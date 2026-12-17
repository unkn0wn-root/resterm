package parser

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/pb33f/libopenapi"
	"github.com/pb33f/libopenapi/datamodel"
	v2 "github.com/pb33f/libopenapi/datamodel/high/v2"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"go.yaml.in/yaml/v4"
)

type parsedDoc struct {
	v2          *v2.Swagger
	v3          *v3.Document
	specVersion string
	origRefs    map[*yaml.Node]string
}

func (l Loader) loadDoc(
	ctx context.Context,
	src string,
	srcURL *url.URL,
	opts Options,
) (parsedDoc, *url.URL, error) {
	raw, finalURL, err := l.readSpec(ctx, src, srcURL, opts)
	if err != nil {
		return parsedDoc{}, nil, err
	}
	doc, err := l.buildDoc(ctx, src, srcURL, finalURL, raw, opts)
	if err != nil {
		return parsedDoc{}, nil, err
	}
	return doc, finalURL, nil
}

func (l Loader) readSpec(
	ctx context.Context,
	src string,
	srcURL *url.URL,
	opts Options,
) ([]byte, *url.URL, error) {
	if srcURL != nil {
		return l.fetchRemote(ctx, srcURL, opts.Headers)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, nil, fmt.Errorf("read spec file: %w", err)
	}
	return raw, nil, nil
}

func (l Loader) buildDoc(
	ctx context.Context,
	src string,
	authOrigin, finalURL *url.URL,
	raw []byte,
	opts Options,
) (parsedDoc, error) {
	cfg := datamodel.NewDocumentConfiguration()
	cfg.Logger = slog.New(slog.DiscardHandler)
	cfg.SkipExternalRefResolution = !opts.ResolveExternalRefs

	remote := opts.ResolveExternalRefs && finalURL != nil
	switch {
	case remote:
		cfg.AllowRemoteReferences = true
		cfg.RemoteURLHandler = l.remoteHandlerWithHeaders(ctx, authOrigin, opts.Headers, nil)
	case opts.ResolveExternalRefs:
		absPath, err := filepath.Abs(src)
		if err != nil {
			return parsedDoc{}, fmt.Errorf("resolve spec path: %w", err)
		}
		absDir := filepath.Dir(absPath)
		cfg.AllowFileReferences = true
		cfg.BasePath = absDir
		cfg.SpecFilePath = absPath
		cfg.LocalFS = newConfinedLocalFS(absDir)
	}

	doc, err := libopenapi.NewDocumentWithConfiguration(raw, cfg)
	if err != nil {
		return parsedDoc{}, err
	}
	info := doc.GetSpecInfo()
	// An OAS 3.2 $self would turn on remote lookups and libopenapi's host rewriting.
	info.Self = ""

	if info.SpecFormat == datamodel.OAS2 {
		refused := make(chan error, 1)
		if remote {
			if err := checkSwagger2Refs(info.RootNode, finalURL); err != nil {
				return parsedDoc{}, err
			}
			// libopenapi reads the config when it builds the model.
			cfg.BaseURL = baseDirURL(finalURL)
			cfg.RemoteURLHandler = l.remoteHandlerWithHeaders(
				ctx,
				authOrigin,
				opts.Headers,
				func(u *url.URL, body []byte) error {
					var root yaml.Node
					if yaml.Unmarshal(body, &root) != nil {
						return nil
					}
					err := checkSwagger2Refs(&root, u)
					if err != nil {
						select {
						case refused <- err:
						default:
						}
					}
					return err
				},
			)
		}
		mod, err := doc.BuildV2Model()
		select {
		case refusal := <-refused:
			return parsedDoc{}, refusal
		default:
		}
		if err != nil {
			return parsedDoc{}, err
		}
		return parsedDoc{
			v2:          &mod.Model,
			specVersion: cmp.Or(strings.TrimSpace(mod.Model.Swagger), strings.TrimSpace(info.Version)),
		}, nil
	}

	var origRefs map[*yaml.Node]string
	if remote {
		origRefs = resolveRootRemoteRefs(info.RootNode, finalURL)
	}
	mod, err := doc.BuildV3Model()
	if err != nil {
		return parsedDoc{}, err
	}
	return parsedDoc{
		v3:          &mod.Model,
		specVersion: cmp.Or(strings.TrimSpace(mod.Model.Version), strings.TrimSpace(info.Version)),
		origRefs:    origRefs,
	}, nil
}
