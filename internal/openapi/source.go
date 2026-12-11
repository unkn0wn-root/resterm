package openapi

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/unkn0wn-root/resterm/internal/http/origin"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
)

type SourceLoadKind uint8

const (
	SourceKindSpec SourceLoadKind = iota
	SourceKindDirectory
)

type SourceLoadResult struct {
	Kind       SourceLoadKind
	Source     string
	Spec       *model.Spec
	Warnings   []string
	Discovered []DiscoveredSpec
	Truncated  bool
}

// SourceLoader is the only place that picks the headers a spec fetch sends.
type SourceLoader struct {
	loader  parser.Loader
	mu      sync.Mutex
	headers map[origin.Origin]http.Header
}

func NewSourceLoader(l parser.Loader, initSource string, baseHeaders http.Header) *SourceLoader {
	s := &SourceLoader{loader: l, headers: make(map[origin.Origin]http.Header)}
	if u, isURL := parser.ParseSpecURL(initSource); isURL && len(baseHeaders) > 0 {
		s.headers[origin.Of(u)] = baseHeaders.Clone()
	}
	return s
}

func (s *SourceLoader) Load(ctx context.Context, src string, opts parser.Options) (SourceLoadResult, error) {
	src = strings.TrimSpace(src)
	u, isURL := parser.ParseSpecURL(src)
	if !isURL {
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			specs, truncated, err := DiscoverSpecs(ctx, src, DiscoverOptions{})
			res := SourceLoadResult{Kind: SourceKindDirectory, Source: src, Discovered: specs, Truncated: truncated}
			return res, err
		}
	}
	if isURL {
		o := origin.Of(u)
		s.mu.Lock()
		if len(opts.Headers) > 0 {
			s.headers[o] = opts.Headers.Clone()
		}
		opts.Headers = s.headers[o].Clone()
		s.mu.Unlock()
	}
	res, err := s.loader.Parse(ctx, src, opts)
	if err != nil {
		return SourceLoadResult{Source: src}, err
	}
	return SourceLoadResult{Kind: SourceKindSpec, Source: src, Spec: res.Spec, Warnings: res.Warnings}, nil
}
