package request

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/authcmd"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	"github.com/unkn0wn-root/resterm/internal/oauth"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestOAuthNeedsHeadlessSeed(t *testing.T) {
	cfg := oauth.Config{
		GrantType: "authorization_code",
		CacheKey:  "oauth-public",
	}
	oa := oauth.NewManager(nil)

	headless := &Engine{}
	if !headless.oauthNeedsHeadlessSeed(oa, "dev", cfg) {
		t.Fatalf("expected unseeded auth code flow to require headless seed")
	}

	interactive := &Engine{cfg: engine.Config{AllowInteractiveOAuth: true}}
	if interactive.oauthNeedsHeadlessSeed(oa, "dev", cfg) {
		t.Fatalf("expected interactive engine to allow auth code flow")
	}

	oa.Restore([]oauth.SnapshotEntry{{
		Key:    "3:dev12:oauth-public",
		Config: cfg,
		Token: oauth.Token{
			AccessToken:  "expired-token",
			RefreshToken: "refresh-1",
			Expiry:       time.Now().Add(-time.Hour),
		},
	}})
	if headless.oauthNeedsHeadlessSeed(oa, "dev", cfg) {
		t.Fatalf("expected cached refresh token to satisfy headless auth code flow")
	}
}

func TestEnsureCommandAuthSetsAuthorizationHeader(t *testing.T) {
	var calls int32
	var seen authcmd.Config

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, cfg authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		seen = cfg
		return []byte("token-basic"), nil
	})

	auth := &restfile.AuthSpec{Type: "command", Params: map[string]string{
		"argv":      `["gh","auth","token"]`,
		"cache_key": "github",
	}}
	req := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: auth}}

	res, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("ensureCommandAuth: %v", err)
	}
	if got := req.Headers.Get("Authorization"); got != "Bearer token-basic" {
		t.Fatalf("expected bearer header, got %q", got)
	}
	if res.Token != "token-basic" {
		t.Fatalf("expected token result, got %q", res.Token)
	}
	if seen.Dir != "/tmp" {
		t.Fatalf("expected command dir /tmp, got %q", seen.Dir)
	}
	if seen.Timeout != 5*time.Second {
		t.Fatalf("expected timeout 5s, got %s", seen.Timeout)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected one command auth execution, got %d", calls)
	}
}

func TestEnsureCommandAuthSkipsWhenHeaderPresent(t *testing.T) {
	called := int32(0)

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&called, 1)
		return []byte("token-basic"), nil
	})

	req := &restfile.Request{
		Headers: http.Header{"Authorization": {"Bearer manual"}},
		Metadata: restfile.RequestMetadata{
			Auth: &restfile.AuthSpec{Type: "command", Params: map[string]string{
				"argv": `["gh","auth","token"]`,
			}},
		},
	}

	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth with existing header: %v", err)
	}
	if atomic.LoadInt32(&called) != 0 {
		t.Fatalf("expected no command auth execution, got %d", called)
	}
	if req.Headers.Get("Authorization") != "Bearer manual" {
		t.Fatalf("expected header to remain unchanged")
	}
}

func TestEnsureCommandAuthCacheOnlyReuseInheritsSeededConfig(t *testing.T) {
	var calls int32

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return []byte("token-basic"), nil
	})

	seedAuth := &restfile.AuthSpec{Type: "command", Params: map[string]string{
		"argv":      `["gh","auth","token"]`,
		"cache_key": "github",
		"header":    "X-Registry-Token",
		"scheme":    "Token",
	}}
	cacheOnlyAuth := &restfile.AuthSpec{Type: "command", Params: map[string]string{
		"cache_key": "github",
	}}

	seedReq := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: seedAuth}}
	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		seedReq,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth seed: %v", err)
	}

	req := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: cacheOnlyAuth}}
	res, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	)
	if err != nil {
		t.Fatalf("ensureCommandAuth cache-only: %v", err)
	}
	if got := req.Headers.Get("X-Registry-Token"); got != "Token token-basic" {
		t.Fatalf("expected inherited seeded header, got %q", got)
	}
	if res.Header != "X-Registry-Token" || res.Value != "Token token-basic" {
		t.Fatalf("unexpected command auth result %#v", res)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected cache-only reuse to skip execution, got %d calls", calls)
	}
}

func TestEnsureCommandAuthCacheOnlyReuseIgnoresUnrelatedAuthorization(t *testing.T) {
	var calls int32

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return []byte("token-basic"), nil
	})

	doc := &restfile.Document{Path: "/tmp/example.http"}
	seedReq := &restfile.Request{Metadata: restfile.RequestMetadata{
		Auth: &restfile.AuthSpec{Type: "command", Params: map[string]string{
			"argv":      `["gh","auth","token"]`,
			"cache_key": "github",
			"header":    "X-Registry-Token",
			"scheme":    "Token",
		}},
	}}
	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		doc,
		seedReq,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth seed: %v", err)
	}

	req := &restfile.Request{
		Headers: http.Header{"Authorization": {"Bearer gateway-token"}},
		Metadata: restfile.RequestMetadata{
			Auth: &restfile.AuthSpec{Type: "command", Params: map[string]string{
				"cache_key": "github",
			}},
		},
	}
	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		doc,
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth cache-only: %v", err)
	}
	if got := req.Headers.Get("X-Registry-Token"); got != "Token token-basic" {
		t.Fatalf("expected inherited seeded header, got %q", got)
	}
	if got := req.Headers.Get("Authorization"); got != "Bearer gateway-token" {
		t.Fatalf("expected unrelated header to survive, got %q", got)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected cache reuse to skip execution, got %d calls", calls)
	}
}

func TestEnsureCommandAuthIsolatesGroupedCredentialProfiles(t *testing.T) {
	var calls int32
	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		n := atomic.AddInt32(&calls, 1)
		return fmt.Appendf(nil, "token-%d", n), nil
	})
	cat, err := vars.NewGroupedCatalog(nil, []vars.Group{{
		Name:    "credentials",
		Default: "personal",
		Profiles: vars.EnvironmentSet{
			"personal": {},
			"ci":       {},
		},
	}})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	personal, _ := cat.Resolve(cat.DefaultSelection())
	ciSel, _ := cat.Select("", map[string]string{"credentials": "ci"})
	ci, _ := cat.Resolve(ciSel)
	auth := &restfile.AuthSpec{Type: "command", Params: map[string]string{
		"argv":      `["token"]`,
		"cache_key": "shared",
	}}
	doc := &restfile.Document{Path: "/tmp/example.http"}

	run := func(env vars.Environment) string {
		t.Helper()
		req := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: auth}}
		if _, err := eng.EnsureCommandAuth(
			context.Background(),
			doc,
			req,
			vars.NewResolver(),
			env.Resolve(),
			time.Second,
		); err != nil {
			t.Fatalf("ensure command auth for %s: %v", env.Label(), err)
		}
		return req.Headers.Get("Authorization")
	}
	if got := run(personal); got != "Bearer token-1" {
		t.Fatalf("personal auth = %q", got)
	}
	if got := run(ci); got != "Bearer token-2" {
		t.Fatalf("ci auth = %q", got)
	}
	if got := run(personal); got != "Bearer token-1" {
		t.Fatalf("cached personal auth = %q", got)
	}
	if calls != 2 {
		t.Fatalf("command executions = %d, want 2", calls)
	}
}

func TestEnsureCommandAuthGlobalCrossFile(t *testing.T) {
	var calls int32
	var seen authcmd.Config

	workspace := t.TempDir()
	defsPath := filepath.Join(workspace, "auth_command.http")
	usePath := filepath.Join(workspace, "rts", "rts_all_features.http")

	cat, sel := testConfig("dev")
	eng := New(
		engine.Config{
			FilePath:      defsPath,
			Catalog:       cat,
			Selection:     sel,
			WorkspaceRoot: workspace,
		},
		rtrun.New(rtrun.Config{}),
	)
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, cfg authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		seen = cfg
		return []byte("token-basic"), nil
	})

	defsDoc := parser.Parse(
		defsPath,
		[]byte(`# @auth global command argv=["gh","auth","token"] cache_key=github-cli-global`),
	)
	eng.registryIndex().Sync(defsDoc)

	seedReq := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Auth: defsDoc.Auth[0].Spec.Clone(),
		},
	}
	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		defsDoc,
		seedReq,
		vars.NewResolver(),
		testEnv("dev").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth seed: %v", err)
	}

	useDoc := parser.Parse(usePath, []byte("GET https://example.com\n"))
	req := &restfile.Request{}
	eng.ResolveInheritedAuth(useDoc, req)
	if req.Metadata.Auth == nil {
		t.Fatal("expected inherited global auth")
	}
	if got := req.Metadata.Auth.SourcePath; got != defsPath {
		t.Fatalf("expected inherited auth source %q, got %q", defsPath, got)
	}

	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		useDoc,
		req,
		vars.NewResolver(),
		testEnv("dev").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth inherited reuse: %v", err)
	}

	if got := seen.Dir; got != filepath.Dir(defsPath) {
		t.Fatalf("expected command dir %q, got %q", filepath.Dir(defsPath), got)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected inherited request to reuse seeded cache, got %d calls", calls)
	}
	if got := req.Headers.Get("Authorization"); got != "Bearer token-basic" {
		t.Fatalf("expected inherited auth header, got %q", got)
	}
}

func TestEnsureCommandAuthWorkspaceScope(t *testing.T) {
	var calls int32

	rt := rtrun.New(rtrun.Config{})
	rt.AuthCmd().SetExecFunc(func(_ context.Context, cfg authcmd.Config) ([]byte, error) {
		n := atomic.AddInt32(&calls, 1)
		return fmt.Appendf(nil, "%s/token-%d", cfg.Dir, n), nil
	})

	authA := &restfile.AuthSpec{
		Type: "command",
		Params: map[string]string{
			"argv":      `["gh","auth","token"]`,
			"cache_key": "shared",
		},
		SourcePath: "/tmp/workspace-a/auth.http",
	}
	authB := &restfile.AuthSpec{
		Type: "command",
		Params: map[string]string{
			"argv":      `["gh","auth","token"]`,
			"cache_key": "shared",
		},
		SourcePath: "/tmp/workspace-b/auth.http",
	}

	cat, sel := testConfig("dev")
	engA := New(engine.Config{
		FilePath:      "/tmp/workspace-a/request.http",
		Catalog:       cat,
		Selection:     sel,
		WorkspaceRoot: "/tmp/workspace-a",
	}, rt)
	engB := New(engine.Config{
		FilePath:      "/tmp/workspace-b/request.http",
		Catalog:       cat,
		Selection:     sel,
		WorkspaceRoot: "/tmp/workspace-b",
	}, rt)

	reqA := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: authA}}
	reqB := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: authB}}

	if _, err := engA.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/workspace-a/request.http"},
		reqA,
		vars.NewResolver(),
		testEnv("dev").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth workspace A: %v", err)
	}
	if _, err := engB.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/workspace-b/request.http"},
		reqB,
		vars.NewResolver(),
		testEnv("dev").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("ensureCommandAuth workspace B: %v", err)
	}

	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected separate command executions per workspace, got %d", calls)
	}
}

func TestBuildCommandAuthConfigExpandsArgvAfterJSONDecode(t *testing.T) {
	eng := newTestEngine()

	auth := &restfile.AuthSpec{Type: "command", Params: map[string]string{
		"argv": `["aws","--profile","{{aws.profile}}","ecr","get-login-password"]`,
	}}
	resolver := vars.NewResolver(vars.NewMapProvider("aws", map[string]string{
		"profile": `qa"blue\team`,
	}))

	cfg, err := eng.BuildCommandAuthConfig(
		&restfile.Document{Path: "/tmp/example.http"},
		auth,
		resolver,
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("buildCommandAuthConfig: %v", err)
	}

	if got := cfg.Argv[2]; got != `qa"blue\team` {
		t.Fatalf("expected expanded argv value with quotes and slashes preserved, got %q", got)
	}
	if cfg.Timeout != 5*time.Second {
		t.Fatalf("expected timeout 5s, got %s", cfg.Timeout)
	}
}

func TestBuildOAuthConfigExpandsKnownParamsAndExtra(t *testing.T) {
	eng := newTestEngine()

	auth := &restfile.AuthSpec{Type: "oauth2", Params: map[string]string{
		"token_url": " https://auth.local/{{oauth.host}}/token ",
		"client_id": "{{oauth.client_id}}",
		"grant":     " client_credentials ",
		"header":    " X-Registry-Token ",
		"prompt":    " {{oauth.prompt}} ",
		"max-age":   " {{oauth.max_age}} ",
	}}
	resolver := vars.NewResolver(vars.NewMapProvider("oauth", map[string]string{
		"host":      "tenant-a",
		"client_id": "client-1",
		"prompt":    "consent",
		"max_age":   "300",
	}))

	cfg, err := eng.BuildOAuthConfig(auth, resolver)
	if err != nil {
		t.Fatalf("buildOAuthConfig: %v", err)
	}

	if cfg.TokenURL != "https://auth.local/tenant-a/token" {
		t.Fatalf("expected expanded token_url, got %q", cfg.TokenURL)
	}
	if cfg.ClientID != "client-1" {
		t.Fatalf("expected expanded client_id, got %q", cfg.ClientID)
	}
	if cfg.GrantType != oauth.GrantClientCredentials {
		t.Fatalf("expected normalized grant type, got %q", cfg.GrantType)
	}
	if cfg.Header != "X-Registry-Token" {
		t.Fatalf("expected trimmed header, got %q", cfg.Header)
	}
	if got := cfg.Extra["prompt"]; got != "consent" {
		t.Fatalf("expected extra prompt, got %q", got)
	}
	if got := cfg.Extra["max_age"]; got != "300" {
		t.Fatalf("expected normalized extra key max_age, got %q", got)
	}
}

func TestEnsureCommandAuthWithoutRuntimeReturnsInitError(t *testing.T) {
	req := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: &restfile.AuthSpec{
		Type: "command",
		Params: map[string]string{
			"argv": `["gh","auth","token"]`,
		},
	}}}

	_, err := (&Engine{}).EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	)
	if err == nil {
		t.Fatal("expected init error")
	}
	if !strings.Contains(err.Error(), errCommandAuthNotInitialized) {
		t.Fatalf("expected init error, got %v", err)
	}
}

func oauthSpec(params map[string]string) *restfile.AuthSpec {
	return &restfile.AuthSpec{Type: "oauth2", Params: params}
}

func TestEnsureOAuthSkipsIncompleteConfigWhenMetadataPresent(t *testing.T) {
	eng := newTestEngine()
	req := grpcAuthRequest(
		oauthSpec(map[string]string{"client_id": "example"}),
		restfile.MetadataPair{Key: "authorization", Value: "Bearer manually-supplied"},
	)

	if _, err := eng.EnsureOAuth(
		context.Background(),
		req,
		vars.NewResolver(),
		httpx.Options{},
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("EnsureOAuth with overriding metadata: %v", err)
	}
	if got := req.Headers.Get("Authorization"); got != "" {
		t.Fatalf("expected no injected header, got %q", got)
	}
}

func TestEnsureOAuthSkipsIncompleteConfigWhenHeaderPresent(t *testing.T) {
	eng := newTestEngine()
	req := &restfile.Request{
		Headers:  http.Header{"Authorization": {"Bearer manually-supplied"}},
		Metadata: restfile.RequestMetadata{Auth: oauthSpec(map[string]string{"client_id": "example"})},
	}

	if _, err := eng.EnsureOAuth(
		context.Background(),
		req,
		vars.NewResolver(),
		httpx.Options{},
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("EnsureOAuth with overriding header: %v", err)
	}
	if got := req.Headers.Get("Authorization"); got != "Bearer manually-supplied" {
		t.Fatalf("expected header to survive untouched, got %q", got)
	}
}

func TestEnsureOAuthUnrelatedHeaderStillRequiresTokenURL(t *testing.T) {
	eng := newTestEngine()
	req := grpcAuthRequest(
		oauthSpec(map[string]string{"client_id": "example", "header": "X-Auth"}),
		restfile.MetadataPair{Key: "authorization", Value: "Bearer manually-supplied"},
	)

	_, err := eng.EnsureOAuth(
		context.Background(),
		req,
		vars.NewResolver(),
		httpx.Options{},
		testEnv("").Resolve(),
		time.Second,
	)
	if err == nil {
		t.Fatal("expected missing token_url to fail when the override targets another header")
	}
	if !strings.Contains(err.Error(), "token_url") {
		t.Fatalf("expected token_url error, got %v", err)
	}
}

func TestEnsureOAuthWithoutOverrideStillRequiresTokenURL(t *testing.T) {
	eng := newTestEngine()
	req := grpcAuthRequest(oauthSpec(map[string]string{"client_id": "example"}))

	_, err := eng.EnsureOAuth(
		context.Background(),
		req,
		vars.NewResolver(),
		httpx.Options{},
		testEnv("").Resolve(),
		time.Second,
	)
	if err == nil {
		t.Fatal("expected missing token_url to fail without an override")
	}
	if !strings.Contains(err.Error(), "token_url") {
		t.Fatalf("expected token_url error, got %v", err)
	}
}

func oauthTokenEngine(t *testing.T) (eng *Engine, calls *int) {
	t.Helper()
	eng = New(engine.Config{}, rtrun.New(rtrun.Config{}))
	calls = new(int)
	eng.rt.OAuth().SetRequestFunc(func(context.Context, *restfile.Request, httpx.Options) (*httpx.Response, error) {
		*calls++
		return &httpx.Response{
			Status:     "200 OK",
			StatusCode: http.StatusOK,
			Body:       []byte(`{"access_token":"tok","token_type":"Bearer","expires_in":3600}`),
		}, nil
	})
	return eng, calls
}

func TestEnsureOAuthRequiresClientID(t *testing.T) {
	const want = "@auth oauth2 requires client_id"
	res := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"empty": ""}))
	env := testEnv("").Resolve()
	for name, params := range map[string]map[string]string{
		"default grant":                 {},
		"client credentials":            {"grant": "client_credentials"},
		"authorization code":            {"grant": "authorization_code", "auth_url": "https://auth.local/login"},
		"authorization code, assertion": {"grant": "authorization_code", "client_assertion": "jwt"},
		"empty variable":                {"client_id": "{{empty}}"},
		"empty assertion":               {"client_assertion": "{{empty}}"},
		"secret without an id":          {"client_secret": "s3cret"},
		"unseeded cache key":            {"cache_key": "ci"},
	} {
		t.Run(name, func(t *testing.T) {
			params["token_url"] = "https://auth.local/token"
			req := &restfile.Request{Metadata: restfile.RequestMetadata{Auth: oauthSpec(params)}}
			eng, calls := oauthTokenEngine(t)
			_, err := eng.EnsureOAuth(t.Context(), req, res, httpx.Options{}, env, time.Second)
			if err == nil || err.Error() != want || diag.ClassOf(err) != diag.ClassAuth {
				t.Errorf("EnsureOAuth() = %v, want the auth error %q", err, want)
			}
			if _, err := eng.PrepareExplainAuthPreview(nil, req, res, env); err == nil || err.Error() != want {
				t.Errorf("explain = %v, want %q", err, want)
			}
			if *calls != 0 {
				t.Errorf("%d token requests, want none", *calls)
			}
		})
	}
}

func TestEnsureOAuthWithoutClientID(t *testing.T) {
	env := testEnv("").Resolve()
	send := func(eng *Engine, params map[string]string, h http.Header) (string, error) {
		req := &restfile.Request{Headers: h, Metadata: restfile.RequestMetadata{Auth: oauthSpec(params)}}
		if _, err := eng.PrepareExplainAuthPreview(nil, req, vars.NewResolver(), env); err != nil {
			return "", fmt.Errorf("explain: %w", err)
		}
		_, err := eng.EnsureOAuth(t.Context(), req, vars.NewResolver(), httpx.Options{}, env, time.Second)
		return req.Headers.Get("Authorization"), err
	}
	const tokenURL = "https://auth.local/token"
	seed := map[string]string{"token_url": tokenURL, "client_id": "ci", "cache_key": "ci"}
	for name, tt := range map[string]struct {
		seed   map[string]string
		params map[string]string
		header http.Header
		want   string
		calls  int
	}{
		"client assertion": {
			params: map[string]string{"token_url": tokenURL, "client_assertion": "jwt"},
			want:   "Bearer tok",
			calls:  1,
		},
		"password grant": {
			params: map[string]string{"token_url": tokenURL, "grant": "password", "username": "u", "password": "p"},
			want:   "Bearer tok",
			calls:  1,
		},
		"seeded cache key": {
			seed:   seed,
			params: map[string]string{"cache_key": "ci"},
			want:   "Bearer tok",
			calls:  1,
		},
		"own header": {
			params: map[string]string{"token_url": tokenURL},
			header: http.Header{"Authorization": {"Bearer mine"}},
			want:   "Bearer mine",
		},
	} {
		t.Run(name, func(t *testing.T) {
			eng, calls := oauthTokenEngine(t)
			if tt.seed != nil {
				if _, err := send(eng, tt.seed, nil); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			got, err := send(eng, tt.params, tt.header)
			if err != nil || got != tt.want || *calls != tt.calls {
				t.Fatalf(
					"Authorization = %q after %d token requests, err %v, want %q after %d",
					got,
					*calls,
					err,
					tt.want,
					tt.calls,
				)
			}
		})
	}
}

// The cached token has expired but holds a refresh token. There is no
// auth_url, so a browser login fails before it opens anything.
func TestEnsureOAuthFallsBackToBrowserOnlyWhenInteractive(t *testing.T) {
	env := testEnv("")
	tests := []struct {
		interactive bool
		err         string
	}{
		{false, "fetch oauth token: cannot fall back to browser login: oauth token refresh failed: 400 Bad Request"},
		{true, "fetch oauth token: authorization_code requires auth_url"},
	}
	for _, tt := range tests {
		eng := New(engine.Config{AllowInteractiveOAuth: tt.interactive}, rtrun.New(rtrun.Config{}))
		oa := eng.rt.OAuth()
		oa.Restore([]oauth.SnapshotEntry{{
			Key: "3:f1:2:ci",
			Env: env.Scope(),
			Config: oauth.Config{
				TokenURL:  "https://auth.local/token",
				ClientID:  "ci",
				GrantType: oauth.GrantAuthorizationCode,
				CacheKey:  "ci",
			},
			Token: oauth.Token{AccessToken: "stale", RefreshToken: "refresh", Expiry: time.Now().Add(-time.Hour)},
		}})
		oa.SetRequestFunc(func(context.Context, *restfile.Request, httpx.Options) (*httpx.Response, error) {
			return &httpx.Response{Status: "400 Bad Request", StatusCode: http.StatusBadRequest}, nil
		})
		req := &restfile.Request{Metadata: restfile.RequestMetadata{
			Auth: oauthSpec(map[string]string{"grant": "authorization_code", "cache_key": "ci"}),
		}}
		_, err := eng.EnsureOAuth(
			context.Background(),
			req,
			vars.NewResolver(),
			httpx.Options{},
			env.Resolve(),
			time.Second,
		)
		if err == nil || err.Error() != tt.err {
			t.Errorf("interactive=%v: err = %v, want %q", tt.interactive, err, tt.err)
		}
	}
}

func TestEnsureCommandAuthSkipsBrokenArgvWhenMetadataPresent(t *testing.T) {
	called := int32(0)

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&called, 1)
		return []byte("token-basic"), nil
	})

	req := grpcAuthRequest(
		&restfile.AuthSpec{Type: "command", Params: map[string]string{
			"argv": `["gh","auth","token","--tenant","{{missing_var}}"]`,
		}},
		restfile.MetadataPair{Key: "authorization", Value: "Bearer manually-supplied"},
	)

	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("EnsureCommandAuth with overriding metadata: %v", err)
	}
	if atomic.LoadInt32(&called) != 0 {
		t.Fatalf("expected no command auth execution, got %d", called)
	}
	if got := req.Headers.Get("Authorization"); got != "" {
		t.Fatalf("expected no injected header, got %q", got)
	}
}

func TestEnsureCommandAuthWithoutOverrideReportsBrokenArgv(t *testing.T) {
	eng := newTestEngine()
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Auth: &restfile.AuthSpec{Type: "command", Params: map[string]string{
				"argv": `["gh","auth","token","--tenant","{{missing_var}}"]`,
			}},
		},
	}

	_, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	)
	if err == nil {
		t.Fatal("expected a broken argv template to fail without an override")
	}
	if !strings.Contains(err.Error(), "missing_var") {
		t.Fatalf("expected undefined variable error, got %v", err)
	}
}

func TestEnsureCommandAuthSkipsBrokenArgvForCustomHeader(t *testing.T) {
	called := int32(0)

	eng := newTestEngine()
	eng.rt.AuthCmd().SetExecFunc(func(_ context.Context, _ authcmd.Config) ([]byte, error) {
		atomic.AddInt32(&called, 1)
		return []byte("token-basic"), nil
	})

	req := grpcAuthRequest(
		&restfile.AuthSpec{Type: "command", Params: map[string]string{
			"argv":   `["gh","auth","token","{{missing_var}}"]`,
			"header": "X-Auth",
		}},
		restfile.MetadataPair{Key: "x-auth", Value: "manually-supplied"},
	)

	if _, err := eng.EnsureCommandAuth(
		context.Background(),
		&restfile.Document{Path: "/tmp/example.http"},
		req,
		vars.NewResolver(),
		testEnv("").Resolve(),
		time.Second,
	); err != nil {
		t.Fatalf("EnsureCommandAuth with overriding metadata: %v", err)
	}
	if atomic.LoadInt32(&called) != 0 {
		t.Fatalf("expected no command auth execution, got %d", called)
	}
}

func newTestEngine() *Engine {
	cat, sel := testConfig("dev")
	return New(
		engine.Config{
			FilePath:  "/tmp/example.http",
			Catalog:   cat,
			Selection: sel,
		},
		rtrun.New(rtrun.Config{}),
	)
}

func TestAuthSecretValuesBasicCredential(t *testing.T) {
	cred := func(user, pass string) string { return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass)) }
	res := vars.NewResolver(vars.NewMapProvider("test", map[string]string{"pw": " s3cr3t pw ", "user": "alice"}))
	tests := []struct {
		name   string
		kind   restfile.AuthKind
		params map[string]string
		want   []string
	}{
		{
			name:   "basic",
			kind:   restfile.AuthBasic,
			params: map[string]string{"username": "alice", "password": "s3cr3tpw"},
			want:   []string{"s3cr3tpw", cred("alice", "s3cr3tpw")},
		},
		{
			name:   "password with spaces",
			kind:   restfile.AuthBasic,
			params: map[string]string{"username": "{{user}}", "password": "{{pw}}"},
			want:   []string{"s3cr3t pw", cred("alice", " s3cr3t pw ")},
		},
		{
			name:   "empty password",
			kind:   restfile.AuthBasic,
			params: map[string]string{"username": "alice", "password": ""},
		},
		{
			name:   "digest",
			kind:   restfile.AuthDigest,
			params: map[string]string{"username": "alice", "password": "s3cr3tpw"},
			want:   []string{"s3cr3tpw"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AuthSecretValues(&restfile.AuthSpec{Type: tt.kind, Params: tt.params}, res)
			slices.Sort(got)
			slices.Sort(tt.want)
			if !slices.Equal(got, tt.want) {
				t.Errorf("AuthSecretValues() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExecuteAuthEvaluatesQuotedExpressions(t *testing.T) {
	tests := []struct {
		name string
		line string
		env  map[string]string
		want string
	}{
		{
			name: "fallback string with hyphen",
			line: `# @auth bearer {{= vars.get("t") ?? "dev-token" }}`,
			want: "Bearer dev-token",
		},
		{
			name: "prefix string concat",
			line: `# @auth bearer {{= "x-" + vars.get("t") }}`,
			env:  map[string]string{"t": "abc"},
			want: "Bearer x-abc",
		},
		{
			name: "brace inside string",
			line: `# @auth bearer {{= "k}z" }}`,
			want: "Bearer k}z",
		},
		{
			name: "basic username expression",
			line: `# @auth basic {{= "a" + "b" }} secret`,
			want: "Basic " + base64.StdEncoding.EncodeToString([]byte("ab:secret")),
		},
		{
			name: "quoted bearer value strips outer quotes",
			line: `# @auth bearer "my token"`,
			want: "Bearer my token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := parser.Parse("auth.http", []byte(tt.line+"\nGET http://example.test\n"))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("parse diagnostics = errors %v warnings %v", doc.Errors, doc.Warnings)
			}
			sent := sendRequest(t, doc, doc.Requests[0], envWith(t, "dev", tt.env), ExecOptions{})
			if got := sent.wire.Header.Get("Authorization"); got != tt.want {
				t.Fatalf("Authorization = %q, want %q", got, tt.want)
			}
		})
	}
}
