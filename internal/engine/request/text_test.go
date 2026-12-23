package request

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestRenderRequestTextKeepsGRPCSchemaSource(t *testing.T) {
	tests := []struct {
		name string
		gr   restfile.GRPCRequest
	}{
		{
			name: "proto files",
			gr: restfile.GRPCRequest{
				Target:      "localhost:50051",
				FullMethod:  "/pkg.Svc/Call",
				ProtoFiles:  []string{"proto/svc.proto", "proto/types.proto"},
				ImportPaths: []string{"proto", "vendor"},
			},
		},
		{
			name: "descriptor set",
			gr: restfile.GRPCRequest{
				Target:        "localhost:50051",
				FullMethod:    "/pkg.Svc/Call",
				DescriptorSet: "api.protoset",
				UseReflection: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{Method: "GRPC", URL: tt.gr.Target, GRPC: &tt.gr}
			text := renderRequestText(req)
			doc := parser.Parse("grpc.http", []byte(text))
			if len(doc.Errors) != 0 || len(doc.Requests) != 1 || doc.Requests[0].GRPC == nil {
				t.Fatalf("parse %q: errors %v, %d requests", text, doc.Errors, len(doc.Requests))
			}
			got := doc.Requests[0].GRPC
			if !slices.Equal(got.ProtoFiles, tt.gr.ProtoFiles) ||
				!slices.Equal(got.ImportPaths, tt.gr.ImportPaths) ||
				got.DescriptorSet != tt.gr.DescriptorSet ||
				got.UseReflection != tt.gr.UseReflection {
				t.Fatalf(
					"parse %q: proto files %q, import paths %q, descriptor %q, reflection %t",
					text, got.ProtoFiles, got.ImportPaths, got.DescriptorSet, got.UseReflection,
				)
			}
		})
	}
}

func TestRenderRequestTextReadsBackBody(t *testing.T) {
	for _, body := range []string{"a=1", "a=1\n", "a=1\n\n", "a\n\nb"} {
		req := &restfile.Request{Method: "POST", URL: "http://example.com/", Body: restfile.BodySource{Text: body}}
		text := RenderRequestText(req)
		if got := parser.Parse("replay.http", []byte(text)).Requests[0].Body.Text; got != body {
			t.Errorf("body %q read back as %q from %q", body, got, text)
		}
	}
}

func TestRenderRequestTextReadsBackEveryProtocol(t *testing.T) {
	protocols := map[string]string{
		"http":      "POST http://a.test\n\n",
		"graphql":   "# @graphql\nPOST http://a.test\n\n",
		"variables": "# @graphql\nPOST http://a.test\n\nq\n# @variables\n",
		"grpc":      "# @grpc a.B/C\nGRPC localhost:1\n\n",
		"websocket": "# @websocket\nGET ws://a.test\n\n",
	}
	bodies := []struct{ option, text string }{
		{"includes false", "x\n@a=1"},
		{"includes false", "@query < ./f"},
		{"inline", "< ./f"},
	}
	for name, head := range protocols {
		for _, body := range bodies {
			src := "# @body " + body.option + "\n" + head + body.text + "\n"
			want := parser.Parse("a.http", []byte(src)).Requests[0]
			text := RenderRequestText(want)
			got := parser.Parse("b.http", []byte(text)).Requests[0]
			if strings.TrimSpace(got.Body.Text) != strings.TrimSpace(want.Body.Text) ||
				got.Body.FilePath != want.Body.FilePath || got.Body.Options != want.Body.Options ||
				!reflect.DeepEqual(got.Body.GraphQL, want.Body.GraphQL) || !reflect.DeepEqual(got.GRPC, want.GRPC) ||
				!reflect.DeepEqual(got.WebSocket, want.WebSocket) {
				t.Errorf("%s: %q reads back differently from %q", name, src, text)
			}
			if len(got.Variables) != 0 {
				t.Errorf("%s: %q reads back with variables %v", name, src, got.Variables)
			}
		}
	}
}

func TestRenderRequestTextKeepsGraphQLFilesWithInlineBody(t *testing.T) {
	const src = "# @body inline\n# @graphql\n# @query < ./q.graphql\n# @variables < ./v.json\nPOST http://a.test\n"
	parse := func(text string) *restfile.Request {
		t.Helper()
		doc := parser.Parse("replay.http", []byte(text))
		if len(doc.Errors) != 0 || len(doc.Requests) != 1 || doc.Requests[0].Body.GraphQL == nil {
			t.Fatalf("parse %q: errors %v, %d requests", text, doc.Errors, len(doc.Requests))
		}
		return doc.Requests[0]
	}

	req := parse(src)
	text := RenderRequestText(req)
	back := parse(text)
	gql := back.Body.GraphQL
	if !back.Body.Options.ForceInline || gql.QueryFile != "./q.graphql" || gql.VariablesFile != "./v.json" ||
		gql.Query != "" || gql.Variables != "" {
		t.Fatalf("replaying %q changed the GraphQL files: %+v", text, gql)
	}
}

func TestRenderRequestTextKeepsBodyOptions(t *testing.T) {
	tests := []struct {
		name string
		req  *restfile.Request
		want restfile.BodyOptions
	}{
		{
			name: "unset",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/_bulk",
				Body:   restfile.BodySource{Text: `{"a":1}`},
			},
		},
		{
			name: "trailing-newline true",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    `{"a":1}`,
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
		},
		{
			name: "trailing-newline false",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    `{"a":1}`,
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(false)},
				},
			},
			want: restfile.BodyOptions{TrailingNewline: restfile.OptOf(false)},
		},
		{
			name: "expand file with trailing-newline",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					FilePath: "./payload.ndjson",
					Options: restfile.BodyOptions{
						ExpandTemplates: true,
						TrailingNewline: restfile.OptOf(true),
					},
				},
			},
			want: restfile.BodyOptions{
				ExpandTemplates: true,
				TrailingNewline: restfile.OptOf(true),
			},
		},
		{
			name: "inline literal body",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/raw",
				Body: restfile.BodySource{
					Text:    "< not a file",
					Options: restfile.BodyOptions{ForceInline: true},
				},
			},
			want: restfile.BodyOptions{ForceInline: true},
		},
		{
			name: "sse with inline body and trailing-newline",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/events",
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{MaxEvents: 1}},
				Body: restfile.BodySource{
					Text:    `{"id":1}`,
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
		},
		{
			name: "sse with expand and trailing-newline",
			req: &restfile.Request{
				Method: "POST",
				URL:    "http://example.com/events",
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{MaxEvents: 1}},
				Body: restfile.BodySource{
					FilePath: "./payload.ndjson",
					Options: restfile.BodyOptions{
						ExpandTemplates: true,
						TrailingNewline: restfile.OptOf(true),
					},
				},
			},
			want: restfile.BodyOptions{
				ExpandTemplates: true,
				TrailingNewline: restfile.OptOf(true),
			},
		},
		{
			name: "grpc with expand",
			req: &restfile.Request{
				Method: "GRPC",
				URL:    "localhost:50051",
				GRPC: &restfile.GRPCRequest{
					Target:        "localhost:50051",
					FullMethod:    "/pkg.Svc/Call",
					MessageFile:   "./msg.json",
					UseReflection: true,
				},
				Body: restfile.BodySource{
					Options: restfile.BodyOptions{ExpandTemplates: true},
				},
			},
			want: restfile.BodyOptions{ExpandTemplates: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := RenderRequestText(tt.req)
			doc := parser.Parse("replay.http", []byte(text))
			if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
				t.Fatalf("parse %q: errors %v, %d requests", text, doc.Errors, len(doc.Requests))
			}
			back := doc.Requests[0]
			if back.Body.Options != tt.want {
				t.Fatalf("options = %+v, want %+v\n%s", back.Body.Options, tt.want, text)
			}
			if tt.req.Body.Text != "" && back.Body.Text != tt.req.Body.Text {
				t.Fatalf("body text = %q, want %q\n%s", back.Body.Text, tt.req.Body.Text, text)
			}
			if tt.req.Body.FilePath != "" && back.Body.FilePath != tt.req.Body.FilePath {
				t.Fatalf("body file = %q, want %q\n%s", back.Body.FilePath, tt.req.Body.FilePath, text)
			}
			if again := RenderRequestText(back); again != text {
				t.Fatalf("second render drifted:\nfirst:\n%s\nsecond:\n%s", text, again)
			}
		})
	}
}
