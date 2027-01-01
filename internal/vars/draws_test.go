package vars

import (
	"strings"
	"sync"
	"testing"
)

// In these tests, {{= x }} appends a UUID and timestamp to the value of x.
func drawing(d Draws, decls map[string]string) *Resolver {
	r := NewResolver(NewTemplateProvider("file", decls))
	r.SetDraws(d)
	r.SetExprEval(func(name string, _ ExprPos, look Lookup, draw *Draw) (string, error) {
		id, err := draw.UUID()
		if err != nil {
			return "", err
		}
		val, _, err := look(name)
		return val + "/" + id + "/" + draw.Now().String(), err
	})
	return r
}

func read(t *testing.T, r *Resolver, name string) string {
	t.Helper()
	got, ok, err := r.Resolve(name)
	if err != nil || !ok {
		t.Fatalf("Resolve(%q) = %v, %v", name, ok, err)
	}
	return got
}

func TestDrawsAreSharedByTheReadersOfADeclaration(t *testing.T) {
	d := NewDraws()
	for _, decl := range []string{"{{$uuid}}", "{{= a }}", "{{= a }}-{{= a }}-{{$uuid}}", "x{{$randomString(20)}}"} {
		decls := map[string]string{"a": "1", "id" + decl: decl, "other" + decl: decl}
		first := read(t, drawing(d, decls), "id"+decl)
		if got := read(t, drawing(d, decls), "id"+decl); got != first {
			t.Errorf("%s: a second resolver reads %q, want %q", decl, got, first)
		}
		if got := read(t, drawing(d, decls), "other"+decl); got == first {
			t.Errorf("%s: another declaration has the same value %q", decl, got)
		}
		if got := read(t, drawing(NewDraws(), decls), "id"+decl); got == first {
			t.Errorf("%s: other draws give the same value %q", decl, got)
		}
		if got := read(t, drawing(Draws{}, decls), "id"+decl); got == first {
			t.Errorf("%s: the zero Draws remembers %q", decl, got)
		}
	}
	r := drawing(d, nil)
	a, _ := r.ExpandTemplates("{{$uuid}}")
	if b, _ := r.ExpandTemplates("{{$uuid}}"); a == b {
		t.Errorf("a helper in the input gave %q twice", a)
	}
}

func TestDrawsDifferWithinADeclaration(t *testing.T) {
	r := drawing(NewDraws(), map[string]string{"helpers": "{{$uuid}} {{$uuid}}", "calls": "{{= twice }}"})
	r.SetExprEval(func(_ string, _ ExprPos, _ Lookup, draw *Draw) (string, error) {
		a, _ := draw.UUID()
		b, err := draw.UUID()
		return a + " " + b, err
	})
	for _, name := range []string{"helpers", "calls"} {
		if a, b, _ := strings.Cut(read(t, r, name), " "); a == b || len(a) != 36 || len(b) != 36 {
			t.Errorf("%s: got %q and %q, want two IDs", name, a, b)
		}
	}
}

func TestDrawsFollowWhatTheDeclarationReads(t *testing.T) {
	d := NewDraws()
	before := read(t, drawing(d, map[string]string{"a": "1", "id": "{{= a }}"}), "id")
	after := read(t, drawing(d, map[string]string{"a": "2", "id": "{{= a }}"}), "id")
	if want := "2" + strings.TrimPrefix(before, "1"); after != want {
		t.Errorf("read %q after a = 2, want %q", after, want)
	}
}

func TestDrawsNextKeepsWhatWasReadBeforeTheLoop(t *testing.T) {
	decls := map[string]string{"list": "{{$uuid}}", "both": "{{$uuid}}", "item": "{{$uuid}}"}
	d := NewDraws()
	kept := read(t, drawing(d.Keep(), decls), "list")
	both := read(t, drawing(d, decls), "both")
	if got := read(t, drawing(d.Keep(), decls), "both"); got != both {
		t.Errorf("the list reads %q, want %q", got, both)
	}
	item := read(t, drawing(d, decls), "item")
	for range 2 {
		d = d.Next()
		if got := read(t, drawing(d, decls), "list"); got != kept {
			t.Errorf("the next item reads %q, want %q", got, kept)
		}
		if got := read(t, drawing(d, decls), "both"); got != both {
			t.Errorf("the next item reads %q, want %q", got, both)
		}
		if got := read(t, drawing(d, decls), "item"); got == item {
			t.Errorf("the next item reads the old value %q", got)
		} else {
			item = got
		}
	}
}

func TestDrawsGiveConcurrentReadersOneValue(t *testing.T) {
	d, decls := NewDraws(), map[string]string{"id": "{{$uuid}}{{$uuid}}"}
	got := make([]string, 16)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { got[i], _, _ = drawing(d, decls).Resolve("id") })
	}
	wg.Wait()
	for _, v := range got {
		if v != got[0] || v == "" {
			t.Fatalf("readers got %q", got)
		}
	}
}

func TestResolveScriptGeneratesOnlySharedHelpers(t *testing.T) {
	decls := map[string]string{"id": "{{$uuid}}-{{= a }}", "bad": "{{$randomInt(5, 1)}}"}
	d := NewDraws()
	got, _, err := drawing(d, decls).ResolveScript("id")
	id, expr, _ := strings.Cut(got, "-{{")
	if err != nil || len(id) != 36 || expr != "= a }}" {
		t.Errorf("a script reads %q, %v", got, err)
	}
	if sent := read(t, drawing(d, decls), "id"); !strings.HasPrefix(sent, id) {
		t.Errorf("the request sends %q, the script read %q", sent, id)
	}
	if got, _, err := drawing(d, decls).ResolveScript("bad"); err != nil || got != decls["bad"] {
		t.Errorf("a script reads the broken helper as %q, %v", got, err)
	}
	if got, _, err := drawing(Draws{}, decls).ResolveScript("id"); err != nil || got != decls["id"] {
		t.Errorf("without draws a script reads %q, %v", got, err)
	}
}
