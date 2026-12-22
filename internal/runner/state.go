package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/config"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
)

const stateFileVersion = 1

type statePaths struct {
	Root    string
	Runtime string
	Auth    string
	History string
}

type runtimeStateFile struct {
	Version int                 `json:"version"`
	State   engine.RuntimeState `json:"state"`
}

type authStateFile struct {
	Version int              `json:"version"`
	State   engine.AuthState `json:"state"`
}

func resolveStatePaths(opts Options, work string) (statePaths, error) {
	if !usesStateDir(opts) {
		return statePaths{}, nil
	}
	root := strings.TrimSpace(opts.StateDir)
	if root == "" {
		root = defaultStateDir(work)
	}
	root, err := absCleanPath(root)
	if err != nil {
		return statePaths{}, err
	}
	return statePaths{
		Root:    root,
		Runtime: filepath.Join(root, "runtime.json"),
		Auth:    filepath.Join(root, "auth.json"),
		History: filepath.Join(root, "history.db"),
	}, nil
}

// defaultStateDir keeps persisted state per workspace. One shared directory
// would let two workspaces that both call an environment "dev" read each
// other's globals and tokens. An explicit --state-dir is honoured as given.
func defaultStateDir(workspace string) string {
	base := filepath.Join(config.Dir(), "runner")
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return base
	}
	if abs, err := filepath.Abs(ws); err == nil {
		ws = abs
	}

	sum := sha256.Sum256([]byte(ws))
	name := hex.EncodeToString(sum[:])[:16]
	// The prefix is only there to be readable. Identity comes from the digest.
	if label := filepath.Base(ws); label != "." && label != ".." && label != string(filepath.Separator) {
		name = label + "-" + name
	}
	return filepath.Join(base, name)
}

func usesStateDir(opts Options) bool {
	return opts.History || opts.PersistGlobals || opts.PersistAuth
}

func openHistoryStore(paths statePaths, opts Options) *history.Buffer {
	if !opts.History || strings.TrimSpace(paths.History) == "" {
		return nil
	}
	return &history.Buffer{Store: histdb.New(paths.History)}
}

func saveRunnerHistory(hist *history.Buffer, secrets []string) error {
	if hist == nil {
		return nil
	}
	flushErr := hist.Flush(secrets...)
	closeErr := hist.Close()
	if err := errors.Join(flushErr, closeErr); err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "save runner history")
	}
	return nil
}

func loadRunnerState(h engine.Executor, paths statePaths, opts Options) error {
	if opts.PersistGlobals {
		state, err := readRuntimeState(paths.Runtime)
		if err != nil {
			return err
		}
		h.LoadRuntimeState(state)
	}
	if opts.PersistAuth {
		state, err := readAuthState(paths.Auth)
		if err != nil {
			return err
		}
		h.LoadAuthState(state)
	}
	return nil
}

func saveRunnerState(h engine.Executor, paths statePaths, opts Options) error {
	if !opts.PersistGlobals && !opts.PersistAuth {
		return nil
	}
	if err := os.MkdirAll(paths.Root, 0o700); err != nil {
		return fmt.Errorf("save runner state: %w", err)
	}
	var runtimeErr, authErr error
	if opts.PersistGlobals {
		runtimeErr = writeRuntimeState(paths.Runtime, h.RuntimeState())
	}
	if opts.PersistAuth {
		authErr = writeAuthState(paths.Auth, h.AuthState())
	}
	if err := errors.Join(runtimeErr, authErr); err != nil {
		return fmt.Errorf("save runner state: %w", err)
	}
	return nil
}

func readRuntimeState(path string) (engine.RuntimeState, error) {
	var file runtimeStateFile
	if err := readStateFile(path, &file); err != nil {
		return engine.RuntimeState{}, err
	}
	return file.State, nil
}

func readAuthState(path string) (engine.AuthState, error) {
	var file authStateFile
	if err := readStateFile(path, &file); err != nil {
		return engine.AuthState{}, err
	}
	return file.State, nil
}

func readStateFile(path string, dst any) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("read state file %s: %w", path, err)
	}
	return nil
}

func writeRuntimeState(path string, state engine.RuntimeState) error {
	return writeStateFile(path, runtimeStateFile{
		Version: stateFileVersion,
		State:   state,
	})
}

func writeAuthState(path string, state engine.AuthState) error {
	return writeStateFile(path, authStateFile{
		Version: stateFileVersion,
		State:   state,
	})
}

func writeStateFile(path string, state any) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(path, data, 0o600)
}
