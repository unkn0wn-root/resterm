package openapi

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
)

const (
	discoverMaxDepth           = 8
	discoverMaxSpecs           = 200
	discoverMaxScanned         = 2000
	yamlScanInitBufBytes       = 16 << 10
	yamlScanMaxLineBytes       = 1 << 20
	maxLeadingWhitespaceToSkip = 4 << 10

	specExtYAML = ".yaml"
	specExtYML  = ".yml"
	specExtJSON = ".json"

	specKeyOpenAPI = "openapi"
	specKeySwagger = "swagger"
	specKeyInfo    = "info"
	specKeyTitle   = "title"
)

var utf8BOM = [...]byte{0xEF, 0xBB, 0xBF}

type DiscoverOptions struct {
	NoRecursive bool
}

type DiscoveredSpec struct {
	Path        string `json:"path"`
	RelPath     string `json:"rel_path"`
	SpecVersion string `json:"spec_version"`
	Title       string `json:"title,omitempty"`
}

func DiscoverSpecs(
	ctx context.Context,
	root string,
	opts DiscoverOptions,
) (specs []DiscoveredSpec, truncated bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	cleanRoot := filepath.Clean(root)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return nil, false, fmt.Errorf("stat discovery root: %w", err)
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("discovery root %s is not a directory", cleanRoot)
	}
	walkRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return nil, false, fmt.Errorf("resolve discovery root: %w", err)
	}

	s := specScanner{root: cleanRoot, walkRoot: walkRoot, maxDepth: discoverMaxDepth}
	if opts.NoRecursive {
		s.maxDepth = 0
	}
	if err := s.scan(ctx); err != nil {
		return nil, false, err
	}
	slices.SortFunc(s.specs, func(a, b DiscoveredSpec) int {
		return cmp.Compare(a.RelPath, b.RelPath)
	})
	return s.specs, s.truncated, nil
}

type specScanner struct {
	root      string
	walkRoot  string
	maxDepth  int
	scanned   int
	specs     []DiscoveredSpec
	truncated bool
}

// Level by level, so a deep folder cannot use up the scan budget before nearer ones are read.
func (s *specScanner) scan(ctx context.Context) error {
	dirs := []string{"."}
	for depth := 0; len(dirs) > 0; depth++ {
		var next []string
		for _, dir := range dirs {
			sub, err := s.scanDir(ctx, dir, depth)
			if err != nil || s.truncated {
				return err
			}
			next = append(next, sub...)
		}
		dirs = next
	}
	return nil
}

func (s *specScanner) scanDir(ctx context.Context, dir string, depth int) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.walkRoot, dir))
	if err != nil {
		if dir == "." {
			return nil, err
		}
		// A folder below the root that cannot be read is skipped.
		return nil, nil
	}
	var sub []string
	for _, d := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := filepath.Join(dir, d.Name())
		if d.IsDir() {
			if depth < s.maxDepth && !skipDiscoverDir(d.Name()) {
				sub = append(sub, rel)
			}
			continue
		}
		s.scanFile(d, rel)
		if s.truncated {
			return nil, nil
		}
	}
	return sub, nil
}

func (s *specScanner) scanFile(d fs.DirEntry, rel string) {
	if !isCandidateSpecExt(d.Name()) {
		return
	}
	fi, err := d.Info()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > parser.MaxSpecBytes {
		return
	}
	if s.scanned == discoverMaxScanned {
		s.truncated = true
		return
	}
	s.scanned++
	ver, title, ok := sniffSpecFile(filepath.Join(s.walkRoot, rel))
	if !ok {
		return
	}
	if len(s.specs) == discoverMaxSpecs {
		s.truncated = true
		return
	}
	s.specs = append(s.specs, DiscoveredSpec{
		Path:        filepath.Join(s.root, rel),
		RelPath:     filepath.ToSlash(rel),
		SpecVersion: ver,
		Title:       title,
	})
}

func skipDiscoverDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor"
}

func isCandidateSpecExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case specExtYAML, specExtYML, specExtJSON:
		return true
	default:
		return false
	}
}

func sniffSpecFile(p string) (version, title string, ok bool) {
	f, err := os.Open(p)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReader(io.LimitReader(f, parser.MaxSpecBytes))
	if bom, err := br.Peek(len(utf8BOM)); err == nil && slices.Equal(bom, utf8BOM[:]) {
		_, _ = br.Discard(len(utf8BOM))
	}

	if strings.EqualFold(filepath.Ext(p), specExtJSON) || startsWithJSONObject(br) {
		return sniffJSONSpec(br)
	}
	return sniffYAMLSpec(br)
}

// startsWithJSONObject leaves the '{' unread for the JSON decoder.
func startsWithJSONObject(br *bufio.Reader) bool {
	for range maxLeadingWhitespaceToSkip {
		b, err := br.ReadByte()
		if err != nil {
			return false
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			_ = br.UnreadByte()
			return b == '{'
		}
	}
	return false
}

func sniffJSONSpec(r io.Reader) (version, title string, ok bool) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", "", false
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim || delim != '{' {
		return "", "", false
	}

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			break
		}
		key, isStr := keyTok.(string)
		if !isStr {
			break
		}
		switch key {
		case specKeyOpenAPI, specKeySwagger:
			var v string
			if err := dec.Decode(&v); err == nil {
				if v = strings.TrimSpace(v); isSpecVersion(v) {
					version = v
				}
			}
		case specKeyInfo:
			var info struct {
				Title string `json:"title"`
			}
			if err := dec.Decode(&info); err == nil {
				title = strings.TrimSpace(info.Title)
			}
		default:
			if err := skipJSONValue(dec); err != nil {
				return version, title, version != ""
			}
		}
		if version != "" && title != "" {
			break
		}
	}
	return version, title, version != ""
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || (delim != '{' && delim != '[') {
		return nil
	}
	depth := 1
	for depth > 0 {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, isDelim := t.(json.Delim); isDelim {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

func sniffYAMLSpec(r io.Reader) (version, title string, ok bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, yamlScanInitBufBytes), yamlScanMaxLineBytes)

	inInfo := false
	infoIndent := -1

	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "---" || trimmed == "..." {
			continue
		}

		indent := leadingSpaces(line)
		if indent == 0 {
			inInfo = false
			infoIndent = -1
			key, val, hasColon := splitYAMLKeyValue(line)
			if !hasColon {
				continue
			}
			switch key {
			case specKeyOpenAPI, specKeySwagger:
				if v := cleanYAMLScalar(val); isSpecVersion(v) {
					version = v
				}
			case specKeyInfo:
				if cleanYAMLScalar(val) == "" {
					inInfo = true
				}
			}
		} else if inInfo {
			if infoIndent < 0 {
				infoIndent = indent
			}
			if indent == infoIndent {
				key, val, hasColon := splitYAMLKeyValue(trimmed)
				if hasColon && key == specKeyTitle {
					if v := cleanYAMLScalar(val); v != "" {
						title = v
					}
				}
			}
		}

		if version != "" && title != "" {
			break
		}
	}

	return version, title, version != ""
}

func isSpecVersion(v string) bool {
	return v != "" && '0' <= v[0] && v[0] <= '9'
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func splitYAMLKeyValue(line string) (key, val string, ok bool) {
	k, v, found := strings.Cut(line, ":")
	if !found {
		return "", "", false
	}
	k = strings.Trim(strings.TrimSpace(k), `"'`)
	if k == "" {
		return "", "", false
	}
	return k, strings.TrimSpace(v), true
}

func cleanYAMLScalar(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "|" || raw == ">" || strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") {
		return ""
	}
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		return strings.TrimSpace(raw[1 : len(raw)-1])
	}
	if idx := strings.Index(raw, " #"); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	return strings.Trim(raw, `"'`)
}
