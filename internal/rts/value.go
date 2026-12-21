package rts

import (
	"math"
	"strings"
)

type VKind int

const (
	VNull VKind = iota
	VBool
	VNum
	VStr
	VList
	VDict
	VFunc
	VNative
	VObj
)

type Value struct {
	K VKind

	B bool
	N float64
	S string // Text of a string, or the digits ParseNum keeps for a large integer.
	L []Value
	M map[string]Value

	F  *Func
	NF NativeFunc
	O  Object
}

type Func struct {
	Name string
	Args []string
	Body *Block
	Env  *Env
	Pos  Pos
}

// Object is the host extension point for RTS values with members and indexes.
type Object interface {
	TypeName() string
	Member(ctx *Ctx, pos Pos, name string) (Value, bool, error)
	Index(ctx *Ctx, pos Pos, key Value) (Value, error)
}

type truthyObject interface {
	Truthy() bool
}

// unboundObject marks host names that are unavailable in the current phase.
type unboundObject interface {
	Unbound() string
}

// InterfaceValuer lets host objects expose a JSON-compatible representation.
type InterfaceValuer interface {
	ToInterface() any
}

func Null() Value                   { return Value{K: VNull} }
func Bool(v bool) Value             { return Value{K: VBool, B: v} }
func Num(v float64) Value           { return Value{K: VNum, N: v} }
func Str(v string) Value            { return Value{K: VStr, S: v} }
func List(v []Value) Value          { return Value{K: VList, L: v} }
func Dict(v map[string]Value) Value { return Value{K: VDict, M: v} }
func Fn(v *Func) Value              { return Value{K: VFunc, F: v} }
func Native(v NativeFunc) Value     { return Value{K: VNative, NF: v} }
func Obj(v Object) Value            { return Value{K: VObj, O: v} }

func (v Value) IsTruthy() bool {
	switch v.K {
	case VNull:
		return false
	case VBool:
		return v.B
	case VNum:
		return v.N != 0
	case VStr:
		return v.S != ""
	case VList:
		return len(v.L) != 0
	case VDict:
		return len(v.M) != 0
	case VObj:
		if v.O != nil {
			if t, ok := v.O.(truthyObject); ok {
				return t.Truthy()
			}
		}
		return true
	default:
		return true
	}
}

func (v Value) TypeName() string {
	switch v.K {
	case VNull:
		return "null"
	case VBool:
		return "bool"
	case VNum:
		return "number"
	case VStr:
		return "string"
	case VList:
		return "list"
	case VDict:
		return "dict"
	case VFunc:
		return "function"
	case VNative:
		return "native"
	case VObj:
		if v.O == nil {
			return "object"
		}
		name := v.O.TypeName()
		if strings.TrimSpace(name) == "" {
			return "object"
		}
		return name
	default:
		return "unknown"
	}
}

// ValueEqual is the one equality relation in the language. It backs ==, !=,
// switch case matching, workflow @switch, and the collection helpers: kinds
// must match, primitives compare by value, and collections are never equal.
func ValueEqual(a, b Value) bool {
	if a.K != b.K {
		return false
	}
	switch a.K {
	case VNull:
		return true
	case VBool:
		return a.B == b.B
	case VNum:
		if math.IsNaN(a.N) || math.IsNaN(b.N) {
			return false
		}
		return CompareNum(a, b) == 0
	case VStr:
		return a.S == b.S
	default:
		return false
	}
}

type Env struct {
	Up   *Env
	Vars map[string]Binding
}

type Binding struct {
	V     Value
	Const bool
	Unset bool
}

func NewEnv(up *Env) *Env {
	return &Env{Up: up, Vars: map[string]Binding{}}
}

func (e *Env) Def(name string, v Value) {
	e.DefWith(name, v, false)
}

func (e *Env) DefConst(name string, v Value) {
	e.DefWith(name, v, true)
}

func (e *Env) DefWith(name string, v Value, isConst bool) {
	e.Vars[name] = Binding{V: v, Const: isConst}
}

// DefUnset declares name with no value yet. Get reports it as undefined and stops
// there, so the name does not reach an outer scope.
func (e *Env) DefUnset(name string) {
	e.Vars[name] = Binding{Const: true, Unset: true}
}

func (e *Env) HasLocal(name string) bool {
	if e == nil {
		return false
	}
	_, ok := e.Vars[name]
	return ok
}

func (e *Env) Set(name string, v Value) (bool, bool) {
	for cur := e; cur != nil; cur = cur.Up {
		if b, ok := cur.Vars[name]; ok {
			if b.Const {
				return true, true
			}
			cur.Vars[name] = Binding{V: v, Const: b.Const}
			return true, false
		}
	}
	return false, false
}

func (e *Env) Get(name string) (Value, bool) {
	for cur := e; cur != nil; cur = cur.Up {
		if b, ok := cur.Vars[name]; ok {
			return b.V, !b.Unset
		}
	}
	return Null(), false
}
