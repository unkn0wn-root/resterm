package shell

import (
	"strings"

	"github.com/unkn0wn-root/resterm/internal/str"
)

// Invocation holds the command and its arguments. Ignored records redirects
// and trailing shell syntax for the import warning.
type Invocation struct {
	Name    string
	Args    []string
	Ignored string
}

// Extract finds the first matching command, even in a pipeline or after a
// wrapper like sudo. A leading # counts as a root prompt only before a match.
func Extract(line string, match func(name string) bool) (Invocation, bool, error) {
	if match == nil {
		return Invocation{}, false, nil
	}
	src := trimPastedPrompt(line, match)
	toks, err := Split(src)
	if err != nil {
		return Invocation{}, false, err
	}

	for i := 0; i < len(toks); {
		inv, next, ok := extractSegment(src, toks, i, match)
		if ok {
			return inv, true, nil
		}
		i = next
	}
	return Invocation{}, false, nil
}

func trimPastedPrompt(line string, match func(name string) bool) string {
	src := TrimPrompt(line)
	if rest, ok := strings.CutPrefix(src, "#"); ok && rest != "" && isSpace(rest[0]) {
		cand := TrimPrompt(rest)
		if match(CommandName(cand)) {
			return cand
		}
	}
	return src
}

func extractSegment(
	src string,
	toks []Token,
	i int,
	match func(name string) bool,
) (Invocation, int, bool) {
	var skipped []string
	skip := func(start, end int) { skipped = append(skipped, src[start:end]) }

	at, next, ok := findCommand(toks, i, skip)
	if !ok {
		return Invocation{}, next, false
	}
	if !match(toks[at].Text) {
		return Invocation{}, skipToNextSegment(toks, at+1), false
	}

	inv := Invocation{Name: toks[at].Text}
	for j := at + 1; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case Word:
			inv.Args = append(inv.Args, t.Text)
		case Stop:
			op := src[t.Start:t.End]
			// Chrome sometimes appends a lone separator. There's nothing to warn about.
			if j+1 < len(toks) || (op != ";" && op != "&") {
				skip(t.Start, len(src))
			}
			inv.Ignored = strings.TrimSpace(str.FoldLines(strings.Join(skipped, " ")))
			return inv, len(toks), true
		case Redirect:
			if j+1 < len(toks) && toks[j+1].Kind == Word {
				j++
			}
			skip(t.Start, toks[j].End)
		}
	}
	inv.Ignored = strings.TrimSpace(str.FoldLines(strings.Join(skipped, " ")))
	return inv, len(toks), true
}

func findCommand(toks []Token, i int, skip func(start, end int)) (at, next int, ok bool) {
	for i < len(toks) {
		t := toks[i]
		switch t.Kind {
		case Stop:
			return 0, i + 1, false
		case Redirect:
			if i+1 < len(toks) && toks[i+1].Kind == Word {
				i++
			}
			skip(t.Start, toks[i].End)
			i++
			continue
		}

		w, isWrap := wrappers[t.Text]
		if !isWrap || t.Quoted {
			return i, i + 1, true
		}

		var keep bool
		i, keep = skipWrapperTokens(toks, i+1, w, skip)
		if !keep {
			return 0, skipToNextSegment(toks, i), false
		}
	}
	return 0, len(toks), false
}

func skipWrapperTokens(toks []Token, i int, w wrapper, skip func(start, end int)) (int, bool) {
	p := wrapperParser{w: w}
	for i < len(toks) {
		t := toks[i]
		switch t.Kind {
		case Stop:
			return i, false
		case Redirect:
			if i+1 < len(toks) && toks[i+1].Kind == Word {
				i++
			}
			skip(t.Start, toks[i].End)
			i++
			continue
		}

		switch p.next(t.Text) {
		case stepAbort:
			return i + 1, false
		case stepCommand:
			return i, true
		default:
			i++
		}
	}
	return i, false
}

func skipToNextSegment(toks []Token, i int) int {
	for i < len(toks) {
		if toks[i].Kind == Stop {
			return i + 1
		}
		i++
	}
	return len(toks)
}
