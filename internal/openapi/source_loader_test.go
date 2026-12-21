package openapi_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
)

const loaderTestSpec = "openapi: 3.0.3\ninfo: {title: T, version: '1'}\npaths: {}\n"

type originLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *originLog) add(entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, entry)
}

func (l *originLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := strings.Join(l.seen, " | ")
	l.seen = nil
	return out
}

func originServer(t *testing.T, log *originLog, name string, redirect *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(name + " " + r.URL.Path + " X-Api-Key=" + r.Header.Get("X-Api-Key"))
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, *redirect, http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(loaderTestSpec))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSourceLoaderKeepsHeadersPerOrigin(t *testing.T) {
	t.Parallel()

	var log originLog
	var bURL string
	a := originServer(t, &log, "A", &bURL)
	b := originServer(t, &log, "B", nil)
	bURL = b.URL + "/landing.yaml"
	key := func(v string) http.Header { return http.Header{"X-Api-Key": {v}} }

	for _, tc := range []struct {
		name   string
		init   string
		flags  http.Header
		steps  []string
		typed  map[int]http.Header
		expect []string
	}{
		{
			name:  "typed header stays on its origin and returns with it",
			steps: []string{a.URL + "/spec.yaml", b.URL + "/public.yaml", a.URL + "/v2/spec.yaml"},
			typed: map[int]http.Header{0: key("a-key")},
			expect: []string{
				"A /spec.yaml X-Api-Key=a-key",
				"B /public.yaml X-Api-Key=",
				"A /v2/spec.yaml X-Api-Key=a-key",
			},
		},
		{
			name:  "flag header binds to the initial origin",
			init:  a.URL + "/spec.yaml",
			flags: key("flag-key"),
			steps: []string{a.URL + "/spec.yaml", b.URL + "/public.yaml", a.URL + "/other.yaml"},
			expect: []string{
				"A /spec.yaml X-Api-Key=flag-key",
				"B /public.yaml X-Api-Key=",
				"A /other.yaml X-Api-Key=flag-key",
			},
		},
		{
			name:  "typed header replaces the set for its origin only",
			init:  a.URL + "/spec.yaml",
			flags: key("flag-key"),
			steps: []string{b.URL + "/spec.yaml", a.URL + "/spec.yaml", b.URL + "/again.yaml", a.URL + "/spec.yaml"},
			typed: map[int]http.Header{0: key("b-key")},
			expect: []string{
				"B /spec.yaml X-Api-Key=b-key",
				"A /spec.yaml X-Api-Key=flag-key",
				"B /again.yaml X-Api-Key=b-key",
				"A /spec.yaml X-Api-Key=flag-key",
			},
		},
		{
			name:   "redirect to another origin drops the header",
			steps:  []string{a.URL + "/redirect"},
			typed:  map[int]http.Header{0: key("a-key")},
			expect: []string{"A /redirect X-Api-Key=a-key | B /landing.yaml X-Api-Key="},
		},
		{
			name:   "local source sends nothing and keeps nothing",
			steps:  []string{filepath.Join(t.TempDir(), "missing.yaml"), b.URL + "/spec.yaml"},
			typed:  map[int]http.Header{0: key("local-key")},
			expect: []string{"", "B /spec.yaml X-Api-Key="},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loader := openapi.NewSourceLoader(parser.Loader{}, tc.init, tc.flags)
			var got []string
			for i, src := range tc.steps {
				_, _ = loader.Load(t.Context(), src, parser.Options{Headers: tc.typed[i]})
				got = append(got, log.take())
			}
			if strings.Join(got, "\n") != strings.Join(tc.expect, "\n") {
				t.Fatalf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.expect, "\n"))
			}
		})
	}
}

func TestSourceLoaderConcurrentLoads(t *testing.T) {
	t.Parallel()

	var log originLog
	a := originServer(t, &log, "A", nil)
	b := originServer(t, &log, "B", nil)
	loader := openapi.NewSourceLoader(parser.Loader{}, "", nil)
	var wg sync.WaitGroup
	for i := range 8 {
		src := a.URL + "/spec.yaml"
		if i%2 == 1 {
			src = b.URL + "/spec.yaml"
		}
		wg.Go(func() {
			_, _ = loader.Load(t.Context(), src, parser.Options{Headers: http.Header{"X-Api-Key": {src}}})
		})
	}
	wg.Wait()
	for _, entry := range strings.Split(log.take(), " | ") {
		name, rest, _ := strings.Cut(entry, " ")
		want := a.URL
		if name == "B" {
			want = b.URL
		}
		if !strings.HasSuffix(rest, "X-Api-Key="+want+"/spec.yaml") {
			t.Errorf("%s got another origin's header: %s", name, rest)
		}
	}
}

func TestSourceLoaderDiscoversDirectories(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.yaml"), []byte(loaderTestSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := openapi.NewSourceLoader(parser.Loader{}, "", nil).Load(t.Context(), dir, parser.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != openapi.SourceKindDirectory || len(res.Discovered) != 1 || res.Source != dir {
		t.Fatalf("unexpected directory result: %#v", res)
	}
	if res.Discovered[0].Title != "T" {
		t.Fatalf("discovered title = %q, want T", res.Discovered[0].Title)
	}
}
