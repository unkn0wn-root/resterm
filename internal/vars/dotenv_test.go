package vars

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/str"
)

func TestIsDotEnvPath(t *testing.T) {
	testCases := []struct {
		path string
		want bool
	}{
		{"resterm.env.json", false},
		{"resterm.env", true},
		{".env", true},
		{".env.prod", true},
		{"/tmp/prod.env", true},
		{"/tmp/env", false},
		{"/tmp/RESTERM.ENV.JSON", false},
	}
	for _, tc := range testCases {
		if got := IsDotEnvPath(tc.path); got != tc.want {
			t.Fatalf("IsDotEnvPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestLoadEnvironmentFileDotEnvWorkspace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env.stage")

	t.Setenv("CLI_REGION", "us-east-1")

	content := `
# comment
workspace=stage
BASE_URL = https://api.example.com
API_URL=${BASE_URL}/v1
TOKEN="${API_URL}/token"
LITERAL='${API_URL}'
TIMEOUT=30 # seconds
REGION = ${CLI_REGION}
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write env file: %v", err)
	}

	cat, err := LoadEnvironmentFile(path)
	if err != nil {
		t.Fatalf("load env: %v", err)
	}
	env := resolveValues(t, cat, "stage")
	if env == nil {
		t.Fatalf("expected stage environment to exist: %#v", cat.Names())
	}
	if env["BASE_URL"] != "https://api.example.com" {
		t.Fatalf("BASE_URL = %q, want %q", env["BASE_URL"], "https://api.example.com")
	}
	if env["API_URL"] != "https://api.example.com/v1" {
		t.Fatalf("API_URL = %q, want %q", env["API_URL"], "https://api.example.com/v1")
	}
	if env["TOKEN"] != "https://api.example.com/v1/token" {
		t.Fatalf("TOKEN = %q, want %q", env["TOKEN"], "https://api.example.com/v1/token")
	}
	if env["LITERAL"] != "${API_URL}" {
		t.Fatalf("LITERAL = %q, want literal ${API_URL}", env["LITERAL"])
	}
	if env["TIMEOUT"] != "30" {
		t.Fatalf("TIMEOUT = %q, want %q", env["TIMEOUT"], "30")
	}
	if env["REGION"] != "us-east-1" {
		t.Fatalf("REGION = %q, want %q", env["REGION"], "us-east-1")
	}
	if env["workspace"] != "stage" {
		t.Fatalf("workspace = %q, want %q", env["workspace"], "stage")
	}
}

func TestLoadEnvironmentFileDotEnvNameFallbacks(t *testing.T) {
	dir := t.TempDir()

	prodPath := filepath.Join(dir, "prod.env")
	if err := os.WriteFile(prodPath, []byte("API=https://api\n"), 0o644); err != nil {
		t.Fatalf("write prod.env: %v", err)
	}
	cat, err := LoadEnvironmentFile(prodPath)
	if err != nil {
		t.Fatalf("load prod env: %v", err)
	}
	if got := cat.Names(); len(got) != 1 || got[0] != "prod" {
		t.Fatalf("expected environment derived from filename 'prod', got keys %v", got)
	}

	defaultPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(defaultPath, []byte("API_URL=https://api.example.com\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	cat, err = LoadEnvironmentFile(defaultPath)
	if err != nil {
		t.Fatalf("load default env: %v", err)
	}
	if got := cat.Names(); len(got) != 1 || got[0] != "default" {
		t.Fatalf("expected default environment, got keys %v", got)
	}
}

func TestLoadEnvironmentFileDotEnvMissingReference(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.env")
	if err := os.WriteFile(path, []byte("URL=${MISSING}\n"), 0o644); err != nil {
		t.Fatalf("write broken env: %v", err)
	}

	_, err := LoadEnvironmentFile(path)
	if err == nil {
		t.Fatalf("expected error for missing reference")
	}
	if diag.ClassOf(err) != diag.ClassParse {
		t.Fatalf("expected parse error, got %v", err)
	}
}

func TestLoadEnvironmentFileDotEnvDuplicateWorkspace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.env")
	content := "workspace=dev\nWORKSPACE=prod\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write dup env: %v", err)
	}

	_, err := LoadEnvironmentFile(path)
	if err == nil {
		t.Fatalf("expected duplicate workspace error")
	}
	if diag.ClassOf(err) != diag.ClassParse {
		t.Fatalf("expected parse error, got %v", err)
	}
}

func TestLoadEnvironmentFileSkipsAByteOrderMark(t *testing.T) {
	for _, tt := range []struct{ name, src, env string }{
		{".env", "API=v1\nB=2\n", "default"},
		{"named.env", "workspace=dev\nAPI=v1\n", "dev"},
		{"resterm.env.json", `{"dev":{"API":"v1"}}`, "dev"},
	} {
		path := filepath.Join(t.TempDir(), tt.name)
		if err := os.WriteFile(path, []byte(str.BOM+tt.src), 0o644); err != nil {
			t.Fatal(err)
		}
		cat, err := LoadEnvironmentFile(path)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if got := resolveValues(t, cat, tt.env)["API"]; got != "v1" {
			t.Errorf("%s: API = %q, want v1", tt.name, got)
		}
	}
}

func TestLoadEnvironmentFileKeepsALaterByteOrderMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	src := "A=1\nB=x" + str.BOM + "y\n" + str.BOM + "C=3\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := LoadEnvironmentFile(path)
	if err != nil {
		t.Fatal(err)
	}
	vals := resolveValues(t, cat, "default")
	if got := vals["B"]; got != "x"+str.BOM+"y" {
		t.Errorf("B = %q, want the mark kept", got)
	}
	if got, ok := vals["C"]; ok {
		t.Errorf("C = %q, want the mark kept in the name", got)
	}
}

func TestDotEnvCommentsMatchLoader(t *testing.T) {
	src := str.BOM + strings.Join([]string{
		"# full line comment",
		"  ; indented semicolon comment",
		"\u00a0# nbsp indented comment",
		"PLAIN=value # inline hash",
		"SEMI=value ; inline semi",
		"HASH_IN_VAL=a#b",
		"SEMI_IN_VAL=a;b",
		"EMPTY= # after equals with space",
		"EMPTY2=#after equals directly",
		`DQ="a\"#b" # after double quotes`,
		`DQ_TIGHT="a"#tight comment`,
		"DQ_NBSP=\"x\"\u00a0# nbsp after quote",
		`SQ='a;b' ; after single quotes`,
		"export EXPORTED=yes # exported comment",
		"EXPORT\tTAB_EXPORT=1 ; upper export",
	}, "\n") + "\n"

	ranges := DotEnvComments(src)
	if len(ranges) != 13 {
		t.Fatalf("DotEnvComments found %d ranges, want 13", len(ranges))
	}

	var stripped strings.Builder
	prev := 0
	for _, r := range ranges {
		if r[0] < prev || r[0] >= r[1] || r[1] > len(src) {
			t.Fatalf("invalid comment range %v after %d", r, prev)
		}
		if c := src[r[0]]; c != '#' && c != ';' {
			t.Fatalf("comment %q does not start with # or ;", src[r[0]:r[1]])
		}
		stripped.WriteString(src[prev:r[0]])
		prev = r[1]
	}
	stripped.WriteString(src[prev:])

	want, err := parseDotEnv(strings.NewReader(src), ".env")
	if err != nil {
		t.Fatalf("parseDotEnv(original): %v", err)
	}
	got, err := parseDotEnv(strings.NewReader(stripped.String()), ".env")
	if err != nil {
		t.Fatalf("parseDotEnv(stripped): %v", err)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("stripped dotenv parsed as %v, want %v", got, want)
	}

	// Malformed lines should not produce false comment highlights.
	for _, bad := range []string{
		"NO_EQUALS # comment",
		"export =1 # missing key",
		`UNCLOSED="abc # still in quote`,
		`JUNK="abc" extra # after junk`,
	} {
		if got := DotEnvComments(bad); len(got) != 0 {
			t.Errorf("DotEnvComments(%q) = %v, want none", bad, got)
		}
	}
}
