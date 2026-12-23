package bodyref

import "testing"

func TestParseBodyFileReference(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{in: "< ./payload.xml", want: "./payload.xml", ok: true},
		{in: "  < ./payload.xml", want: "./payload.xml", ok: true},
		{in: "<\t./payload.xml", want: "./payload.xml", ok: true},
		{in: "<\u00a0./payload.xml", want: "./payload.xml", ok: true},
		{in: "< ./payload>v1.xml", want: "./payload>v1.xml", ok: true},
		{in: "<?xml version=\"1.0\"?>", ok: false},
		{in: "<soap:Envelope xmlns:soap=\"http://schemas.xmlsoap.org/soap/envelope/\">", ok: false},
		{in: "<get_the_infos_ssm/>", ok: false},
		{in: "</soap:Body>", ok: false},
		{in: "<Invoice>", ok: false},
		{in: "<payload.xml", ok: false},
		{in: "<./payload.xml", ok: false},
		{in: "<", ok: false},
		{in: "< ", ok: false},
		{in: "@query < ./query.graphql", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := Parse(tt.in, false)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("Parse(%q)=(%q,%v), want (%q,%v)", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestParseForceInlineRejectsBodyReferences(t *testing.T) {
	if got, ok := Parse("< ./payload.xml", true); ok || got != "" {
		t.Fatalf("expected forced inline body text, got (%q,%v)", got, ok)
	}
}

func TestIncludeLine(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{in: "@payload.json", want: "payload.json", ok: true},
		{in: "  @ payload.json  ", want: "payload.json", ok: true},
		{in: "@my file.json", want: "my file.json", ok: true},
		{in: "@{template}"},
		{in: "@"},
		{in: "@   "},
		{in: "plain text"},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := IncludeLine(tt.in)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("IncludeLine(%q)=(%q,%v), want (%q,%v)", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestEscapeUnescapeIncludeLineBijection(t *testing.T) {
	tests := []struct {
		in      string
		escaped string
		changed bool
	}{
		{in: "@/etc/hosts", escaped: `\@/etc/hosts`, changed: true},
		{in: "  @/etc/hosts", escaped: `  \@/etc/hosts`, changed: true},
		{in: `\@/etc/hosts`, escaped: `\\@/etc/hosts`, changed: true},
		{in: `  \\@ foo.txt`, escaped: `  \\\@ foo.txt`, changed: true},
		{in: "@{var}", escaped: "@{var}", changed: false},
		{in: "plain text", escaped: "plain text", changed: false},
		{in: `\plain`, escaped: `\plain`, changed: false},
		{in: `\ @foo`, escaped: `\ @foo`, changed: false},
		{in: "@", escaped: "@", changed: false},
	}

	for _, tt := range tests {
		got, changed := EscapeIncludeLine(tt.in)
		if got != tt.escaped || changed != tt.changed {
			t.Errorf("EscapeIncludeLine(%q) = (%q, %v), want (%q, %v)", tt.in, got, changed, tt.escaped, tt.changed)
		}
		if _, isInc := IncludeLine(got); isInc {
			t.Errorf("EscapeIncludeLine(%q) = %q still parses as IncludeLine", tt.in, got)
		}
		back, unescaped := UnescapeIncludeLine(got)
		if back != tt.in || unescaped != tt.changed {
			t.Errorf("UnescapeIncludeLine(%q) = (%q, %v), want (%q, %v)", got, back, unescaped, tt.in, tt.changed)
		}
	}
}
