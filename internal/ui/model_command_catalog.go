package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/helpdoc"
	"github.com/unkn0wn-root/resterm/internal/prompt"
)

// usage is only set when it adds argument hints beyond the plain name.
type exCommandDef struct {
	kind     exCommandKind
	name     string
	aliases  []string
	usage    string
	argHints []prompt.Item
	summary  string
	hasArgs  bool
	noBang   bool
}

// anyArgs is the maxArgs of a subcommand that parses its own flags.
const anyArgs = -1

// args holds full usage text. hint shortens it for the picker.
type subCommandDef struct {
	name     string
	args     string
	hint     string
	argHints []prompt.Item
	summary  string
	maxArgs  int
}

func (d subCommandDef) acceptsArgs() bool { return d.maxArgs != 0 }

func (d subCommandDef) tooManyArgs(n int) bool { return d.maxArgs != anyArgs && n > d.maxArgs }

type exCatalog struct {
	defs   []exCommandDef
	mock   []subCommandDef
	record []subCommandDef
}

const mockStartUsage = "[[--addr|-a] <host:port>] [(--source|-s <file[,file]>)... | [--recursive|-r] [--all]]"

var mockStartHints = []prompt.Item{
	{Label: "--addr|-a <host:port>", Summary: "Alternative to positional address"},
	{Label: "--source|-s <file[,file]>", Summary: "Repeat or use commas; no -r/--all"},
	{Label: "--recursive|-r", Summary: "Include subdirectories; no --source"},
	{Label: "--all", Summary: "Whole workspace; no --source"},
}

const recordStartUsage = "--upstream <origin> [--listen <host:port>] [limit, redaction, and filter flags]"

var recordStartHints = []prompt.Item{
	{Label: "--upstream <origin>", Summary: "HTTP(S) server to forward to (required)"},
	{Label: "--listen <host:port>", Summary: "Local listen address"},
	{Label: "--max-entries|--max-bytes|--body-limit", Summary: "Capture limits"},
	{Label: "--redact-header|--redact-field", Summary: "Additional secret names (repeatable)"},
	{Label: "--skip|--only <[METHOD ]path>", Summary: "Capture filters in mock path syntax (repeatable)"},
}

var openAPIHints = []prompt.Item{
	{Label: "--header|-H \"Name: Value\"", Summary: "Header for a URL spec (repeatable)"},
	{Label: "--resolve-refs", Summary: "Resolve external $ref references"},
}

var exCommands = exCatalog{
	defs: []exCommandDef{
		{kind: exCommandWrite, name: "write", aliases: []string{"w"}, summary: "Save the current file"},
		{
			kind: exCommandQuit, name: "quit", aliases: []string{"q", "qa", "qall"},
			usage: "quit[!]", summary: "Quit; ! discards unsaved changes",
		},
		{kind: exCommandWriteQuit, name: "wq", summary: "Save and quit"},
		{
			kind: exCommandExit, name: "exit", aliases: []string{"x", "xit"},
			summary: "Save changes when needed, then quit",
		},
		{
			kind: exCommandEdit, name: "edit", aliases: []string{"e"},
			usage: "edit [path]", summary: "Open a file or workspace", hasArgs: true,
		},
		{
			kind: exCommandHelp, name: "help", aliases: []string{"h", "man"},
			usage: "help [topic]", summary: "Open embedded help", hasArgs: true,
		},
		{kind: exCommandNoHighlight, name: "nohlsearch", aliases: []string{"noh"}, summary: "Clear search highlights"},
		{
			kind: exCommandDiagnostics, name: "diagnostics", usage: "diagnostics [on|off|next|prev]",
			summary: "Show, navigate, or toggle editor diagnostics", hasArgs: true, noBang: true,
		},
		{
			kind: exCommandMock, name: "mock",
			usage: "mock [command]", summary: "Control the workspace mock server", hasArgs: true, noBang: true,
		},
		{
			kind: exCommandRecord, name: "record",
			usage: "record [command]", summary: "Record traffic as requests or mocks", hasArgs: true, noBang: true,
		},
		{
			kind: exCommandDocs, name: "docs",
			usage: "docs [topic]", summary: "Open web documentation", hasArgs: true, noBang: true,
		},
		{
			kind:     exCommandOpenAPI,
			name:     "openapi",
			usage:    "openapi [path|url] [flags]",
			argHints: openAPIHints,
			summary:  "Explore and import an OpenAPI/Swagger spec",
			hasArgs:  true,
			noBang:   true,
		},
	},
	mock: []subCommandDef{
		{name: "status", summary: "Show server address and counters"},
		{
			name: "start", args: mockStartUsage, argHints: mockStartHints,
			hint: "[host:port] [flags]", summary: "Start the mock server", maxArgs: anyArgs,
		},
		{name: "stop", summary: "Stop the mock server"},
		{
			name: "restart", args: mockStartUsage, argHints: mockStartHints,
			hint: "[host:port] [flags]", summary: "Restart with another address or scope", maxArgs: anyArgs,
		},
		{name: "logs", summary: "Open the request log"},
		{name: "clear", summary: "Clear request logs and verification journal"},
		{name: "reset", args: "[sequence]", summary: "Reset all or one response sequence", maxArgs: 1},
		{name: "verify", summary: "Check active @expect declarations"},
		{name: "capture", summary: "Capture the focused response as a mock"},
	},
	record: []subCommandDef{
		{name: "status", summary: "Show recorder state and counters"},
		{
			name: "start", args: recordStartUsage, argHints: recordStartHints,
			hint: "--upstream <origin> [flags]", summary: "Start the recording proxy", maxArgs: anyArgs,
		},
		{name: "list", summary: "Open the recorded traffic list"},
		{name: "stop", summary: "Stop the recording proxy"},
		{name: "clear", summary: "Discard the stopped session and its captures"},
		{name: "as-request", args: "[id|all]", summary: "Insert recordings as requests", maxArgs: 1},
		{name: "as-mock", args: "[id|all]", summary: "Insert recordings as mock scenarios", maxArgs: 1},
	},
}

func (d exCommandDef) label() string {
	label := d.name
	if d.usage != "" {
		label = d.usage
	}
	if len(d.aliases) == 0 {
		return label
	}

	aliases := make([]string, len(d.aliases))
	for i, alias := range d.aliases {
		aliases[i] = ":" + alias
	}
	return label + " (" + strings.Join(aliases, ", ") + ")"
}

// label goes in the picker, where it shares the row with the summary. usage is
// the full grammar, also used as the argument hint when there are no argHints.
func (d subCommandDef) label() string { return joinArgs(d.name, cmp.Or(d.hint, d.args)) }

func (d subCommandDef) usage() string { return joinArgs(d.name, d.args) }

func joinArgs(name, args string) string {
	if args == "" {
		return name
	}
	return name + " " + args
}

func (c exCatalog) Parse(input string) exCommand {
	line := prompt.Lex(input)
	if line.Unclosed != 0 {
		return exCommand{kind: exCommandInvalid, err: fmt.Errorf("unclosed %q quote", line.Unclosed)}
	}
	fields := line.Values()
	if len(fields) == 0 {
		return exCommand{kind: exCommandEmpty}
	}

	bang := strings.HasSuffix(fields[0], "!")
	def, ok := c.Lookup(commandName(fields[0]))
	if !ok || (bang && def.noBang) {
		return exCommand{kind: exCommandUnknown, name: strings.Join(fields, " ")}
	}
	if !def.hasArgs && len(fields) > 1 {
		return exCommand{kind: exCommandTrailing, name: strings.Join(fields[1:], " ")}
	}
	return exCommand{kind: def.kind, bang: bang, args: fields[1:]}
}

// Lookup expects a lowercase name without its bang suffix.
func (c exCatalog) Lookup(name string) (exCommandDef, bool) {
	for _, def := range c.defs {
		if name == def.name || slices.Contains(def.aliases, name) {
			return def, true
		}
	}
	return exCommandDef{}, false
}

func commandName(token string) string {
	return strings.ToLower(strings.TrimSuffix(token, "!"))
}

type lineBody struct {
	text  string
	start int
	end   int
}

func commandBody(input string) lineBody {
	text, start, end := prompt.Body(input)
	return lineBody{text: text, start: start, end: end}
}

func (b lineBody) item(label, summary, replacement string) prompt.Item {
	return prompt.Item{
		Label:   label,
		Summary: summary,
		Edit:    prompt.Edit{Start: b.start, End: b.end, Text: replacement},
	}
}

func (c exCatalog) Suggestions(input string) []prompt.Item {
	body := commandBody(input)
	head, rest, typed := cutSpace(body.text)
	if !typed {
		return c.commandSuggestions(body)
	}

	def, ok := c.Lookup(commandName(head))
	if !ok {
		return nil
	}
	switch def.kind {
	case exCommandHelp, exCommandDocs:
		return topicSuggestions(body, def.name, rest)
	case exCommandMock:
		return subSuggestions(body, "mock", c.mock, rest)
	case exCommandRecord:
		return subSuggestions(body, "record", c.record, rest)
	case exCommandDiagnostics:
		var items []prompt.Item
		for _, action := range [...]struct{ name, summary string }{
			{name: "on", summary: "Enable diagnostics for this session"},
			{name: "off", summary: "Disable diagnostics for this session"},
			{name: "next", summary: "Jump to the next diagnostic"},
			{name: "prev", summary: "Jump to the previous diagnostic"},
		} {
			if strings.HasPrefix(action.name, rest) {
				label := "diagnostics " + action.name
				items = append(items, body.item(label, action.summary, label))
			}
		}
		return items
	default:
		if len(def.argHints) == 0 {
			return nil
		}
		return hintItems(body, def.usage, def.argHints)
	}
}

// Mock and Record expect a lowercase subcommand name.
func (c exCatalog) Mock(name string) (subCommandDef, bool) { return lookupSub(c.mock, name) }

func (c exCatalog) Record(name string) (subCommandDef, bool) { return lookupSub(c.record, name) }

func lookupSub(defs []subCommandDef, name string) (subCommandDef, bool) {
	for _, def := range defs {
		if def.name == name {
			return def, true
		}
	}
	return subCommandDef{}, false
}

func subNames(defs []subCommandDef) []string {
	names := make([]string, len(defs))
	for i, def := range defs {
		names[i] = def.name
	}
	return names
}

func (c exCatalog) commandSuggestions(body lineBody) []prompt.Item {
	filter := commandName(strings.TrimSpace(body.text))
	out := make([]prompt.Item, 0, len(c.defs))
	for _, def := range c.defs {
		if filter != "" && !def.matches(filter) {
			continue
		}
		insert := def.name
		if def.hasArgs {
			insert += " "
		}
		out = append(out, body.item(def.label(), def.summary, insert))
	}
	return out
}

func topicSuggestions(body lineBody, command, filter string) []prompt.Item {
	topics := helpdoc.Suggest(filter)
	out := make([]prompt.Item, 0, len(topics))
	for _, topic := range topics {
		out = append(out, body.item(topic.ID, topic.Summary, command+" "+topic.ID))
	}
	return out
}

// Option hints leave the input unchanged when selected.
func subSuggestions(body lineBody, command string, defs []subCommandDef, rest string) []prompt.Item {
	head, _, typing := cutSpace(rest)
	name := strings.ToLower(head)
	if typing {
		def, ok := lookupSub(defs, name)
		if !ok || !def.acceptsArgs() {
			return nil
		}
		if len(def.argHints) == 0 {
			return []prompt.Item{body.item(def.usage(), "", body.text)}
		}
		return hintItems(body, def.label(), def.argHints)
	}

	out := make([]prompt.Item, 0, len(defs))
	for _, def := range defs {
		if name != "" && !strings.Contains(def.name, name) {
			continue
		}
		insert := command + " " + def.name
		if def.acceptsArgs() {
			insert += " "
		}
		out = append(out, body.item(def.label(), def.summary, insert))
	}
	return out
}

// hintItems lists usage and option hints. Each leaves the input unchanged when selected.
func hintItems(body lineBody, label string, hints []prompt.Item) []prompt.Item {
	items := []prompt.Item{body.item(label, "", body.text)}
	for _, hint := range hints {
		items = append(items, body.item(hint.Label, hint.Summary, body.text))
	}
	return items
}

// cutSpace splits the first word off s. Anything after that word counts,
// including a lone trailing space.
func cutSpace(s string) (head, rest string, found bool) {
	idx := strings.IndexFunc(s, unicode.IsSpace)
	if idx < 0 {
		return s, "", false
	}
	return s[:idx], s[idx+1:], true
}

func (d exCommandDef) matches(filter string) bool {
	if strings.Contains(d.name, filter) {
		return true
	}
	for _, alias := range d.aliases {
		if strings.Contains(alias, filter) {
			return true
		}
	}
	return false
}
