package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/intellisense"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

type completionLines []string

func (l completionLines) LineCount() int         { return len(l) }
func (l completionLines) LineRunes(i int) []rune { return []rune(l[i]) }

func (l completionLines) SourceLine(i int) parser.SourceLine {
	var syntax parser.SourceSyntax
	syntax.Classify(strings.Join(l, "\n"))
	return syntax.Line(i)
}

func TestMetadataRuneStylerNameDirective(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	styles := styleLine(styler, "# @name getUser")
	if styles == nil {
		t.Fatalf("expected styles for metadata line")
	}
	if got, want := styles[0].Render(
		"#",
	), lipgloss.NewStyle().
		Foreground(palette.CommentMarker).
		Render("#"); got != want {
		t.Fatalf("comment marker style mismatch:\nwant %q\n got %q", want, got)
	}
	if got, want := styles[2].Render(
		"@",
	), lipgloss.NewStyle().
		Foreground(palette.DirectiveColors["name"]).
		Bold(true).
		Render("@"); got != want {
		t.Fatalf("directive style mismatch:\nwant %q\n got %q", want, got)
	}
	if got, want := styles[8].Render(
		"g",
	), lipgloss.NewStyle().
		Foreground(palette.Value).
		Render("g"); got != want {
		t.Fatalf("value style mismatch:\nwant %q\n got %q", want, got)
	}
}

func TestMetadataRuneStylerDimsOrdinaryComments(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	line := "-- ordinary comment"
	styles := styleLine(newMetadataRuneStyler(palette), line)
	assertMetadataTokenColor(t, styles, line, line, palette.CommentMarker)
}

func TestMetadataRuneStylerKeepsDirectiveEmphasisInsideComments(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)
	source := strings.Join([]string{
		"/**",
		" * @name Blocked",
		" */",
	}, "\n")
	styler.SetSource(source)

	line := " * @name Blocked"
	styles := styler.StylesForLine([]rune(line), 1)
	assertMetadataTokenColor(t, styles, line, "*", palette.CommentMarker)
	assertMetadataTokenColor(t, styles, line, "@name", palette.DirectiveColors["name"])
	assertMetadataTokenColor(t, styles, line, "Blocked", palette.Value)
	if !styles[strings.Index(line, "@name")].GetBold() {
		t.Fatal("expected block-comment directive to remain bold")
	}
}

func TestMetadataRuneStylerKeepsDirectiveArgumentsUndimmed(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	line := "# @auth request bearer request-token-{{$uuid}}"
	styles := styleLine(styler, line)

	assertMetadataTokenColor(t, styles, line, "#", palette.CommentMarker)
	assertMetadataTokenColor(t, styles, line, "@auth", palette.DirectiveColors["auth"])
	assertMetadataTokenColor(t, styles, line, "request", palette.Value)
	assertMetadataTokenNotColor(t, styles, line, "bearer request-token-{{$uuid}}", palette.CommentMarker)
}

func TestMetadataRuneStylerColoursEveryLineOfAnArgument(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)
	lines := []string{
		"# @assert (",
		"#   response.statusCode == 200",
		`# ) => "echo endpoint did not return the query arguments"`,
		"# ordinary prose",
	}
	styler.SetSource(strings.Join(lines, "\n"))

	for no, line := range lines[:3] {
		styles := styler.StylesForLine([]rune(line), no)
		if styles == nil {
			t.Fatalf("line %d has no styles", no+1)
		}
		assertMetadataTokenColor(t, styles, line, "#", palette.CommentMarker)
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
		if no == 0 {
			text = "("
		}
		assertMetadataTokenColor(t, styles, line, text, palette.Value)
	}

	prose := lines[3]
	styles := styler.StylesForLine([]rune(prose), 3)
	assertMetadataTokenColor(t, styles, prose, "ordinary prose", palette.CommentMarker)
}

func TestMetadataRuneStylerColoursMultilineOptionValues(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata

	t.Run("bracketed value and following option", func(t *testing.T) {
		lines := []string{
			"# @match json-rules={",
			`#   "score": {"lt": 40}`,
			`# } headers={"X-Env":"test"}`,
		}
		styler := newMetadataRuneStyler(palette)
		styler.SetSource(strings.Join(lines, "\n"))

		styles := styler.StylesForLine([]rune(lines[0]), 0)
		assertMetadataTokenColor(t, styles, lines[0], "json-rules", palette.SettingKey)
		assertMetadataTokenColor(t, styles, lines[0], "{", palette.SettingValue)

		styles = styler.StylesForLine([]rune(lines[1]), 1)
		assertMetadataTokenColor(t, styles, lines[1], `"score": {"lt": 40}`, palette.SettingValue)

		styles = styler.StylesForLine([]rune(lines[2]), 2)
		assertMetadataTokenColor(t, styles, lines[2], "}", palette.SettingValue)
		assertMetadataTokenColor(t, styles, lines[2], "headers", palette.SettingKey)
		assertMetadataTokenColor(t, styles, lines[2], `{"X-Env":"test"}`, palette.SettingValue)
	})

	t.Run("quoted value", func(t *testing.T) {
		lines := []string{
			`# @match regex="first`,
			`# second" query={"page":"2"}`,
		}
		styler := newMetadataRuneStyler(palette)
		styler.SetSource(strings.Join(lines, "\n"))

		styles := styler.StylesForLine([]rune(lines[1]), 1)
		assertMetadataTokenColor(t, styles, lines[1], `second"`, palette.SettingValue)
		assertMetadataTokenColor(t, styles, lines[1], "query", palette.SettingKey)
		assertMetadataTokenColor(t, styles, lines[1], `{"page":"2"}`, palette.SettingValue)
	})

	t.Run("bare quoted field", func(t *testing.T) {
		lines := []string{
			`# @match "first`,
			`# second" query={"page":"2"}`,
		}
		styler := newMetadataRuneStyler(palette)
		styler.SetSource(strings.Join(lines, "\n"))

		styles := styler.StylesForLine([]rune(lines[1]), 1)
		assertMetadataTokenColor(t, styles, lines[1], `second"`, palette.Value)
		assertMetadataTokenColor(t, styles, lines[1], "query", palette.SettingKey)
		assertMetadataTokenColor(t, styles, lines[1], `{"page":"2"}`, palette.SettingValue)
	})

	t.Run("escaped line ending", func(t *testing.T) {
		lines := []string{
			`# @match regex="first\`,
			`# " query={"page":"2"}`,
		}
		styler := newMetadataRuneStyler(palette)
		styler.SetSource(strings.Join(lines, "\n"))

		styles := styler.StylesForLine([]rune(lines[1]), 1)
		assertMetadataTokenColor(t, styles, lines[1], `"`, palette.SettingValue)
		assertMetadataTokenColor(t, styles, lines[1], "query", palette.SettingKey)
		assertMetadataTokenColor(t, styles, lines[1], `{"page":"2"}`, palette.SettingValue)
	})

	t.Run("expression continuation", func(t *testing.T) {
		lines := []string{
			"# @retry-backoff exponential(",
			"#   100ms,",
			"#   2s",
			"# ) jitter=10%",
		}
		styler := newMetadataRuneStyler(palette)
		styler.SetSource(strings.Join(lines, "\n"))

		styles := styler.StylesForLine([]rune(lines[1]), 1)
		assertMetadataTokenColor(t, styles, lines[1], "100ms", palette.Value)
		assertMetadataTokenNotColor(t, styles, lines[1], "100ms", palette.SettingValue)
	})
}

func TestDirectiveMarkMatchesCompletion(t *testing.T) {
	lines := completionLines{"# @", "# @:", "# @:x", "# @::", "# ordinary prose", "#", "> {%", "# @", "> %}"}

	var syntax parser.SourceSyntax
	syntax.Classify(strings.Join(lines, "\n"))

	for no, line := range lines {
		ctx, ok := intellisense.Analyze(lines, no, len([]rune(line)))
		opens := ok && ctx.Kind == intellisense.KindDirective
		coloured := syntax.Line(no).Kind == parser.SourceLineDirective
		if opens != coloured {
			t.Fatalf("%q: completion opens = %v, editor colours a directive = %v", line, opens, coloured)
		}
	}
}

func TestMetadataRuneStylerColoursADirectiveMarkBeingTyped(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	line := "# @"
	styles := styleLine(styler, line)
	if styles == nil {
		t.Fatal("a directive being typed has no styles")
	}
	assertMetadataTokenColor(t, styles, line, "#", palette.CommentMarker)
	assertMetadataTokenColor(t, styles, line, "@", palette.DirectiveDefault)
}

func TestMetadataRuneStylerSourceChangeInvalidatesContext(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)
	line := []rune("same text")

	styler.SetSource("/*\nsame text\n*/")
	if styles := styler.StylesForLine(line, 1); styles == nil {
		t.Fatal("expected text inside block comment to be styled")
	}

	styler.SetSource("GET https://example.test\nsame text\nbody")
	if styles := styler.StylesForLine(line, 1); styles != nil {
		t.Fatalf("unchanged text kept stale block-comment style: %+v", styles)
	}
}

// The colon in "@name: value" is a separator, so it must not be styled as part
// of the value. Parse accepts both spellings and the editor has to agree.
func TestMetadataRuneStylerColonSeparator(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	if palette.Value == palette.DirectiveDefault {
		t.Fatal("value and directive colors must differ for this test to mean anything")
	}

	tests := []struct {
		name string
		line string
		want []int
	}{
		{name: "space", line: "# @name getUser", want: []int{8, 9, 10, 11, 12, 13, 14}},
		{name: "colon", line: "# @name:getUser", want: []int{8, 9, 10, 11, 12, 13, 14}},
		{name: "colon and space", line: "# @name: getUser", want: []int{9, 10, 11, 12, 13, 14, 15}},
		{name: "rest mode colon", line: "# @desc:some text", want: []int{8, 9, 10, 11, 12, 13, 14, 15, 16}},
		// A non-breaking space is a separator too, so the value starts past it.
		{name: "unicode space", line: "# @name\u00a0getUser", want: []int{8, 9, 10, 11, 12, 13, 14}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			styler := newMetadataRuneStyler(palette)
			styles := styleLine(styler, tt.line)
			if styles == nil {
				t.Fatalf("expected styles for %q", tt.line)
			}
			var got []int
			for i := range styles {
				if styles[i].GetForeground() == palette.Value {
					got = append(got, i)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("StylesForLine(%q) value indices = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

func TestMetadataRuneStylerSettingDirective(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	line := "# @setting timeout 5s"
	styles := styleLine(styler, line)
	if styles == nil {
		t.Fatalf("expected styles for metadata line")
	}
	if got, want := styles[2].Render(
		"@",
	), lipgloss.NewStyle().
		Foreground(palette.DirectiveColors["setting"]).
		Bold(true).
		Render("@"); got != want {
		t.Fatalf("directive style mismatch:\nwant %q\n got %q", want, got)
	}
	if got, want := styles[11].Render(
		"t",
	), lipgloss.NewStyle().
		Foreground(palette.SettingKey).
		Bold(true).
		Render("t"); got != want {
		t.Fatalf("setting key style mismatch:\nwant %q\n got %q", want, got)
	}
	if got, want := styles[19].Render(
		"5",
	), lipgloss.NewStyle().
		Foreground(palette.SettingValue).
		Render("5"); got != want {
		t.Fatalf("setting value style mismatch:\nwant %q\n got %q", want, got)
	}
}

func TestMetadataRuneStylerSettingEqualsDirective(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	tests := []struct {
		name  string
		line  string
		value string
	}{
		{name: "value", line: "# @setting timeout=5s", value: "5s"},
		{name: "empty value", line: "# @setting timeout="},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			styles := styleLine(styler, tt.line)
			assertMetadataTokenColor(t, styles, tt.line, "timeout", palette.SettingKey)
			assertMetadataTokenNotColor(t, styles, tt.line, "=", palette.SettingKey)
			if tt.value != "" {
				assertMetadataTokenColor(t, styles, tt.line, tt.value, palette.SettingValue)
			}
		})
	}
}

func TestMetadataRuneStylerBodyDirective(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	tests := []struct {
		name  string
		line  string
		hasEq bool
	}{
		{name: "space form", line: "# @body trailing-newline false"},
		{name: "equals form", line: "# @body trailing-newline=false", hasEq: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			styles := styleLine(styler, tt.line)
			assertMetadataTokenColor(t, styles, tt.line, "trailing-newline", palette.SettingKey)
			assertMetadataTokenColor(t, styles, tt.line, "false", palette.SettingValue)
			if tt.hasEq {
				assertMetadataTokenNotColor(t, styles, tt.line, "=", palette.SettingKey)
			}
		})
	}
}

func TestMetadataRuneStylerOptionDirectives(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	tests := []struct {
		name        string
		line        string
		keys        []string
		values      []string
		positionals []string
	}{
		{
			name:   "settings",
			line:   "# @settings timeout=5s insecure=false",
			keys:   []string{"timeout", "insecure"},
			values: []string{"5s", "false"},
		},
		{
			name:   "body",
			line:   "# @body expand=true includes=escaped",
			keys:   []string{"expand", "includes"},
			values: []string{"true", "escaped"},
		},
		{
			name:        "setting with a space before equals",
			line:        "# @setting timeout =5s",
			positionals: []string{"timeout", "=5s"},
		},
		{
			name:        "setting with a space before less-or-equal",
			line:        "# @setting timeout <=5s",
			positionals: []string{"timeout", "<=5s"},
		},
		{
			name:        "ssh",
			line:        `# @ssh "file edge" host=jump timeout="5 s" persist`,
			keys:        []string{"host", "timeout"},
			values:      []string{"jump", `"5 s"`},
			positionals: []string{`"file edge"`, "persist"},
		},
		{
			name:   "json value",
			line:   `# @mock json={"name":"hello resterm"} status=200`,
			keys:   []string{"json", "status"},
			values: []string{`{"name":"hello resterm"}`, "200"},
		},
		{
			name:   "escaped space",
			line:   `# @ssh host=hello\ resterm timeout=5s`,
			keys:   []string{"host", "timeout"},
			values: []string{`hello\ resterm`, "5s"},
		},
		{
			name:        "comparison is positional",
			line:        "# @else last.statusCode==200 run=next",
			keys:        []string{"run"},
			values:      []string{"next"},
			positionals: []string{"last.statusCode==200"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			styles := styleLine(styler, tt.line)
			for _, key := range tt.keys {
				assertMetadataTokenColor(t, styles, tt.line, key, palette.SettingKey)
			}
			for _, value := range tt.values {
				assertMetadataTokenColor(t, styles, tt.line, value, palette.SettingValue)
			}
			for _, positional := range tt.positionals {
				assertMetadataTokenColor(t, styles, tt.line, positional, palette.Value)
			}
		})
	}
}

func TestMetadataRuneStylerSettingKeyIsNotBold(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)

	line := "# @mock method=POST path=/accounts name=flagged"
	styles := styleLine(styler, line)
	for _, key := range []string{"method", "path", "name"} {
		start, end := metadataTokenRange(t, styles, line, key)
		for i := start; i < end; i++ {
			if styles[i].GetBold() {
				t.Fatalf("StylesForLine(%q) key %q rune %d is bold", line, key, i-start)
			}
		}
	}
}

func TestMetadataRuneStylerTimeoutUsesGenericValue(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	if palette.Value == palette.SettingValue {
		t.Fatal("generic and setting value colors must differ for this test to mean anything")
	}

	line := "# @timeout 5s"
	styles := styleLine(newMetadataRuneStyler(palette), line)
	assertMetadataTokenColor(t, styles, line, "5s", palette.Value)
}

func TestMetadataRuneStylerRequestLines(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)
	color := palette.RequestLine
	if color == "" {
		t.Fatal("expected request line color in palette")
	}
	expected := lipgloss.NewStyle().Foreground(color).Bold(true).Render("P")

	styles := styleLine(styler, "POST https://api.example.com")
	if styles == nil {
		t.Fatalf("expected styles for HTTP request line")
	}
	if got := styles[0].Render("P"); got != expected {
		t.Fatalf("HTTP request style mismatch:\nwant %q\n got %q", expected, got)
	}

	styles = styleLine(styler, "GRPC localhost:50051")
	if styles == nil {
		t.Fatalf("expected styles for gRPC request line")
	}
	if got := styles[0].Render(
		"G",
	); got != lipgloss.NewStyle().
		Foreground(color).
		Bold(true).
		Render("G") {
		t.Fatalf("gRPC request style mismatch:\nwant %q\n got %q", expected, got)
	}

	styles = styleLine(styler, "WS wss://stream.example.com")
	if styles == nil {
		t.Fatalf("expected styles for WebSocket request line")
	}
	wsWant := lipgloss.NewStyle().Foreground(color).Bold(true).Render("W")
	if got := styles[0].Render("W"); got != wsWant {
		t.Fatalf("WebSocket request style mismatch:\nwant %q\n got %q", wsWant, got)
	}
}

// The returned range is in runes, matching how StylesForLine indexes the line.
func metadataTokenRange(t *testing.T, styles []lipgloss.Style, line, token string) (int, int) {
	t.Helper()
	before, _, ok := strings.Cut(line, token)
	if !ok {
		t.Fatalf("token %q is not in %q", token, line)
	}
	start := len([]rune(before))
	end := start + len([]rune(token))
	if len(styles) < end {
		t.Fatalf("StylesForLine(%q) returned %d styles, need %d", line, len(styles), end)
	}
	return start, end
}

func assertMetadataTokenColor(t *testing.T, styles []lipgloss.Style, line, token string, want lipgloss.Color) {
	t.Helper()
	start, end := metadataTokenRange(t, styles, line, token)
	for i := start; i < end; i++ {
		if got := styles[i].GetForeground(); got != want {
			t.Fatalf("StylesForLine(%q) token %q rune %d color = %q, want %q", line, token, i-start, got, want)
		}
	}
}

func assertMetadataTokenNotColor(t *testing.T, styles []lipgloss.Style, line, token string, unwanted lipgloss.Color) {
	t.Helper()
	start, end := metadataTokenRange(t, styles, line, token)
	for i := start; i < end; i++ {
		if got := styles[i].GetForeground(); got == unwanted {
			t.Fatalf(
				"StylesForLine(%q) token %q rune %d color = %q, do not want %q",
				line,
				token,
				i-start,
				got,
				unwanted,
			)
		}
	}
}

func TestMetadataRuneStylerFollowsParser(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	for _, tt := range []struct {
		src  string // highlight the last line
		want bool
	}{
		{"GET https://a.test", true},
		{"get https://a.test", true},
		{"ws://a.test/s", true},
		{"GRPC a.test:1", true},
		{"GET", true},
		{"Delete account", true},
		{"ET https://a.test", true},
		{"GET https://a.test\nPOST https://b.test", true},

		{"Delete", false},
		{"note", false},
		{"https://a.test", false},
		{"curl a.test", false},
		{"GET https://a.test\nTrace : 1", false},
		{"GET https://a.test\nPOSTcode:12345", false},
		{"GET https://a.test\n\nGET https://b.test", false},
		{"curl a.test -d '\nDelete account", false},
		{"> {%\nGET https://a.test", false},
	} {
		s := newMetadataRuneStyler(palette)
		s.SetSource(tt.src)
		no := strings.Count(tt.src, "\n")
		line := []rune(tt.src[strings.LastIndexByte(tt.src, '\n')+1:])
		styles := s.StylesForLine(line, no)
		if got := len(styles) > 0 && styles[0].GetForeground() == s.requestLineStyle.GetForeground(); got != tt.want {
			t.Errorf("%q: the last line has the color of a request line: %v, want %v", tt.src, got, tt.want)
		}
	}
}

func TestMetadataRuneStylerRequestSeparator(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := newMetadataRuneStyler(palette)
	color := palette.RequestSeparator
	if color == "" {
		t.Fatal("expected request separator color in palette")
	}

	styles := styleLine(styler, "### graphql list items")
	if styles == nil {
		t.Fatalf("expected styles for request separator")
	}
	if got, want := styles[0].Render(
		"#",
	), lipgloss.NewStyle().
		Foreground(color).
		Bold(true).
		Render("#"); got != want {
		t.Fatalf("request separator style mismatch:\nwant %q\n got %q", want, got)
	}
	if got, want := styles[5].Render(
		"g",
	), lipgloss.NewStyle().
		Foreground(color).
		Bold(true).
		Render("g"); got != want {
		t.Fatalf("request separator text not styled uniformly:\nwant %q\n got %q", want, got)
	}

	styles = styleLine(styler, "###")
	if styles == nil {
		t.Fatalf("expected styles for compact request separator")
	}
	if got, want := styles[0].Render(
		"#",
	), lipgloss.NewStyle().
		Foreground(color).
		Bold(true).
		Render("#"); got != want {
		t.Fatalf(
			"request separator without space not styled correctly:\nwant %q\n got %q",
			want,
			got,
		)
	}
}

func styleLine(styler *metadataRuneStyler, line string) []lipgloss.Style {
	styler.SetSource(line)
	return styler.StylesForLine([]rune(line), 0)
}

func TestSelectEditorRuneStylerByPath(t *testing.T) {
	th := theme.DefaultTheme()
	palette := th.EditorMetadata

	for _, path := range []string{"", "requests.http", "requests.REST"} {
		if _, ok := selectEditorRuneStyler(path, palette).(*metadataRuneStyler); !ok {
			t.Errorf("selectEditorRuneStyler(%q) is not *metadataRuneStyler", path)
		}
	}
	if _, ok := selectEditorRuneStyler("helpers.rts", palette).(*rtsRuneStyler); !ok {
		t.Error("selectEditorRuneStyler(helpers.rts) is not *rtsRuneStyler")
	}
	for _, path := range []string{"README.md", "notes.txt", "body.json", "resterm.env.json"} {
		if got := selectEditorRuneStyler(path, palette); got != nil {
			t.Errorf("selectEditorRuneStyler(%q) = %T, want nil", path, got)
		}
		diagStyler := newEditorDiagnosticStyler(nil, th)
		diagStyler.SetSource("GET https://example.test\n")
		if styles := diagStyler.StylesForLine([]rune("GET https://example.test"), 0); styles != nil {
			t.Errorf("diagnostic styler with nil base styled %q: %v", path, styles)
		}
	}
}
