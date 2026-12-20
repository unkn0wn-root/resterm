package rts

import (
	"slices"
	"testing"
)

func TestFileRefsInExpr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		src      string
		shadowed []string
		want     []FileRef
	}{
		{
			name: "plain json.file literal",
			src:  `json.file("_data/users.json")`,
			want: []FileRef{{Path: "_data/users.json", Static: true}},
		},
		{
			name: "rts and stdlib qualified and indexed forms",
			src:  `[rts.json.file("a.json"), stdlib.json["file"]("b.json"), rts["json"]["file"]("c.json"), json["file"]("d.json")]`,
			want: []FileRef{
				{Path: "a.json", Static: true},
				{Path: "b.json", Static: true},
				{Path: "c.json", Static: true},
				{Path: "d.json", Static: true},
			},
		},
		{
			name: "dynamic path reported as non-static",
			src:  `json.file("_data/" + env.name + ".json")`,
			want: []FileRef{{Static: false}},
		},
		{
			name: "calls inside try",
			src:  `(try json.file("opt.json")).value ?? (try json.file(path)).value`,
			want: []FileRef{{Path: "opt.json", Static: true}, {Static: false}},
		},
		{
			name:     "shadowed json namespace ignored while rts.json still matched",
			src:      `[json.file("ignored.json"), rts.json.file("kept.json")]`,
			shadowed: []string{"json"},
			want:     []FileRef{{Path: "kept.json", Static: true}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := FileRefsInExpr(tt.src, Pos{}, tt.shadowed...)
			for i := range got {
				got[i].Pos = Pos{}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestFileRefsInModuleRespectsLexicalShadowing(t *testing.T) {
	t.Parallel()

	src := `
export fn load(path) {
  let a = json.file("first.json")
  let dyn = json.file(path)
  if true {
    let json = {file: fn_other}
    let ignored = json.file("shadowed.json")
  }
  let after = json.file("after-block.json")
  let shadowedParam = helper("x")
  return [a, dyn, after, shadowedParam]
}

fn helper(json) {
  return json.file("param-shadow.json")
}
`
	got := FileRefsInModule(NewFile("mod.rts", []byte(src)))
	type item struct {
		path   string
		static bool
		line   int
	}
	var gotItems []item
	for _, r := range got {
		gotItems = append(gotItems, item{path: r.Path, static: r.Static, line: r.Pos.Line})
	}
	want := []item{
		{path: "first.json", static: true, line: 3},
		{path: "", static: false, line: 4},
		{path: "after-block.json", static: true, line: 9},
	}
	if !slices.Equal(gotItems, want) {
		t.Fatalf("got %#v, want %#v", gotItems, want)
	}
}
