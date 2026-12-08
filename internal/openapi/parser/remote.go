package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pb33f/libopenapi/index"
	"go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/http/origin"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	importUserAgent = "resterm-openapi-import"
	importAccept    = "application/json, application/yaml, application/x-yaml, " +
		"text/yaml, text/plain;q=0.9, */*;q=0.8"
	maxRedirects = 10

	MaxSpecBytes        = 50 << 20 // 50 MiB
	DefaultFetchTimeout = 30 * time.Second
)

var defaultHTTPClient = &http.Client{Timeout: DefaultFetchTimeout}

// ParseSpecURL reports false for local paths, Windows drive paths like C:\spec.yaml included.
func ParseSpecURL(src string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(src))
	if err != nil {
		return nil, false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return nil, false
		}
		return u, true
	default:
		return nil, false
	}
}

func (l Loader) httpClient(headers http.Header) *http.Client {
	base := defaultHTTPClient
	if l.Client != nil {
		base = l.Client
	}
	return clientWithOriginScopedHeaders(base, headers)
}

func clientWithOriginScopedHeaders(base *http.Client, scoped http.Header) *http.Client {
	if len(scoped) == 0 {
		return base
	}
	scopedSet := make(map[string]struct{}, len(scoped))
	for k := range scoped {
		scopedSet[strings.ToLower(k)] = struct{}{}
	}

	c := *base
	prev := base.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if prev != nil {
			if err := prev(req, via); err != nil {
				return err
			}
		} else if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if len(via) > 0 && !origin.Same(via[0].URL, req.URL) {
			for k := range req.Header {
				if _, drop := scopedSet[strings.ToLower(k)]; drop {
					delete(req.Header, k)
				}
			}
		}
		return nil
	}
	return &c
}

func (l Loader) fetchRemote(
	ctx context.Context,
	u *url.URL,
	headers http.Header,
) ([]byte, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build request: %w", err)
	}
	applyFetchHeaders(req, headers)

	resp, err := l.httpClient(headers).Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch spec: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, nil, fmt.Errorf("fetch spec: unexpected status %s", resp.Status)
	}

	body, err := readRemoteBody(resp.Body, "spec")
	if err != nil {
		return nil, nil, err
	}

	return body, resp.Request.URL, nil
}

func (l Loader) remoteHandlerWithHeaders(
	ctx context.Context,
	authOrigin *url.URL,
	headers http.Header,
	check func(u *url.URL, body []byte) error,
) func(string) (*http.Response, error) {
	client := l.httpClient(headers)
	return func(raw string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(req.URL.Scheme, "http") && !strings.EqualFold(req.URL.Scheme, "https") {
			return nil, fmt.Errorf("fetch external ref: unsupported scheme %q", req.URL.Scheme)
		}
		// A ref on another origin, a redirect target included, never sees the headers.
		var reqHeaders http.Header
		if len(headers) > 0 && authOrigin != nil && origin.Same(authOrigin, req.URL) {
			reqHeaders = headers
		}
		applyFetchHeaders(req, reqHeaders)

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("fetch external ref: unexpected status %s", resp.Status)
		}
		body, err := readRemoteBody(resp.Body, "external ref")
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if check != nil {
			if err := check(req.URL, body); err != nil {
				return nil, err
			}
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		return resp, nil
	}
}

func applyFetchHeaders(req *http.Request, custom http.Header) {
	req.Header.Set("User-Agent", importUserAgent)
	req.Header.Set("Accept", importAccept)
	for name, vals := range custom {
		if len(vals) == 0 {
			continue
		}
		req.Header.Del(name)
		for _, v := range vals {
			req.Header.Add(name, v)
		}
	}
}

func readRemoteBody(r io.Reader, subject string) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, MaxSpecBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s body: %w", subject, err)
	}
	if int64(len(body)) > MaxSpecBytes {
		return nil, fmt.Errorf("%s exceeds maximum size of %d bytes", subject, MaxSpecBytes)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("%s response body was empty", subject)
	}
	return body, nil
}

// libopenapi resolves refs against BaseURL as a directory, not as the spec file.
func baseDirURL(u *url.URL) *url.URL {
	c := *u
	c.RawQuery = ""
	c.Fragment = ""
	if i := strings.LastIndex(c.Path, "/"); i >= 0 {
		c.Path = c.Path[:i+1]
	} else {
		c.Path = "/"
	}
	return &c
}

func resolveRelativeServers(spec *model.Spec, base *url.URL) {
	fix := func(servers []model.Server) {
		for i := range servers {
			servers[i].URL = absoluteServerURL(base, servers[i].URL)
		}
	}
	fix(spec.Servers)
	for i := range spec.Operations {
		fix(spec.Operations[i].Servers)
	}
}

func absoluteServerURL(base *url.URL, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return raw
	}
	ref, err := url.Parse(s)
	if err != nil || ref.IsAbs() {
		return raw
	}
	return base.ResolveReference(ref).String()
}

// Absolute refs let libopenapi run without a BaseURL, which would move every ref to its host.
func resolveRootRemoteRefs(root *yaml.Node, base *url.URL) map[*yaml.Node]string {
	orig := make(map[*yaml.Node]string)
	for _, n := range refValues(root) {
		if abs, ok := resolveRemoteRefURI(base, n.Value); ok {
			orig[n] = n.Value
			n.Value = abs
		}
	}
	return orig
}

// libopenapi fetches every Swagger 2.0 ref from the spec's host, so refs elsewhere are refused.
func checkSwagger2Refs(root *yaml.Node, base *url.URL) error {
	for _, n := range refValues(root) {
		path, _, _ := strings.Cut(n.Value, "#")
		ref, err := url.Parse(path)
		if path == "" || err != nil {
			continue
		}
		u := base.ResolveReference(ref)
		if (u.Scheme == "http" || u.Scheme == "https") && !origin.Same(base, u) {
			return fmt.Errorf(
				"unsupported Swagger 2.0 $ref %q on another host than the spec (%s)",
				n.Value,
				origin.Of(base),
			)
		}
	}
	return nil
}

// refValues asks libopenapi's index, so the refs are the ones its build follows.
func refValues(root *yaml.Node) []*yaml.Node {
	cfg := index.CreateClosedAPIIndexConfig()
	cfg.Logger = slog.New(slog.DiscardHandler)
	cfg.AvoidBuildIndex = true
	refs := index.NewSpecIndexWithConfig(root, cfg).GetRawReferencesSequenced()
	out := make([]*yaml.Node, len(refs))
	for i, r := range refs {
		// KeyNode holds the $ref value, not the key.
		out[i] = r.KeyNode
	}
	return out
}

func resolveRemoteRefURI(base *url.URL, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	refPath, frag, hasFrag := strings.Cut(trimmed, "#")
	if refPath == "" {
		return "", false
	}
	refURL, err := url.Parse(refPath)
	if err != nil || refURL.IsAbs() {
		return "", false
	}
	resolved := base.ResolveReference(refURL).String()
	if hasFrag {
		resolved += "#" + frag
	}
	return resolved, true
}

// confinedLocalFS keeps every ref lookup inside baseDir, through symlinks too.
type confinedLocalFS struct {
	baseDir     string
	realBaseDir string
	inner       *index.LocalFS
	logger      *slog.Logger
}

func newConfinedLocalFS(absDir string) *confinedLocalFS {
	cleanBase := filepath.Clean(absDir)
	realBase := cleanBase
	if resolved, err := filepath.EvalSymlinks(cleanBase); err == nil {
		realBase = filepath.Clean(resolved)
	}
	return &confinedLocalFS{
		baseDir:     cleanBase,
		realBaseDir: realBase,
	}
}

func (c *confinedLocalFS) SetRolodex(r *index.Rolodex) {
	if r == nil {
		return
	}
	idxCfg := r.GetConfig()
	if idxCfg != nil {
		idxCfg.AllowFileLookup = true
	}
	lfs, err := index.NewLocalFSWithConfig(&index.LocalFSConfig{
		BaseDirectory: c.baseDir,
		IndexConfig:   idxCfg,
		Logger:        c.logger,
	})
	if err != nil {
		return
	}
	lfs.SetRolodex(r)
	if c.logger != nil {
		lfs.SetLogger(c.logger)
	}
	c.inner = lfs
}

func (c *confinedLocalFS) SetLogger(logger *slog.Logger) {
	c.logger = logger
	if c.inner != nil {
		c.inner.SetLogger(logger)
	}
}

func (c *confinedLocalFS) GetFiles() map[string]index.RolodexFile {
	if c.inner == nil {
		return nil
	}
	return c.inner.GetFiles()
}

func (c *confinedLocalFS) Open(name string) (fs.File, error) {
	return c.OpenWithContext(context.Background(), name)
}

func (c *confinedLocalFS) OpenWithContext(ctx context.Context, name string) (fs.File, error) {
	if c.inner == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrClosed}
	}
	target, err := c.resolveContained(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return c.inner.OpenWithContext(ctx, target)
}

func (c *confinedLocalFS) Stat(name string) (fs.FileInfo, error) {
	target, err := c.resolveContained(name)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return os.Stat(target)
}

func (c *confinedLocalFS) resolveContained(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fs.ErrInvalid
	}
	var cand string
	if filepath.IsAbs(name) {
		cand = filepath.Clean(name)
	} else {
		cand = filepath.Clean(filepath.Join(c.baseDir, filepath.FromSlash(name)))
	}
	if !isWithinDir(c.baseDir, cand) {
		return "", fs.ErrPermission
	}
	realCand, err := filepath.EvalSymlinks(cand)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fs.ErrNotExist
		}
		return "", err
	}
	realCand = filepath.Clean(realCand)
	if !isWithinDir(c.realBaseDir, realCand) {
		return "", fs.ErrPermission
	}
	info, err := os.Stat(realCand)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && info.Size() > MaxSpecBytes {
		return "", fmt.Errorf("external ref exceeds maximum size of %d bytes", MaxSpecBytes)
	}
	return cand, nil
}

func isWithinDir(baseDir, target string) bool {
	rel, err := filepath.Rel(baseDir, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
