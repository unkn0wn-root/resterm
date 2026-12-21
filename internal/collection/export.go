package collection

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const (
	ManifestFile = "manifest.json"

	defaultEnvTemplateFile = "resterm.env.example.json"
	defaultEnvSourceFile   = "resterm.env.json"
	altEnvSourceFile       = "rest-client.env.json"

	envPlaceholder = "REPLACE_ME"
)

type ExportOptions struct {
	Workspace    string
	OutDir       string
	Name         string
	Recursive    bool
	Force        bool
	ProtoSources func(gr *restfile.GRPCRequest, dir string) ([]string, error)
}

type ExportResult struct {
	OutDir       string
	ManifestPath string
	FileCount    int
	Warnings     []string
}

type expFile struct {
	Role FileRole
	Data []byte
}

type bundleFile struct {
	Path string
	Data []byte
}

func ExportBundle(ctx context.Context, o ExportOptions) (ExportResult, error) {
	wsAbs, wsReal, err := resolveDir(o.Workspace, "workspace")
	if err != nil {
		return ExportResult{}, err
	}

	outAbs, err := cleanAbsPath(o.OutDir, "output")
	if err != nil {
		return ExportResult{}, err
	}

	env := newEnvGuard(wsAbs, wsReal)
	byPath := make(map[string]expFile)
	warnings, err := collectRequests(byPath, wsAbs, wsReal, env, o)
	if err != nil {
		return ExportResult{}, err
	}

	envData, err := buildEnvTemplate(wsAbs, wsReal, env)
	if err != nil {
		return ExportResult{}, err
	}
	if err := addFile(byPath, defaultEnvTemplateFile, RoleEnvTemplate, envData); err != nil {
		return ExportResult{}, err
	}

	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = filepath.Base(wsAbs)
	}

	mf, fs := buildManifest(name, byPath)
	if err := writeBundleDir(ctx, outAbs, fs, mf, o.Force); err != nil {
		return ExportResult{}, err
	}

	return ExportResult{
		OutDir:       outAbs,
		ManifestPath: filepath.Join(outAbs, ManifestFile),
		FileCount:    len(mf.Files),
		Warnings:     warnings,
	}, nil
}

type scanKind uint8

const (
	scanRTS scanKind = iota
	scanTemplate
)

type scanKey struct {
	kind         scanKind
	path         string
	baseDir      string
	shadows      string
	scanIncludes bool
}

type fileReadKey struct {
	baseDir string
	ref     string
}

type fileReadResult struct {
	rel  string
	data []byte
	err  error
}

type exportCollector struct {
	rootAbs  string
	rootReal string
	env      *envGuard
	byPath   map[string]expFile
	reads    map[fileReadKey]fileReadResult
	seenScan map[scanKey]struct{}
	warnings map[exportWarning]struct{}
}

type exportWarning struct {
	rel  string
	line int
	text string
}

func (c *exportCollector) warnDynamic(sourceRel string, line int, kind dynamicKind) {
	c.warnings[exportWarning{sourceRel, line, kind.warningText()}] = struct{}{}
}

func (c *exportCollector) warnSkipped(sourceRel string, line int, refPath string, err error) {
	text := fmt.Sprintf("json.file(%q) was not bundled: %v", refPath, err)
	c.warnings[exportWarning{sourceRel, line, text}] = struct{}{}
}

func formatRefLoc(rel string, line int) string {
	if line > 0 {
		return fmt.Sprintf("%s:%d", rel, line)
	}
	return rel
}

func (c *exportCollector) readFile(baseDir, refPath string) (string, []byte, error) {
	key := fileReadKey{baseDir: baseDir, ref: strings.TrimSpace(refPath)}
	if cached, ok := c.reads[key]; ok {
		return cached.rel, cached.data, cached.err
	}
	_, rel, data, err := readWorkspaceFile(c.rootAbs, c.rootReal, baseDir, key.ref, c.env)
	c.reads[key] = fileReadResult{rel: rel, data: data, err: err}
	return rel, data, err
}

func (c *exportCollector) addDep(sourceRel, baseDir string, r ref) error {
	depRel, depData, err := c.readFile(baseDir, r.Path)
	if err != nil {
		// json.file() may never run, so a file the bundle cannot carry is only a warning.
		if r.Optional {
			c.warnSkipped(sourceRel, r.Line, r.Path, err)
			return nil
		}
		return fmt.Errorf("%s: %w", formatRefLoc(sourceRel, r.Line), err)
	}
	if err := addFileNormalized(c.byPath, depRel, r.Role, depData); err != nil {
		return err
	}
	if r.ScanRTS {
		if err := c.scanRTSFile(depRel, depData, baseDir, r.Shadows); err != nil {
			return err
		}
	}
	if r.ScanTPL {
		if err := c.scanTemplateFile(depRel, depData, baseDir, r.Shadows, r.ScanIncludes); err != nil {
			return err
		}
	}
	return nil
}

func (c *exportCollector) scanRTSFile(modRel string, data []byte, baseDir string, shadows []string) error {
	// json.file() resolves from the calling file's directory, so the key includes baseDir.
	key := scanKey{
		kind:    scanRTS,
		path:    modRel,
		baseDir: baseDir,
		shadows: strings.Join(shadows, "\x00"),
	}
	if _, ok := c.seenScan[key]; ok {
		return nil
	}
	c.seenScan[key] = struct{}{}

	for _, r := range rts.FileRefsInModule(rts.NewFile(modRel, data), shadows...) {
		if !r.Static {
			c.warnDynamic(modRel, r.Pos.Line, dynamicJSONFile)
			continue
		}
		if err := c.addDep(modRel, baseDir, ref{
			Path:     r.Path,
			Role:     RoleAsset,
			Optional: true,
			Line:     r.Pos.Line,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (c *exportCollector) scanTemplateFile(
	fileRel string,
	data []byte,
	baseDir string,
	shadows []string,
	scanIncludes bool,
) error {
	key := scanKey{
		kind:         scanTemplate,
		path:         fileRel,
		baseDir:      baseDir,
		shadows:      strings.Join(shadows, "\x00"),
		scanIncludes: scanIncludes,
	}
	if _, ok := c.seenScan[key]; ok {
		return nil
	}
	c.seenScan[key] = struct{}{}

	text := string(data)
	if scanIncludes {
		for inc := range bodyIncludes(text) {
			if inc.Dynamic {
				c.warnDynamic(fileRel, inc.Line, dynamicBodyInclude)
				continue
			}
			if err := c.addDep(fileRel, baseDir, ref{Path: inc.Path, Role: RoleAsset, Line: inc.Line}); err != nil {
				return err
			}
		}
	}
	for expr, lineOff := range vars.TemplateExprs(text) {
		line := lineOff + 1
		for _, r := range rts.FileRefsInExpr(expr, rts.Pos{Line: line}, shadows...) {
			refLine := cmp.Or(r.Pos.Line, line)
			if !r.Static {
				c.warnDynamic(fileRel, refLine, dynamicJSONFile)
				continue
			}
			if err := c.addDep(fileRel, baseDir, ref{
				Path:     r.Path,
				Role:     RoleAsset,
				Optional: true,
				Line:     refLine,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *exportCollector) resolveUseAlias(baseDir, refPath string) string {
	depRel, data, err := c.readFile(baseDir, refPath)
	if err != nil {
		return ""
	}
	return rts.ModuleName(rts.NewFile(depRel, data))
}

func collectRequests(
	byPath map[string]expFile,
	rootAbs, rootReal string,
	env *envGuard,
	o ExportOptions,
) ([]string, error) {
	ents, err := files.ListRequests(rootAbs, files.ListOptions{Recursive: o.Recursive})
	if err != nil {
		return nil, fmt.Errorf("list request files: %w", err)
	}
	for _, ent := range ents {
		if entPath := strings.TrimSpace(ent.Path); entPath != "" && files.IsRequest(entPath) {
			env.scanAncestors(filepath.Dir(entPath), rootAbs)
		}
	}

	col := exportCollector{
		rootAbs:  rootAbs,
		rootReal: rootReal,
		env:      env,
		byPath:   byPath,
		reads:    make(map[fileReadKey]fileReadResult),
		seenScan: make(map[scanKey]struct{}),
		warnings: make(map[exportWarning]struct{}),
	}

	found := false
	for _, ent := range ents {
		entPath := strings.TrimSpace(ent.Path)
		if entPath == "" || !files.IsRequest(entPath) {
			continue
		}

		found = true
		abs, rel, data, err := readWorkspaceFile(rootAbs, rootReal, rootAbs, entPath, env)
		if err != nil {
			return nil, err
		}
		if err := addFileNormalized(byPath, rel, RoleRequest, data); err != nil {
			return nil, err
		}

		doc := parser.Parse(abs, data)
		if err := parser.Check(doc); err != nil {
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}

		baseDir := filepath.Dir(abs)
		collected := collectRefs(doc, func(p string) string {
			return col.resolveUseAlias(baseDir, p)
		})
		for _, dyn := range collected.Dynamic {
			col.warnDynamic(rel, dyn.Line, dyn.Kind)
		}

		refs := collected.Files
		for _, req := range doc.Requests {
			if req.GRPC == nil || len(req.GRPC.ProtoFiles) == 0 || o.ProtoSources == nil {
				continue
			}
			line := req.LineRange.Start
			paths, err := o.ProtoSources(req.GRPC, baseDir)
			if err != nil {
				// The proto reader returns a diagnostic, which is shown in place of plain wrappers.
				return nil, diag.Wrap(err, "collect proto files for "+formatRefLoc(rel, line))
			}
			for _, p := range paths {
				refs = append(refs, ref{Path: p, Role: RoleAsset, Line: line})
			}
		}
		for _, r := range refs {
			if err := col.addDep(rel, baseDir, r); err != nil {
				return nil, err
			}
		}
	}

	if !found {
		return nil, errors.New("no .http/.rest request files found in workspace")
	}
	ws := slices.SortedFunc(maps.Keys(col.warnings), func(a, b exportWarning) int {
		return cmp.Or(strings.Compare(a.rel, b.rel), cmp.Compare(a.line, b.line), strings.Compare(a.text, b.text))
	})
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = formatRefLoc(w.rel, w.line) + ": " + w.text
	}
	return out, nil
}

// addFileNormalized stores a file keyed by a pre-normalized bundle path.
// Callers must validate rel with NormRelPath before calling.
func addFileNormalized(byPath map[string]expFile, rel string, role FileRole, data []byte) error {
	if isManifestFile(rel) {
		return fmt.Errorf("bundle path %q %w", rel, errManifestFile)
	}
	next := expFile{Role: role, Data: data}
	if cur, ok := byPath[rel]; ok {
		if !slices.Equal(cur.Data, next.Data) {
			return fmt.Errorf("path conflict for %s with different content", rel)
		}
		// Same content can appear under multiple roles; keep the most specific role.
		if roleRank(cur.Role) > roleRank(next.Role) {
			next.Role = cur.Role
		}
	}
	byPath[rel] = next
	return nil
}

func addFile(byPath map[string]expFile, rel string, role FileRole, data []byte) error {
	rel, err := NormRelPath(rel)
	if err != nil {
		return fmt.Errorf("invalid bundle path %q: %w", rel, err)
	}
	return addFileNormalized(byPath, rel, role, data)
}

func roleRank(r FileRole) int {
	switch r {
	case RoleRequest:
		return 4
	case RoleEnvTemplate:
		return 3
	case RoleScript:
		return 2
	default:
		return 1
	}
}

func buildManifest(name string, byPath map[string]expFile) (Manifest, []bundleFile) {
	files := make([]File, 0, len(byPath))
	out := make([]bundleFile, 0, len(byPath))
	for p, f := range byPath {
		files = append(files, File{
			Path:   p,
			Role:   f.Role,
			Size:   int64(len(f.Data)),
			Digest: SumSHA256(f.Data),
		})
		out = append(out, bundleFile{Path: p, Data: f.Data})
	}

	// Files are already valid by construction:
	// paths come from NormRelPath, roles are from fixed enums, size and digest
	// are derived directly from file bytes.
	return NewManifest(name, files), out
}

func writeBundleDir(ctx context.Context, outAbs string, files []bundleFile, m Manifest, force bool) error {
	return replaceDir(ctx, outAbs, force, func(dir string) error {
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			dst, err := SafeJoin(dir, f.Path)
			if err != nil {
				return fmt.Errorf("prepare bundle path %s: %w", f.Path, err)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return fmt.Errorf("create bundle dir for %s: %w", f.Path, err)
			}
			if err := os.WriteFile(dst, f.Data, 0o644); err != nil {
				return fmt.Errorf("write bundle file %s: %w", f.Path, err)
			}
		}

		manData, err := EncodeManifest(m)
		if err != nil {
			return err
		}
		manPath := filepath.Join(dir, ManifestFile)
		if err := os.WriteFile(manPath, manData, 0o644); err != nil {
			return fmt.Errorf("write manifest: %w", err)
		}
		return nil
	})
}

func replaceDir(ctx context.Context, outAbs string, force bool, fill func(dir string) error) error {
	parent := filepath.Dir(outAbs)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create output parent dir: %w", err)
	}
	parentReal := parent
	if p, err := filepath.EvalSymlinks(parent); err == nil {
		parentReal = p
	}
	outReal := filepath.Join(parentReal, filepath.Base(outAbs))

	fi, err := os.Lstat(outReal)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat output path: %w", err)
	}

	exists := err == nil
	if exists {
		switch {
		case !force:
			return fmt.Errorf("output path already exists: %s", outAbs)
		case fi.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a link. Remove the link or choose another path", outAbs)
		case !fi.IsDir() || !isBundle(outReal):
			return fmt.Errorf("%s exists and is not a resterm bundle. Remove it or choose another path", outAbs)
		}
	}

	// The stage sits next to outAbs so both renames stay on one file system.
	stage, err := os.MkdirTemp(parentReal, ".resterm-collection-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}

	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(stage)
		}
	}()

	// The old bundle moves into the stage during the swap, so the new one gets its own folder.
	src := filepath.Join(stage, "bundle")
	if err := os.Mkdir(src, 0o700); err != nil {
		return fmt.Errorf("create temp bundle dir: %w", err)
	}
	if err := fill(src); err != nil {
		return err
	}
	// A cancel is honored up to here. The swap itself is never cut short.
	if err := ctx.Err(); err != nil {
		return err
	}

	old := filepath.Join(stage, "old")
	if exists {
		if err := os.Rename(outReal, old); err != nil {
			return fmt.Errorf("move old bundle aside: %w", err)
		}
	}
	if err := os.Rename(src, outReal); err != nil {
		err = fmt.Errorf("move bundle into place: %w", err)
		if !exists {
			return err
		}
		if rerr := os.Rename(old, outReal); rerr != nil {
			keep = true
			return errors.Join(err, fmt.Errorf("%w. The old bundle is in %s", rerr, old))
		}
		return err
	}
	return nil
}

func isBundle(dir string) bool {
	if fi, err := os.Lstat(filepath.Join(dir, ManifestFile)); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	_, err := readBundleManifest(dir)
	return err == nil
}
