package rts

import "strings"

const (
	jsonFileMethod  = "file"
	jsonNamespace   = "json"
	rtsNamespace    = "rts"
	stdlibNamespace = "stdlib"
)

type FileRef struct {
	Path   string
	Static bool
	Pos    Pos
}

func FileRefsInExpr(src string, at Pos, shadowed ...string) []FileRef {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil
	}
	ex, err := ParseExpr(src, at)
	if err != nil {
		return nil
	}

	w := newFileRefWalker(shadowed)
	w.walkExpr(ex)
	return w.refs
}

func ModuleName(f *File) string {
	if f == nil || strings.TrimSpace(string(f.src)) == "" {
		return ""
	}
	mod, err := ParseModule(f)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(mod.Name)
}

func FileRefsInModule(f *File, shadowed ...string) []FileRef {
	if f == nil || strings.TrimSpace(string(f.src)) == "" {
		return nil
	}
	mod, err := ParseModule(f)
	if err != nil {
		return nil
	}

	w := newFileRefWalker(shadowed)
	w.walkStmts(mod.Stmts)
	return w.refs
}

type fileRefWalker struct {
	shadow map[string]int
	refs   []FileRef
}

func newFileRefWalker(shadowed []string) *fileRefWalker {
	var sh map[string]int
	if len(shadowed) > 0 {
		sh = make(map[string]int, len(shadowed))
		for _, name := range shadowed {
			if name = strings.TrimSpace(name); name != "" {
				sh[name]++
			}
		}
	}
	return &fileRefWalker{shadow: sh}
}

func (w *fileRefWalker) bind(name string, scope *[]string) {
	if name == "" {
		return
	}
	if w.shadow == nil {
		w.shadow = make(map[string]int)
	}
	w.shadow[name]++
	*scope = append(*scope, name)
}

func (w *fileRefWalker) release(names []string) {
	for _, name := range names {
		w.shadow[name]--
		if w.shadow[name] <= 0 {
			delete(w.shadow, name)
		}
	}
}

func (w *fileRefWalker) isShadowed(name string) bool {
	return w.shadow[name] > 0
}

func (w *fileRefWalker) walkBlock(block *Block) {
	if block == nil {
		return
	}
	w.walkStmts(block.Stmts)
}

func (w *fileRefWalker) walkStmts(stmts []Stmt) {
	var scope []string
	for _, st := range stmts {
		w.walkStmt(st, &scope)
	}
	w.release(scope)
}

func (w *fileRefWalker) walkStmt(st Stmt, scope *[]string) {
	switch s := st.(type) {
	case *LetStmt:
		w.walkExpr(s.Val)
		w.bind(s.Name, scope)
	case *AssignStmt:
		w.walkExpr(s.Val)
	case *ReturnStmt:
		w.walkExpr(s.Val)
	case *ExprStmt:
		w.walkExpr(s.Exp)
	case *FnDef:
		w.bind(s.Name, scope)
		var fnScope []string
		for _, param := range s.Params {
			w.bind(param, &fnScope)
		}
		w.walkBlock(s.Body)
		w.release(fnScope)
	case *IfStmt:
		w.walkExpr(s.Cond)
		w.walkBlock(s.Then)
		for _, el := range s.Elifs {
			w.walkExpr(el.Cond)
			w.walkBlock(el.Body)
		}
		w.walkBlock(s.Else)
	case *SwitchStmt:
		w.walkExpr(s.Tag)
		for _, cl := range s.Clauses {
			for _, ex := range cl.Exprs {
				w.walkExpr(ex)
			}
			w.walkBlock(cl.Body)
		}
	case *ForStmt:
		var loopScope []string
		w.walkStmt(s.Init, &loopScope)
		w.walkExpr(s.Cond)
		w.walkStmt(s.Post, &loopScope)
		if s.Range != nil {
			w.walkExpr(s.Range.Expr)
			if s.Range.Declare {
				w.bind(s.Range.Key, &loopScope)
				w.bind(s.Range.Val, &loopScope)
			}
		}
		w.walkBlock(s.Body)
		w.release(loopScope)
	}
}

func (w *fileRefWalker) walkExpr(ex Expr) {
	Inspect(ex, func(ex Expr) bool {
		if call, ok := ex.(*Call); ok && w.isJSONFileCallee(call.Callee) {
			w.recordCall(call)
		}
		return true
	})
}

func (w *fileRefWalker) recordCall(call *Call) {
	ref := FileRef{Pos: call.Pos()}
	if len(call.Args) > 0 {
		if lit, ok := call.Args[0].(*Literal); ok && lit.Kind == LitStr {
			if p := strings.TrimSpace(lit.S); p != "" {
				ref.Path = p
				ref.Static = true
			}
		}
	}
	w.refs = append(w.refs, ref)
}

func (w *fileRefWalker) isJSONFileCallee(ex Expr) bool {
	base, name, ok := memberAccess(ex)
	if !ok || name != jsonFileMethod {
		return false
	}
	if id, ok := base.(*Ident); ok {
		return id.Name == jsonNamespace && !w.isShadowed(jsonNamespace)
	}
	root, mid, ok := memberAccess(base)
	if !ok || mid != jsonNamespace {
		return false
	}
	id, ok := root.(*Ident)
	if !ok {
		return false
	}
	return (id.Name == rtsNamespace || id.Name == stdlibNamespace) && !w.isShadowed(id.Name)
}

func memberAccess(ex Expr) (base Expr, name string, ok bool) {
	switch e := ex.(type) {
	case *Member:
		return e.X, e.Name, true
	case *Index:
		lit, ok := e.Idx.(*Literal)
		if !ok || lit.Kind != LitStr {
			return nil, "", false
		}
		return e.X, lit.S, true
	default:
		return nil, "", false
	}
}
