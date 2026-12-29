package grpc

import (
	"strings"
	"testing"
)

func TestParseMethodLine(t *testing.T) {
	const word = " can be a method or a word in a note. Write GRPC to send a request"
	for _, tt := range []struct {
		line, target, err string
	}{
		{line: "GRPC localhost:50051", target: "localhost:50051"},
		{line: "GRPC\tdns:///a.test", target: "dns:///a.test"},
		{line: "GRPC service", target: "service"},
		{line: "GRPC unix:/tmp/a.sock", target: "unix:/tmp/a.sock"},
		{line: "GRPC {{ host }}:50051", target: "{{ host }}:50051"},
		{line: "grpc localhost:50051", target: "localhost:50051"},
		{line: "Grpc {{ host }}", target: "{{ host }}"},
		{line: "grpc grpcs://a.test", target: "grpcs://a.test"},
		{line: "grpc unix:/tmp/a.sock", target: "unix:/tmp/a.sock"},
		{line: "grpc dns:a.test:50051", target: "dns:a.test:50051"},
		{line: "grpc a.{{env}}.test", target: "a.{{env}}.test"},

		{line: "grpc service", target: "service", err: `"grpc"` + word},
		{line: "grpc is used here", target: "is used here", err: `"grpc"` + word},
		{line: "gRPC note:important", target: "note:important", err: `"gRPC"` + word},
		{line: "grpc note about {{env}}", target: "note about {{env}}", err: "the target has text after it. Remove it"},
		{line: "GRPC my service", target: "my service", err: "the target has text after it. Remove it"},
		{line: "GRPC a.test:1 # note", target: "a.test:1 # note", err: "the target has text after it. Remove it"},
		{line: "GRPC", err: "the request line has no target. Add one such as localhost:50051"},
	} {
		addr, ok, err := ParseMethodLine(tt.line)
		if addr != tt.target || ok != (tt.err == "") {
			t.Errorf("ParseMethodLine(%q) = %q, %v, want %q", tt.line, addr, ok, tt.target)
		}
		if err != nil && err.Error() != tt.err || err == nil && tt.err != "" {
			t.Errorf("ParseMethodLine(%q) error = %v, want %q", tt.line, err, tt.err)
		}
	}

	for _, line := range []string{"", "grpc", "GRPCS a.test:1", "GRPClocalhost:1", "GET a.test", strings.ToLower("GRPCURL a")} {
		if addr, ok, err := ParseMethodLine(line); ok || err != nil || addr != "" {
			t.Errorf("ParseMethodLine(%q) = %q, %v, %v, want no request line", line, addr, ok, err)
		}
	}
}
