package request

import (
	"bytes"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/settings"
	"github.com/unkn0wn-root/resterm/internal/tlsconfig"
)

// renderSentHTTPText checks whether the saved request can be replayed by
// parsing it again and comparing the target, headers, body and settings.
func renderSentHTTPText(
	req *restfile.Request,
	sent *httpx.SentRequest,
	mset map[string]string,
) (string, bool) {
	if sent == nil {
		return renderRequestText(req), false
	}

	set := maps.Clone(sent.Settings)
	if raw, ok := mset["no-cookies"]; ok {
		if on, valid := directive.ParseBool(raw); valid && on {
			if set == nil {
				set = make(map[string]string)
			}
			set["no-cookies"] = "true"
		}
	}

	ct := header.Value(sent.Headers, "Content-Type")
	multipart := restfile.IsMultipartMime(ct)

	var (
		bodyText string
		bodyOpts restfile.BodyOptions
		omitted  = sent.BodyOmitted
	)
	if !omitted && len(sent.Body) > 0 {
		if !utf8.Valid(sent.Body) {
			omitted = true
		} else {
			bodyText = string(sent.Body)
			if multipart {
				bodyText = normalizeMultipartBody(bodyText)
			}
			bodyOpts = bodyOptionsForText(bodyText, ct)
		}
	}

	var w requestTextWriter
	if req != nil && req.Metadata.NoLog {
		w.writeLine(directive.NoLog.Comment())
	}
	w.writeSettings(set)
	w.writeBodyOptions(bodyOpts)
	w.writeRequestLine(sent.Method, sent.URL)
	w.writeHeaders(sent.Headers)
	w.blankLine()
	if req != nil {
		w.writeWebSocketSection(req.WebSocket)
		w.writeSSESection(req.SSE)
	}
	switch {
	case sent.GraphQL != nil:
		w.writeGraphQLSection(&restfile.GraphQLBody{
			Query:         sent.GraphQL.Query,
			OperationName: sent.GraphQL.OperationName,
			Variables:     sent.GraphQL.Variables,
		})
	case bodyText != "":
		w.writeTextBlock(bodyText)
	case omitted && req != nil && req.Body.FilePath != "":
		w.writeFileReference(req.Body.FilePath)
	}

	text := w.String()
	if sent.NonReplayable || omitted {
		return text, false
	}
	return text, verifySentHTTPText(text, req, sent, set)
}

func renderSentGRPCText(req *restfile.Request, opts grpcx.Options) (string, bool) {
	if req == nil || req.GRPC == nil {
		return renderRequestText(req), false
	}

	set, nonReplayable := sentGRPCSettings(opts)
	grpc := *req.GRPC
	if !grpc.Plaintext.Set && !grpcx.EffectivePlaintext(&grpc, opts) {
		grpc.Plaintext = restfile.OptOf(false)
	}

	var bodyOpts restfile.BodyOptions
	unexpandedFile := false
	if msg, ok := grpc.MessageExpanded.Get(); ok {
		grpc.Message = msg
		grpc.MessageFile = ""
		grpc.MessageExpanded = restfile.Opt[string]{}
		if len(grpc.Message) > httpx.MaxSentBodyBytes {
			grpc.Message = ""
			nonReplayable = true
		} else {
			bodyOpts = bodyOptionsForText(grpc.Message, "")
		}
	} else if strings.TrimSpace(grpc.Message) != "" {
		if len(grpc.Message) > httpx.MaxSentBodyBytes {
			grpc.Message = ""
			nonReplayable = true
		} else {
			bodyOpts = bodyOptionsForText(grpc.Message, "")
		}
	} else if strings.TrimSpace(grpc.MessageFile) != "" {
		unexpandedFile = true
	}

	var w requestTextWriter
	if req.Metadata.NoLog {
		w.writeLine(directive.NoLog.Comment())
	}
	w.writeSettings(set)
	w.writeBodyOptions(bodyOpts)
	w.writeRequestLine(req.Method, req.URL)
	w.writeHeaders(req.Headers)
	w.blankLine()
	w.writeGRPCSection(&grpc)

	text := w.String()
	if nonReplayable || unexpandedFile {
		return text, false
	}
	return text, verifySentGRPCText(text, req, &grpc, set)
}

func sentGRPCSettings(opts grpcx.Options) (map[string]string, bool) {
	var (
		out           map[string]string
		nonReplayable bool
	)
	put := func(k, v string) {
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	if opts.Insecure {
		put("grpc-insecure", "true")
	}
	if len(opts.RootCAs) > 0 {
		for _, p := range opts.RootCAs {
			if strings.ContainsAny(p, ",; \t\r\n") {
				nonReplayable = true
			}
		}
		put("grpc-root-cas", strings.Join(opts.RootCAs, ","))
		if opts.RootMode != "" && opts.RootMode != tlsconfig.RootModeReplace {
			put("grpc-root-mode", string(opts.RootMode))
		}
	}
	if opts.ClientCert != "" {
		put("grpc-client-cert", opts.ClientCert)
	}
	if opts.ClientKey != "" {
		put("grpc-client-key", opts.ClientKey)
	}
	if opts.Compression != "" {
		put("grpc-compression", opts.Compression)
	}
	return out, nonReplayable
}

func normalizeMultipartBody(text string) string {
	text = strings.TrimSuffix(text, eol.CRLF)
	return strings.ReplaceAll(text, eol.CRLF, "\n")
}

func bodyOptionsForText(body, contentType string) restfile.BodyOptions {
	var opts restfile.BodyOptions
	if body == "" {
		return opts
	}
	firstLine, _, _ := strings.Cut(body, "\n")
	if _, isFile := bodyref.Parse(firstLine, false); isFile {
		opts.ForceInline = true
	}
	if hasAtBodyLine(body) {
		opts.Includes = restfile.BodyIncludesDisabled
	}
	if restfile.IsNDJSONMime(contentType) && !strings.HasSuffix(body, "\n") {
		opts.TrailingNewline = restfile.OptOf(false)
	}
	return opts
}

func hasAtBodyLine(body string) bool {
	for line := range eol.Lines(body) {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "@") {
			return true
		}
	}
	return false
}

func verifySentHTTPText(
	text string,
	req *restfile.Request,
	sent *httpx.SentRequest,
	wantSettings map[string]string,
) bool {
	doc := parser.Parse("", []byte(text))
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		return false
	}
	got := doc.Requests[0]
	if !hasOnlySentDirectives(doc, got) {
		return false
	}
	if got.Metadata.NoLog != (req != nil && req.Metadata.NoLog) {
		return false
	}
	if got.Method != sent.Method || got.URL != sent.URL {
		return false
	}
	gotSettings := settings.Merge(doc.Settings, got.Settings)
	if !sameHeaderValues(got.Headers, sent.Headers) || !sameSettingValues(gotSettings, wantSettings) {
		return false
	}
	if (req != nil && req.SSE != nil) != (got.SSE != nil) {
		return false
	}
	if got.SSE != nil && got.SSE.Options != req.SSE.Options {
		return false
	}
	if (req != nil && req.WebSocket != nil) != (got.WebSocket != nil) {
		return false
	}
	if got.WebSocket != nil && !sameWebSocketRequest(got.WebSocket, req.WebSocket) {
		return false
	}
	if sent.GraphQL != nil {
		if got.Body.GraphQL == nil ||
			got.Body.GraphQL.QueryFile != "" || got.Body.GraphQL.VariablesFile != "" ||
			got.Body.GraphQL.Query != sent.GraphQL.Query ||
			got.Body.GraphQL.OperationName != sent.GraphQL.OperationName ||
			got.Body.GraphQL.Variables != sent.GraphQL.Variables {
			return false
		}
		return true
	}
	if got.Body.GraphQL != nil || got.Body.FilePath != "" {
		return false
	}
	return bytes.Equal(replayHTTPBodyBytes(got), sent.Body)
}

func verifySentGRPCText(
	text string,
	req *restfile.Request,
	want *restfile.GRPCRequest,
	wantSettings map[string]string,
) bool {
	doc := parser.Parse("", []byte(text))
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		return false
	}
	got := doc.Requests[0]
	if !hasOnlySentDirectives(doc, got) || got.GRPC == nil {
		return false
	}
	if got.Metadata.NoLog != req.Metadata.NoLog {
		return false
	}
	if got.Method != req.Method || got.URL != req.URL {
		return false
	}
	gotSettings := settings.Merge(doc.Settings, got.Settings)
	if !sameHeaderValues(got.Headers, req.Headers) || !sameSettingValues(gotSettings, wantSettings) {
		return false
	}
	g := got.GRPC
	if g.Target != want.Target ||
		g.FullMethod != want.FullMethod ||
		g.DescriptorSet != want.DescriptorSet ||
		g.UseReflection != want.UseReflection ||
		g.Plaintext != want.Plaintext ||
		g.Authority != want.Authority ||
		!slices.Equal(g.ProtoFiles, want.ProtoFiles) ||
		!slices.Equal(g.ImportPaths, want.ImportPaths) ||
		!slices.Equal(g.Metadata, want.Metadata) ||
		g.MessageFile != "" {
		return false
	}
	return strings.TrimSpace(g.Message) == strings.TrimSpace(want.Message)
}

func hasOnlySentDirectives(doc *restfile.Document, req *restfile.Request) bool {
	if doc == nil ||
		len(doc.Variables) != 0 ||
		len(doc.Constants) != 0 ||
		len(doc.Globals) != 0 ||
		len(doc.Auth) != 0 ||
		len(doc.SSH) != 0 ||
		len(doc.K8s) != 0 ||
		len(doc.Mocks) != 0 ||
		len(doc.Workflows) != 0 {
		return false
	}
	md := req.Metadata
	return len(req.Variables) == 0 &&
		len(req.RunVars) == 0 &&
		len(md.Scripts) == 0 &&
		len(md.Asserts) == 0 &&
		len(md.Captures) == 0 &&
		len(md.Applies) == 0 &&
		md.When == nil &&
		md.ForEach == nil &&
		md.Profile == nil &&
		md.Compare == nil &&
		md.Auth == nil &&
		!md.AuthDisabled &&
		req.SSH == nil &&
		req.K8s == nil
}

func sameHeaderValues(got, want http.Header) bool {
	if len(got) != len(want) {
		return false
	}
	for k, wv := range want {
		gv, ok := got[http.CanonicalHeaderKey(k)]
		if !ok || !slices.Equal(gv, wv) {
			return false
		}
	}
	return true
}

func sameSettingValues(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	return maps.Equal(got, want)
}

func sameWebSocketRequest(got, want *restfile.WebSocketRequest) bool {
	if got == nil || want == nil {
		return got == want
	}
	if got.Options.HandshakeTimeout != want.Options.HandshakeTimeout ||
		got.Options.IdleTimeout != want.Options.IdleTimeout ||
		got.Options.MaxMessageBytes != want.Options.MaxMessageBytes ||
		got.Options.Compression != want.Options.Compression ||
		!slices.Equal(got.Options.Subprotocols, want.Options.Subprotocols) {
		return false
	}
	return slices.Equal(got.Steps, want.Steps)
}

// Keep this in sync with httpx.prepareBody when Written.Body is true.
func replayHTTPBodyBytes(req *restfile.Request) []byte {
	if req == nil || req.Body.Text == "" {
		return nil
	}
	ct := header.Value(req.Headers, "Content-Type")
	if restfile.IsMultipartMime(ct) {
		var b bytes.Buffer
		for line := range eol.Lines(req.Body.Text) {
			b.WriteString(line)
			b.WriteString(eol.CRLF)
		}
		return b.Bytes()
	}
	text := req.Body.Text
	if req.Body.TrailingNewline(ct) && text[len(text)-1] != '\n' {
		text += "\n"
	}
	return []byte(text)
}
