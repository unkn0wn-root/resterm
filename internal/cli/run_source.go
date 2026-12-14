package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

const stdinRunName = "stdin.http"

type RunSource struct {
	Path  string
	Data  []byte
	Stdin bool
}

// StdinRunPath gives stdin-backed runs a stable request-file path so relative
// resolution still has a workspace anchor.
func StdinRunPath(workspace string) string {
	root := resolveWorkspace("", workspace)
	return filepath.Join(root, stdinRunName)
}

type SourceFlags struct {
	stdinPath string
}

func (f *SourceFlags) Bind(fs *FlagSet) {
	fs.StringVar(&f.stdinPath, "stdin-path", "", "Use this request file path for stdin (-)")
}

func (f SourceFlags) Source(fs *FlagSet, workspace string) (RunSource, error) {
	path := strings.TrimSpace(fs.Arg(0))
	switch {
	case path == "":
		return RunSource{}, errors.New("request file path is required")
	case fs.NArg() > 1:
		return RunSource{}, fmt.Errorf("unexpected args: %s", strings.Join(fs.Args()[1:], " "))
	case fs.WasSet("stdin-path") && f.stdinPath == "":
		return RunSource{}, errors.New("--stdin-path requires a non-empty path")
	case path != "-" && f.stdinPath != "":
		return RunSource{}, errors.New("--stdin-path requires stdin (-)")
	case path != "-":
		return RunSource{Path: CleanExecPath(path)}, nil
	}
	path = CleanExecPath(f.stdinPath)
	if path == "" {
		path = StdinRunPath(workspace)
	}
	return RunSource{Path: path, Stdin: true}, nil
}

func (src *RunSource) Read(in io.Reader) error {
	var err error
	if src.Stdin {
		src.Data, err = io.ReadAll(in)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
	} else {
		src.Data, err = os.ReadFile(src.Path)
		if err != nil {
			return fmt.Errorf("read file: %w", err)
		}
	}
	return nil
}

func ParseRunDoc(src RunSource) (*restfile.Document, error) {
	doc := parser.Parse(src.Path, src.Data)
	if err := parser.Check(doc); err != nil {
		return nil, diag.Redact(err, redact.New(doc.SecretValues()...).Text)
	}
	return doc, nil
}
