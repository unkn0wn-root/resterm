package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
)

const (
	openAPISubcommandName = "openapi"
	listPathColWidth      = 40
	listMethodColWidth    = 7
	listOpPathColWidth    = 36
	cliJSONIndent         = "  "
)

func handleOpenAPISubcommand(args []string) (bool, error) {
	if len(args) == 0 || args[0] != openAPISubcommandName {
		return false, nil
	}
	if len(args) == 1 && cli.HasFileConflict(openAPISubcommandName) {
		return true, cli.CommandFileConflict(
			"resterm",
			openAPISubcommandName,
			"pass a subcommand like `resterm openapi explore` or `resterm openapi import spec.yaml`",
		)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return true, runOpenAPI(ctx, args[1:], os.Stdout, os.Stderr)
}

func runOpenAPI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, openAPIUsageText())
		return cli.UsageError(errors.New("openapi: subcommand is required"))
	}
	if cli.IsHelpArg(args[0]) {
		_, err := fmt.Fprintln(stdout, openAPIUsageText())
		return err
	}

	op := strings.ToLower(strings.TrimSpace(args[0]))
	var err error
	switch op {
	case "explore":
		err = runOpenAPIExplore(ctx, args[1:], stdout, stderr)
	case "import":
		err = runOpenAPIImport(ctx, args[1:], stdout, stderr)
	case "list":
		err = runOpenAPIList(ctx, args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintln(stderr, openAPIUsageText())
		return cli.UsageError(fmt.Errorf("openapi: unknown subcommand %q", op))
	}
	if errors.Is(err, context.Canceled) {
		return cli.ExitErr{Err: err, Code: runfail.ExitCanceled}
	}
	return err
}

func openAPIUsageText() string {
	return strings.TrimSpace(`
Usage: resterm openapi <subcommand> [flags] [path|url]

Subcommands:
  explore [path|url]   Interactively explore local or remote OpenAPI/Swagger specs and export selected operations
  import  <path|url>   Convert an OpenAPI/Swagger spec to .http file(s) with filtering and split-by-tag support
  list    [path|url]   Inspect operations in a spec or discover local OpenAPI/Swagger specs in a directory

Run 'resterm openapi <subcommand> --help' for subcommand flags.
`)
}

type openAPIRemoteFlags struct {
	headers     []string
	bearer      string
	resolveRefs bool
	insecure    bool
	proxyURL    string
	timeout     time.Duration
}

func (f *openAPIRemoteFlags) bind(fs *cli.FlagSet) {
	fs.StringListVarAliases(
		&f.headers,
		"Custom HTTP header for remote spec fetch (Name: Value, repeatable)",
		"header",
		"H",
	)
	fs.StringVar(&f.bearer, "bearer", "", "Bearer token for remote spec fetch (same-origin only)")
	fs.BoolVar(&f.resolveRefs, "resolve-refs", false, "Resolve external $ref references")
	fs.BoolVarAliases(&f.insecure, false, "Skip TLS certificate verification for remote fetches", "insecure", "k")
	fs.StringVarAliases(&f.proxyURL, "", "Proxy URL for remote fetches", "proxy", "x")
	fs.DurationVarAliases(&f.timeout, parser.DefaultFetchTimeout, "HTTP timeout for remote fetches", "timeout", "t")
}

func (f *openAPIRemoteFlags) checkSource(src string) error {
	if _, isURL := parser.ParseSpecURL(src); !isURL && (len(f.headers) > 0 || f.bearer != "") {
		return cli.UsageError(errors.New("--header and --bearer need an http(s) spec URL"))
	}
	return nil
}

func (f *openAPIRemoteFlags) buildParseConfig() (parser.Options, *http.Client, error) {
	if f.timeout <= 0 {
		return parser.Options{}, nil, cli.UsageError(errors.New("timeout must be positive"))
	}
	hdrs := http.Header{}
	hasAuth := false
	for _, raw := range f.headers {
		name, val, err := openapi.ParseHeaderFlag(raw)
		if err != nil {
			return parser.Options{}, nil, cli.UsageError(err)
		}
		if strings.EqualFold(name, "Authorization") {
			hasAuth = true
		}
		hdrs.Add(name, val)
	}
	if f.bearer != "" {
		if hasAuth {
			return parser.Options{}, nil, cli.UsageError(
				errors.New("cannot combine --bearer with an Authorization --header"),
			)
		}
		hdrs.Set("Authorization", "Bearer "+f.bearer)
	}
	if err := openapi.ValidateHeaders(hdrs); err != nil {
		return parser.Options{}, nil, cli.UsageError(err)
	}

	var client *http.Client
	if f.insecure || f.proxyURL != "" || f.timeout != parser.DefaultFetchTimeout {
		c, err := openapi.NewHTTPClient(openapi.HTTPClientConfig{
			Timeout:  f.timeout,
			Insecure: f.insecure,
			ProxyURL: f.proxyURL,
		})
		if err != nil {
			return parser.Options{}, nil, cli.UsageError(err)
		}
		client = c
	}

	return parser.Options{
		ResolveExternalRefs: f.resolveRefs,
		Headers:             hdrs,
	}, client, nil
}

type openAPIGenerationFlags struct {
	outFile      string
	outDir       string
	modeRaw      string
	baseVar      string
	serverIndex  int
	requiredOnly bool
}

func (f *openAPIGenerationFlags) bind(fs *cli.FlagSet, outUsage, outDirUsage string) {
	fs.StringVarAliases(&f.outFile, "", outUsage, "out", "o")
	fs.StringVar(&f.outDir, "out-dir", "", outDirUsage)
	fs.StringVar(&f.modeRaw, "mode", string(generator.ModeRequests), "Output mode: requests, mocks, or both")
	fs.StringVar(&f.baseVar, "base-var", generator.DefaultBaseURLVariable, "Variable name for the generated base URL")
	fs.IntVar(&f.serverIndex, "server-index", 0, "Preferred server index (0-based)")
	fs.BoolVar(&f.requiredOnly, "required-only", false, "Emit only required query, header, and cookie parameters")
}

func (f *openAPIGenerationFlags) build() (generator.Options, error) {
	mode, err := generator.ParseMode(f.modeRaw)
	if err != nil {
		return generator.Options{}, cli.UsageError(err)
	}
	if err := generator.ValidateBaseURLVariable(f.baseVar); err != nil {
		return generator.Options{}, cli.UsageError(err)
	}
	paramScope := generator.ParamScopeAll
	if f.requiredOnly {
		paramScope = generator.ParamScopeRequired
	}
	return generator.Options{
		BaseURLVariable:      f.baseVar,
		PreferredServerIndex: f.serverIndex,
		Mode:                 mode,
		ParamScope:           paramScope,
	}, nil
}

type openAPIFilterFlags struct {
	tags              []string
	methods           []string
	pathPattern       string
	opIDs             []string
	includeDeprecated bool
}

func (f *openAPIFilterFlags) bind(fs *cli.FlagSet) {
	fs.StringListVarAliases(&f.tags, "Filter by tag (repeatable). Use 'untagged' for untagged operations.", "tag")
	fs.StringListVarAliases(&f.methods, "Filter by HTTP method (repeatable)", "method")
	fs.StringVar(
		&f.pathPattern,
		"path",
		"",
		"Filter by path substring, or by a whole-path glob where * also matches / (e.g. /v1/*)",
	)
	fs.StringListVarAliases(&f.opIDs, "Filter by operationId (repeatable)", "op")
	fs.BoolVar(&f.includeDeprecated, "include-deprecated", false, "Include deprecated operations")
}

func (f *openAPIFilterFlags) build() (openapi.OperationFilter, error) {
	methods := make([]model.HTTPMethod, 0, len(f.methods))
	for _, m := range f.methods {
		methods = append(methods, model.HTTPMethod(m))
	}
	flt := openapi.OperationFilter{
		Tags:              f.tags,
		Methods:           methods,
		PathPattern:       f.pathPattern,
		OperationIDs:      f.opIDs,
		IncludeDeprecated: f.includeDeprecated,
	}
	if err := flt.Validate(); errors.Is(err, path.ErrBadPattern) {
		return openapi.OperationFilter{}, cli.UsageError(fmt.Errorf("invalid --path pattern %q", f.pathPattern))
	} else if err != nil {
		return openapi.OperationFilter{}, cli.UsageError(err)
	}
	return flt, nil
}

func parseOpenAPISubFlags(fs *cli.FlagSet, args []string, stdout io.Writer) (bool, error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, cli.ErrHelp) {
			cli.PrintFlagSetUsage(stdout, "resterm", fs)
			return true, nil
		}
		return false, cli.UsageError(err)
	}
	return false, nil
}

func writeOpenAPISummary(stdout, stderr io.Writer, summary *openapi.WriteSummary) {
	for _, w := range summary.Warnings {
		_, _ = fmt.Fprintf(stderr, "Warning: %s\n", w)
	}
	if len(summary.Files) == 1 {
		_, _ = fmt.Fprintf(
			stdout,
			"Generated %s (%d requests, %d mocks)\n",
			summary.Files[0],
			summary.RequestCount,
			summary.MockCount,
		)
		return
	}
	_, _ = fmt.Fprintf(
		stdout,
		"Generated %d files (%d requests, %d mocks):\n",
		len(summary.Files),
		summary.RequestCount,
		summary.MockCount,
	)
	for _, f := range summary.Files {
		_, _ = fmt.Fprintf(stdout, "  %s\n", f)
	}
}

func runOpenAPIImport(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := cli.NewSubcommandFlagSet("resterm", "openapi import", stderr)
	var (
		splitByTag  bool
		force       bool
		genFlags    openAPIGenerationFlags
		remote      openAPIRemoteFlags
		filterFlags openAPIFilterFlags
	)

	genFlags.bind(
		fs,
		"Output .http file path",
		"Output directory when splitting by tag (implies --split-by-tag)",
	)
	fs.BoolVar(&splitByTag, "split-by-tag", false, "Split generated requests into one .http file per tag")
	fs.BoolVar(&force, "force", false, "Overwrite existing output file(s)")
	remote.bind(fs)
	filterFlags.bind(fs)

	if done, err := parseOpenAPISubFlags(fs, args, stdout); done || err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cli.UsageError(errors.New("openapi import: expected exactly one <path|url> argument"))
	}
	src := strings.TrimSpace(fs.Arg(0))
	if src == "" {
		return cli.UsageError(errors.New("openapi import: spec path or URL cannot be empty"))
	}

	if genFlags.outDir != "" {
		splitByTag = true
	}
	if splitByTag && genFlags.outFile != "" {
		return cli.UsageError(errors.New("openapi import: cannot combine --out with --split-by-tag/--out-dir"))
	}
	if out := genFlags.outFile; out != "" && os.IsPathSeparator(out[len(out)-1]) {
		return cli.UsageError(fmt.Errorf("openapi import: --out %s names a directory. Pass a file path", out))
	}
	if err := remote.checkSource(src); err != nil {
		return err
	}

	parseOpts, client, err := remote.buildParseConfig()
	if err != nil {
		return err
	}
	flt, err := filterFlags.build()
	if err != nil {
		return err
	}
	genOpts, err := genFlags.build()
	if err != nil {
		return err
	}

	layout := openapi.LayoutSingleFile
	destPath := genFlags.outFile
	if splitByTag {
		layout = openapi.LayoutSplitByTag
		destPath = genFlags.outDir
	}
	if destPath == "" {
		destPath = openapi.DefaultOutputPath(src)
		if splitByTag {
			destPath = strings.TrimSuffix(destPath, filepath.Ext(destPath))
		}
	}

	summary, err := importOpenAPI(ctx, src, client, parseOpts, openapi.ExportOptions{
		Layout:    layout,
		DestPath:  destPath,
		Overwrite: force,
		Filter:    flt,
		Generator: genOpts,
	})
	if err != nil {
		return fmt.Errorf("openapi import: %w", err)
	}
	writeOpenAPISummary(stdout, stderr, summary)
	return nil
}

func importOpenAPI(
	ctx context.Context,
	src string,
	client *http.Client,
	parseOpts parser.Options,
	opts openapi.ExportOptions,
) (*openapi.WriteSummary, error) {
	if _, isURL := parser.ParseSpecURL(src); !isURL && fsx.SameFile(src, opts.DestPath) {
		return nil, cli.UsageError(fmt.Errorf("output path %s matches input spec", opts.DestPath))
	}
	res, err := parser.Loader{Client: client}.Parse(ctx, src, parseOpts)
	if err != nil {
		return nil, err
	}
	opts.SourcePath = src
	opts.HeaderComment = openapi.DefaultHeaderComment(version)
	opts.SpecWarnings = res.Warnings
	return openapi.Export(ctx, res.Spec, opts)
}

func runOpenAPIList(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := cli.NewSubcommandFlagSet("resterm", "openapi list", stderr)
	var (
		asJSON      bool
		noRecursive bool
		remote      openAPIRemoteFlags
		filterFlags openAPIFilterFlags
	)

	fs.BoolVar(&asJSON, "json", false, "Emit JSON output")
	fs.BoolVar(&noRecursive, "no-recursive", false, "Only scan the top level when listing a directory")
	remote.bind(fs)
	filterFlags.bind(fs)

	if done, err := parseOpenAPISubFlags(fs, args, stdout); done || err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return cli.UsageError(errors.New("openapi list: expected at most one [path|url] argument"))
	}

	target := "."
	if fs.NArg() == 1 {
		target = cmp.Or(strings.TrimSpace(fs.Arg(0)), ".")
	}

	if _, isURL := parser.ParseSpecURL(target); !isURL {
		if info, err := os.Stat(target); err == nil && info.IsDir() {
			var specFlag string
			fs.Visit(func(f *flag.Flag) {
				if specFlag == "" && f.Name != "json" && f.Name != "no-recursive" {
					specFlag = "--" + f.Name
					if len(f.Name) == 1 {
						specFlag = "-" + f.Name
					}
				}
			})
			if specFlag != "" {
				return cli.UsageError(fmt.Errorf("openapi list: flag %s applies to a spec, not a directory", specFlag))
			}
			specs, truncated, err := openapi.DiscoverSpecs(ctx, target, openapi.DiscoverOptions{
				NoRecursive: noRecursive,
			})
			if err != nil {
				return fmt.Errorf("openapi list: %w", err)
			}
			if truncated {
				_, _ = fmt.Fprintf(stderr, "Note: stopped at %d specs. List a subdirectory to see more.\n", len(specs))
			}
			return renderDiscoveredList(stdout, target, specs, asJSON)
		}
	}

	if err := remote.checkSource(target); err != nil {
		return err
	}
	parseOpts, client, err := remote.buildParseConfig()
	if err != nil {
		return err
	}
	flt, err := filterFlags.build()
	if err != nil {
		return err
	}

	parseRes, err := parser.Loader{Client: client}.Parse(ctx, target, parseOpts)
	if err != nil {
		return fmt.Errorf("openapi list: %w", err)
	}
	for _, w := range parseRes.Warnings {
		_, _ = fmt.Fprintf(stderr, "Warning: %s\n", w)
	}

	cat := openapi.BuildCatalog(parseRes.Spec, flt)
	return renderCatalogList(stdout, target, cat, asJSON)
}

func renderDiscoveredList(
	w io.Writer,
	root string,
	specs []openapi.DiscoveredSpec,
	asJSON bool,
) error {
	if asJSON {
		if specs == nil {
			specs = []openapi.DiscoveredSpec{}
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", cliJSONIndent)
		return enc.Encode(specs)
	}
	if len(specs) == 0 {
		_, err := fmt.Fprintf(w, "No OpenAPI/Swagger specs found in %s\n", root)
		return err
	}
	for _, s := range specs {
		title := ""
		if s.Title != "" {
			title = "  " + s.Title
		}
		if _, err := fmt.Fprintf(
			w,
			"%-*s  [OAS %s]%s\n",
			listPathColWidth,
			s.RelPath,
			s.SpecVersion,
			title,
		); err != nil {
			return err
		}
	}
	return nil
}

type listJSONPayload struct {
	Source      string       `json:"source"`
	Title       string       `json:"title,omitempty"`
	Version     string       `json:"version,omitempty"`
	SpecVersion string       `json:"spec_version,omitempty"`
	Servers     []string     `json:"servers,omitempty"`
	Operations  []listJSONOp `json:"operations"`
}

type listJSONOp struct {
	Key        string   `json:"key"`
	Method     string   `json:"method"`
	Path       string   `json:"path"`
	ID         string   `json:"operation_id,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Deprecated bool     `json:"deprecated,omitempty"`
}

func renderCatalogList(w io.Writer, src string, cat openapi.Catalog, asJSON bool) error {
	if asJSON {
		payload := listJSONPayload{
			Source:      src,
			Title:       cat.Spec.Title,
			Version:     cat.Spec.Version,
			SpecVersion: cat.Spec.SpecVersion,
			Operations:  []listJSONOp{},
		}
		for _, s := range cat.Spec.Servers {
			payload.Servers = append(payload.Servers, s.URL)
		}
		for _, op := range cat.UniqueOperations() {
			payload.Operations = append(payload.Operations, listJSONOp{
				Key:        op.Key(),
				Method:     string(op.Method),
				Path:       op.Path,
				ID:         op.ID,
				Summary:    op.Summary,
				Tags:       op.Tags,
				Deprecated: op.Deprecated,
			})
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", cliJSONIndent)
		return enc.Encode(payload)
	}

	_, _ = fmt.Fprintf(w, "%s", cmp.Or(cat.Spec.Title, src))
	if cat.Spec.Version != "" {
		_, _ = fmt.Fprintf(w, " v%s", cat.Spec.Version)
	}
	if cat.Spec.SpecVersion != "" {
		_, _ = fmt.Fprintf(w, " (OAS %s)", cat.Spec.SpecVersion)
	}
	_, _ = fmt.Fprintln(w)
	for i, s := range cat.Spec.Servers {
		_, _ = fmt.Fprintf(w, "  Server[%d]: %s\n", i, s.URL)
	}
	if cat.TotalOperations == 0 {
		_, err := fmt.Fprintln(w, "No matching operations.")
		return err
	}
	for _, grp := range cat.Groups {
		_, _ = fmt.Fprintf(w, "\n[%s] (%d)\n", grp.Name, len(grp.Operations))
		for _, op := range grp.Operations {
			dep := ""
			if op.Deprecated {
				dep = " [deprecated]"
			}
			summary := ""
			if op.Summary != "" {
				summary = " - " + op.Summary
			}
			row := fmt.Sprintf(
				"  %-*s %-*s%s%s",
				listMethodColWidth,
				op.Method,
				listOpPathColWidth,
				op.Path,
				dep,
				summary,
			)
			if _, err := fmt.Fprintln(w, strings.TrimRight(row, " ")); err != nil {
				return err
			}
		}
	}
	return nil
}
