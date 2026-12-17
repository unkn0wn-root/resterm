package openapi

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const untaggedFilterName = "untagged"

type OperationSet map[string]struct{}

func (s OperationSet) Has(op model.Operation) bool {
	_, ok := s[op.Key()]
	return ok
}

func (s OperationSet) Add(op model.Operation) {
	s[op.Key()] = struct{}{}
}

func (s OperationSet) Remove(op model.Operation) {
	delete(s, op.Key())
}

func (s OperationSet) Toggle(op model.Operation) {
	key := op.Key()
	if _, ok := s[key]; ok {
		delete(s, key)
		return
	}
	s[key] = struct{}{}
}

func (s OperationSet) Clone() OperationSet {
	return maps.Clone(s)
}

func (s OperationSet) Keys() []string {
	return slices.Sorted(maps.Keys(s))
}

// OperationFilter selects operations. A non-empty SelectedKeys overrides every other field.
type OperationFilter struct {
	Tags              []string
	Methods           []model.HTTPMethod
	PathPattern       string
	OperationIDs      []string
	Query             string
	IncludeDeprecated bool
	SelectedKeys      OperationSet
}

func (f OperationFilter) Validate() error {
	for _, m := range f.Methods {
		if m == "" || strings.IndexFunc(string(m), isNotToken) >= 0 {
			return fmt.Errorf("invalid HTTP method %q", m)
		}
	}
	if _, err := pathRegexp(f.PathPattern); err != nil {
		return fmt.Errorf("invalid path pattern %q: %w", f.PathPattern, path.ErrBadPattern)
	}
	return nil
}

func isNotToken(r rune) bool {
	return !httpguts.IsTokenRune(r)
}

func (f OperationFilter) apply(spec *model.Spec) *model.Spec {
	pathRE, pathErr := pathRegexp(f.PathPattern)
	match := func(op model.Operation) bool {
		if len(f.SelectedKeys) > 0 {
			return f.SelectedKeys.Has(op)
		}
		if op.Deprecated && !f.IncludeDeprecated {
			return false
		}
		if len(f.Tags) > 0 && !matchAnyTag(op.Tags, f.Tags) {
			return false
		}
		if len(f.Methods) > 0 && !matchAnyMethod(op.Method, f.Methods) {
			return false
		}
		// A pattern that fails Validate matches nothing.
		if pathErr != nil || pathRE != nil && !pathRE.MatchString(op.Path) {
			return false
		}
		if len(f.OperationIDs) > 0 && !matchAnyOpID(op, f.OperationIDs) {
			return false
		}
		if f.Query != "" && !matchQuery(op, f.Query) {
			return false
		}
		return true
	}
	out := *spec
	out.Operations = nil
	for _, op := range spec.Operations {
		if match(op) {
			out.Operations = append(out.Operations, op)
		}
	}
	return &out
}

func matchAnyTag(opTags, wantTags []string) bool {
	hasTag := false
	for _, raw := range opTags {
		if strings.TrimSpace(raw) != "" {
			hasTag = true
			break
		}
	}
	if !hasTag {
		return slices.ContainsFunc(wantTags, func(want string) bool {
			return strings.EqualFold(strings.TrimSpace(want), untaggedFilterName)
		})
	}
	for _, want := range wantTags {
		want = strings.TrimSpace(want)
		if want == "" {
			continue
		}
		for _, tag := range opTags {
			if strings.EqualFold(strings.TrimSpace(tag), want) {
				return true
			}
		}
	}
	return false
}

func matchAnyMethod(method model.HTTPMethod, want []model.HTTPMethod) bool {
	return slices.ContainsFunc(want, func(w model.HTTPMethod) bool {
		return strings.EqualFold(string(w), string(method))
	})
}

func pathRegexp(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	if !strings.ContainsAny(pattern, "*?[") {
		return regexp.Compile("(?i)" + regexp.QuoteMeta(pattern))
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	inClass := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\':
			i++
			writeGlobLiteral(&b, pattern[i])
		case inClass && c == ']':
			inClass = false
			b.WriteByte(c)
		case inClass && (c == '-' || c == '^'):
			b.WriteByte(c)
		case inClass:
			writeGlobLiteral(&b, c)
		case c == '[':
			inClass = true
			b.WriteByte(c)
		case c == '*':
			b.WriteString(".*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			writeGlobLiteral(&b, c)
		}
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}

func writeGlobLiteral(b *strings.Builder, c byte) {
	if c < utf8.RuneSelf && !unicode.IsLetter(rune(c)) && !unicode.IsDigit(rune(c)) {
		b.WriteByte('\\')
	}
	b.WriteByte(c)
}

func matchAnyOpID(op model.Operation, want []string) bool {
	eff := op.EffectiveID()
	if eff == "" {
		return false
	}
	return slices.ContainsFunc(want, func(id string) bool {
		return strings.EqualFold(eff, id)
	})
}

func matchQuery(op model.Operation, query string) bool {
	terms := strings.Fields(strings.ToLower(query))
	haystack := strings.ToLower(strings.Join([]string{
		string(op.Method),
		op.Path,
		op.ID,
		op.Summary,
		strings.Join(op.Tags, " "),
	}, " "))
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}
