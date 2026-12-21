package runtime

import (
	"runtime"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestConstantsPinPerDocument(t *testing.T) {
	t.Parallel()

	cs := NewConstants()
	open := &restfile.Document{Path: "api.http"}
	replay := &restfile.Document{Path: "api.http"}
	key := ConstKey{Name: "tag", Text: "{{$randomString(8)}}"}

	if _, ok := cs.Helpers(open); ok {
		t.Fatal("a new document is already pinned")
	}
	if got := cs.PinHelpers(open, map[ConstKey]string{key: "first"}); got[key] != "first" {
		t.Fatalf("first pin kept %q, want first", got[key])
	}
	if got := cs.PinHelpers(open, map[ConstKey]string{key: "second"}); got[key] != "first" {
		t.Fatalf("second pin kept %q, want first", got[key])
	}
	cs.PinHelpers(replay, map[ConstKey]string{key: "replayed"})
	if got, ok := cs.Helpers(open); !ok || got[key] != "first" {
		t.Fatalf("open document after a reparse of its path = (%q, %v), want (first, true)", got[key], ok)
	}
	if got, ok := cs.Helpers(replay); !ok || got[key] != "replayed" {
		t.Fatalf("reparsed document = (%q, %v), want (replayed, true)", got[key], ok)
	}
	plain := &restfile.Document{}
	cs.PinHelpers(plain, nil)
	if _, ok := cs.Helpers(plain); !ok {
		t.Fatal("a document without helpers is pinned again on every request")
	}
	runtime.KeepAlive(open)
	runtime.KeepAlive(replay)
	runtime.KeepAlive(plain)
}

func TestConstantsZeroValueAndNilSafety(t *testing.T) {
	t.Parallel()

	key := ConstKey{Name: "tag", Text: "{{$randomString(8)}}"}
	vals := map[ConstKey]string{key: "abc"}

	var nilStore *Constants
	doc := &restfile.Document{Path: "api.http"}
	if got, ok := nilStore.Helpers(doc); ok || got != nil {
		t.Fatalf("nilStore.Helpers = (%v, %v), want (nil, false)", got, ok)
	}
	if got := nilStore.PinHelpers(doc, vals); got[key] != "abc" {
		t.Fatalf("nilStore.PinHelpers = %v, want %v", got, vals)
	}

	var zero Constants
	if got, ok := zero.Helpers(nil); ok || got != nil {
		t.Fatalf("zero.Helpers(nil) = (%v, %v), want (nil, false)", got, ok)
	}
	if got := zero.PinHelpers(nil, vals); got[key] != "abc" {
		t.Fatalf("zero.PinHelpers(nil) = %v, want %v", got, vals)
	}
	if got, ok := zero.Helpers(doc); ok || got != nil {
		t.Fatalf("zero.Helpers(doc) before pin = (%v, %v), want (nil, false)", got, ok)
	}
	if got := zero.PinHelpers(doc, vals); got[key] != "abc" {
		t.Fatalf("zero.PinHelpers(doc) = %v, want %v", got, vals)
	}
	if got, ok := zero.Helpers(doc); !ok || got[key] != "abc" {
		t.Fatalf("zero.Helpers(doc) after pin = (%v, %v), want (%v, true)", got, ok, vals)
	}
	runtime.KeepAlive(doc)
}

func TestConstantsForgetCollectedDocuments(t *testing.T) {
	t.Parallel()

	cs := NewConstants()
	cs.PinHelpers(&restfile.Document{Path: "gone.http"}, map[ConstKey]string{{Name: "a", Text: "b"}: "c"})

	deadline := time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		cs.mu.Lock()
		n := len(cs.docs)
		cs.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d entries kept for documents nothing references", n)
		}
		time.Sleep(time.Millisecond)
	}
}
