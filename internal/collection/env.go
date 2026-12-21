package collection

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/vars"
)

const maxSymlinkHops = 40

var errEnvironmentFile = errors.New(
	"reads an environment file, which a bundle carries only as " + defaultEnvTemplateFile,
)

func isEnvironmentFile(path string) bool {
	return vars.IsEnvFileName(path) || vars.LooksLikeEnvFile(path) || vars.IsDotEnvPath(path)
}

// envGuard identifies workspace environment files by both name (across symlink
// hops) and filesystem identity (os.SameFile), preventing symlinked or
// hard-linked environment files from being exported unredacted under another name.
type envGuard struct {
	rootAbs  string
	rootReal string
	scanned  map[string]struct{}
	files    []os.FileInfo
}

func newEnvGuard(rootAbs, rootReal string) *envGuard {
	g := &envGuard{
		rootAbs:  rootAbs,
		rootReal: rootReal,
		scanned:  make(map[string]struct{}),
	}
	g.scanDir(rootAbs)
	g.scanDir(rootReal)
	return g
}

func (g *envGuard) scanAncestors(dir, base string) {
	if g == nil || dir == "" || base == "" {
		return
	}
	cur := filepath.Clean(dir)
	base = filepath.Clean(base)
	for withinBase(base, cur) {
		g.scanDir(cur)
		if cur == base {
			return
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return
		}
		cur = parent
	}
}

func (g *envGuard) scanDir(dir string) {
	if g == nil || dir == "" {
		return
	}
	dir = filepath.Clean(dir)
	key := dir
	if realDir, err := filepath.EvalSymlinks(dir); err == nil {
		key = realDir
	}
	if _, ok := g.scanned[key]; ok {
		return
	}
	g.scanned[key] = struct{}{}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !isEnvironmentFile(ent.Name()) {
			continue
		}
		// Stat follows symlinks so os.SameFile matches the target file too.
		info, err := os.Stat(filepath.Join(dir, ent.Name()))
		if err != nil || info.IsDir() {
			continue
		}
		g.files = append(g.files, info)
	}
}

func (g *envGuard) isEnvFile(abs, real string, info os.FileInfo) bool {
	if isEnvironmentFile(abs) || isEnvironmentFile(real) || hasEnvSymlinkHop(abs) {
		return true
	}
	if g == nil || info == nil {
		return false
	}
	g.scanAncestors(filepath.Dir(abs), g.rootAbs)
	g.scanAncestors(filepath.Dir(real), g.rootReal)
	for _, envInfo := range g.files {
		if os.SameFile(info, envInfo) {
			return true
		}
	}
	return false
}

func hasEnvSymlinkHop(abs string) bool {
	cur := filepath.Clean(abs)
	for range maxSymlinkHops {
		if isEnvironmentFile(cur) {
			return true
		}
		info, err := os.Lstat(cur)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, err := os.Readlink(cur)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(target) {
			dir := filepath.Dir(cur)
			if realDir, err := filepath.EvalSymlinks(dir); err == nil {
				dir = realDir
			}
			target = filepath.Join(dir, target)
		}
		cur = filepath.Clean(target)
	}
	return false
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
		if env.isEnvFile(wf.abs, wf.real, wf.info) {
			return nil, fmt.Errorf("reference %q %w", defaultEnvTemplateFile, errEnvironmentFile)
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
	if err := json.Unmarshal(raw, &v); err != nil {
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
