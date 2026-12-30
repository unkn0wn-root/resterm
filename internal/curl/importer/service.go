package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/curl"
	"github.com/unkn0wn-root/resterm/internal/curl/shell"
	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

const errWriterNotConfigured = "curlimport: writer not configured"

var errBody = errors.New("a request file cannot hold this body unchanged. " +
	"Save the text in a file and pass that, for example with --data-binary @file")

type DocumentWriter interface {
	WriteDocument(ctx context.Context, doc *restfile.Document, dst string, opts WriterOptions) error
}

type WriterOptions struct {
	OverwriteExisting bool
	HeaderComment     string
}

type Service struct {
	Writer DocumentWriter
}

func (s *Service) GenerateHTTPFile(ctx context.Context, cmd, dst string, opts WriterOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.Writer == nil {
		return errors.New(errWriterNotConfigured)
	}

	doc, warn, err := buildDoc(cmd)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	opts.HeaderComment = buildHeader(opts.HeaderComment, cmd, warn)
	return s.Writer.WriteDocument(ctx, doc, dst, opts)
}

func buildDoc(cmd string) (*restfile.Document, []string, error) {
	cmds, skipped := shell.SplitCommands(cmd)
	if len(cmds) == 0 {
		cmds, skipped = []string{cmd}, nil
	}
	reqs := []*restfile.Request{}
	var warn []string
	for _, line := range skipped {
		warn = append(warn, "skipped text outside a curl command: "+line)
	}
	for i, cur := range cmds {
		res, err := curl.ParseCommandsInfo(cur)
		if err != nil {
			return nil, nil, fmt.Errorf("curl command %d: %w", i+1, err)
		}
		for _, item := range res {
			warn = append(warn, item.Warn...)
			if item.Req == nil {
				continue
			}
			if text := emptyBlankLines(item.Req.Body.Text); text != item.Req.Body.Text {
				item.Req.Body.Text = text
				warn = append(warn, "blank lines in the body are sent without their spaces")
			}
			err := restwriter.CheckRequest(item.Req)
			if errors.Is(err, restwriter.ErrBodyChanged) {
				err = errBody
			}
			if err != nil {
				return nil, nil, fmt.Errorf("curl command %d: %w", i+1, err)
			}
			reqs = append(reqs, item.Req)
		}
	}
	warn = uniqSorted(warn)
	return &restfile.Document{Requests: reqs}, warn, nil
}

// emptyBlankLines drops the spaces of lines that hold nothing else, because a
// request file does not keep them. A body of only such lines stays, so the
// check refuses it.
func emptyBlankLines(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	var b strings.Builder
	for line, term := range eol.Lines(text) {
		if strings.Trim(line, " \t") != "" {
			b.WriteString(line)
		}
		b.WriteString(term)
	}
	return b.String()
}

func buildHeader(base, cmd string, warn []string) string {
	var lines []string
	lines = appendLines(lines, base)
	lines = append(lines, sourceLines(cmd)...)
	for _, w := range warn {
		if t := strings.TrimSpace(w); t != "" {
			lines = append(lines, "Warning: "+t)
		}
	}
	return strings.Join(lines, "\n")
}

func appendLines(lines []string, raw string) []string {
	for line := range strings.SplitSeq(raw, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			lines = append(lines, t)
		}
	}
	return lines
}

func sourceLines(cmd string) []string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil
	}
	parts := strings.Split(cmd, "\n")
	out := make([]string, 0, len(parts)+1)
	out = append(out, "Source:")
	for _, part := range parts {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func uniqSorted(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}
