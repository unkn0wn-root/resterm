package stdlib

import (
	"math"
	"strconv"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/rts"
)

const (
	sigNum    = "num(x[, def])"
	sigInt    = "int(x[, def])"
	sigBool   = "bool(x[, def])"
	sigTypeof = "typeof(x)"
)

func coreNum(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	return conv(ctx, pos, args, sigNum, "expects number/string/bool", numTry)
}

func coreInt(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	return conv(ctx, pos, args, sigInt, "expects int/string/bool", intTry)
}

func coreBool(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	return conv(ctx, pos, args, sigBool, "expects bool/number/string", func(v rts.Value) (rts.Value, bool) {
		b, ok := boolTry(v)
		return rts.Bool(b), ok
	})
}

func coreTypeof(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigTypeof)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}
	return rts.Str(na.Arg(0).TypeName()), nil
}

func conv(
	ctx *rts.Ctx,
	pos rts.Pos,
	args []rts.Value,
	sig, em string,
	f func(rts.Value) (rts.Value, bool),
) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sig)
	if err := na.CountOptional(1); err != nil {
		return rts.Null(), err
	}
	if v, ok := f(na.Arg(0)); ok {
		return v, nil
	}
	if na.Has(1) {
		if v, ok := f(na.Arg(1)); ok {
			return v, nil
		}
	}
	return rts.Null(), rts.Errf(ctx, pos, "%s %s", sig, em)
}

func numTry(v rts.Value) (rts.Value, bool) {
	switch v.K {
	case rts.VNum:
		if math.IsNaN(v.N) || math.IsInf(v.N, 0) {
			return rts.Null(), false
		}
		return v, true
	case rts.VBool:
		if v.B {
			return rts.Num(1), true
		}
		return rts.Num(0), true
	case rts.VStr:
		s := strings.TrimSpace(v.S)
		if s == "" {
			return rts.Null(), false
		}
		n, err := rts.ParseNum(s)
		if err != nil {
			return rts.Null(), false
		}
		return n, true
	case rts.VNull:
		return rts.Null(), false
	default:
		return rts.Null(), false
	}
}

func intTry(v rts.Value) (rts.Value, bool) {
	switch v.K {
	case rts.VNum:
		if math.IsNaN(v.N) || math.IsInf(v.N, 0) {
			return rts.Null(), false
		}
		if math.Trunc(v.N) != v.N {
			return rts.Null(), false
		}
		return v, true
	case rts.VBool:
		if v.B {
			return rts.Num(1), true
		}
		return rts.Num(0), true
	case rts.VStr:
		s := strings.TrimSpace(v.S)
		if s == "" {
			return rts.Null(), false
		}
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return rts.Null(), false
		}
		return numTry(v)
	case rts.VNull:
		return rts.Null(), false
	default:
		return rts.Null(), false
	}
}

func boolTry(v rts.Value) (bool, bool) {
	switch v.K {
	case rts.VBool:
		return v.B, true
	case rts.VNum:
		if math.IsNaN(v.N) || math.IsInf(v.N, 0) {
			return false, false
		}
		return v.N != 0, true
	case rts.VStr:
		s := strings.TrimSpace(v.S)
		if s == "" {
			return false, false
		}
		s = strings.ToLower(s)
		switch s {
		case "true", "t", "yes", "y", "on", "1":
			return true, true
		case "false", "f", "no", "n", "off", "0":
			return false, true
		}
		n, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return false, false
		}
		return n != 0, true
	case rts.VNull:
		return false, false
	default:
		return false, false
	}
}
