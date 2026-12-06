package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
)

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
