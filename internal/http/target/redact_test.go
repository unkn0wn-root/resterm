package target

import (
	"encoding/base64"
	"slices"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/redact"
)

func TestRedactPassword(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{"https://alice:s3cr3t@api.example.com/v1?x=1", "https://alice:" + redact.Mask + "@api.example.com/v1?x=1"},
		{"http://:s3cr3t@127.0.0.1:8080/x", "http://:" + redact.Mask + "@127.0.0.1:8080/x"},
		{"wss://u:p%40ss@ws.example.com/live", "wss://u:" + redact.Mask + "@ws.example.com/live"},
		{"https://u:s3cr3t@{{host}}/path", "https://u:" + redact.Mask + "@{{host}}/path"},
		{"alice:s3cr3t@localhost:50051", "alice:" + redact.Mask + "@localhost:50051"},
		{
			"alice:s3cr3t@localhost:8080/cb?next=https://other.test",
			"alice:" + redact.Mask + "@localhost:8080/cb?next=https://other.test",
		},
		{"//alice:s3cr3t@api.example.com/v1", "//alice:" + redact.Mask + "@api.example.com/v1"},
		{
			"//alice:s3cr3t@api.example.com/cb?next=https://other.test",
			"//alice:" + redact.Mask + "@api.example.com/cb?next=https://other.test",
		},
		{"https://alice:my secret@api.example.com/v1", "https://alice:" + redact.Mask + "@api.example.com/v1"},
		{"Auth: alice@example.com", "Auth: alice@example.com"},
		{"https://alice@api.example.com/v1", "https://alice@api.example.com/v1"},
		{"https://alice:@api.example.com/v1", "https://alice:@api.example.com/v1"},
		{"https://api.example.com/v1?next=u:p@other", "https://api.example.com/v1?next=u:p@other"},
		{"/users/alice:bob@home", "/users/alice:bob@home"},
	}
	for _, tt := range tests {
		if got := RedactPassword(tt.in); got != tt.want {
			t.Errorf("RedactPassword(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPasswordSecrets(t *testing.T) {
	t.Parallel()
	got := PasswordSecrets("https://alice:p%40ss1234@api.example.com/x")
	wantB64 := base64.StdEncoding.EncodeToString([]byte("alice:p@ss1234"))
	for _, want := range []string{"p%40ss1234", "p@ss1234", wantB64} {
		if !slices.Contains(got, want) {
			t.Errorf("PasswordSecrets() = %q, missing %q", got, want)
		}
	}
	if got := PasswordSecrets("https://alice@api.example.com/x"); len(got) != 0 {
		t.Errorf("user-only URL returned %q, want none", got)
	}
}
