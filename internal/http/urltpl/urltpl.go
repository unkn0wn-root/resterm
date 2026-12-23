package urltpl

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/vars"
)

const (
	tokenPrefix      = "rtpl_"
	tokenRandomBytes = 16
	tokenMaxAttempts = 8
)

// RawQuery returns the literal query component of a request target. Closed
// {{...}} templates are opaque, so delimiters inside them are not URL syntax.
func RawQuery(raw string) (string, bool) {
	q := outsideTemplate(raw, '?')
	f := outsideTemplate(raw, '#')
	if q < 0 || f >= 0 && f < q {
		return "", false
	}

	raw = raw[q+1:]
	if f = outsideTemplate(raw, '#'); f >= 0 {
		raw = raw[:f]
	}
	return raw, true
}

// ParseTargetQuery parses a request target without requiring the non-query
// portion to be a valid URL. Closed {{...}} templates remain opaque data.
func ParseTargetQuery(raw string) (map[string][]string, error) {
	q, ok := RawQuery(raw)
	if !ok {
		return map[string][]string{}, nil
	}

	state := newTemplateState(q)
	vals, err := url.ParseQuery(state.replace(q))
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(vals))
	for key, items := range vals {
		key = state.restore(key)
		for _, item := range items {
			out[key] = append(out[key], state.restore(item))
		}
	}
	return out, nil
}

func outsideTemplate(s string, sep byte) int {
	off := 0
	for _, ph := range vars.Placeholders(s) {
		if i := strings.IndexByte(s[off:ph[0]], sep); i >= 0 {
			return off + i
		}
		off = ph[1]
	}
	if i := strings.IndexByte(s[off:], sep); i >= 0 {
		return off + i
	}
	return -1
}

// PatchQuery keeps templates in raw intact. Keys and values are data and are
// encoded, so a value cannot become a template.
func PatchQuery(raw string, patch map[string]*string) (string, error) {
	if len(patch) == 0 {
		return raw, nil
	}

	state := newTemplateState(collectSources(raw, patch, nil)...)
	updated, err := patchQueryURL(state.replace(raw), patch)
	if err != nil {
		return "", err
	}
	return state.restore(updated), nil
}

// MergeQuery is PatchQuery for parameters with several values.
func MergeQuery(raw string, patch map[string][]string) (string, error) {
	if len(patch) == 0 {
		return raw, nil
	}

	state := newTemplateState(collectSources(raw, nil, patch)...)
	updated, err := mergeQueryURL(state.replace(raw), patch)
	if err != nil {
		return "", err
	}
	return state.restore(updated), nil
}

// queryOf reads the query a rewrite is about to re-encode. url.URL.Query drops
// pairs it cannot decode, which would delete them from the URL the caller gets
// back, so a malformed escape stops the rewrite instead.
func queryOf(u *url.URL) (url.Values, error) {
	return url.ParseQuery(u.RawQuery)
}

func patchQueryURL(raw string, patch map[string]*string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}

	vals, err := queryOf(parsed)
	if err != nil {
		return "", err
	}
	for key, val := range patch {
		if val == nil {
			vals.Del(key)
			continue
		}
		vals.Set(key, *val)
	}
	parsed.RawQuery = vals.Encode()
	return parsed.String(), nil
}

func mergeQueryURL(raw string, patch map[string][]string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}

	vals, err := queryOf(parsed)
	if err != nil {
		return "", err
	}
	for key, items := range patch {
		if len(items) == 0 {
			vals.Del(key)
			continue
		}
		vals.Del(key)
		for _, item := range items {
			vals.Add(key, item)
		}
	}
	parsed.RawQuery = vals.Encode()
	return parsed.String(), nil
}

type templateState struct {
	sources []string
	tokens  map[string]string
	byValue map[string]string
	nextID  int
}

func newTemplateState(sources ...string) *templateState {
	return &templateState{
		sources: sources,
		tokens:  make(map[string]string),
		byValue: make(map[string]string),
	}
}

func (s *templateState) replace(input string) string {
	var b strings.Builder
	last := 0
	for _, ph := range vars.Placeholders(input) {
		tpl := input[ph[0]:ph[1]]
		token, ok := s.byValue[tpl]
		if !ok {
			token = s.nextToken()
			s.tokens[token] = tpl
			s.byValue[tpl] = token
		}
		b.WriteString(input[last:ph[0]])
		b.WriteString(token)
		last = ph[1]
	}
	b.WriteString(input[last:])
	return b.String()
}

func (s *templateState) restore(input string) string {
	if len(s.tokens) == 0 {
		return input
	}

	keys := make([]string, 0, len(s.tokens))
	for key := range s.tokens {
		keys = append(keys, key)
	}

	sort.Slice(keys, func(i, j int) bool {
		return len(keys[i]) > len(keys[j])
	})

	out := input
	for _, key := range keys {
		out = strings.ReplaceAll(out, key, s.tokens[key])
	}
	return out
}

func (s *templateState) nextToken() string {
	for range tokenMaxAttempts {
		token, err := randomToken()
		if err == nil && s.tokenAvailable(token) {
			return token
		}
	}
	for {
		token := tokenPrefix + strconv.FormatInt(int64(s.nextID), 36) + "x"
		s.nextID++
		if s.tokenAvailable(token) {
			return token
		}
	}
}

func (s *templateState) tokenAvailable(token string) bool {
	if _, exists := s.tokens[token]; exists {
		return false
	}
	for _, src := range s.sources {
		if strings.Contains(src, token) {
			return false
		}
	}
	return true
}

func collectSources(raw string, patch map[string]*string, merge map[string][]string) []string {
	var sources []string
	if raw != "" {
		sources = append(sources, raw)
	}
	if len(patch) > 0 {
		for key, val := range patch {
			sources = append(sources, key)
			if val != nil {
				sources = append(sources, *val)
			}
		}
	}
	if len(merge) > 0 {
		for key, vals := range merge {
			sources = append(sources, key)
			sources = append(sources, vals...)
		}
	}
	return sources
}

func randomToken() (string, error) {
	buf := make([]byte, tokenRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return tokenPrefix + hex.EncodeToString(buf), nil
}
