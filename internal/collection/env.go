package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// Matches Go's filepath.EvalSymlinks symlink hop limit.
const maxSymlinkHops = 255

var (
	errEnvironmentFile = errors.New(
		"reads an environment file, which a bundle carries only as " + defaultEnvTemplateFile,
	)
	errEnvTemplateLinksEnv = errors.New(
		"links to an environment file, which must not be copied unredacted",
	)
)

func isEnvironmentFile(path string) bool {
	return vars.IsEnvFileName(path) || vars.LooksLikeEnvFile(path) || vars.IsDotEnvPath(path)
}

// envGuard identifies workspace environment files by both name (across every
// symlink hop) and filesystem identity (os.SameFile), preventing symlinked or
// hard-linked environment files from being exported unredacted under another name.
type envGuard struct {
	files []os.FileInfo
}

func newEnvGuard(ctx context.Context, rootReal string) (*envGuard, error) {
	var files []os.FileInfo
	err := filepath.WalkDir(rootReal, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if p == rootReal {
				return walkErr
			}
			return nil
		}
		if d.IsDir() {
			if p != rootReal && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !isEnvironmentFile(d.Name()) {
			return nil
		}
		// Stat follows symlinks so os.SameFile matches the target file too.
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			return nil
		}
		files = append(files, info)
		return nil
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("scan workspace environment files: %w", err)
	}
	return &envGuard{files: files}, nil
}

func (g *envGuard) isEnvFile(abs, real string, info os.FileInfo) (bool, error) {
	if isEnvironmentFile(abs) || isEnvironmentFile(real) {
		return true, nil
	}
	hop, err := hasEnvSymlinkHop(abs)
	if err != nil {
		return false, err
	}
	if hop {
		return true, nil
	}
	if g == nil || info == nil {
		return false, nil
	}
	for _, envInfo := range g.files {
		if os.SameFile(info, envInfo) {
			return true, nil
		}
	}
	return false, nil
}

// hasEnvSymlinkHop walks abs segment-by-segment (resolving directory symlinks
// before applying "..") and reports whether any terminal symlink hop names an
// environment file. Fails closed on symlink loop/limit or inspection errors.
func hasEnvSymlinkHop(abs string) (bool, error) {
	resolved, pending := splitPathRoot(abs)
	hops := 0

	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		switch seg {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}

		next := filepath.Join(resolved, seg)
		info, err := os.Lstat(next)
		if err != nil {
			return false, fmt.Errorf("inspect path %s: %w", next, err)
		}
		if len(pending) == 0 && !info.IsDir() && isEnvironmentFile(next) {
			return true, nil
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}

		hops++
		if hops > maxSymlinkHops {
			return false, fmt.Errorf("too many symlink hops resolving %s", abs)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return false, fmt.Errorf("read symlink %s: %w", next, err)
		}
		var targetSegs []string
		switch {
		case filepath.IsAbs(target):
			resolved, targetSegs = splitPathRoot(target)
		case len(target) > 0 && os.IsPathSeparator(target[0]):
			resolved = filepath.VolumeName(resolved) + string(filepath.Separator)
			targetSegs = splitPathSegs(target)
		default:
			targetSegs = splitPathSegs(target)
		}
		pending = slices.Concat(targetSegs, pending)
	}
	return false, nil
}

func splitPathRoot(p string) (string, []string) {
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	if len(rest) > 0 && os.IsPathSeparator(rest[0]) {
		vol += string(filepath.Separator)
		rest = rest[1:]
	}
	return vol, splitPathSegs(rest)
}

func splitPathSegs(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool {
		return r < 128 && os.IsPathSeparator(byte(r))
	})
}

func buildEnvTemplate(rootAbs, rootReal string, env *envGuard) ([]byte, error) {
	abs, err := resolveWorkspacePath(rootAbs, rootAbs, defaultEnvTemplateFile)
	if err != nil {
		return nil, err
	}
	wf, ok, err := statWorkspaceAbsFileIfExists(rootReal, abs, defaultEnvTemplateFile)
	if err != nil {
		return nil, err
	}
	if ok {
		isEnv, err := env.isEnvFile(wf.abs, wf.real, wf.info)
		if err != nil {
			return nil, err
		}
		if isEnv {
			return nil, fmt.Errorf("%s %w", defaultEnvTemplateFile, errEnvTemplateLinksEnv)
		}
		data, err := os.ReadFile(wf.real)
		if err != nil {
			return nil, fmt.Errorf("read file %s: %w", wf.abs, err)
		}
		return data, nil
	}

	srcs := []string{defaultEnvSourceFile, altEnvSourceFile}
	for _, src := range srcs {
		raw, ok, err := readWorkspaceFileIfExists(rootAbs, rootReal, src)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		return redactEnv(raw, src)
	}

	return []byte("{}\n"), nil
}

func redactEnv(raw []byte, src string) ([]byte, error) {
	var v any
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte(str.BOM)), &v); err != nil {
		return nil, fmt.Errorf("parse env file %s: %w", src, err)
	}
	mask := redactEnvironment(v)
	data, err := json.MarshalIndent(mask, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode env template from %s: %w", src, err)
	}
	return ensureTrailingNewline(data), nil
}

func redactEnvironment(v any) any {
	root, ok := v.(map[string]any)
	if !ok || !hasEnvKey(root, vars.GroupsEnvKey) {
		return redactAny(v)
	}
	out := make(map[string]any, len(root))
	for key, value := range root {
		if envKey(key) == vars.GroupsEnvKey {
			out[key] = redactGroups(value)
			continue
		}
		out[key] = redactAny(value)
	}
	return out
}

func redactGroups(v any) any {
	groups, ok := v.(map[string]any)
	if !ok {
		return redactAny(v)
	}
	out := make(map[string]any, len(groups))
	for name, value := range groups {
		group, ok := value.(map[string]any)
		if !ok {
			out[name] = redactAny(value)
			continue
		}
		profiles := make(map[string]any, len(group))
		for key, profile := range group {
			if envKey(key) == vars.DefaultEnvKey {
				if _, ok := profile.(string); ok {
					profiles[key] = profile
				} else {
					profiles[key] = redactAny(profile)
				}
			} else {
				profiles[key] = redactAny(profile)
			}
		}
		out[name] = profiles
	}
	return out
}

func hasEnvKey(m map[string]any, want string) bool {
	for key := range m {
		if envKey(key) == want {
			return true
		}
	}
	return false
}

func envKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func redactAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			out[k] = redactAny(child)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = redactAny(t[i])
		}
		return out
	default:
		return envPlaceholder
	}
}
