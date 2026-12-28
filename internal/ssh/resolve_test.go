package ssh

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestResolveUseMissingWithInline(t *testing.T) {
	spec := &restfile.SSHSpec{
		Use: "missing",
		Inline: &restfile.SSHProfile{
			Host: "jump",
		},
	}

	if _, err := Resolve(spec, nil, nil, nil, ""); err == nil {
		t.Fatalf("expected error for missing profile")
	} else if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveUseInvalidProfileReportsDefinitionError(t *testing.T) {
	tests := []struct {
		src    string
		want   string
		render []string
	}{
		{
			src:  "\n\n# @ssh global jump\n",
			want: `ssh profile "jump" is invalid: line 3: @ssh global scope requires host`,
			render: []string{
				`error[unknown]: ssh profile "jump" is invalid: line 3: @ssh global scope requires host`,
				`ssh profile "jump" is invalid: line 3`,
				"╰─> @ssh global scope requires host",
			},
		},
		{
			src:  "# @ssh global jump host=h agent=maybe persist=sure\n",
			want: "ssh profile \"jump\" is invalid: line 1: invalid @ssh agent. Use true or false\ninvalid @ssh persist. Use true or false",
			render: []string{
				`error[unknown]: ssh profile "jump" is invalid: line 1: invalid @ssh agent. Use true or false; invalid @ssh persist. Use true or false`,
				`ssh profile "jump" is invalid: line 1`,
				"├─> invalid @ssh agent. Use true or false",
				"╰─> invalid @ssh persist. Use true or false",
			},
		},
	}
	for _, tt := range tests {
		doc := parser.Parse("defs.http", []byte(tt.src))
		inline := &restfile.SSHSpec{Use: "jump", Inline: &restfile.SSHProfile{User: "u"}}
		if _, err := Resolve(inline, nil, doc.SSH, nil, ""); err == nil || err.Error() != tt.want {
			t.Fatalf("with inline options: err = %v, want %q", err, tt.want)
		}
		_, err := Resolve(&restfile.SSHSpec{Use: "jump"}, nil, doc.SSH, nil, "")
		if err == nil || err.Error() != tt.want {
			t.Fatalf("err = %v, want %q", err, tt.want)
		}
		if got, want := diag.Render(err), strings.Join(tt.render, "\n"); got != want {
			t.Errorf("Render() = %q, want %q", got, want)
		}
	}
}

func TestResolveUseWithInlineOverrides(t *testing.T) {
	spec := &restfile.SSHSpec{
		Use: "edge",
		Inline: &restfile.SSHProfile{
			Host: "inline-host",
		},
	}
	fileProfiles := []restfile.SSHProfile{
		{Scope: directive.ScopeFile, Name: "edge", Host: "profile-host"},
	}

	cfg, err := Resolve(spec, fileProfiles, nil, nil, "")
	if err != nil {
		t.Fatalf("resolve err: %v", err)
	}
	if cfg.Host != "inline-host" {
		t.Fatalf("expected inline host override, got %q", cfg.Host)
	}
}

func TestResolvePrefersFileProfileOverGlobal(t *testing.T) {
	spec := &restfile.SSHSpec{Use: "edge"}
	fileProfiles := []restfile.SSHProfile{
		{Scope: directive.ScopeFile, Name: "edge", Host: "file-host"},
	}
	globalProfiles := []restfile.SSHProfile{
		{Scope: directive.ScopeGlobal, Name: "edge", Host: "global-host"},
	}

	cfg, err := Resolve(spec, fileProfiles, globalProfiles, nil, "")
	if err != nil {
		t.Fatalf("resolve err: %v", err)
	}
	if cfg.Host != "file-host" {
		t.Fatalf("expected file profile host, got %q", cfg.Host)
	}
}

func TestResolveExpandsAfterMerge(t *testing.T) {
	tmp := t.TempDir()
	key := filepath.Join(tmp, "id_ed25519")
	kh := filepath.Join(tmp, "known_hosts")
	spec := &restfile.SSHSpec{
		Use: "edge",
		Inline: &restfile.SSHProfile{
			PortStr: "{{ssh_port}}",
			User:    "{{ssh_user}}",
			Pass:    "env:ssh_pw",
		},
	}
	fileProfiles := []restfile.SSHProfile{{
		Scope:      directive.ScopeFile,
		Name:       "edge",
		Host:       "{{ssh_host}}",
		Key:        "{{ssh_key}}",
		KnownHosts: "{{ssh_known_hosts}}",
	}}
	res := vars.NewResolver(vars.NewMapProvider("test", map[string]string{
		"ssh_host":        "jump.example.com",
		"ssh_port":        "2022",
		"ssh_user":        "ops",
		"ssh_pw":          "secret",
		"ssh_key":         key,
		"ssh_known_hosts": kh,
	}))

	cfg, err := Resolve(spec, fileProfiles, nil, res, "dev")
	if err != nil {
		t.Fatalf("resolve err: %v", err)
	}
	if cfg.Host != "jump.example.com" || cfg.Port != 2022 || cfg.User != "ops" {
		t.Fatalf("unexpected expanded endpoint: %+v", cfg)
	}
	if cfg.Pass != "secret" || cfg.KeyPath != key || cfg.KnownHosts != kh {
		t.Fatalf("unexpected expanded auth fields: %+v", cfg)
	}
	if cfg.Label != "dev" {
		t.Fatalf("expected env label dev, got %q", cfg.Label)
	}
}

func TestResolveInlineOverridesOptionalFields(t *testing.T) {
	spec := &restfile.SSHSpec{
		Use: "edge",
		Inline: &restfile.SSHProfile{
			Host:         "inline-host",
			PortStr:      "2222",
			User:         "inline-user",
			Pass:         "inline-pass",
			Key:          "/tmp/inline-key",
			KeyPass:      "inline-key-pass",
			KnownHosts:   "/tmp/inline-known-hosts",
			Agent:        restfile.Opt[bool]{Val: false, Set: true},
			Strict:       restfile.Opt[bool]{Val: false, Set: true},
			Persist:      restfile.Opt[bool]{Val: true, Set: true},
			TimeoutStr:   "5s",
			KeepAliveStr: "2s",
			RetriesStr:   "4",
		},
	}
	fileProfiles := []restfile.SSHProfile{{
		Scope:        directive.ScopeFile,
		Name:         "edge",
		Host:         "profile-host",
		PortStr:      "22",
		User:         "profile-user",
		Pass:         "profile-pass",
		Key:          "/tmp/profile-key",
		KeyPass:      "profile-key-pass",
		KnownHosts:   "/tmp/profile-known-hosts",
		Agent:        restfile.Opt[bool]{Val: true, Set: true},
		Strict:       restfile.Opt[bool]{Val: true, Set: true},
		Persist:      restfile.Opt[bool]{Val: false, Set: true},
		TimeoutStr:   "30s",
		KeepAliveStr: "10s",
		RetriesStr:   "1",
	}}

	cfg, err := Resolve(spec, fileProfiles, nil, nil, "")
	if err != nil {
		t.Fatalf("resolve err: %v", err)
	}
	if cfg.Host != "inline-host" ||
		cfg.Port != 2222 ||
		cfg.User != "inline-user" ||
		cfg.Pass != "inline-pass" ||
		cfg.KeyPath != "/tmp/inline-key" ||
		cfg.KeyPass != "inline-key-pass" ||
		cfg.KnownHosts != "/tmp/inline-known-hosts" {
		t.Fatalf("inline string overrides failed: %+v", cfg)
	}
	if cfg.Agent || cfg.Strict || !cfg.Persist {
		t.Fatalf("inline bool overrides failed: %+v", cfg)
	}
	if cfg.Timeout != 5*time.Second || cfg.KeepAlive != 2*time.Second || cfg.Retries != 4 {
		t.Fatalf("inline option overrides failed: %+v", cfg)
	}
}
