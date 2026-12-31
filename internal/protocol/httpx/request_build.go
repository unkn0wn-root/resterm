package httpx

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type preparedHTTPRequest struct {
	request    *http.Request
	options    Options
	optionsSet bool
	body       []byte
	sent       *SentRequest
}

// BuildHTTPRequest prepares the request with expansions and returns the body bytes for reuse.
func (c *Client) BuildHTTPRequest(
	ctx context.Context,
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
) (*http.Request, Options, []byte, error) {
	if req == nil {
		return nil, opts, nil, diag.New(
			diag.ClassProtocol,
			"request is nil",
			diag.WithComponent(diag.ComponentHTTP),
		)
	}

	prepared, err := c.prepareRequest(ctx, req, resolver, opts, true)
	if err != nil {
		if prepared.optionsSet {
			return nil, prepared.options, nil, err
		}
		return nil, opts, nil, err
	}

	return prepared.request, prepared.options, prepared.body, nil
}

func (c *Client) prepareRequest(
	ctx context.Context,
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
	captureBody bool,
) (preparedHTTPRequest, error) {
	if req == nil {
		return preparedHTTPRequest{options: opts, optionsSet: true}, diag.New(
			diag.ClassProtocol,
			"request is nil",
			diag.WithComponent(diag.ComponentHTTP),
		)
	}

	headers, err := expandRequestHeaders(req, resolver)
	if err != nil {
		return preparedHTTPRequest{}, err
	}

	contentType := header.Value(headers, "Content-Type")
	plan, err := c.prepareBody(req, contentType, resolver, opts)
	if err != nil {
		return preparedHTTPRequest{}, err
	}

	body, reader, err := requestBodyReader(plan, captureBody)
	if err != nil {
		return preparedHTTPRequest{}, err
	}
	sentBody, sentBodyOmitted := body, false
	if !captureBody {
		sentBody, sentBodyOmitted = captureSentBody(reader)
	} else if len(body) > MaxSentBodyBytes {
		sentBody, sentBodyOmitted = nil, true
	}

	httpReq, effective, sent, err := c.buildHTTPRequest(
		ctx,
		req,
		headers,
		resolver,
		opts,
		reader,
		plan.url,
		sentBody,
		sentBodyOmitted,
	)
	if err != nil {
		return preparedHTTPRequest{options: effective, optionsSet: true}, err
	}
	if effective.CookieJar != nil {
		effective.CookieJar = newRequestJar(effective, sent)
	}

	return preparedHTTPRequest{
		request:    httpReq,
		options:    effective,
		optionsSet: true,
		body:       body,
		sent:       sent,
	}, nil
}

func requestBodyReader(plan bodyPlan, captureBody bool) ([]byte, io.Reader, error) {
	if plan.rd == nil {
		return nil, nil, nil
	}

	if !captureBody {
		return nil, plan.rd, nil
	}

	body, err := io.ReadAll(plan.rd)
	if err != nil {
		return nil, nil, diag.WrapAs(
			diag.ClassProtocol,
			err,
			"read request body",
			diag.WithComponent(diag.ComponentHTTP),
		)
	}

	return body, bytes.NewReader(body), nil
}

func expandRequestHeaders(req *restfile.Request, resolver *vars.Resolver) (http.Header, error) {
	if resolver == nil {
		return req.Headers.Clone(), nil
	}
	return req.ExpandHeaders(func(name, value string) (string, error) {
		out, err := resolver.ExpandTemplatesAt(value, req.HeaderPos(name, value))
		if err != nil {
			op := "expand header " + name
			if at := req.Origin(); at != "" {
				op += " (" + at + ")"
			}
			return "", diag.WrapAs(diag.ClassProtocol, err, op, diag.WithComponent(diag.ComponentHTTP))
		}
		return out, nil
	})
}

func (c *Client) buildHTTPRequest(
	ctx context.Context,
	req *restfile.Request,
	headers http.Header,
	resolver *vars.Resolver,
	opts Options,
	body io.Reader,
	urlOverride string,
	sentBody []byte,
	sentBodyOmitted bool,
) (*http.Request, Options, *SentRequest, error) {
	if req == nil {
		return nil, opts, nil, diag.New(
			diag.ClassProtocol,
			"request is nil",
			diag.WithComponent(diag.ComponentHTTP),
		)
	}

	scheme := requestSchemeOf(req)
	var target string
	var err error
	if urlOverride != "" || req.Written.URL {
		// The GraphQL GET URL is expanded already and a written URL is data.
		target, err = resolveTarget(cmp.Or(urlOverride, req.URL), opts.BaseURL, resolver, scheme)
	} else {
		target, err = resolveRequestTarget(req.URL, opts.BaseURL, resolver, scheme, req.URLPos())
	}
	if err != nil {
		return nil, opts, nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, target, body)
	if err != nil {
		return nil, opts, nil, diag.WrapAs(
			diag.ClassProtocol,
			err,
			"build request",
			diag.WithComponent(diag.ComponentHTTP),
		)
	}
	if verErr := checkHTTPVersionRequest(httpReq, opts.HTTPVersion); verErr != nil {
		return nil, opts, nil, verErr
	}

	if headers != nil {
		httpReq.Header = headers
	}
	// net/http reads Host from Request.Host, not from Header.
	// Connections and TLS still use the URL's host.
	explicitHost := httpReq.Header.Get("Host")
	if explicitHost != "" {
		httpReq.Host = explicitHost
	}
	httpReq.Header.Del("Host")

	if req.Body.GraphQL != nil && req.WebSocket == nil && !strings.EqualFold(req.Method, "GET") {
		if httpReq.Header.Get("Content-Type") == "" {
			httpReq.Header.Set("Content-Type", "application/json")
		}
	}

	sent := buildSentRequest(req, httpReq, explicitHost, sentBody, sentBodyOmitted, opts)

	plan, err := c.applyAuthentication(httpReq, resolver, req.Metadata.Auth)
	if err != nil {
		return nil, opts, nil, err
	}
	fillUserAgent(httpReq.Header, opts.UserAgent)
	opts.CredentialHeaders = slices.Concat(opts.CredentialHeaders, plan.Targets)
	opts.digest = plan.Digest
	return httpReq, opts, sent, nil
}
