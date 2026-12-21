package headless

import "github.com/unkn0wn-root/resterm/internal/vars"

func testCatalog(names ...string) vars.Catalog {
	set := make(vars.EnvironmentSet, len(names))
	for _, name := range names {
		set[name] = map[string]string{}
	}
	cat, _ := vars.NewCatalog(set)
	return cat
}

func testSelection(name string) vars.Selection {
	if name == "" {
		return vars.Selection{}
	}
	cat := testCatalog(name)
	sel, _ := cat.Select(name, nil)
	return sel
}
