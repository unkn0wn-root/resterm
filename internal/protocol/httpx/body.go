package httpx

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/filelookup"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type bodyPlan struct {
	rd  io.Reader
	url string
}

func (c *Client) prepareBody(
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
) (bodyPlan, error) {
	if req.Body.GraphQL != nil {
		// A WebSocket sends the operation in its subscribe message instead.
		if req.WebSocket != nil {
			return bodyPlan{}, nil
		}
		return c.prepareGraphQLBody(req, resolver, opts)
	}

	lookup := newFileLookup(opts.BaseDir, opts)

	switch {
	case req.Body.FilePath != "":
		data, path, err := c.readFile(lookup, req.Body.FilePath, "body file")
		if err != nil {
			return bodyPlan{}, err
		}

		if resolver != nil && req.Body.Options.ExpandTemplates {
			return c.textBodyPlan(string(data), func(text string, line int) (string, error) {
				out, err := resolver.ExpandTemplatesAt(text, diag.Pos{Path: path, Line: line, Col: 1})
				if err != nil {
					// No source: renderers quote the failing line, and a body
					// may hold credentials beside the placeholder.
					return "", diag.WrapAs(diag.ClassProtocol, err, "expand body file templates")
				}
				return out, nil
			}, lookup, req)
		}
		data = ensureTrailingNewline(data, req.Body.Options.TrailingNewline.Val)
		return bodyPlan{rd: bytes.NewReader(data)}, nil
	case req.Body.Text != "" && req.Written.Body:
		// A body written at run time is data. Expanding it, or reading an
		// "@ path" line in it, could send variables or local files. Only
		// multipart framing and explicit trailing-newline apply.
		if !isMultipartRequest(req) {
			text := ensureTrailingNewlineString(req.Body.Text, req.Body.Options.TrailingNewline.Val)
			return bodyPlan{rd: strings.NewReader(text)}, nil
		}
		var b bytes.Buffer
		writeBodyText(&b, req.Body.Text, true)
		return bodyPlan{rd: &b}, nil
	case req.Body.Text != "":
		var expand bodyExpand
		if resolver != nil {
			expand = func(text string, line int) (string, error) {
				locate := func(l, col int) diag.Pos { return req.LocateBody(line+l-1, col) }
				out, err := resolver.ExpandTemplatesLocated(text, locate)
				if err != nil {
					return "", diag.WrapAs(diag.ClassProtocol, err, "expand body template")
				}
				return out, nil
			}
		}
		return c.textBodyPlan(req.Body.Text, expand, lookup, req)
	default:
		return bodyPlan{}, nil
	}
}

func (c *Client) textBodyPlan(
	body string,
	expand bodyExpand,
	lookup filelookup.Lookup,
	req *restfile.Request,
) (bodyPlan, error) {
	processed, err := c.injectBodyIncludes(body, expand, lookup, isMultipartRequest(req))
	if err != nil {
		return bodyPlan{}, err
	}
	processed = ensureTrailingNewline(processed, req.Body.Options.TrailingNewline.Val)
	return bodyPlan{rd: bytes.NewReader(processed)}, nil
}

func ensureTrailingNewline(data []byte, enabled bool) []byte {
	if !enabled || len(data) == 0 || data[len(data)-1] == '\n' {
		return data
	}
	return append(slices.Clip(data), '\n')
}

func ensureTrailingNewlineString(text string, enabled bool) string {
	if !enabled || len(text) == 0 || text[len(text)-1] == '\n' {
		return text
	}
	return text + "\n"
}

// Multipart bodies need CRLF framing on the wire. The Content-Type header is
// what is actually sent (scripts may rewrite it after parse); Body.MimeType is
// the parse-time fallback.
func isMultipartRequest(req *restfile.Request) bool {
	ct := req.Headers.Get("Content-Type")
	if ct == "" {
		ct = req.Body.MimeType
	}
	return restfile.IsMultipartMime(ct)
}

type graphQLOperation struct {
	query string
	name  string
	vars  map[string]any
	// varsJSON tells a null value from no variables, which vars cannot.
	varsJSON string
}

func (c *Client) prepareGraphQLOperation(
	gql *restfile.GraphQLBody,
	resolver *vars.Resolver,
	opts Options,
) (graphQLOperation, error) {
	lookup := newFileLookup(opts.BaseDir, opts)

	query, err := c.gqlQuery(gql, resolver, lookup)
	if err != nil {
		return graphQLOperation{}, err
	}

	name, err := gqlOpName(gql, resolver)
	if err != nil {
		return graphQLOperation{}, err
	}

	varsMap, varsJSON, err := c.gqlVars(gql, resolver, lookup)
	if err != nil {
		return graphQLOperation{}, err
	}
	return graphQLOperation{query: query, name: name, vars: varsMap, varsJSON: varsJSON}, nil
}

// GET requests put everything in query params, POST uses JSON body.
// Variables need special handling since they must be valid JSON in both cases.
func (c *Client) prepareGraphQLBody(
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
) (bodyPlan, error) {
	op, err := c.prepareGraphQLOperation(req.Body.GraphQL, resolver, opts)
	if err != nil {
		return bodyPlan{}, err
	}

	if strings.EqualFold(req.Method, "GET") {
		urlRes := resolver
		if req.Written.URL {
			urlRes = nil
		}
		url, err := buildGraphQLURL(req.URL, urlRes, op)
		if err != nil {
			return bodyPlan{}, err
		}
		// Preserve the long-standing package behavior for callers that inspect
		// the restfile request after preparation.
		req.URL = url
		return bodyPlan{url: url}, nil
	}

	body, err := buildGraphQLPayload(op)
	if err != nil {
		return bodyPlan{}, err
	}
	return bodyPlan{rd: bytes.NewReader(body)}, nil
}

func (c *Client) gqlQuery(
	gql *restfile.GraphQLBody,
	resolver *vars.Resolver,
	lookup filelookup.Lookup,
) (string, error) {
	query, err := c.graphQLSectionContent(
		gql.Query,
		gql.QueryFile,
		lookup,
		"GraphQL query",
	)
	if err != nil {
		return "", err
	}

	if resolver != nil {
		if expanded, expandErr := resolver.ExpandTemplates(query); expandErr == nil {
			query = expanded
		} else {
			return "", diag.WrapAs(diag.ClassProtocol, expandErr, "expand graphql query")
		}
	}

	query = strings.TrimSpace(query)
	if query == "" {
		return "", diag.New(diag.ClassProtocol, "graphql query is empty")
	}

	return query, nil
}

func gqlOpName(gql *restfile.GraphQLBody, resolver *vars.Resolver) (string, error) {
	op := strings.TrimSpace(gql.OperationName)
	if op == "" || resolver == nil {
		return op, nil
	}
	expanded, err := resolver.ExpandTemplates(op)
	if err != nil {
		return "", diag.WrapAs(diag.ClassProtocol, err, "expand graphql operation name")
	}
	return strings.TrimSpace(expanded), nil
}

func (c *Client) gqlVars(
	gql *restfile.GraphQLBody,
	resolver *vars.Resolver,
	lookup filelookup.Lookup,
) (map[string]any, string, error) {
	raw, err := c.graphQLSectionContent(
		gql.Variables,
		gql.VariablesFile,
		lookup,
		"GraphQL variables",
	)
	if err != nil {
		return nil, "", err
	}

	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", nil
	}

	if resolver != nil {
		if expanded, expandErr := resolver.ExpandTemplates(raw); expandErr == nil {
			raw = strings.TrimSpace(expanded)
		} else {
			return nil, "", diag.WrapAs(diag.ClassProtocol, expandErr, "expand graphql variables")
		}
	}

	parsed, parseErr := decodeGraphQLVariables(raw)
	if parseErr != nil {
		return nil, "", parseErr
	}

	normalised, marshalErr := json.Marshal(parsed)
	if marshalErr != nil {
		return nil, "", diag.WrapAs(diag.ClassProtocol, marshalErr, "encode graphql variables")
	}
	return parsed, string(normalised), nil
}

func buildGraphQLURL(rawURL string, resolver *vars.Resolver, op graphQLOperation) (string, error) {
	expandedURL := rawURL
	if resolver != nil {
		if expanded, expandErr := resolver.ExpandTemplates(expandedURL); expandErr == nil {
			expandedURL = expanded
		} else {
			return "", diag.WrapAs(diag.ClassProtocol, expandErr, "expand graphql request url")
		}
	}
	if expandedURL == "" {
		return "", diag.New(diag.ClassProtocol, "graphql request url is empty")
	}

	parsedURL, urlErr := url.Parse(expandedURL)
	if urlErr != nil {
		return "", diag.WrapAs(diag.ClassProtocol, urlErr, "parse graphql request url")
	}

	values := parsedURL.Query()
	values.Set("query", op.query)
	if op.name != "" {
		values.Set("operationName", op.name)
	} else {
		values.Del("operationName")
	}

	if op.varsJSON != "" {
		values.Set("variables", op.varsJSON)
	} else {
		values.Del("variables")
	}

	parsedURL.RawQuery = values.Encode()
	return parsedURL.String(), nil
}

func buildGraphQLPayload(op graphQLOperation) ([]byte, error) {
	payload := map[string]any{
		"query": op.query,
	}

	if op.name != "" {
		payload["operationName"] = op.name
	}

	if op.vars != nil {
		payload["variables"] = op.vars
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, diag.WrapAs(diag.ClassProtocol, err, "encode graphql payload")
	}
	return body, nil
}

func (c *Client) graphQLSectionContent(
	inline, filePath string,
	lookup filelookup.Lookup,
	label string,
) (string, error) {
	inline = strings.TrimSpace(inline)
	if inline != "" {
		return inline, nil
	}

	if filePath == "" {
		return "", nil
	}

	data, _, err := c.readFile(lookup, filePath, strings.ToLower(label))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// Second Decode call checks for trailing garbage after the JSON object.
// Without this, extra content would silently get ignored.
func decodeGraphQLVariables(raw string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return nil, diag.WrapAs(diag.ClassProtocol, err, "parse graphql variables")
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return nil, diag.Newf(
				diag.ClassProtocol,
				"unexpected trailing data in graphql variables",
			)
		}
		return nil, diag.WrapAs(diag.ClassProtocol, err, "parse graphql variables")
	}
	return payload, nil
}
