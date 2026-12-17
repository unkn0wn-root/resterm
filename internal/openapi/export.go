package openapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

const (
	outputDirPerm  = 0o755
	outputFilePerm = 0o600
)

type OutputLayout string

const (
	LayoutSingleFile OutputLayout = "single"
	LayoutSplitByTag OutputLayout = "split"
)

type ExportOptions struct {
	Layout        OutputLayout
	DestPath      string
	SourcePath    string
	Overwrite     bool
	HeaderComment string
	SpecWarnings  []string
	Filter        OperationFilter
	Generator     generator.Options
}

type WriteSummary struct {
	Files        []string
	RequestCount int
	MockCount    int
	Warnings     []string
}

type exportFile struct {
	path    string
	content string
	reqs    int
	mocks   int
}

func Generate(ctx context.Context, spec *model.Spec, opts ExportOptions) (*restfile.Document, []string, error) {
	filtered := opts.Filter.apply(spec)
	if len(filtered.Operations) == 0 {
		return nil, nil, ErrNoOperationsMatched
	}
	res, err := generator.Generate(ctx, filtered, opts.Generator)
	if err != nil {
		return nil, nil, err
	}
	if len(res.Document.Requests) == 0 && len(res.Document.Mocks) == 0 {
		return nil, nil, errNothingGenerated(res.Warnings)
	}
	return res.Document, appendUniqueStrings(appendUniqueStrings(nil, opts.SpecWarnings), res.Warnings), nil
}

// Operations can match and still all be skipped, and the warnings say why.
func errNothingGenerated(warnings []string) error {
	if len(warnings) == 0 {
		return ErrNoOperationsMatched
	}
	return fmt.Errorf("%w. %s", ErrNoOperationsMatched, strings.Join(warnings, ". "))
}

// Export checks every destination before it writes any file. A failure partway returns the files written so far.
func Export(ctx context.Context, spec *model.Spec, opts ExportOptions) (*WriteSummary, error) {
	files, warnings, err := renderExport(ctx, spec, opts)
	if err != nil {
		return nil, err
	}
	return writeExport(ctx, files, warnings, opts)
}

func renderExport(ctx context.Context, spec *model.Spec, opts ExportOptions) ([]exportFile, []string, error) {
	if opts.Layout != LayoutSplitByTag {
		doc, warnings, err := Generate(ctx, spec, opts)
		if err != nil {
			return nil, nil, err
		}
		content, err := renderChecked(doc, restwriter.Options{
			HeaderComment: appendWarnings(opts.HeaderComment, warnings),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("render document: %w. Nothing was written", err)
		}
		return []exportFile{{
			path:    filepath.Clean(opts.DestPath),
			content: content,
			reqs:    len(doc.Requests),
			mocks:   len(doc.Mocks),
		}}, warnings, nil
	}

	filtered := opts.Filter.apply(spec)
	if len(filtered.Operations) == 0 {
		return nil, nil, ErrNoOperationsMatched
	}
	dir := filepath.Clean(opts.DestPath)
	baseWarnings := appendUniqueStrings(nil, opts.SpecWarnings)
	warnings := slices.Clone(baseWarnings)
	var files []exportFile
	for _, ts := range splitByTag(filtered) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		subSpec := *filtered
		subSpec.Operations = ts.Operations

		res, err := generator.Generate(ctx, &subSpec, opts.Generator)
		if err != nil {
			return nil, nil, err
		}
		warnings = appendUniqueStrings(warnings, res.Warnings)
		if len(res.Document.Requests) == 0 && len(res.Document.Mocks) == 0 {
			continue
		}

		header := appendWarnings(opts.HeaderComment, appendUniqueStrings(slices.Clone(baseWarnings), res.Warnings))
		content, err := renderChecked(res.Document, restwriter.Options{HeaderComment: header})
		if err != nil {
			return nil, nil, fmt.Errorf("render %s: %w. Nothing was written", ts.Filename, err)
		}
		files = append(files, exportFile{
			path:    filepath.Join(dir, ts.Filename),
			content: content,
			reqs:    len(res.Document.Requests),
			mocks:   len(res.Document.Mocks),
		})
	}
	if len(files) == 0 {
		return nil, nil, errNothingGenerated(warnings[len(baseWarnings):])
	}
	return files, warnings, nil
}

var errReadBack = errors.New("the file does not read back as written")

// renderChecked refuses a file that would send something other than doc, the
// document it was rendered from.
func renderChecked(doc *restfile.Document, opts restwriter.Options) (string, error) {
	text, err := restwriter.Render(doc, opts)
	if err != nil {
		return "", err
	}
	if err := checkReadBack(doc, text, opts); err != nil {
		return "", err
	}
	return text, nil
}

// checkReadBack parses text and compares it with doc. A generated file holds
// only variables, requests and mocks, so any other declaration is spec text
// that turned into syntax. Requests are compared on what they send and mocks
// only by count, so the parsed file must also render back to the same text.
func checkReadBack(doc *restfile.Document, text string, opts restwriter.Options) error {
	got := restparser.Parse("", []byte(text))
	if err := restparser.Check(got); err != nil {
		return fmt.Errorf("%w: %w", errReadBack, err)
	}
	if !slices.EqualFunc(got.Variables, doc.Variables, sameVariable) {
		return errReadBack
	}
	if !slices.EqualFunc(got.Globals, doc.Globals, sameVariable) {
		return errReadBack
	}
	if len(got.Constants) > 0 || len(got.Uses) > 0 || len(got.Patches) > 0 || len(got.Auth) > 0 {
		return errReadBack
	}
	if len(got.SSH) > 0 || len(got.K8s) > 0 || len(got.Workflows) > 0 || len(got.Settings) > 0 {
		return errReadBack
	}
	if len(got.Requests) > len(doc.Requests) || len(got.Mocks) != len(doc.Mocks) {
		return errReadBack
	}
	for i, want := range doc.Requests {
		if i >= len(got.Requests) || !sameRequest(got.Requests[i], want) {
			return fmt.Errorf("request %q does not read back as written", want.Metadata.Name)
		}
	}
	if again, err := restwriter.Render(got, opts); err != nil || again != text {
		return errReadBack
	}
	return nil
}

// The writer trims a value, so the trimmed value is the one it means to write.
func sameVariable(got, want restfile.Variable) bool {
	return got.Name == want.Name &&
		got.Value == strings.TrimSpace(want.Value) &&
		got.Scope == want.Scope &&
		got.Secret == want.Secret
}

func sameRequest(got, want *restfile.Request) bool {
	m, w := got.Metadata, want.Metadata
	if got.Method != want.Method || got.URL != want.URL || m.Name != w.Name {
		return false
	}
	if !maps.EqualFunc(got.Headers, want.Headers, slices.Equal) {
		return false
	}
	if got.Body.Text != want.Body.Text || got.Body.FilePath != want.Body.FilePath {
		return false
	}
	if got.Body.Options.ExpandTemplates != want.Body.Options.ExpandTemplates {
		return false
	}
	if !slices.EqualFunc(got.Variables, want.Variables, sameVariable) {
		return false
	}
	if !sameAuth(m.Auth, w.Auth) || m.AllowSensitiveHeaders != w.AllowSensitiveHeaders {
		return false
	}
	if !maps.Equal(got.Settings, want.Settings) {
		return false
	}
	// The generator writes none of these, so any of them is spec text read as syntax.
	if len(m.Scripts) > 0 || len(m.Uses) > 0 || len(m.Captures) > 0 || len(m.Applies) > 0 || len(m.Asserts) > 0 {
		return false
	}
	return len(got.RunVars) == 0 && m.When == nil && m.ForEach == nil && got.SSH == nil && got.K8s == nil
}

func sameAuth(got, want *restfile.AuthSpec) bool {
	if got == nil || want == nil {
		return got == want
	}
	return got.Type == want.Type && maps.Equal(got.Params, want.Params)
}

func writeExport(
	ctx context.Context,
	files []exportFile,
	warnings []string,
	opts ExportOptions,
) (*WriteSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Layout == LayoutSplitByTag {
		dir := filepath.Clean(opts.DestPath)
		if info, err := os.Stat(dir); err == nil && !info.IsDir() {
			return nil, fmt.Errorf("split destination %s is not a directory", dir)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("stat destination %s: %w", dir, err)
		}
	} else if p := opts.DestPath; p != "" {
		// The cleaned path is written, but cleaning drops a trailing /. or /x/.. that names a
		// folder and a part that runs through a file, so the path is checked as given first.
		if os.IsPathSeparator(p[len(p)-1]) || filepath.Base(p) == "." || filepath.Base(p) == ".." {
			return nil, fmt.Errorf("give a file path, not a folder: %s", p)
		}
		if _, err := os.Lstat(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("stat destination %s: %w", p, err)
		}
	}

	sourcePath := opts.SourcePath
	if _, isURL := parser.ParseSpecURL(sourcePath); isURL {
		sourcePath = ""
	}
	for _, f := range files {
		if sourcePath != "" && fsx.SameFile(sourcePath, f.path) {
			return nil, fmt.Errorf("destination %s matches input spec", f.path)
		}
		info, err := os.Lstat(f.path)
		if err == nil {
			if info.IsDir() {
				return nil, fmt.Errorf("destination %s is a directory", f.path)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				if target, statErr := os.Stat(f.path); statErr == nil && target.IsDir() {
					return nil, fmt.Errorf("destination %s points to a directory", f.path)
				}
			}
			if !opts.Overwrite {
				return nil, fmt.Errorf("destination %s already exists: %w", f.path, fs.ErrExist)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("stat destination %s: %w", f.path, err)
		}
	}

	summary := &WriteSummary{Files: make([]string, 0, len(files)), Warnings: warnings}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return summary, partialWriteError(len(summary.Files), len(files), err)
		}
		if err := writeAtomicFile(f.path, f.content, opts.Overwrite); err != nil {
			return summary, partialWriteError(len(summary.Files), len(files), err)
		}
		summary.Files = append(summary.Files, f.path)
		summary.RequestCount += f.reqs
		summary.MockCount += f.mocks
	}
	return summary, nil
}

func partialWriteError(written, total int, err error) error {
	if written == 0 {
		return err
	}
	return fmt.Errorf("wrote %d of %d files: %w", written, total, err)
}

func DefaultOutputPath(src string) string {
	if u, ok := parser.ParseSpecURL(src); ok {
		return defaultFilenameFromBase(path.Base(u.Path), nil)
	}
	stem := strings.TrimSuffix(src, filepath.Ext(src))
	if base := filepath.Base(stem); strings.TrimSpace(base) == "" || base == "." {
		return defaultOutputFile
	}
	return stem + httpFileExt
}

func DefaultOutputFilename(src string, spec *model.Spec) string {
	if u, ok := parser.ParseSpecURL(src); ok {
		return defaultFilenameFromBase(path.Base(u.Path), spec)
	}
	return defaultFilenameFromBase(filepath.Base(src), spec)
}

func DefaultSplitDir(src string, spec *model.Spec) string {
	return strings.TrimSuffix(DefaultOutputFilename(src, spec), httpFileExt)
}

func defaultFilenameFromBase(base string, spec *model.Spec) string {
	if stem := strings.TrimSuffix(base, filepath.Ext(base)); stem != "" && stem != "." && stem != "/" {
		return stem + httpFileExt
	}
	if spec != nil {
		if slug := sanitizeTagSlug(spec.Title); slug != fallbackTagSlug {
			return slug + httpFileExt
		}
	}
	return defaultOutputFile
}

func writeAtomicFile(dst, content string, overwrite bool) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, outputDirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	if overwrite {
		if err := fsx.WriteAtomic(dst, []byte(content), outputFilePerm); err != nil {
			return fmt.Errorf("write %s: %w", dst, err)
		}
		return nil
	}
	if err := fsx.WriteAtomicExclusive(dst, []byte(content), outputFilePerm); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("destination %s already exists: %w", dst, fs.ErrExist)
		}
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}

func appendWarnings(base string, ws []string) string {
	var lines []string
	if base != "" {
		lines = append(lines, base)
	}
	for _, w := range ws {
		lines = append(lines, "Warning: "+w)
	}
	return strings.Join(lines, "\n")
}

func appendUniqueStrings(dst, src []string) []string {
	for _, s := range src {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(dst, s) {
			continue
		}
		dst = append(dst, s)
	}
	return dst
}
