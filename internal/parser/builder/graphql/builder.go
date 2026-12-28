package graphql

import (
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type Builder struct {
	enabled          bool
	operation        string
	collectVariables bool
	query            source
	variables        source
}

type source struct {
	lines []string
	file  string
}

func (s *source) add(line string, forceInline bool) {
	if file, ok := bodyref.Parse(line, forceInline); ok {
		*s = source{file: file}
		return
	}
	s.lines = append(s.lines, line)
}

// Inline text overrides a file reference. Blank lines don't.
func (s *source) content() (text, file string) {
	if text = strings.TrimSpace(strings.Join(s.lines, "\n")); text != "" {
		return text, ""
	}
	return "", s.file
}

func New() *Builder {
	return &Builder{}
}

func (b *Builder) HandleDirective(name directive.Name, rest string) (handled, reset bool, err error) {
	switch name {
	case directive.GraphQL:
		reset, err := b.toggle(strings.TrimSpace(rest))
		return true, reset, err
	case directive.GraphQLOperation:
		if b.enabled {
			b.operation = rest
		}
		return b.enabled, false, nil
	case directive.Variables:
		if !b.enabled {
			return false, false, nil
		}
		b.collectVariables = true
		b.variables = source{}
		if rest = strings.TrimSpace(rest); rest != "" {
			b.variables.add(rest, false)
		}
		return true, false, nil
	case directive.Query:
		if !b.enabled {
			return false, false, nil
		}
		b.collectVariables = false
		b.query = source{}
		if rest = strings.TrimSpace(rest); rest != "" {
			b.query.add(rest, false)
		}
		return true, false, nil
	}
	return false, false, nil
}

func (b *Builder) toggle(rest string) (reset bool, err error) {
	on, ok := directive.ParseToggle(rest)
	if !ok {
		return false, fmt.Errorf("invalid @graphql %q: expected true or false", rest)
	}
	if !on {
		*b = Builder{}
	}
	b.enabled = on
	return !on, nil
}

func (b *Builder) HandleBodyLine(line string, forceInline bool) bool {
	if !b.enabled {
		return false
	}
	if b.collectVariables {
		b.variables.add(line, forceInline)
	} else {
		b.query.add(line, forceInline)
	}
	return true
}

func (b *Builder) Finalize(existingMime string) (*restfile.GraphQLBody, string, bool) {
	if !b.enabled {
		return nil, existingMime, false
	}

	gql := &restfile.GraphQLBody{OperationName: strings.TrimSpace(b.operation)}
	gql.Query, gql.QueryFile = b.query.content()
	gql.Variables, gql.VariablesFile = b.variables.content()

	mime := existingMime
	if mime == "" {
		mime = "application/json"
	}
	return gql, mime, true
}
