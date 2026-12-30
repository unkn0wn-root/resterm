package intellisense

import "github.com/unkn0wn-root/resterm/internal/parser/requestline"

var methods = methodItems()

func methodItems() []Item {
	list := requestline.Methods()
	items := make([]Item, len(list))
	for i, m := range list {
		items[i] = Item{Label: m.Name, Summary: m.Summary}
	}
	return items
}

func IsMethodKeyword(token string) bool {
	_, ok := requestline.Lookup(token)
	return ok
}

type methodSource struct{}

func (methodSource) Provide(ctx Context, _ Scope) []Item {
	if ctx.Kind != KindMethod {
		return nil
	}
	return filter(methods, ctx.Query)
}
