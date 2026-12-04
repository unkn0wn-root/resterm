package parser

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/pb33f/libopenapi"
	"github.com/pb33f/libopenapi/datamodel"
	v2 "github.com/pb33f/libopenapi/datamodel/high/v2"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"go.yaml.in/yaml/v4"
)

type parsedDoc struct {
	v2          *v2.Swagger
	v3          *v3.Document
	specVersion string
	origRefs    map[*yaml.Node]string
}

func (l *Loader) loadDoc(
	ctx context.Context,
	src string,
	srcURL *url.URL,
	opts openapi.ParseOptions,
) (*v3.Document, []string, error) {
	raw, rErr := l.readSpec(ctx, src, srcURL)
	if rErr != nil {
		return nil, nil, rErr
	}

	doc, err := l.buildDoc(ctx, src, srcURL, raw, opts)
	if err != nil {
		return nil, nil, err
	}
	return doc, nil, nil
}

func (l *Loader) readSpec(ctx context.Context, src string, srcURL *url.URL) ([]byte, error) {
	if srcURL != nil {
		return l.fetchRemote(ctx, srcURL)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("read spec file: %w", err)
	}
	return raw, nil
}

func (l *Loader) buildDoc(
	ctx context.Context,
	src string,
	srcURL *url.URL,
	raw []byte,
	opts openapi.ParseOptions,
) (*v3.Document, error) {
	cfg := datamodel.NewDocumentConfiguration()
	cfg.SkipExternalRefResolution = !opts.ResolveExternalRefs
	if opts.ResolveExternalRefs {
		if srcURL != nil {
			cfg.BaseURL = baseDirURL(srcURL)
			cfg.AllowRemoteReferences = true
			cfg.RemoteURLHandler = l.remoteHandler(ctx)
		} else {
			cp := filepath.Clean(src)
			cfg.AllowFileReferences = true
			cfg.BasePath = filepath.Dir(cp)
			cfg.SpecFilePath = cp
		}
	}

	doc, err := libopenapi.NewDocumentWithConfiguration(raw, cfg)
	if err != nil {
		return nil, err
	}

	mod, mErr := doc.BuildV3Model()
	if mErr != nil {
		return nil, mErr
	}
	if mod == nil {
		return nil, fmt.Errorf("build OpenAPI model: nil model")
	}

	return &mod.Model, nil
}
