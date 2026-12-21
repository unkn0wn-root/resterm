package rts

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
)

type loopAction int

const (
	loopNext loopAction = iota
	loopBreak
	loopContinue
)

type VM struct {
	ctx *Ctx
}

type Comp struct {
	Mod *Mod
	Env *Env
	Exp map[string]Value
}

type ret struct {
	v Value
}

func (r ret) Error() string { return "return" }

type breakSig struct {
	pos   Pos
	label string
}

func (b breakSig) Error() string { return "break" }

type continueSig struct {
	pos   Pos
	label string
}

func (c continueSig) Error() string { return "continue" }

// targets reports whether a break or continue naming label should be consumed
// by a for or switch named target. An unlabeled signal stops at the first one.
func targets(label, target string) bool {
	return label == "" || label == target
}

// Exec runs mod in a new top-level scope that predeclares the names in pre.
// Hosts use Eng.ExecModule. Exec is for callers that build their own Ctx.
func Exec(ctx *Ctx, mod *Mod, pre map[string]Value) (*Comp, error) {
	if mod == nil {
		return nil, fmt.Errorf("nil module")
	}
	if ctx == nil {
		ctx = NewCtx(context.Background(), Limits{})
	}
	return exec(ctx, mod, newTopEnv(newUniverse(pre)))
}

// exec runs mod in env, the top-level scope its declarations go into.
func exec(ctx *Ctx, mod *Mod, env *Env) (*Comp, error) {
	vm := &VM{ctx: ctx}
	exp := map[string]Value{}
	for _, st := range mod.Stmts {
		if err := vm.execStmt(env, exp, st); err != nil {
			if _, ok := err.(ret); ok {
				return nil, Errf(ctx, st.Pos(), "return outside fn")
			}
			if b, ok := err.(breakSig); ok {
				return nil, Errf(ctx, b.pos, "break outside loop or switch")
			}
			if c, ok := err.(continueSig); ok {
				return nil, Errf(ctx, c.pos, "continue outside loop")
			}
			return nil, err
		}
	}
	return &Comp{Mod: mod, Env: env, Exp: exp}, nil
}

func (vm *VM) execStmt(env *Env, exp map[string]Value, st Stmt) error {
	if err := vm.tick(st.Pos()); err != nil {
		return err
	}
	switch s := st.(type) {
	case *LetStmt:
		if env.HasLocal(s.Name) {
			return Errf(vm.ctx, s.Pos(), "name already defined: %q", s.Name)
		}
		v, err := vm.eval(env, s.Val)
		if err != nil {
			return err
		}
		if err := vm.chkVal(s.Pos(), v); err != nil {
			return err
		}
		if s.Const {
			env.DefConst(s.Name, v)
		} else {
			env.Def(s.Name, v)
		}
		if s.Exported && exp != nil {
			exp[s.Name] = v
		}
		return nil
	case *AssignStmt:
		v, err := vm.eval(env, s.Val)
		if err != nil {
			return err
		}
		if err := vm.chkVal(s.Pos(), v); err != nil {
			return err
		}
		found, isConst := env.Set(s.Name, v)
		if !found {
			return Errf(vm.ctx, s.Pos(), "assign to undefined name %q", s.Name)
		}
		if isConst {
			return Errf(vm.ctx, s.Pos(), "assign to const name %q", s.Name)
		}
		return nil
	case *ReturnStmt:
		if s.Val == nil {
			return ret{v: Null()}
		}
		v, err := vm.eval(env, s.Val)
		if err != nil {
			return err
		}
		return ret{v: v}
	case *ExprStmt:
		_, err := vm.eval(env, s.Exp)
		return err
	case *FnDef:
		if env.HasLocal(s.Name) {
			return Errf(vm.ctx, s.Pos(), "name already defined: %q", s.Name)
		}
		fn := &Func{
			Name: s.Name,
			Args: append([]string(nil), s.Params...),
			Body: s.Body,
			Env:  env,
			Pos:  s.Pos(),
		}
		v := Fn(fn)
		env.DefConst(s.Name, v)
		if s.Exported && exp != nil {
			exp[s.Name] = v
		}
		return nil
	case *IfStmt:
		c, err := vm.eval(env, s.Cond)
		if err != nil {
			return err
		}
		if c.IsTruthy() {
			return vm.execBlock(env, exp, s.Then)
		}
		for _, el := range s.Elifs {
			c2, err := vm.eval(env, el.Cond)
			if err != nil {
				return err
			}
			if c2.IsTruthy() {
				return vm.execBlock(env, exp, el.Body)
			}
		}
		if s.Else != nil {
			return vm.execBlock(env, exp, s.Else)
		}
		return nil
	case *SwitchStmt:
		return vm.execSwitch(env, exp, s)
	case *ForStmt:
		return vm.execFor(env, exp, s)
	case *BreakStmt:
		return breakSig{pos: s.Pos(), label: s.Label}
	case *ContinueStmt:
		return continueSig{pos: s.Pos(), label: s.Label}
	default:
		return Errf(vm.ctx, st.Pos(), "unknown stmt")
	}
}

func (vm *VM) execBlock(up *Env, exp map[string]Value, b *Block) error {
	if b == nil {
		return nil
	}
	env := NewEnv(up)
	for _, st := range b.Stmts {
		if err := vm.execStmt(env, exp, st); err != nil {
			if _, ok := err.(ret); ok {
				return err
			}
			return err
		}
	}
	return nil
}

// execSwitch evaluates the tag once, then walks clauses in source order and
// runs the first match. The default clause is remembered rather than run in
// place so it can sit anywhere between the cases.
func (vm *VM) execSwitch(up *Env, exp map[string]Value, s *SwitchStmt) error {
	var tag Value
	if s.Tag != nil {
		v, err := vm.eval(up, s.Tag)
		if err != nil {
			return err
		}
		tag = v
	}

	var def *Block
	for i := range s.Clauses {
		cl := &s.Clauses[i]
		if cl.Exprs == nil {
			def = cl.Body
			continue
		}
		match, err := vm.matchCase(up, s.Tag != nil, tag, cl.Exprs)
		if err != nil {
			return err
		}
		if match {
			return vm.execClause(up, exp, s.Label, cl.Body)
		}
	}
	return vm.execClause(up, exp, s.Label, def)
}

func (vm *VM) matchCase(env *Env, tagged bool, tag Value, exprs []Expr) (bool, error) {
	for _, ex := range exprs {
		v, err := vm.eval(env, ex)
		if err != nil {
			return false, err
		}
		if tagged {
			if ValueEqual(tag, v) {
				return true, nil
			}
			continue
		}
		if v.IsTruthy() {
			return true, nil
		}
	}
	return false, nil
}

// execClause runs a clause body and stops break at the switch. A break naming
// some outer target keeps going, and so does everything else: continue, return,
// aborts, and runtime errors.
func (vm *VM) execClause(up *Env, exp map[string]Value, label string, body *Block) error {
	err := vm.execBlock(up, exp, body)
	if b, ok := err.(breakSig); ok && targets(b.label, label) {
		return nil
	}
	return err
}

func (vm *VM) execFor(up *Env, exp map[string]Value, s *ForStmt) error {
	if s.Range != nil {
		return vm.execRange(up, exp, s)
	}
	env := NewEnv(up)
	if s.Init != nil {
		if err := vm.execStmt(env, exp, s.Init); err != nil {
			return err
		}
	}
	for {
		if err := vm.tick(s.Pos()); err != nil {
			return err
		}
		if s.Cond != nil {
			c, err := vm.eval(env, s.Cond)
			if err != nil {
				return err
			}
			if !c.IsTruthy() {
				break
			}
		}
		action, err := vm.execLoopBlock(env, exp, s.Label, s.Body)
		if err != nil {
			return err
		}
		switch action {
		case loopBreak:
			return nil
		case loopContinue:
			if s.Post != nil {
				if err := vm.execStmt(env, exp, s.Post); err != nil {
					return err
				}
			}
			continue
		}
		if s.Post != nil {
			if err := vm.execStmt(env, exp, s.Post); err != nil {
				return err
			}
		}
	}
	return nil
}

// execLoopBlock runs one iteration. A signal aimed at an outer label is handed
// back as an error so it keeps traveling up through the enclosing statements.
func (vm *VM) execLoopBlock(
	env *Env,
	exp map[string]Value,
	label string,
	body *Block,
) (loopAction, error) {
	err := vm.execBlock(env, exp, body)
	if err == nil {
		return loopNext, nil
	}
	switch sig := err.(type) {
	case ret:
		return loopNext, err
	case breakSig:
		if targets(sig.label, label) {
			return loopBreak, nil
		}
		return loopNext, err
	case continueSig:
		if targets(sig.label, label) {
			return loopContinue, nil
		}
		return loopNext, err
	default:
		return loopNext, err
	}
}

func (vm *VM) execRange(up *Env, exp map[string]Value, s *ForStmt) error {
	rng := s.Range
	if rng == nil {
		return nil
	}
	env := NewEnv(up)
	src, err := vm.eval(env, rng.Expr)
	if err != nil {
		return err
	}
	if rng.Declare {
		vm.defRangeVar(env, rng.Key)
		vm.defRangeVar(env, rng.Val)
	}
	switch src.K {
	case VList:
		for i, it := range src.L {
			if err := vm.tick(s.Pos()); err != nil {
				return err
			}
			action, err := vm.execRangeStep(env, exp, s, Num(float64(i)), it)
			if err != nil {
				return err
			}
			if action == loopBreak {
				return nil
			}
			if action == loopContinue {
				continue
			}
		}
	case VDict:
		keys := make([]string, 0, len(src.M))
		for k := range src.M {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := vm.tick(s.Pos()); err != nil {
				return err
			}
			action, err := vm.execRangeStep(env, exp, s, Str(k), src.M[k])
			if err != nil {
				return err
			}
			if action == loopBreak {
				return nil
			}
			if action == loopContinue {
				continue
			}
		}
	case VStr:
		for idx, r := range src.S {
			if err := vm.tick(s.Pos()); err != nil {
				return err
			}
			action, err := vm.execRangeStep(env, exp, s, Num(float64(idx)), Str(string(r)))
			if err != nil {
				return err
			}
			if action == loopBreak {
				return nil
			}
			if action == loopContinue {
				continue
			}
		}
	default:
		return Errf(vm.ctx, rng.Expr.Pos(), "range over non-iterable value")
	}
	return nil
}

func (vm *VM) execRangeStep(
	env *Env,
	exp map[string]Value,
	s *ForStmt,
	keyVal Value,
	itemVal Value,
) (loopAction, error) {
	rng := s.Range
	pos := s.Pos()
	if err := vm.assignRangeVar(env, rng.Key, keyVal, rng.Declare, pos); err != nil {
		return loopNext, err
	}
	if err := vm.assignRangeVar(env, rng.Val, itemVal, rng.Declare, pos); err != nil {
		return loopNext, err
	}
	return vm.execLoopBlock(env, exp, s.Label, s.Body)
}

func (vm *VM) defRangeVar(env *Env, name string) {
	if name == "" || name == "_" {
		return
	}
	env.DefConst(name, Null())
}

func (vm *VM) assignRangeVar(env *Env, name string, val Value, declare bool, pos Pos) error {
	if name == "" || name == "_" {
		return nil
	}
	if declare {
		env.DefConst(name, val)
		return nil
	}
	found, isConst := env.Set(name, val)
	if !found {
		return Errf(vm.ctx, pos, "assign to undefined name %q", name)
	}
	if isConst {
		return Errf(vm.ctx, pos, "assign to const name %q", name)
	}
	return nil
}

func (vm *VM) eval(env *Env, ex Expr) (Value, error) {
	if err := vm.tick(ex.Pos()); err != nil {
		return Null(), err
	}
	switch e := ex.(type) {
	case *Ident:
		v, ok := env.Get(e.Name)
		if !ok {
			base := &RuntimeError{Pos: e.Pos(), Msg: fmt.Sprintf("undefined name %q", e.Name)}
			return Null(), WrapErr(vm.ctx, &UndefinedNameError{RuntimeError: base, Name: e.Name})
		}
		if err := vm.checkBound(e.Pos(), v); err != nil {
			return Null(), err
		}
		return v, nil
	case *Literal:
		switch e.Kind {
		case LitNull:
			return Null(), nil
		case LitBool:
			return Bool(e.B), nil
		case LitNum:
			return Value{K: VNum, N: e.N, S: e.S}, nil
		case LitStr:
			if err := vm.checkStr(e.Pos(), e.S); err != nil {
				return Null(), err
			}
			return Str(e.S), nil
		}
		return Null(), Errf(vm.ctx, e.Pos(), "bad literal")
	case *Unary:
		x, err := vm.eval(env, e.X)
		if err != nil {
			return Null(), err
		}
		switch e.Op {
		case UnNot:
			return Bool(!x.IsTruthy()), nil
		case UnNeg:
			n, err := toNum(e.Pos(), x)
			if err != nil {
				return Null(), WrapErr(vm.ctx, err)
			}
			v := Num(-n)
			if digits, ok := strings.CutPrefix(x.S, "-"); ok {
				v.S = digits
			} else if x.S != "" {
				v.S = "-" + x.S
			}
			return v, nil
		}
		return Null(), Errf(vm.ctx, e.Pos(), "bad unary")
	case *Binary:
		return vm.evalBin(env, e)
	case *Ternary:
		c, err := vm.eval(env, e.Cond)
		if err != nil {
			return Null(), err
		}
		if c.IsTruthy() {
			return vm.eval(env, e.Then)
		}
		return vm.eval(env, e.Else)
	case *TryExpr:
		v, err := vm.eval(env, e.X)
		if err != nil {
			if IsAbort(err) {
				return Null(), err
			}
			return newResult(false, Null(), err), nil
		}
		return newResult(true, v, nil), nil
	case *Call:
		return vm.evalCall(env, e)
	case *Index:
		x, err := vm.eval(env, e.X)
		if err != nil {
			return Null(), err
		}
		idx, err := vm.eval(env, e.Idx)
		if err != nil {
			return Null(), err
		}
		switch x.K {
		case VList:
			i, err := vm.listIndex(e.Pos(), idx)
			if err != nil {
				return Null(), err
			}
			if i < 0 || i >= len(x.L) {
				return Null(), nil
			}
			return x.L[i], nil
		case VDict:
			k, err := Key(e.Pos(), idx)
			if err != nil {
				return Null(), WrapErr(vm.ctx, err)
			}
			v, ok := x.M[k]
			if !ok {
				return Null(), nil
			}
			return v, nil
		case VObj:
			if x.O == nil {
				return Null(), Errf(vm.ctx, e.Pos(), "object has no index")
			}
			if err := vm.checkBound(e.Pos(), x); err != nil {
				return Null(), err
			}
			v, err := x.O.Index(vm.ctx, e.Pos(), idx)
			if err != nil {
				return Null(), WrapErr(vm.ctx, err)
			}
			return v, nil
		case VFunc, VNative:
			return Null(), vm.callFirstErr(e.Pos(), "index", e.X)
		default:
			return Null(), Errf(vm.ctx, e.Pos(), "index on non-collection")
		}
	case *Member:
		x, err := vm.eval(env, e.X)
		if err != nil {
			return Null(), err
		}
		switch x.K {
		case VDict:
			v, ok := x.M[e.Name]
			if !ok {
				return Null(), nil
			}
			return v, nil
		case VObj:
			if x.O == nil {
				return Null(), Errf(vm.ctx, e.Pos(), "object has no members")
			}
			if err := vm.checkBound(e.Pos(), x); err != nil {
				return Null(), err
			}
			v, ok, err := x.O.Member(vm.ctx, e.Pos(), e.Name)
			if err != nil {
				return Null(), WrapErr(vm.ctx, err)
			}
			if !ok {
				return Null(), nil
			}
			return v, nil
		case VFunc, VNative:
			return Null(), vm.callFirstErr(e.Pos(), "member", e.X)
		default:
			return Null(), Errf(vm.ctx, e.Pos(), "member on non-object")
		}
	case *ListLit:
		if vm.ctx != nil && vm.ctx.Lim.MaxList > 0 && len(e.Elems) > vm.ctx.Lim.MaxList {
			return Null(), Errf(vm.ctx, e.Pos(), "list too large")
		}
		out := make([]Value, 0, len(e.Elems))
		for _, it := range e.Elems {
			v, err := vm.eval(env, it)
			if err != nil {
				return Null(), err
			}
			out = append(out, v)
		}
		return List(out), nil
	case *DictLit:
		if vm.ctx != nil && vm.ctx.Lim.MaxDict > 0 && len(e.Entries) > vm.ctx.Lim.MaxDict {
			return Null(), Errf(vm.ctx, e.Pos(), "dict too large")
		}
		out := make(map[string]Value, len(e.Entries))
		for _, it := range e.Entries {
			if err := vm.checkStr(it.P, it.Key); err != nil {
				return Null(), err
			}
			v, err := vm.eval(env, it.Val)
			if err != nil {
				return Null(), err
			}
			out[it.Key] = v
		}
		return Dict(out), nil
	default:
		return Null(), Errf(vm.ctx, ex.Pos(), "unknown expr")
	}
}

func (vm *VM) listIndex(pos Pos, idx Value) (int, error) {
	if idx.K != VNum {
		return 0, Errf(vm.ctx, pos, "list index must be number")
	}
	const (
		maxInt64Float = float64(^uint64(0) >> 1)
		minInt64Float = -maxInt64Float - 1
	)
	n := idx.N
	switch {
	case math.IsNaN(n), math.IsInf(n, 0), math.Trunc(n) != n:
		return 0, Errf(vm.ctx, pos, "list index must be integer")
	case n > maxInt64Float, n < minInt64Float:
		return 0, Errf(vm.ctx, pos, "list index out of range")
	}
	return int(n), nil
}

func (vm *VM) evalCall(env *Env, c *Call) (Value, error) {
	cal, err := vm.eval(env, c.Callee)
	if err != nil {
		return Null(), err
	}
	args := make([]Value, 0, len(c.Args))
	for _, a := range c.Args {
		v, err := vm.eval(env, a)
		if err != nil {
			return Null(), err
		}
		args = append(args, v)
	}
	return vm.callVal(c.Pos(), cal, args)
}

func (vm *VM) callVal(pos Pos, cal Value, args []Value) (Value, error) {
	switch cal.K {
	case VFunc:
		fn := cal.F
		if fn == nil {
			return Null(), Errf(vm.ctx, pos, "call on nil fn")
		}
		if len(args) != len(fn.Args) {
			return Null(), Errf(vm.ctx, pos, "%s(%s) expects %d argument%s, got %d",
				fn.Name, strings.Join(fn.Args, ", "), len(fn.Args), plural(len(fn.Args)), len(args))
		}
		if vm.ctx != nil {
			if vm.ctx.Lim.MaxCall > 0 && vm.ctx.depth >= vm.ctx.Lim.MaxCall {
				return Null(), Errf(vm.ctx, pos, "call depth exceeded")
			}
			vm.ctx.depth++
			vm.ctx.push(Frame{Kind: FrameFn, Pos: fn.Pos, Name: fn.Name})
			defer func() {
				vm.ctx.pop()
				vm.ctx.depth--
			}()
		}
		env := NewEnv(fn.Env)
		for i, name := range fn.Args {
			env.Def(name, args[i])
		}
		err := vm.execBlock(env, nil, fn.Body)
		if err != nil {
			if r, ok := err.(ret); ok {
				return r.v, nil
			}
			if b, ok := err.(breakSig); ok {
				return Null(), Errf(vm.ctx, b.pos, "break outside loop or switch")
			}
			if c, ok := err.(continueSig); ok {
				return Null(), Errf(vm.ctx, c.pos, "continue outside loop")
			}
			return Null(), err
		}
		return Null(), nil
	case VNative:
		if cal.NF == nil {
			return Null(), Errf(vm.ctx, pos, "call on nil native")
		}
		v, err := cal.NF(vm.ctx, pos, args)
		if err != nil {
			return Null(), err
		}
		if err := vm.chkVal(pos, v); err != nil {
			return Null(), err
		}
		return v, nil
	default:
		return Null(), Errf(vm.ctx, pos, "not callable")
	}
}

func (vm *VM) evalBin(env *Env, e *Binary) (Value, error) {
	switch e.Op {
	case OpAnd:
		l, err := vm.eval(env, e.Left)
		if err != nil {
			return Null(), err
		}
		if !l.IsTruthy() {
			return Bool(false), nil
		}
		r, err := vm.eval(env, e.Right)
		if err != nil {
			return Null(), err
		}
		return Bool(r.IsTruthy()), nil
	case OpOr:
		l, err := vm.eval(env, e.Left)
		if err != nil {
			return Null(), err
		}
		if l.IsTruthy() {
			return Bool(true), nil
		}
		r, err := vm.eval(env, e.Right)
		if err != nil {
			return Null(), err
		}
		return Bool(r.IsTruthy()), nil
	case OpCoalesce:
		l, err := vm.eval(env, e.Left)
		if err != nil {
			return Null(), err
		}
		if l.K != VNull {
			return l, nil
		}
		return vm.eval(env, e.Right)
	}

	l, err := vm.eval(env, e.Left)
	if err != nil {
		return Null(), err
	}
	r, err := vm.eval(env, e.Right)
	if err != nil {
		return Null(), err
	}

	switch e.Op {
	case OpAdd:
		switch {
		case l.K == VNum && r.K == VNum:
			return Num(l.N + r.N), nil
		case l.K == VList && r.K == VList:
			return Null(), Errf(vm.ctx, e.Pos(), "cannot add two lists")
		case l.K == VDict && r.K == VDict:
			return Null(), Errf(vm.ctx, e.Pos(), "cannot add two dicts")
		case l.K == VNull, r.K == VNull, l.K != VStr && r.K != VStr:
			return Null(), Errf(vm.ctx, e.Pos(), "cannot add %s and %s", l.TypeName(), r.TypeName())
		}
		ls, err := ToStr(vm.ctx, e.Pos(), l)
		if err != nil {
			return Null(), err
		}
		rs, err := ToStr(vm.ctx, e.Pos(), r)
		if err != nil {
			return Null(), err
		}
		if err := vm.checkStr(e.Pos(), ls+rs); err != nil {
			return Null(), err
		}
		return Str(ls + rs), nil
	case OpSub, OpMul, OpDiv, OpMod:
		ln, err := toNum(e.Pos(), l)
		if err != nil {
			return Null(), WrapErr(vm.ctx, err)
		}
		rn, err := toNum(e.Pos(), r)
		if err != nil {
			return Null(), WrapErr(vm.ctx, err)
		}
		switch e.Op {
		case OpSub:
			return Num(ln - rn), nil
		case OpMul:
			return Num(ln * rn), nil
		case OpDiv:
			if rn == 0 {
				return Null(), Errf(vm.ctx, e.Pos(), "division by zero")
			}
			return Num(ln / rn), nil
		case OpMod:
			if rn == 0 {
				return Null(), Errf(vm.ctx, e.Pos(), "division by zero")
			}
			return Num(math.Mod(ln, rn)), nil
		}
	case OpEq:
		return Bool(ValueEqual(l, r)), nil
	case OpNe:
		return Bool(!ValueEqual(l, r)), nil
	case OpLt, OpLe, OpGt, OpGe:
		return cmp(vm.ctx, e.Pos(), e.Op, l, r)
	case OpIn, OpNotIn:
		ok, err := ValueContains(vm.ctx, e.Pos(), r, l)
		if err != nil {
			return Null(), err
		}
		if e.Op == OpNotIn {
			ok = !ok
		}
		return Bool(ok), nil
	}

	return Null(), Errf(vm.ctx, e.Pos(), "bad op")
}

func (vm *VM) tick(pos Pos) error {
	if vm.ctx == nil {
		return nil
	}
	return vm.ctx.tick(pos)
}

func (vm *VM) chkVal(pos Pos, v Value) error {
	if v.K == VStr {
		return vm.checkStr(pos, v.S)
	}
	if vm.ctx == nil {
		return nil
	}
	switch v.K {
	case VList:
		if vm.ctx.Lim.MaxList > 0 && len(v.L) > vm.ctx.Lim.MaxList {
			return Errf(vm.ctx, pos, "list too large")
		}
	case VDict:
		if vm.ctx.Lim.MaxDict > 0 && len(v.M) > vm.ctx.Lim.MaxDict {
			return Errf(vm.ctx, pos, "dict too large")
		}
	}
	return nil
}

func (vm *VM) checkStr(pos Pos, s string) error {
	if vm.ctx == nil || vm.ctx.Lim.MaxStr <= 0 {
		return nil
	}
	if len(s) > vm.ctx.Lim.MaxStr {
		return Errf(vm.ctx, pos, "string too long")
	}
	return nil
}

func cmp(ctx *Ctx, pos Pos, op BinOp, a, b Value) (Value, error) {
	if a.K == VNum && b.K == VNum {
		switch op {
		case OpLt:
			return Bool(a.N < b.N), nil
		case OpLe:
			return Bool(a.N <= b.N), nil
		case OpGt:
			return Bool(a.N > b.N), nil
		case OpGe:
			return Bool(a.N >= b.N), nil
		}
	}
	if a.K == VStr && b.K == VStr {
		switch op {
		case OpLt:
			return Bool(a.S < b.S), nil
		case OpLe:
			return Bool(a.S <= b.S), nil
		case OpGt:
			return Bool(a.S > b.S), nil
		case OpGe:
			return Bool(a.S >= b.S), nil
		}
	}
	return Null(), Errf(ctx, pos, "cannot compare")
}

// checkBound aborts so try cannot hide an unavailable host name.
func (vm *VM) checkBound(pos Pos, v Value) error {
	if v.K != VObj || v.O == nil {
		return nil
	}
	u, ok := v.O.(unboundObject)
	if !ok {
		return nil
	}
	why := u.Unbound()
	if why == "" {
		return nil
	}
	return rtAbort(vm.ctx, pos, AbortScript, "%s", why)
}

// callFirstErr reports a member or index read on a function, as in f.x for f().x.
func (vm *VM) callFirstErr(pos Pos, op string, x Expr) error {
	if name, ok := qualifiedName(x); ok {
		return Errf(vm.ctx, pos, "%s on function %s. Call it first", op, name)
	}
	return Errf(vm.ctx, pos, "%s on function. Call it first", op)
}

// qualifiedName renders an identifier or a member chain such as a.b.c.
func qualifiedName(ex Expr) (string, bool) {
	switch e := ex.(type) {
	case *Ident:
		return e.Name, true
	case *Member:
		base, ok := qualifiedName(e.X)
		if !ok {
			return "", false
		}
		return base + "." + e.Name, true
	default:
		return "", false
	}
}
