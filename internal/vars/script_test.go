package vars

import (
	"slices"
	"testing"
)

func TestScriptScopeRereadsVariablesAfterAWrite(t *testing.T) {
	var w Writes
	var seen []Writes
	sc := NewScriptScope(ScriptInput{
		Variables: map[string]string{"url": "first"},
		Reread: func(w Writes) map[string]string {
			seen = append(seen, w)
			return map[string]string{"url": "again"}
		},
	}, &w)

	if got, _ := sc.Var("URL"); got != "first" || len(seen) != 0 {
		t.Fatalf("before a write: %q after %d rereads, want the first value and none", got, len(seen))
	}
	for i, write := range []func(){
		func() { sc.SetVar("a", "1") },
		func() { sc.SetGlobal("g", "1", false) },
		func() { sc.DelGlobal("g") },
	} {
		write()
		for range 2 {
			if got, _ := sc.Var("url"); got != "again" {
				t.Fatalf("after write %d: url = %q, want the value read again", i, got)
			}
		}
		if len(seen) != i+1 {
			t.Fatalf("after write %d: %d rereads, want one for each write", i, len(seen))
		}
	}
	if g, _ := seen[2].Globals.Get("g"); !g.Delete || !seen[2].Variables.Has("a") {
		t.Fatalf("last reread saw %+v, want every write", seen[2])
	}
}

func TestScriptScopeReadsItsOwnWritesDirectly(t *testing.T) {
	var w Writes
	sc := NewScriptScope(ScriptInput{
		Variables: map[string]string{"a": "seed"},
		Reread: func(Writes) map[string]string {
			t.Error("reading the script's own write read every variable again")
			return nil
		},
	}, &w)
	for _, val := range []string{"1", "2"} {
		sc.SetVar("A", val)
		if got, ok := sc.Var("a"); !ok || got != val {
			t.Fatalf("a = %q, %v, want %q", got, ok, val)
		}
	}
}

func TestScriptScopeWithoutReread(t *testing.T) {
	var w Writes
	sc := NewScriptScope(ScriptInput{Variables: map[string]string{"token": "seed"}}, &w)
	sc.SetVar("Token", "set")
	sc.SetGlobal("token", "global", false)
	if got, _ := sc.Var("token"); got != "set" {
		t.Fatalf("token = %q, want the script's own value", got)
	}
}

func TestScriptScopeIgnoresBlankNames(t *testing.T) {
	var w Writes
	var sec Secrets
	sc := NewScriptScope(ScriptInput{Secrets: &sec}, &w)
	sc.SetVar("  ", "ghost")
	sc.SetGlobal("", "ghost", true)
	sc.DelGlobal(" ")
	if w.Variables.Len() != 0 || w.Globals.Len() != 0 || len(sec.Values()) != 0 {
		t.Fatalf("writes = %+v, secrets = %q, want none", w, sec.Values())
	}
	if _, ok := sc.Var(""); ok {
		t.Fatal("a blank name reads as set")
	}
}

func TestScriptScopeRecordsSecrets(t *testing.T) {
	var w Writes
	var sec Secrets
	sc := NewScriptScope(ScriptInput{Secrets: &sec}, &w)
	sc.SetGlobal("token", "hidden", true)
	sc.SetGlobal("token", "public", false)
	sc.DelGlobal("token")
	if got := sec.Values(); !slices.Equal(got, []string{"hidden"}) {
		t.Fatalf("secrets = %q, want the value that was secret", got)
	}
}
