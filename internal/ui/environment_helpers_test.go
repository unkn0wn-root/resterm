package ui

import "github.com/unkn0wn-root/resterm/internal/vars"

func testCatalog(set vars.EnvironmentSet) vars.Catalog {
	cat, _ := vars.NewCatalog(set)
	return cat
}

func testEnvCatalog(names ...string) vars.Catalog {
	set := make(vars.EnvironmentSet, len(names))
	for _, name := range names {
		set[name] = map[string]string{}
	}
	return testCatalog(set)
}

func testSelection(name string) vars.Selection {
	if name == "" {
		return vars.Selection{}
	}
	cat := testEnvCatalog(name)
	sel, _ := cat.Select(name, nil)
	return sel
}

func testEnv(name string) vars.Environment {
	if name == "" {
		env, _ := (vars.Catalog{}).Resolve(vars.Selection{})
		return env
	}
	cat := testEnvCatalog(name)
	sel, _ := cat.Select(name, nil)
	env, _ := cat.Resolve(sel)
	return env
}
