package restwriter

import "testing"

func TestCheckRequestBody(t *testing.T) {
	const multipart = "multipart/form-data; boundary=resterm"
	part := func(line string) string {
		return "--resterm\nContent-Disposition: form-data; name=\"a\"\n\n" + line + "\n--resterm--\n"
	}
	tests := []struct {
		name string
		body string
		ct   string
		want string
		ok   bool
	}{
		{"json", "{\n  \"a\": 1\n}", "application/json", "{\n  \"a\": 1\n}", true},
		{"xml", "<?xml version=\"1.0\"?>\n<root>\n  <a>1</a>\n</root>\n", "application/xml", "", true},
		{"form", "a=1&b=%23x", "application/x-www-form-urlencoded", "", true},
		{"crlf", "a\r\nb", "text/plain", "a\nb", true},
		{"trailing newline", "x\n", "text/plain", "", true},
		{"file reference on line 1", "< f", "text/plain", "", true},
		{"hash inside a part", part("# x"), multipart, "", true},
		{"script inside a part", part("> x"), multipart, "", true},
		{"title", "# T", "text/markdown", "", false},
		{"markdown", "# Title\n\nSome text\n// x\n## Sub", "text/markdown", "", false},
		{"slash comment", "x\n// x", "text/plain", "", false},
		{"dash comment", "x\n-- x", "text/plain", "", false},
		{"block comment", "x\n/* x", "text/plain", "", false},
		{"script", "x\n> x", "text/plain", "", false},
		{"variable", "@a = b", "text/plain", "", false},
		{"file reference on line 2", "x\n< f", "text/plain", "", false},
		{"separator", "x\n###", "text/plain", "", false},
		{"line of spaces", "x\n  ", "text/plain", "", false},
		{"hash before the parts", "# x\n" + part("x"), multipart, "", false},
		{"hash inside a part without the boundary", part("# x"), "multipart/form-data", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CheckRequestBody(tt.body, tt.ct)
			if !tt.ok {
				if err == nil {
					t.Fatalf("CheckRequestBody(%q, %q) = %q, want an error", tt.body, tt.ct, got)
				}
				return
			}
			want := tt.want
			if want == "" {
				want = tt.body
			}
			if err != nil || got != want {
				t.Fatalf("CheckRequestBody(%q, %q) = %q, %v, want %q", tt.body, tt.ct, got, err, want)
			}
		})
	}
}
