package openapiexplorer

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

const (
	modalMaxErrLines    = 3
	modalPathWrapMinRem = 12
)

func modalWrappedBudget(text string, contentW, room int) (lines []string, padAfter bool) {
	if text == "" || room <= 0 {
		return nil, false
	}
	lines = wrapModalText(text, contentW, min(room, modalMaxErrLines))
	return lines, len(lines)+1 <= room
}

// wrapModalText wraps plain text to width across at most maxLines lines,
// breaking long path/URL tokens on slash boundaries before hard-wrapping.
func wrapModalText(text string, width, maxLines int) []string {
	text = strings.TrimSpace(text)
	if text == "" || width <= 0 || maxLines <= 0 {
		return nil
	}
	if maxLines == 1 || ansi.StringWidth(text) <= width {
		return []string{truncateLine(text, width)}
	}

	words := strings.Fields(text)
	lines := make([]string, 0, min(maxLines, len(words)))
	cur := ""
	curW := 0

	for i := 0; i < len(words); i++ {
		if len(lines) == maxLines-1 {
			rest := strings.Join(words[i:], " ")
			if cur != "" {
				rest = cur + " " + rest
			}
			return append(lines, truncateLine(rest, width))
		}

		tok := words[i]
		tokW := ansi.StringWidth(tok)

		if cur == "" {
			if tokW <= width {
				cur, curW = tok, tokW
				continue
			}
			head, rest := splitLongToken(tok, width)
			lines = append(lines, head)
			if rest != "" {
				words[i] = rest
				i--
			}
			continue
		}

		if curW+1+tokW <= width {
			cur += " " + tok
			curW += 1 + tokW
			continue
		}

		// Split long path/URL tokens across lines at a slash so the first line stays balanced.
		rem := width - curW - 1
		if rem >= modalPathWrapMinRem && strings.ContainsAny(tok, `/\`) {
			if head, rest := splitPathToken(tok, rem); head != "" {
				lines = append(lines, cur+" "+head)
				cur, curW = "", 0
				if rest != "" {
					words[i] = rest
					i--
				}
				continue
			}
		}

		lines = append(lines, cur)
		cur, curW = "", 0
		i--
	}

	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func truncateLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if width <= ansi.StringWidth(truncEllipsis) {
		return ansi.Truncate(s, width, "")
	}
	return ansi.Truncate(s, width, truncEllipsis)
}

func truncateLeft(s string, maxW int, prefix string) string {
	if maxW <= 0 {
		return ""
	}
	w := ansi.StringWidth(s)
	if w <= maxW {
		return s
	}
	pw := ansi.StringWidth(prefix)
	if maxW <= pw {
		return ansi.Truncate(prefix, maxW, "")
	}
	cut := w - (maxW - pw)
	out := ansi.TruncateLeft(s, cut, prefix)
	for ansi.StringWidth(out) > maxW && cut < w {
		cut++
		out = ansi.TruncateLeft(s, cut, prefix)
	}
	return out
}

func splitPathToken(tok string, maxW int) (head, rest string) {
	if maxW <= 0 {
		return "", tok
	}
	if ansi.StringWidth(tok) <= maxW {
		return tok, ""
	}
	best := 0
	w, off, state := 0, 0, -1
	for rem := tok; len(rem) > 0; {
		var gr string
		gr, rem, _, state = uniseg.FirstGraphemeClusterInString(rem, state)
		gw := ansi.StringWidth(gr)
		if w+gw > maxW {
			break
		}
		w += gw
		off += len(gr)
		if gr == "/" || gr == `\` {
			best = off
		}
	}
	if best == 0 {
		return "", tok
	}
	return tok[:best], tok[best:]
}

func splitLongToken(tok string, maxW int) (head, rest string) {
	if maxW <= 0 {
		return "", tok
	}
	if head, rest = splitPathToken(tok, maxW); head != "" {
		return head, rest
	}
	w, off, state := 0, 0, -1
	for rem := tok; len(rem) > 0; {
		var gr string
		gr, rem, _, state = uniseg.FirstGraphemeClusterInString(rem, state)
		gw := ansi.StringWidth(gr)
		if w+gw > maxW && off > 0 {
			break
		}
		w += gw
		off += len(gr)
		if w >= maxW {
			break
		}
	}
	return tok[:off], tok[off:]
}

func clampLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n")
}

func clampDimensions(s string, maxW, maxH int) string {
	if maxW <= 0 || maxH <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxH {
		lines = lines[:maxH]
	}
	for i, line := range lines {
		if ansi.StringWidth(line) > maxW {
			lines[i] = ansi.Truncate(line, maxW, "")
		}
	}
	return strings.Join(lines, "\n")
}
