package vars

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/str"
)

const (
	dotEnvDefaultName = "default"
)

type quoteMode int

const (
	quoteModeNone quoteMode = iota
	quoteModeSingle
	quoteModeDouble
)

// detection keeps JSON discovery stable by requiring names that intentionally look like .env files
func IsDotEnvPath(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	if strings.HasSuffix(base, ".json") {
		return false
	}
	return base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env")
}

func loadDotEnvEnvironment(path string) (envs EnvironmentSet, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, diag.WrapAsf(diag.ClassFilesystem, err, "open env file %s", path)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = diag.WrapAsf(diag.ClassFilesystem, closeErr, "close env file %s", path)
		}
	}()

	values, err := parseDotEnv(f, path)
	if err != nil {
		return nil, err
	}

	envName := deriveDotEnvName(values, path)
	if envName == "" {
		envName = dotEnvDefaultName
	}
	envs = make(EnvironmentSet, 1)
	envs[envName] = values
	return envs, nil
}

func parseDotEnv(r io.Reader, path string) (map[string]string, error) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	values := make(map[string]string)
	workspaceSeen := false
	lineNumber := 0
	for scanner.Scan() {
		// process lines in order so interpolation can only see keys defined above,
		// matching typical dotenv and keeping cycles obvious
		lineNumber++
		line := scanner.Text()
		if lineNumber == 1 {
			line = strings.TrimPrefix(line, str.BOM)
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}

		key, rawValue, err := parseDotEnvAssignment(trimmed, lineNumber)
		if err != nil {
			return nil, err
		}

		value, mode, err := parseDotEnvValue(rawValue, lineNumber)
		if err != nil {
			return nil, err
		}

		if mode != quoteModeSingle {
			// single quotes purposely stay literal
			// so a value such as '${TOKEN}' never surprises the reader by expanding
			value, err = expandDotEnvValue(value, values, lineNumber)
			if err != nil {
				return nil, err
			}
		}
		if isWorkspaceKey(key) {
			if workspaceSeen {
				return nil, diag.Newf(
					diag.ClassParse,
					"dotenv line %d: workspace defined multiple times",
					lineNumber,
				)
			}
			workspaceSeen = true
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, diag.WrapAsf(diag.ClassFilesystem, err, "read env file %s", path)
	}

	return values, nil
}

// DotEnvComments returns the non-empty byte ranges [start, end) of comments in
// a dotenv file in sorted, non-overlapping order, using the same rules as the
// dotenv loader.
func DotEnvComments(src string) [][2]int {
	var out [][2]int
	start := 0
	for line := range strings.SplitSeq(src, "\n") {
		if at := dotEnvLineCommentOffset(line, start == 0); at >= 0 {
			out = append(out, [2]int{start + at, start + len(line)})
		}
		start += len(line) + 1
	}
	return out
}

func dotEnvLineCommentOffset(line string, first bool) int {
	lead := 0
	if first && strings.HasPrefix(line, str.BOM) {
		lead = len(str.BOM)
	}
	lead += len(line[lead:]) - len(str.TrimLeft(line[lead:]))
	if lead >= len(line) {
		return -1
	}
	if line[lead] == '#' || line[lead] == ';' {
		return lead
	}

	eq := strings.IndexByte(line[lead:], '=')
	if eq < 0 {
		return -1
	}
	key := stripExportPrefix(line[lead : lead+eq])
	if strings.TrimSpace(key) == "" {
		return -1
	}

	off := lead + eq + 1
	for off < len(line) && (line[off] == ' ' || line[off] == '\t') {
		off++
	}
	if off >= len(line) {
		return -1
	}
	if quote := line[off]; quote == '"' || quote == '\'' {
		for i := off + 1; i < len(line); i++ {
			switch line[i] {
			case '\\':
				i++
			case quote:
				if at, ok := dotEnvTrailingComment(line[i+1:]); ok && at >= 0 {
					return i + 1 + at
				}
				return -1
			}
		}
		return -1
	}

	if at := inlineCommentOffset(line[off:]); at >= 0 {
		return off + at
	}
	return -1
}

func stripExportPrefix(s string) string {
	if len(s) > 6 && strings.EqualFold(s[:6], "export") && (s[6] == ' ' || s[6] == '\t') {
		return s[6:]
	}
	return s
}

func dotEnvTrailingComment(after string) (off int, valid bool) {
	at := len(after) - len(str.TrimLeft(after))
	if at >= len(after) {
		return -1, true
	}
	if after[at] == '#' || after[at] == ';' {
		return at, true
	}
	return -1, false
}

func parseDotEnvAssignment(line string, lineNumber int) (string, string, error) {
	line = strings.TrimSpace(stripExportPrefix(line))

	key, value, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", diag.Newf(
			diag.ClassParse,
			"dotenv line %d: expected KEY=value",
			lineNumber,
		)
	}

	key = strings.TrimSpace(key)
	if key == "" {
		return "", "", diag.Newf(diag.ClassParse, "dotenv line %d: missing key", lineNumber)
	}
	return key, value, nil
}

func parseDotEnvValue(raw string, lineNumber int) (string, quoteMode, error) {
	leadingTrimmed := strings.TrimLeft(raw, " \t")
	if leadingTrimmed == "" {
		return "", quoteModeNone, nil
	}

	switch leadingTrimmed[0] {
	case '"':
		value, err := parseQuotedValue(leadingTrimmed, quoteModeDouble, lineNumber)
		return value, quoteModeDouble, err
	case '\'':
		value, err := parseQuotedValue(leadingTrimmed, quoteModeSingle, lineNumber)
		return value, quoteModeSingle, err
	default:
		return stripInlineComment(leadingTrimmed), quoteModeNone, nil
	}
}

func parseQuotedValue(input string, mode quoteMode, lineNumber int) (string, error) {
	quote := byte('"')
	if mode == quoteModeSingle {
		quote = '\''
	}

	var b strings.Builder
	for i := 1; i < len(input); i++ {
		ch := input[i]
		if ch == '\\' {
			if i+1 >= len(input) {
				return "", diag.Newf(
					diag.ClassParse,
					"dotenv line %d: unfinished escape",
					lineNumber,
				)
			}
			i++
			next := input[i]
			if mode == quoteModeDouble {
				b.WriteByte(resolveDoubleQuoteEscape(next))
			} else {
				b.WriteByte(next)
			}
			continue
		}
		if ch == quote {
			if _, ok := dotEnvTrailingComment(input[i+1:]); !ok {
				return "", diag.Newf(
					diag.ClassParse,
					"dotenv line %d: unexpected content after quoted value",
					lineNumber,
				)
			}
			return b.String(), nil
		}
		b.WriteByte(ch)
	}
	return "", diag.Newf(
		diag.ClassParse,
		"dotenv line %d: unterminated quoted value",
		lineNumber,
	)
}

func inlineCommentOffset(value string) int {
	inWhitespace := false
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case ' ', '\t':
			inWhitespace = true
		case '#', ';':
			if i == 0 || inWhitespace {
				return i
			}
			inWhitespace = false
		default:
			inWhitespace = false
		}
	}
	return -1
}

func stripInlineComment(value string) string {
	if i := inlineCommentOffset(value); i >= 0 {
		value = value[:i]
	}
	return strings.TrimSpace(value)
}

func expandDotEnvValue(value string, resolved map[string]string, lineNumber int) (string, error) {
	// single pass keeps evaluation predictable and avoids repeated expansion which could mask typos.
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if ch == '\\' && i+1 < len(value) && value[i+1] == '$' {
			b.WriteByte('$')
			i++
			continue
		}
		if ch != '$' {
			b.WriteByte(ch)
			continue
		}
		if i+1 >= len(value) {
			b.WriteByte(ch)
			continue
		}
		if value[i+1] == '{' {
			end := strings.IndexByte(value[i+2:], '}')
			if end < 0 {
				return "", diag.Newf(
					diag.ClassParse,
					"dotenv line %d: missing closing brace for ${",
					lineNumber,
				)
			}
			end += i + 2
			name := strings.TrimSpace(value[i+2 : end])
			if name == "" {
				return "", diag.Newf(
					diag.ClassParse,
					"dotenv line %d: empty variable name",
					lineNumber,
				)
			}
			replacement, err := resolveDotEnvRef(name, resolved, lineNumber)
			if err != nil {
				return "", err
			}
			b.WriteString(replacement)
			i = end
			continue
		}
		if isDotEnvNameChar(value[i+1]) {
			j := i + 1
			for j < len(value) && isDotEnvNameChar(value[j]) {
				j++
			}
			name := value[i+1 : j]
			replacement, err := resolveDotEnvRef(name, resolved, lineNumber)
			if err != nil {
				return "", err
			}
			b.WriteString(replacement)
			i = j - 1
			continue
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}

func resolveDotEnvRef(name string, resolved map[string]string, lineNumber int) (string, error) {
	if value, ok := resolved[name]; ok {
		return value, nil
	}
	// allow OS envs fallbacks so sensitive values can stay outside the dotenv file and be passed at launch time
	if value, ok := lookupEnv(name); ok {
		return value, nil
	}
	return "", diag.Newf(
		diag.ClassParse,
		"dotenv line %d: variable %q is not defined",
		lineNumber,
		name,
	)
}

func isDotEnvNameChar(ch byte) bool {
	if ch >= 'a' && ch <= 'z' {
		return true
	}
	if ch >= 'A' && ch <= 'Z' {
		return true
	}
	if ch >= '0' && ch <= '9' {
		return true
	}
	return ch == '_'
}

func resolveDoubleQuoteEscape(ch byte) byte {
	switch ch {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case '0':
		return 0
	case '"':
		return '"'
	case '\\':
		return '\\'
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	default:
		return ch
	}
}

func deriveDotEnvName(values map[string]string, path string) string {
	// favor the workspace key so users can rename environments without touching filenames
	if name := workspaceName(values); name != "" {
		return name
	}

	base := filepath.Base(path)
	lower := strings.ToLower(base)
	switch {
	case lower == ".env":
		return dotEnvDefaultName
	case strings.HasPrefix(lower, ".env.") && len(base) > len(".env."):
		return strings.TrimSpace(base[len(".env."):])
	case strings.HasSuffix(lower, ".env") && len(base) > len(".env"):
		return strings.TrimSpace(base[:len(base)-len(".env")])
	}

	stem := strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	if stem == "" || strings.EqualFold(stem, ".env") {
		return dotEnvDefaultName
	}
	return stem
}

func workspaceName(values map[string]string) string {
	for key, value := range values {
		if isWorkspaceKey(key) {
			trimmed := strings.TrimSpace(value)
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func isWorkspaceKey(key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), "workspace")
}
