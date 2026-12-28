package ssh

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestNormalizeProfileDefaults(t *testing.T) {
	p := restfile.SSHProfile{
		Name: "edge",
		Host: "10.0.0.1",
	}
	cfg, err := NormalizeProfile(p)
	if err != nil {
		t.Fatalf("normalize err: %v", err)
	}
	if cfg.Port != 22 {
		t.Fatalf("expected default port 22, got %d", cfg.Port)
	}
	if !cfg.Strict {
		t.Fatalf("expected strict default true")
	}
	if !cfg.Agent {
		t.Fatalf("expected agent default true")
	}
	if cfg.KnownHosts == "" ||
		!strings.HasSuffix(cfg.KnownHosts, filepath.Join(".ssh", "known_hosts")) {
		t.Fatalf("unexpected known hosts %q", cfg.KnownHosts)
	}
	if cfg.Timeout != defaultTimeout {
		t.Fatalf("unexpected timeout %v", cfg.Timeout)
	}
}

func TestNormalizeProfileValues(t *testing.T) {
	p := restfile.SSHProfile{
		Name:         "named",
		Host:         "jump",
		PortStr:      "2022",
		User:         "ops",
		Pass:         "pw",
		Key:          "/tmp/key",
		KeyPass:      "kp",
		KnownHosts:   "/tmp/kh",
		TimeoutStr:   "5s",
		KeepAliveStr: "2s",
		RetriesStr:   "3",
		Agent:        restfile.Opt[bool]{Val: false, Set: true},
		Strict:       restfile.Opt[bool]{Val: false, Set: true},
		Persist:      restfile.Opt[bool]{Val: true, Set: true},
	}

	cfg, err := NormalizeProfile(p)
	if err != nil {
		t.Fatalf("normalize err: %v", err)
	}

	if cfg.Port != 2022 {
		t.Fatalf("port parse failed: %d", cfg.Port)
	}
	if cfg.User != "ops" || cfg.Pass != "pw" || cfg.KeyPath != "/tmp/key" || cfg.KeyPass != "kp" {
		t.Fatalf("unexpected auth fields: %+v", cfg)
	}
	if cfg.KnownHosts != "/tmp/kh" {
		t.Fatalf("unexpected known_hosts %q", cfg.KnownHosts)
	}
	if cfg.Agent {
		t.Fatalf("expected agent false")
	}
	if cfg.Strict {
		t.Fatalf("expected strict false")
	}
	if !cfg.Persist {
		t.Fatalf("expected persist true")
	}
	if cfg.Timeout != 5*time.Second {
		t.Fatalf("timeout parse failed: %v", cfg.Timeout)
	}
	if cfg.KeepAlive != 2*time.Second {
		t.Fatalf("keepalive parse failed: %v", cfg.KeepAlive)
	}
	if cfg.Retries != 3 {
		t.Fatalf("retries parse failed: %d", cfg.Retries)
	}
}

func TestNormalizeProfileAcceptsExtendedDurations(t *testing.T) {
	p := restfile.SSHProfile{
		Host:         "jump",
		TimeoutStr:   "1d",
		KeepAliveStr: "2w",
	}
	cfg, err := NormalizeProfile(p)
	if err != nil {
		t.Fatalf("normalize err: %v", err)
	}
	if cfg.Timeout != 24*time.Hour {
		t.Fatalf("timeout parse failed: %v", cfg.Timeout)
	}
	if cfg.KeepAlive != 14*24*time.Hour {
		t.Fatalf("keepalive parse failed: %v", cfg.KeepAlive)
	}
}

func TestNormalizeProfileExpandsPaths(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	p := restfile.SSHProfile{
		Host:       "jump",
		Key:        "~/id_ed25519",
		KnownHosts: "~/known_hosts",
	}
	cfg, err := NormalizeProfile(p)
	if err != nil {
		t.Fatalf("normalize err: %v", err)
	}
	if cfg.KeyPath != filepath.Join(tmp, "id_ed25519") {
		t.Fatalf("unexpected key path %q", cfg.KeyPath)
	}
	if cfg.KnownHosts != filepath.Join(tmp, "known_hosts") {
		t.Fatalf("unexpected known_hosts %q", cfg.KnownHosts)
	}
}

func TestNormalizeProfileRejectsInvalidNumbers(t *testing.T) {
	t.Run("port", func(t *testing.T) {
		if _, err := NormalizeProfile(restfile.SSHProfile{Host: "h", PortStr: "-1"}); err == nil {
			t.Fatalf("expected port error")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		if _, err := NormalizeProfile(
			restfile.SSHProfile{Host: "h", TimeoutStr: "not-a-duration"},
		); err == nil {
			t.Fatalf("expected timeout error")
		}
	})
	t.Run("keepalive", func(t *testing.T) {
		if _, err := NormalizeProfile(
			restfile.SSHProfile{Host: "h", KeepAliveStr: "-5s"},
		); err == nil {
			t.Fatalf("expected keepalive error")
		}
	})
	t.Run("retries", func(t *testing.T) {
		if _, err := NormalizeProfile(
			restfile.SSHProfile{Host: "h", RetriesStr: "-2"},
		); err == nil {
			t.Fatalf("expected retries error")
		}
	})
}

func TestCacheKeyReflectsAuthAndOptions(t *testing.T) {
	base := Config{
		Label:      "env",
		Name:       "edge",
		Host:       "jump",
		Port:       22,
		User:       "ops",
		Pass:       "pw1",
		KeyPass:    "kp1",
		KeyPath:    "/tmp/key1",
		KnownHosts: "/tmp/kh",
		Strict:     true,
		Agent:      true,
		Persist:    true,
		Timeout:    5 * time.Second,
		KeepAlive:  2 * time.Second,
		Retries:    1,
	}
	baseKey := sessionKeyFor(base)

	changedPass := base
	changedPass.Pass = "pw2"
	if sessionKeyFor(changedPass) == baseKey {
		t.Fatalf("expected cache key to change when password changes")
	}

	changedKeyPass := base
	changedKeyPass.KeyPass = "kp2"
	if sessionKeyFor(changedKeyPass) == baseKey {
		t.Fatalf("expected cache key to change when key passphrase changes")
	}

	changedKeepAlive := base
	changedKeepAlive.KeepAlive = base.KeepAlive + time.Second
	if sessionKeyFor(changedKeepAlive) == baseKey {
		t.Fatalf("expected cache key to change when keepalive changes")
	}

	changedRetries := base
	changedRetries.Retries = base.Retries + 1
	if sessionKeyFor(changedRetries) == baseKey {
		t.Fatalf("expected cache key to change when retries changes")
	}
}

func TestPrepareExecConfigNormalizesDefaults(t *testing.T) {
	execCfg, err := prepareExecConfig(Config{Host: " jump "})
	if err != nil {
		t.Fatalf("prepare config: %v", err)
	}
	if execCfg.Name != "default" || execCfg.Host != "jump" {
		t.Fatalf("unexpected normalized identity: %+v", execCfg.Config)
	}
	if execCfg.Port != defaultPort || execCfg.Timeout != defaultTimeout {
		t.Fatalf("unexpected normalized defaults: %+v", execCfg.Config)
	}
	if execCfg.addr() != "jump:22" {
		t.Fatalf("unexpected endpoint address: %q", execCfg.addr())
	}
}

func TestPrepareExecConfigPreservesRawSecrets(t *testing.T) {
	execCfg, err := prepareExecConfig(Config{
		Host:    " jump ",
		Pass:    " pw ",
		KeyPass: " kp ",
	})
	if err != nil {
		t.Fatalf("prepare config: %v", err)
	}
	if execCfg.Pass != " pw " || execCfg.KeyPass != " kp " {
		t.Fatalf("expected raw secrets to be preserved: %+v", execCfg.Config)
	}
}

func TestNormalizeProfileErrorsLeaveOutTheValue(t *testing.T) {
	const token = "Kx7QmPz9TvLw2RbN"
	for opt, p := range map[string]restfile.SSHProfile{
		"port":      {Host: "h", PortStr: token},
		"timeout":   {Host: "h", TimeoutStr: token},
		"keepalive": {Host: "h", KeepAliveStr: token},
		"retries":   {Host: "h", RetriesStr: token},
	} {
		_, err := NormalizeProfile(p)
		if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "ssh "+opt) {
			t.Errorf("%s: error = %v, want it to name the option without the value", opt, err)
		}
	}
}
