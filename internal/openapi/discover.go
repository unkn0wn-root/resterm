package openapi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
)

const (
	discoverMaxDepth           = 8
	discoverMaxSpecs           = 200
	discoverMaxScanned         = 2000
	yamlScanInitBufBytes       = 16 << 10
	yamlScanMaxLineBytes       = 1 << 20
	maxLeadingWhitespaceToSkip = 4 << 10
	maxHeaderDecodeBytes       = 64 << 10
	maxYAMLAliasHops           = 16

	specExtYAML = ".yaml"
	specExtYML  = ".yml"
	specExtJSON = ".json"

	specKeyOpenAPI = "openapi"
	specKeySwagger = "swagger"
	specKeyInfo    = "info"
	specKeyTitle   = "title"
)

var utf8BOM = [...]byte{0xEF, 0xBB, 0xBF}

type DiscoverOptions struct {
	NoRecursive bool
}

type DiscoveredSpec struct {
	Path        string `json:"path"`
	RelPath     string `json:"rel_path"`
	SpecVersion string `json:"spec_version"`
	Title       string `json:"title,omitempty"`
}

func DiscoverSpecs(
	ctx context.Context,
	root string,
	opts DiscoverOptions,
) (specs []DiscoveredSpec, truncated bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	cleanRoot := filepath.Clean(root)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return nil, false, fmt.Errorf("stat discovery root: %w", err)
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("discovery root %s is not a directory", cleanRoot)
	}
	walkRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return nil, false, fmt.Errorf("resolve discovery root: %w", err)
	}

	s := specScanner{root: cleanRoot, walkRoot: walkRoot, maxDepth: discoverMaxDepth}
	if opts.NoRecursive {
		s.maxDepth = 0
	}
	if err := s.scan(ctx); err != nil {
		return nil, false, err
	}
	slices.SortFunc(s.specs, func(a, b DiscoveredSpec) int {
		return cmp.Compare(a.RelPath, b.RelPath)
	})
	return s.specs, s.truncated, nil
}

type specScanner struct {
	root      string
	walkRoot  string
	maxDepth  int
	scanned   int
	specs     []DiscoveredSpec
	truncated bool
}

// Level by level, so a deep folder cannot use up the scan budget before nearer ones are read.
func (s *specScanner) scan(ctx context.Context) error {
	dirs := []string{"."}
	for depth := 0; len(dirs) > 0; depth++ {
		var next []string
		for _, dir := range dirs {
			sub, err := s.scanDir(ctx, dir, depth)
			if err != nil || s.truncated {
				return err
			}
			next = append(next, sub...)
		}
		dirs = next
	}
	return nil
}

func (s *specScanner) scanDir(ctx context.Context, dir string, depth int) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.walkRoot, dir))
	if err != nil {
		if dir == "." {
			return nil, err
		}
		// A folder below the root that cannot be read is skipped.
		return nil, nil
	}
	var sub []string
	for _, d := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := filepath.Join(dir, d.Name())
		if d.IsDir() {
			if depth < s.maxDepth && !skipDiscoverDir(d.Name()) {
				sub = append(sub, rel)
			}
			continue
		}
		s.scanFile(d, rel)
		if s.truncated {
			return nil, nil
		}
	}
	return sub, nil
}

func (s *specScanner) scanFile(d fs.DirEntry, rel string) {
	if !isCandidateSpecExt(d.Name()) {
		return
	}
	fi, err := d.Info()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > parser.MaxSpecBytes {
		return
	}
	if s.scanned == discoverMaxScanned {
		s.truncated = true
		return
	}
	s.scanned++
	ver, title, ok := sniffSpecFile(filepath.Join(s.walkRoot, rel))
	if !ok {
		return
	}
	if len(s.specs) == discoverMaxSpecs {
		s.truncated = true
		return
	}
	s.specs = append(s.specs, DiscoveredSpec{
		Path:        filepath.Join(s.root, rel),
		RelPath:     filepath.ToSlash(rel),
		SpecVersion: ver,
		Title:       displayTitle(title),
	})
}

func skipDiscoverDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor"
}

func isCandidateSpecExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case specExtYAML, specExtYML, specExtJSON:
		return true
	default:
		return false
	}
}

func sniffSpecFile(p string) (version, title string, ok bool) {
	f, err := os.Open(p)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReader(io.LimitReader(f, parser.MaxSpecBytes))
	var bomOffset int64
	if bom, err := br.Peek(len(utf8BOM)); err == nil && slices.Equal(bom, utf8BOM[:]) {
		_, _ = br.Discard(len(utf8BOM))
		bomOffset = int64(len(utf8BOM))
	}

	isJSON := strings.EqualFold(filepath.Ext(p), specExtJSON)
	if !isJSON && !startsWithJSONObject(br) {
		return sniffYAMLSpec(br)
	}
	version, title, ok, syntaxErr := sniffJSONSpec(br)
	if !isJSON && syntaxErr {
		// Flow-style YAML stops the JSON decoder, so a small file is read again as YAML.
		if _, err := f.Seek(bomOffset, io.SeekStart); err == nil {
			if v, t, yok := sniffFlowYAML(f); yok {
				return v, t, true
			}
		}
	}
	return version, title, ok
}

func startsWithJSONObject(br *bufio.Reader) bool {
	// Peek only, so the YAML scan still sees the first line's indentation.
	buf, _ := br.Peek(maxLeadingWhitespaceToSkip)
	buf = bytes.TrimLeft(buf, " \t\r\n")
	return len(buf) > 0 && buf[0] == '{'
}

func sniffJSONSpec(r io.Reader) (version, title string, ok, syntaxErr bool) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", "", false, true
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim || delim != '{' {
		return "", "", false, true
	}

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return version, title, version != "", true
		}
		key, isStr := keyTok.(string)
		if !isStr {
			return version, title, version != "", true
		}
		switch key {
		case specKeyOpenAPI, specKeySwagger:
			var v string
			if err := dec.Decode(&v); err != nil {
				if isJSONSyntaxErr(err) {
					return version, title, version != "", true
				}
				continue
			}
			if v = strings.TrimSpace(v); isSpecVersion(v) {
				version = v
			}
		case specKeyInfo:
			var info struct {
				Title string `json:"title"`
			}
			if err := dec.Decode(&info); err != nil {
				if isJSONSyntaxErr(err) {
					return version, title, version != "", true
				}
				continue
			}
			title = strings.TrimSpace(info.Title)
		default:
			if err := skipJSONValue(dec); err != nil {
				return version, title, version != "", true
			}
		}
		if version != "" && title != "" {
			break
		}
	}
	return version, title, version != "", false
}

func isJSONSyntaxErr(err error) bool {
	var se *json.SyntaxError
	return errors.As(err, &se) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || (delim != '{' && delim != '[') {
		return nil
	}
	depth := 1
	for depth > 0 {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, isDelim := t.(json.Delim); isDelim {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

// The line scan gives the version and a fallback title, and the YAML decoder gives the exact one.
func sniffYAMLSpec(r io.Reader) (version, title string, ok bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, yamlScanInitBufBytes), yamlScanMaxLineBytes)

	s := yamlSniffer{infoIndent: -1}
	for sc.Scan() {
		if !s.feed(sc.Text()) {
			break
		}
	}
	return s.result()
}

type yamlSniffer struct {
	head        bytes.Buffer
	headFull    bool
	infoBuf     bytes.Buffer
	infoFull    bool
	captureInfo bool

	started     bool
	flow        bool
	explicitKey bool
	mapped      bool
	inInfo      bool
	infoDone    bool
	rootIndent  int
	infoIndent  int

	version string
	title   string
}

func (s *yamlSniffer) feed(raw string) bool {
	line := strings.TrimSpace(raw)
	indent := leadingSpaces(raw)

	switch {
	case isDocumentMarker(raw):
		if s.started {
			return false // only the first document describes the spec
		}
		rest := strings.TrimSpace(raw[3:])
		if rest != "" && rest[0] != '#' {
			if isFlowMappingStart(rest) {
				s.flow = true
				s.started = true
			} else if stripYAMLNodeProps(rest) != "" {
				return false // root node is not a mapping (e.g. "--- [1]" or "--- scalar")
			}
		}
	case line == "" || line[0] == '#' || raw[0] == '%':
	case s.flow:
		// A document in flow style is decoded whole, not read line by line.
	case !s.started && isFlowMappingStart(line):
		s.started, s.flow = true, true
	case !s.started && stripYAMLNodeProps(line) == "":
		// An anchor or tag line comes before the root node, so wait for the node.
	case !s.started || indent == s.rootIndent:
		if !s.started && isYAMLSequenceStart(line) {
			return false
		}
		if isYAMLExplicitKey(line) {
			if !s.started {
				s.started, s.rootIndent, s.explicitKey = true, indent, true
			} else if s.inInfo {
				s.inInfo, s.infoDone = false, true
			}
			break
		}
		key, val, isKey := splitYAMLKeyValue(line)
		if !isKey {
			if !s.started {
				return false
			}
			break
		}
		s.started, s.rootIndent = true, indent
		s.mapped = true
		if s.inInfo {
			s.inInfo, s.infoDone = false, true
		}
		switch key {
		case specKeyOpenAPI, specKeySwagger:
			if v := cleanYAMLScalar(val); isSpecVersion(v) {
				s.version = v
			}
		case specKeyInfo:
			if !s.infoDone {
				s.inInfo, s.infoIndent = true, -1
				s.captureInfo = s.headFull
			}
		}
	default:
		if !s.inInfo || s.title != "" {
			break
		}
		if s.infoIndent < 0 {
			s.infoIndent = indent
		}
		if key, val, isKey := splitYAMLKeyValue(line); isKey && key == specKeyTitle && indent == s.infoIndent {
			s.title = cleanYAMLScalar(val)
		}
	}

	if !s.infoDone {
		appendBoundedLine(&s.head, &s.headFull, raw)
	}
	if s.captureInfo && s.inInfo {
		appendBoundedLine(&s.infoBuf, &s.infoFull, raw)
	}
	if s.flow && s.headFull {
		return false
	}
	if s.version == "" {
		return true
	}
	if s.infoDone {
		return false
	}
	bufFull := s.headFull && (!s.captureInfo || s.infoFull)
	return !bufFull || s.title == ""
}

func (s *yamlSniffer) result() (version, title string, ok bool) {
	switch {
	case !s.mapped:
		if (!s.flow && !s.explicitKey) || s.headFull {
			return "", "", false
		}
		h, parsed := decodeSpecHead(s.head.Bytes())
		if !parsed || !isSpecVersion(h.version) {
			return "", "", false
		}
		return h.version, h.title, true
	case s.version == "":
		return "", "", false
	case s.infoDone || s.inInfo:
		var buf []byte
		switch {
		case !s.headFull:
			buf = s.head.Bytes()
		case s.captureInfo && !s.infoFull:
			buf = s.infoBuf.Bytes()
		}
		if len(buf) > 0 {
			if h, parsed := decodeSpecHead(buf); parsed {
				s.title = h.title
			}
		}
	}
	return s.version, s.title, true
}

func appendBoundedLine(buf *bytes.Buffer, full *bool, line string) {
	if *full {
		return
	}
	if buf.Len()+len(line)+1 > maxHeaderDecodeBytes {
		*full = true
		return
	}
	buf.WriteString(line)
	buf.WriteByte('\n')
}

// A marker starts at column 0, so an indented --- inside a block scalar is text.
func isDocumentMarker(line string) bool {
	if len(line) < 3 || line[:3] != "---" && line[:3] != "..." {
		return false
	}
	return len(line) == 3 || line[3] == ' ' || line[3] == '\t'
}

func stripYAMLNodeProps(s string) string {
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" || s[0] == '#' {
			return ""
		}
		if s[0] != '&' && s[0] != '!' {
			return s
		}
		i := 0
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		s = s[i:]
	}
}

func isFlowMappingStart(s string) bool {
	s = stripYAMLNodeProps(s)
	return s != "" && s[0] == '{'
}

func isYAMLSequenceStart(s string) bool {
	s = stripYAMLNodeProps(s)
	if s == "" {
		return false
	}
	return s[0] == '[' || s == "-" || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "-\t")
}

func isYAMLExplicitKey(s string) bool {
	s = stripYAMLNodeProps(s)
	return s == "?" || strings.HasPrefix(s, "? ") || strings.HasPrefix(s, "?\t")
}

func sniffFlowYAML(r io.Reader) (version, title string, ok bool) {
	data, err := io.ReadAll(io.LimitReader(r, maxHeaderDecodeBytes+1))
	if err != nil || len(data) > maxHeaderDecodeBytes {
		return "", "", false
	}
	h, parsed := decodeSpecHead(data)
	if !parsed || !isSpecVersion(h.version) {
		return "", "", false
	}
	return h.version, h.title, true
}

type specHead struct {
	version string
	title   string
}

// yaml.Node keeps an odd info or title value from failing the whole decode.
func decodeSpecHead(data []byte) (specHead, bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return specHead{}, false
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	root = derefYAMLNode(root)
	if root == nil || root.Kind != yaml.MappingNode {
		return specHead{}, false
	}

	ver := strings.TrimSpace(cmp.Or(
		yamlScalarString(yamlMappingLookup(root, specKeyOpenAPI)),
		yamlScalarString(yamlMappingLookup(root, specKeySwagger)),
	))
	var title string
	if info := yamlMappingLookup(root, specKeyInfo); info != nil {
		title = yamlScalarString(yamlMappingLookup(info, specKeyTitle))
	}
	return specHead{version: ver, title: title}, true
}

func derefYAMLNode(n *yaml.Node) *yaml.Node {
	for range maxYAMLAliasHops {
		if n == nil || n.Kind != yaml.AliasNode {
			return n
		}
		n = n.Alias
	}
	return nil
}

func yamlScalarString(n *yaml.Node) string {
	n = derefYAMLNode(n)
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

// yamlMappingLookup searches n (and transitive "<<" merge targets in YAML
// depth-first order) for key, visiting each AST node at most once so cyclic or
// high-fanout merge DAGs stay O(V+E).
func yamlMappingLookup(n *yaml.Node, key string) *yaml.Node {
	n = derefYAMLNode(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}

	var buf [8]*yaml.Node
	stack := append(buf[:0], n)
	var seen map[*yaml.Node]struct{}

	for len(stack) > 0 {
		cur := derefYAMLNode(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if seen != nil {
			if _, ok := seen[cur]; ok {
				continue
			}
			seen[cur] = struct{}{}
		}

		switch cur.Kind {
		case yaml.SequenceNode:
			for i := len(cur.Content) - 1; i >= 0; i-- {
				if item := derefYAMLNode(cur.Content[i]); item != nil && item.Kind == yaml.MappingNode {
					if _, ok := seen[item]; !ok {
						stack = append(stack, item)
					}
				}
			}
		case yaml.MappingNode:
			var merges []*yaml.Node
			for i := 0; i+1 < len(cur.Content); i += 2 {
				k := derefYAMLNode(cur.Content[i])
				v := cur.Content[i+1]
				if k == nil || k.Kind != yaml.ScalarNode {
					continue
				}
				if k.Tag == "!!merge" {
					merges = append(merges, v)
					continue
				}
				if k.Value == key {
					return derefYAMLNode(v)
				}
			}
			if len(merges) == 0 {
				continue
			}
			if seen == nil {
				seen = map[*yaml.Node]struct{}{cur: {}}
			}
			// Push in reverse so earlier merge entries are searched first.
			for i := len(merges) - 1; i >= 0; i-- {
				m := derefYAMLNode(merges[i])
				if m == nil || (m.Kind != yaml.MappingNode && m.Kind != yaml.SequenceNode) {
					continue
				}
				if _, ok := seen[m]; !ok {
					stack = append(stack, m)
				}
			}
		}
	}
	return nil
}

// Titles are printed to a terminal, so control characters are dropped.
func displayTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func isSpecVersion(v string) bool {
	return v != "" && '0' <= v[0] && v[0] <= '9'
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

// A plain key ends at a colon followed by white space, a quoted key at its closing quote.
func splitYAMLKeyValue(line string) (key, val string, ok bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return "", "", false
	}
	if q := s[0]; q == '"' || q == '\'' {
		end := findClosingYAMLQuote(s, q)
		if end < 0 {
			return "", "", false
		}
		rest, ok := strings.CutPrefix(strings.TrimLeft(s[end+1:], " \t"), ":")
		if !ok {
			return "", "", false
		}
		return s[1:end], strings.TrimSpace(rest), true
	}
	for i := range len(s) {
		if s[i] == ':' && (i == len(s)-1 || s[i+1] == ' ' || s[i+1] == '\t') {
			key = strings.TrimSpace(s[:i])
			return key, strings.TrimSpace(s[i+1:]), key != ""
		}
	}
	return "", "", false
}

func findClosingYAMLQuote(s string, q byte) int {
	for i := 1; i < len(s); i++ {
		if q == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] == q {
			if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i
		}
	}
	return -1
}

func cleanYAMLScalar(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] == '#' || raw == "|" || raw == ">" || raw[0] == '{' || raw[0] == '[' {
		return ""
	}
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		return strings.TrimSpace(raw[1 : len(raw)-1])
	}
	if idx := strings.Index(raw, " #"); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	return strings.Trim(raw, `"'`)
}
