package httpx

import (
	"context"
	"net/http"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestBuildHTTPRequestKeepsBodyLineEndings(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "lf", body: "line1\nline2"},
		{name: "crlf", body: "line1\r\nline2"},
		{name: "mixed", body: "line1\ncrlf\r\nlast"},
		{name: "trailing", body: "line1\r\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/",
				Body:   restfile.BodySource{Text: tt.body},
			}

			_, _, body, err := NewClient(nil).BuildHTTPRequest(
				context.Background(),
				req,
				nil,
				Options{},
			)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			if string(body) != tt.body {
				t.Fatalf("body = %q, want %q", body, tt.body)
			}
		})
	}
}

func TestBuildHTTPRequestKeepsCRLFAroundExpansionsAndIncludes(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodPost,
		URL:    "http://example.com/",
		Body:   restfile.BodySource{Text: "head {{env.num}}\r\n@part.txt\r\ntail"},
	}
	resolver := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"num": "500"}))
	client := NewClient(mapFS{"part.txt": []byte("included")})

	_, _, body, err := client.BuildHTTPRequest(context.Background(), req, resolver, Options{})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if want := "head 500\r\nincluded\r\ntail"; string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

func TestBuildHTTPRequestKeepsBodyFileLineEndingsWhileExpanding(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodPost,
		URL:    "http://example.com/",
		Body: restfile.BodySource{
			FilePath: "payload.txt",
			Options:  restfile.BodyOptions{ExpandTemplates: true},
		},
	}
	resolver := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"num": "7"}))
	client := NewClient(mapFS{"payload.txt": []byte("a {{env.num}}\r\nb\r\n")})

	_, _, body, err := client.BuildHTTPRequest(context.Background(), req, resolver, Options{})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if want := "a 7\r\nb\r\n"; string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

func TestBuildHTTPRequestTrailingNewline(t *testing.T) {
	tests := []struct {
		name     string
		req      *restfile.Request
		resolver *vars.Resolver
		files    mapFS
		want     string
	}{
		{
			name: "inline body gets trailing newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{\"index\":{}}\n{\"a\":1}",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: "{\"index\":{}}\n{\"a\":1}\n",
		},
		{
			name: "inline body already ending in lf is unchanged",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{\"a\":1}\n",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: "{\"a\":1}\n",
		},
		{
			name: "inline body already ending in crlf is unchanged",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{\"a\":1}\r\n",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: "{\"a\":1}\r\n",
		},
		{
			name: "explicit false leaves inline body without newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{\"a\":1}",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(false)},
				},
			},
			want: "{\"a\":1}",
		},
		{
			name: "empty body stays empty",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: "",
		},
		{
			name: "template expanding to empty stays empty",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{{empty}}",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			resolver: vars.NewResolver(vars.NewMapProvider("env", map[string]string{"empty": ""})),
			want:     "",
		},
		{
			name: "raw file gets trailing newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					FilePath: "bulk.ndjson",
					Options:  restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			files: mapFS{"bulk.ndjson": []byte("{\"a\":1}")},
			want:  "{\"a\":1}\n",
		},
		{
			name: "expanded file gets trailing newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					FilePath: "bulk.ndjson",
					Options: restfile.BodyOptions{
						ExpandTemplates: true,
						TrailingNewline: restfile.OptOf(true),
					},
				},
			},
			resolver: vars.NewResolver(vars.NewMapProvider("env", map[string]string{"id": "42"})),
			files:    mapFS{"bulk.ndjson": []byte("{\"id\":{{id}}}")},
			want:     "{\"id\":42}\n",
		},
		{
			name: "written body gets trailing newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/_bulk",
				Body: restfile.BodySource{
					Text:    "{\"a\":1}",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
				Written: restfile.Written{Body: true},
			},
			want: "{\"a\":1}\n",
		},
		{
			name: "sse post body gets trailing newline",
			req: &restfile.Request{
				Method: http.MethodPost,
				URL:    "http://example.com/events",
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{MaxEvents: 1}},
				Body: restfile.BodySource{
					Text:    "{\"id\":1}",
					Options: restfile.BodyOptions{TrailingNewline: restfile.OptOf(true)},
				},
			},
			want: "{\"id\":1}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(tt.files)
			_, _, body, err := client.BuildHTTPRequest(context.Background(), tt.req, tt.resolver, Options{})
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			if string(body) != tt.want {
				t.Fatalf("body = %q, want %q", body, tt.want)
			}
		})
	}
}
