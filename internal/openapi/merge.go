package openapi

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const mergeSeparatorLine = "###\n"

var errAltersExisting = errors.New(
	"appending imported OpenAPI items would alter existing content. End the file with ### and retry",
)

type MergeOptions struct {
	HeaderComment string
	Warnings      []string
}

type MergeResult struct {
	Text         string
	Document     *restfile.Document
	RequestCount int
	MockCount    int
	Warnings     []string
}

// MergeIntoBuffer appends doc to existing and verifies the merged text parses with the old items unchanged.
func MergeIntoBuffer(path, existing string, doc *restfile.Document, opts MergeOptions) (MergeResult, error) {
	before := restparser.Parse(path, []byte(existing))
	if err := restparser.Check(before); err != nil {
		return MergeResult{}, fmt.Errorf("cannot insert into a document with parse errors. Fix them first: %w", err)
	}

	trimmed, mergeWarnings := deduplicateBufferVars(before, doc)
	if names, fileVar := overriddenNames(existing, trimmed); len(names) > 0 {
		fix := "declare " + strings.Join(names, ", ") + " in this file"
		// The only file variable the generator writes is the base URL.
		if fileVar {
			fix += " or rename the base variable"
		}
		return MergeResult{}, errors.New(fix + ". Inserting could change what existing requests send")
	}
	mergeWarnings = append(mergeWarnings, renameClashingRequests(before, trimmed)...)
	headerWarnings := appendUniqueStrings(nil, opts.Warnings)
	headerWarnings = appendUniqueStrings(headerWarnings, mergeWarnings)
	block, err := renderChecked(trimmed, restwriter.Options{
		HeaderComment: appendWarnings(opts.HeaderComment, headerWarnings),
	})
	if err != nil {
		return MergeResult{}, fmt.Errorf("render import block: %w. Nothing was inserted", err)
	}

	text := block
	if strings.TrimSpace(existing) != "" {
		if !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		text = existing + mergeSeparatorLine + block
	}
	after := restparser.Parse(path, []byte(text))
	if restparser.Check(after) != nil {
		return MergeResult{}, errAltersExisting
	}
	if len(after.Requests) != len(before.Requests)+len(doc.Requests) ||
		len(after.Mocks) != len(before.Mocks)+len(doc.Mocks) {
		return MergeResult{}, errors.New("the file ends inside an open /* comment. Close it and retry")
	}
	// preservedPrefix indexes after by the items of before, so the count check comes first.
	if !preservedPrefix(before, after) {
		return MergeResult{}, errAltersExisting
	}

	return MergeResult{
		Text:         text,
		Document:     after,
		RequestCount: len(doc.Requests),
		MockCount:    len(doc.Mocks),
		Warnings:     mergeWarnings,
	}, nil
}

func deduplicateBufferVars(before, doc *restfile.Document) (*restfile.Document, []string) {
	clone := *doc
	// A name the file declares keeps the file's value. A constant outranks every
	// scope, request variables included, so it is the value the requests see.
	constants := make(map[string]string, len(before.Constants))
	for _, c := range before.Constants {
		constants[vars.NameKey(c.Name)] = strings.TrimSpace(c.Value)
	}
	declared := indexVars(slices.Concat(before.Variables, before.Globals))
	maps.Copy(declared, constants)
	fileVars, warnings := filterVars(doc.Variables, declared)
	globals, globalWarnings := filterVars(doc.Globals, declared)
	warnings = append(warnings, globalWarnings...)
	clone.Variables = fileVars
	clone.Globals = globals
	clone.Requests = slices.Clone(doc.Requests)
	for i, r := range clone.Requests {
		kept, reqWarnings := filterVars(r.Variables, constants)
		if len(kept) == len(r.Variables) {
			continue
		}
		req := *r
		req.Variables = kept
		clone.Requests[i] = &req
		warnings = appendUniqueStrings(warnings, reqWarnings)
	}
	return &clone, warnings
}

// A file or global declaration outranks the environment, so declaring a name the file reads
// from there would change what its requests send, and where. block has already dropped the
// names the file declares, constants included. Any mention counts as a read, since
// templates, expressions and scripts reach a value in many ways.
func overriddenNames(existing string, block *restfile.Document) (names []string, fileVar bool) {
	read := func(name string) bool {
		// A dot does not join names, so vars.baseUrl reads baseUrl.
		mention := regexp.MustCompile(`(?i)(?:^|[^\pL\pN_-])` + regexp.QuoteMeta(name) + `(?:$|[^\pL\pN_-])`)
		return mention.MatchString(existing)
	}
	for _, v := range block.Variables {
		if read(v.Name) {
			names = append(names, v.Name)
			fileVar = true
		}
	}
	for _, v := range block.Globals {
		if read(v.Name) {
			names = append(names, v.Name)
		}
	}
	return names, fileVar
}

// run picks a request by name ignoring case, so an inserted request must not reuse a name the file has.
func renameClashingRequests(before, block *restfile.Document) []string {
	taken := make(map[string]bool, len(before.Requests))
	for _, r := range before.Requests {
		taken[vars.NameKey(r.Metadata.Name)] = true
	}
	var warnings []string
	block.Requests = slices.Clone(block.Requests)
	for i, r := range block.Requests {
		name := r.Metadata.Name
		if name == "" {
			continue
		}
		v := name
		for n := 2; taken[vars.NameKey(v)]; n++ {
			v = fmt.Sprintf("%s_%d", name, n)
		}
		taken[vars.NameKey(v)] = true
		if v != name {
			renamed := *r
			renamed.Metadata.Name = v
			block.Requests[i] = &renamed
			warnings = append(
				warnings,
				fmt.Sprintf("request %q renamed to %q. The file already has a request with that name", name, v),
			)
		}
	}
	return warnings
}

func indexVars(vs []restfile.Variable) map[string]string {
	out := make(map[string]string, len(vs))
	for _, v := range vs {
		out[vars.NameKey(v.Name)] = strings.TrimSpace(v.Value)
	}
	return out
}

func filterVars(src []restfile.Variable, existing map[string]string) ([]restfile.Variable, []string) {
	if len(src) == 0 {
		return nil, nil
	}
	out := make([]restfile.Variable, 0, len(src))
	var warnings []string
	for _, v := range src {
		prevVal, exists := existing[vars.NameKey(v.Name)]
		if !exists {
			out = append(out, v)
			continue
		}
		if prevVal != strings.TrimSpace(v.Value) {
			warnings = append(warnings, fmt.Sprintf(
				"variable %q is already declared in this file with a different value. Kept the file's declaration",
				v.Name,
			))
		}
	}
	return out, warnings
}

func preservedPrefix(before, after *restfile.Document) bool {
	for i, want := range before.Requests {
		got := after.Requests[i]
		if got.Method != want.Method || got.URL != want.URL || got.Metadata.Name != want.Metadata.Name {
			return false
		}
		if got.Body.Text != want.Body.Text {
			return false
		}
	}
	for i, want := range before.Mocks {
		got := after.Mocks[i]
		if got.Method != want.Method || got.Path != want.Path || got.Name != want.Name {
			return false
		}
		if !slices.EqualFunc(got.Responses, want.Responses, sameResponseBody) {
			return false
		}
	}
	return true
}

func sameResponseBody(got, want restfile.MockResponse) bool {
	return got.Body.Text == want.Body.Text
}
