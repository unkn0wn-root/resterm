package request

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func RenderRequestText(req *restfile.Request) string { return renderRequestText(req) }

func renderRequestText(req *restfile.Request) string {
	if req == nil {
		return ""
	}

	var w requestTextWriter
	w.writeBodyOptions(req.Body.Options)
	w.writeRequestLine(req.Method, req.URL)
	w.writeHeaders(req.Headers)
	w.blankLine()
	w.writeWebSocketSection(req.WebSocket)
	w.writeSSESection(req.SSE)

	switch {
	case req.GRPC != nil:
		w.writeGRPCSection(req.GRPC)
	case req.Body.GraphQL != nil:
		w.writeGraphQLSection(req.Body.GraphQL)
	case req.Body.FilePath != "":
		w.writeFileReference(req.Body.FilePath)
	case strings.TrimSpace(req.Body.Text) != "":
		w.writeTextBlock(req.Body.Text)
	}

	return w.String()
}

type requestTextWriter struct {
	strings.Builder
}

func (w *requestTextWriter) writeSettings(set map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		if val := strings.TrimSpace(set[key]); val != "" {
			w.writeLine(directive.Setting.Comment() + " " + key + " " + val)
		}
	}
}

func (w *requestTextWriter) writeBodyOptions(opts restfile.BodyOptions) {
	if opts.ExpandTemplates {
		w.writeLine(directive.Body.Comment() + " expand")
	}
	if opts.ForceInline {
		w.writeLine(directive.Body.Comment() + " inline")
	}
	switch opts.Includes {
	case restfile.BodyIncludesDisabled:
		w.writeLine(directive.Body.Comment() + " includes false")
	case restfile.BodyIncludesEscaped:
		w.writeLine(directive.Body.Comment() + " includes escaped")
	}
	if trailing, ok := opts.TrailingNewline.Get(); ok {
		if trailing {
			w.writeLine(directive.Body.Comment() + " trailing-newline")
		} else {
			w.writeLine(directive.Body.Comment() + " trailing-newline false")
		}
	}
}

// Even a variable or profile name could resolve to different credentials on replay.
func maskedAuth(auth *restfile.AuthSpec) string {
	const mask = redact.Mask
	switch kind := auth.Kind(); kind {
	case restfile.AuthBasic, restfile.AuthDigest:
		return fmt.Sprintf("%s %s %s", kind, mask, mask)
	case restfile.AuthBearer:
		return fmt.Sprintf("%s %s", kind, mask)
	case restfile.AuthAPIKey:
		place, _ := restfile.ParseAPIKeyPlacement(auth.Params["placement"])
		return fmt.Sprintf("%s %s %s %s", kind, cmp.Or(place, restfile.APIKeyHeader), mask, mask)
	case restfile.AuthHeader:
		return fmt.Sprintf("%s %s", mask, mask)
	case restfile.AuthOAuth2:
		return fmt.Sprintf("%s token_url=%s", kind, mask)
	default:
		// Only command auth supports use=.
		return fmt.Sprintf("%s cmd=%s", restfile.AuthCommand, mask)
	}
}

func (w *requestTextWriter) writeRequestLine(method, url string) {
	fmt.Fprintf(&w.Builder, "%s %s\n", method, url)
}

func (w *requestTextWriter) writeHeaders(headers http.Header) {
	headerNames := make([]string, 0, len(headers))
	for name := range headers {
		headerNames = append(headerNames, name)
	}
	sort.Strings(headerNames)

	for _, name := range headerNames {
		for _, value := range headers[name] {
			w.writeLine(fmt.Sprintf("%s: %s", name, value))
		}
	}
}

func (w *requestTextWriter) writeWebSocketSection(ws *restfile.WebSocketRequest) {
	if ws == nil {
		return
	}

	w.writeLine(renderWebSocketDirectiveLine(ws.Options))
	for _, step := range ws.Steps {
		if line := renderWebSocketStepLine(step); line != "" {
			w.writeLine(line)
		}
	}
	w.blankLine()
}

func (w *requestTextWriter) writeSSESection(sse *restfile.SSERequest) {
	if sse == nil {
		return
	}

	w.writeLine(renderSSEDirectiveLine(sse.Options))
}

func (w *requestTextWriter) writeGRPCSection(grpc *restfile.GRPCRequest) {
	if grpc == nil {
		return
	}

	if grpc.FullMethod != "" {
		w.writeLine(directive.GRPC.Comment() + " " +
			strings.TrimPrefix(grpc.FullMethod, "/"))
	}
	if grpc.DescriptorSet != "" {
		w.writeLine(directive.GRPCDescriptor.Comment() + " " + grpc.DescriptorSet)
	}
	for _, p := range grpc.ProtoFiles {
		w.writeLine(directive.GRPCProto.Comment() + " " + p)
	}
	for _, p := range grpc.ImportPaths {
		w.writeLine(directive.GRPCImportPath.Comment() + " " + p)
	}
	if !grpc.UseReflection {
		w.writeLine(directive.GRPCReflection.Comment() + " false")
	}
	if v, ok := grpc.Plaintext.Get(); ok {
		w.writeLine(fmt.Sprintf("%s %t", directive.GRPCPlaintext.Comment(), v))
	}
	if grpc.Authority != "" {
		w.writeLine(directive.GRPCAuthority.Comment() + " " + grpc.Authority)
	}
	for _, pair := range grpc.Metadata {
		w.writeLine(fmt.Sprintf(
			"%s %s: %s",
			directive.GRPCMetadata.Comment(),
			pair.Key,
			pair.Value,
		))
	}

	w.blankLine()
	if msg, ok := grpc.MessageExpanded.Get(); ok && strings.TrimSpace(msg) != "" {
		w.writeTextBlock(msg)
	} else if strings.TrimSpace(grpc.Message) != "" {
		w.writeTextBlock(grpc.Message)
	} else if strings.TrimSpace(grpc.MessageFile) != "" {
		w.writeFileReference(strings.TrimSpace(grpc.MessageFile))
	}
}

func (w *requestTextWriter) writeGraphQLSection(gql *restfile.GraphQLBody) {
	if gql == nil {
		return
	}

	w.writeLine(directive.GraphQL.Comment())
	if strings.TrimSpace(gql.OperationName) != "" {
		w.writeLine(directive.Operation.Comment() + " " +
			strings.TrimSpace(gql.OperationName))
	}

	switch {
	case strings.TrimSpace(gql.Query) != "":
		w.writeTextBlock(gql.Query)
	case strings.TrimSpace(gql.QueryFile) != "":
		w.writeLine(directive.Query.Comment() + " < " + strings.TrimSpace(gql.QueryFile))
	}

	if strings.TrimSpace(gql.Variables) == "" && strings.TrimSpace(gql.VariablesFile) == "" {
		return
	}

	w.blankLine()
	if strings.TrimSpace(gql.Variables) != "" {
		w.writeLine(directive.Variables.Comment())
		w.writeTextBlock(gql.Variables)
	} else {
		w.writeLine(directive.Variables.Comment() + " < " + strings.TrimSpace(gql.VariablesFile))
	}
}

func (w *requestTextWriter) writeTextBlock(text string) {
	w.WriteString(text)
	w.WriteByte('\n')
	// The parser drops one blank line before the end, so a trailing line break needs one more.
	if strings.HasSuffix(text, "\n") {
		w.WriteByte('\n')
	}
}

func (w *requestTextWriter) writeFileReference(path string) {
	w.writeLine("< " + path)
}

func (w *requestTextWriter) writeLine(line string) {
	w.WriteString(line)
	w.WriteByte('\n')
}

func (w *requestTextWriter) blankLine() {
	w.WriteByte('\n')
}

func renderSSEDirectiveLine(opts restfile.SSEOptions) string {
	return renderDirectiveLine(
		directive.SSE.Comment(),
		durationDirectivePart("duration", opts.TotalTimeout),
		durationDirectivePart("idle", opts.IdleTimeout),
		intDirectivePart("max-events", opts.MaxEvents),
		int64DirectivePart("max-bytes", opts.MaxBytes),
		int64DirectivePart("max-line-bytes", opts.MaxLineBytes),
		int64DirectivePart("max-event-bytes", opts.MaxEventBytes),
	)
}

func renderWebSocketDirectiveLine(opts restfile.WebSocketOptions) string {
	return renderDirectiveLine(
		directive.WebSocket.Comment(),
		durationDirectivePart("timeout", opts.HandshakeTimeout),
		durationDirectivePart("idle", opts.IdleTimeout),
		int64DirectivePart("max-message-bytes", opts.MaxMessageBytes),
		csvDirectivePart("subprotocols", opts.Subprotocols),
		boolDirectivePart("compression", opts.Compression),
	)
}

func renderDirectiveLine(name string, parts ...string) string {
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			filtered = append(filtered, part)
		}
	}
	if len(filtered) == 0 {
		return name
	}
	return name + " " + strings.Join(filtered, " ")
}

func durationDirectivePart(name string, value time.Duration) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%s=%s", name, value)
}

func intDirectivePart(name string, value int) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%s=%d", name, value)
}

func int64DirectivePart(name string, value int64) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%s=%d", name, value)
}

func csvDirectivePart(name string, values []string) string {
	if len(values) == 0 {
		return ""
	}
	return fmt.Sprintf("%s=%s", name, strings.Join(values, ","))
}

func boolDirectivePart(name string, opt restfile.Opt[bool]) string {
	v, ok := opt.Get()
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s=%t", name, v)
}

func renderWebSocketStepLine(st restfile.WebSocketStep) string {
	prefix := directive.WS.Comment() + " "

	switch st.Type {
	case restfile.WebSocketStepSendText:
		return prefix + "send " + st.Value
	case restfile.WebSocketStepSendJSON:
		return prefix + "send-json " + st.Value
	case restfile.WebSocketStepSendBase64:
		return prefix + "send-base64 " + st.Value
	case restfile.WebSocketStepSendFile:
		if st.File == "" {
			return ""
		}
		return prefix + "send-file " + st.File
	case restfile.WebSocketStepPing:
		if strings.TrimSpace(st.Value) == "" {
			return prefix + "ping"
		}
		return prefix + "ping " + st.Value
	case restfile.WebSocketStepPong:
		if strings.TrimSpace(st.Value) == "" {
			return prefix + "pong"
		}
		return prefix + "pong " + st.Value
	case restfile.WebSocketStepWait:
		return prefix + "wait " + st.Duration.String()
	case restfile.WebSocketStepClose:
		if st.Code == 0 {
			if strings.TrimSpace(st.Reason) == "" {
				return prefix + "close"
			}
			return prefix + "close " + st.Reason
		}

		reason := strings.TrimSpace(st.Reason)
		if reason == "" {
			return fmt.Sprintf("%sclose %d", prefix, st.Code)
		}
		return fmt.Sprintf("%sclose %d %s", prefix, st.Code, reason)
	default:
		return ""
	}
}
