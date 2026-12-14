package intellisense

import (
	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/prompt"
)

func (ctx Context) PathRequest(root string) prompt.PathRequest {
	return prompt.PathRequest{
		Value:  ctx.Query,
		Suffix: ctx.Path.Suffix,
		Edit:   prompt.Edit{Start: ctx.Start, End: ctx.End},
		Spec:   ctx.Path.spec(root),
	}
}

func (ctx PathContext) spec(root string) prompt.PathSpec {
	filter, summary := files.AnyPathFilter(), "file"
	switch ctx.Kind {
	case PathRTS:
		filter, summary = files.KindPathFilter(files.KindScript), "RestermScript module"
	case PathGraphQL:
		filter, summary = files.KindPathFilter(files.KindGraphQL), "GraphQL file"
	case PathJSON:
		filter, summary = files.KindPathFilter(files.KindJSON), "JSON file"
	case PathScript:
		filter, summary = files.KindPathFilter(files.KindScript, files.KindJavaScript), "script file"
	case PathProto:
		filter, summary = files.KindPathFilter(files.KindProto), "proto file"
	}
	separators := prompt.SeparatorNone
	if ctx.List {
		separators = prompt.SeparatorPathList
	}
	return prompt.PathSpec{
		Root:        root,
		Files:       filter,
		FileSummary: summary,
		Separators:  separators,
		ExpandHome:  ctx.Home,
		Quote:       ctx.Quote,
	}
}

func (ctx Context) PathItems(items []prompt.Item) []Item {
	converted := make([]Item, 0, len(items))
	for _, item := range items {
		out := Item{
			Label:      item.Label,
			Summary:    item.Summary,
			Insert:     item.Edit.Text,
			CursorBack: item.Edit.CursorBack,
			Continue:   item.Continue,
		}
		if ctx.Path.Continues && item.Edit.CursorBack == 0 {
			out.Continue = true
		}
		// Add no space while entering a directory or completing the rest of the line.
		if item.Continue || !ctx.Path.Quote {
			out = out.WithoutTrailingSpace()
		}
		converted = append(converted, out)
	}
	return converted
}
