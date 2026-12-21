package collection

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type fsPathError struct {
	msg string
	err *fs.PathError
}

func (e *fsPathError) Error() string { return e.msg }
func (e *fsPathError) Unwrap() error { return e.err }

func newFSPathError(op, abs string, cause error, msg string) error {
	return &fsPathError{
		msg: msg,
		err: &fs.PathError{Op: op, Path: abs, Err: cause},
	}
}

func NormRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("collection path is empty")
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("collection path contains null byte")
	}

	// Manifest paths are canonical slash-separated paths.
	p = strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("absolute path is not allowed: %q", p)
	}
	if hasWinDrive(p) {
		return "", fmt.Errorf("volume path is not allowed: %q", p)
	}

	c := path.Clean(p)
	if c == "." || c == "" {
		return "", fmt.Errorf("path resolves to empty: %q", p)
	}
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("path escapes bundle root: %q", p)
	}
	return c, nil
}

func SafeJoin(base, rel string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", errors.New("base path is empty")
	}
	rel, err := NormRelPath(rel)
	if err != nil {
		return "", err
	}

	base = filepath.Clean(base)
	if !filepath.IsAbs(base) {
		abs, err := filepath.Abs(base)
		if err != nil {
			return "", fmt.Errorf("resolve base path: %w", err)
		}
		base = abs
	}
	dst := filepath.Join(base, filepath.FromSlash(rel))
	if !withinBase(base, dst) {
		return "", fmt.Errorf("path escapes target root: %q", rel)
	}
	return dst, nil
}

func withinBase(base, dst string) bool {
	if base == "" || dst == "" {
		return false
	}
	if !filepath.IsAbs(base) || !filepath.IsAbs(dst) {
		return false
	}

	rel, err := filepath.Rel(base, dst)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	rel = filepath.ToSlash(rel)
	return rel != ".." && !strings.HasPrefix(rel, "../")
}

// hasWinDrive rejects Windows volume paths so manifests remain portable and
// cannot escape roots on Windows after slash normalization.
func hasWinDrive(p string) bool {
	if len(p) < 2 {
		return false
	}
	a := p[0]
	if (a < 'a' || a > 'z') && (a < 'A' || a > 'Z') {
		return false
	}
	return p[1] == ':'
}

func cleanAbsPath(raw, label string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("%s path is required", label)
	}
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", fmt.Errorf("resolve %s path: %w", label, err)
	}
	return abs, nil
}

func resolveDir(path, label string) (abs, real string, err error) {
	abs, err = cleanAbsPath(path, label)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", fmt.Errorf("stat %s: %w", label, err)
	}
	if !info.IsDir() {
		return "", "", newFSPathError(
			"stat",
			abs,
			errors.New("not a directory"),
			fmt.Sprintf("%s is not a directory: %s", label, abs),
		)
	}
	real, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s: %w", label, err)
	}
	return abs, real, nil
}

type workspaceFile struct {
	abs  string
	real string
	info os.FileInfo
}

func resolveWorkspacePath(rootAbs, baseDir, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("dependency path is empty")
	}
	abs := filepath.Clean(filepath.Join(baseDir, ref))
	if filepath.IsAbs(ref) {
		abs = filepath.Clean(ref)
	}
	if !withinBase(rootAbs, abs) {
		return "", fmt.Errorf("reference %q resolves outside workspace (%s)", ref, abs)
	}
	return abs, nil
}

func readWorkspaceFile(rootAbs, rootReal, baseDir, ref string, env *envGuard) (string, string, []byte, error) {
	abs, err := resolveWorkspacePath(rootAbs, baseDir, ref)
	if err != nil {
		return "", "", nil, err
	}

	wf, ok, err := statWorkspaceAbsFileIfExists(rootReal, abs, ref)
	if err != nil {
		return "", "", nil, err
	}
	if !ok {
		return "", "", nil, newFSPathError("stat", abs, fs.ErrNotExist, "referenced file not found: "+abs)
	}
	// A symlink or hard link must not carry an environment file into a bundle under another name.
	isEnv, err := env.isEnvFile(wf.abs, wf.real, wf.info)
	if err != nil {
		return "", "", nil, err
	}
	if isEnv {
		return "", "", nil, fmt.Errorf("reference %q %w", strings.TrimSpace(ref), errEnvironmentFile)
	}

	rel, err := filepath.Rel(rootAbs, wf.abs)
	if err != nil {
		return "", "", nil, fmt.Errorf("make relative path for %s: %w", wf.abs, err)
	}
	rel, err = NormRelPath(filepath.ToSlash(rel))
	if err != nil {
		return "", "", nil, fmt.Errorf("normalize bundle path for %s: %w", wf.abs, err)
	}
	if isManifestFile(rel) {
		return "", "", nil, fmt.Errorf("reference %q %w", strings.TrimSpace(ref), errManifestFile)
	}

	data, err := os.ReadFile(wf.real)
	if err != nil {
		return "", "", nil, fmt.Errorf("read file %s: %w", wf.abs, err)
	}
	return wf.abs, rel, data, nil
}

func readWorkspaceFileIfExists(rootAbs, rootReal, rel string) ([]byte, bool, error) {
	abs, err := resolveWorkspacePath(rootAbs, rootAbs, rel)
	if err != nil {
		return nil, false, err
	}

	wf, ok, err := statWorkspaceAbsFileIfExists(rootReal, abs, rel)
	if err != nil || !ok {
		return nil, ok, err
	}
	data, err := os.ReadFile(wf.real)
	if err != nil {
		return nil, false, fmt.Errorf("read file %s: %w", wf.abs, err)
	}
	return data, true, nil
}

func statWorkspaceAbsFileIfExists(rootReal, abs, ref string) (workspaceFile, bool, error) {
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return workspaceFile{}, false, nil
		}
		return workspaceFile{}, false, fmt.Errorf("stat referenced file %s: %w", abs, err)
	}
	if info.IsDir() {
		return workspaceFile{}, false, newFSPathError(
			"stat",
			abs,
			errors.New("is a directory"),
			"referenced path is a directory: "+abs,
		)
	}

	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return workspaceFile{}, false, fmt.Errorf("resolve referenced file %s: %w", abs, err)
	}
	if !withinBase(rootReal, real) {
		return workspaceFile{}, false, fmt.Errorf(
			"reference %q resolves outside workspace via symlink (%s)",
			strings.TrimSpace(ref),
			real,
		)
	}

	return workspaceFile{abs: abs, real: real, info: info}, true, nil
}
