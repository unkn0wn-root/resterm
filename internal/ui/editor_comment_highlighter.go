package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/files"
	js "github.com/unkn0wn-root/resterm/internal/parser/javascript"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// commentRuneStyler colors only the comments of a file. Nothing in it is a
// request, even when a line looks like one.
type commentRuneStyler struct {
	find  commentFinder
	style lipgloss.Style
	lines map[int][][2]int // rune ranges per line
	cache map[int]lineCache
}

// commentFinder returns the non-empty byte ranges [start, end) of the comments
// in src in sorted, non-overlapping order.
type commentFinder func(src string) [][2]int

func newCommentRuneStyler(find commentFinder, color lipgloss.Color) *commentRuneStyler {
	return &commentRuneStyler{
		find:  find,
		style: lipgloss.NewStyle().Foreground(color),
		lines: make(map[int][][2]int),
		cache: make(map[int]lineCache),
	}
}

// commentFinderFor returns nil for a file without comments that resterm knows.
func commentFinderFor(path string) commentFinder {
	if vars.IsDotEnvPath(path) {
		return vars.DotEnvComments
	}
	switch kind, _ := files.ClassifyWorkspace(path); kind {
	case files.KindGraphQL:
		return graphQLComments
	case files.KindJavaScript:
		return js.Comments
	case files.KindProto:
		return protoComments
	default:
		return nil
	}
}

func (s *commentRuneStyler) SetSource(source string) {
	clear(s.lines)
	clear(s.cache)
	comments := s.find(source)
	start, no := 0, 0
	for line := range strings.SplitSeq(source, "\n") {
		if len(comments) == 0 {
			break
		}
		end := start + len(line)
		at, col := start, 0 // the same place in bytes and in runes
		for len(comments) > 0 && comments[0][0] < end {
			if comments[0][1] <= start {
				comments = comments[1:]
				continue
			}
			from, to := max(comments[0][0], start), min(comments[0][1], end)
			first := col + utf8.RuneCountInString(source[at:from])
			at, col = to, first+utf8.RuneCountInString(source[from:to])
			if first < col {
				s.lines[no] = append(s.lines[no], [2]int{first, col})
			}
			if comments[0][1] > end {
				break // it goes on below
			}
			comments = comments[1:]
		}
		start = end + 1
		no++
	}
}

func (s *commentRuneStyler) StylesForLine(line []rune, idx int) []lipgloss.Style {
	ranges := s.lines[idx]
	if len(line) == 0 || len(ranges) == 0 {
		delete(s.cache, idx)
		return nil
	}

	lineHash := hashRunes(line)
	if cached, ok := s.cache[idx]; ok && cached.computed && cached.hash == lineHash &&
		cached.length == len(line) {
		return cached.styles
	}

	p := stylePainter{n: len(line)}
	for _, r := range ranges {
		p.paint(r[0], min(r[1], len(line)), s.style)
	}
	s.cache[idx] = lineCache{hash: lineHash, length: len(line), computed: true, styles: p.styles}
	return p.styles
}

func protoComments(src string) [][2]int {
	var out [][2]int
	for i := 0; i < len(src); {
		rest := src[i:]
		switch {
		case strings.HasPrefix(rest, "//"):
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			out = append(out, [2]int{i, i + n})
			i += n
		case strings.HasPrefix(rest, "/*"):
			n := len(rest)
			if end := strings.Index(rest[2:], "*/"); end >= 0 {
				n = 2 + end + 2
			}
			out = append(out, [2]int{i, i + n})
			i += n
		case rest[0] == '"', rest[0] == '\'':
			i += singleLineStringLen(rest, rest[0])
		default:
			i++
		}
	}
	return out
}

func graphQLComments(src string) [][2]int {
	var out [][2]int
	for i := 0; i < len(src); {
		rest := src[i:]
		switch {
		case rest[0] == '#':
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			out = append(out, [2]int{i, i + n})
			i += n
		case strings.HasPrefix(rest, `"""`):
			i += graphQLBlockStringLen(rest)
		case rest[0] == '"':
			i += singleLineStringLen(rest, '"')
		default:
			i++
		}
	}
	return out
}

// graphQLBlockStringLen returns the length of the """ string that s starts
// with. The only escape in it is \""".
func graphQLBlockStringLen(s string) int {
	n := 3
	for {
		i := strings.Index(s[n:], `"""`)
		if i < 0 {
			return len(s)
		}
		n += i + 3
		if s[n-4] != '\\' {
			return n
		}
	}
}

// singleLineStringLen returns the length of a quoted string starting with
// quote. It ends at the line break if the closing quote is missing.
func singleLineStringLen(s string, quote byte) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case quote:
			return i + 1
		case '\n':
			return i
		}
	}
	return len(s)
}
