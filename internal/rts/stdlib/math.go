package stdlib

import (
	"math"

	"github.com/unkn0wn-root/resterm/internal/rts"
)

const (
	sigMathAbs   = "math.abs(x)"
	sigMathMin   = "math.min(a, b)"
	sigMathMax   = "math.max(a, b)"
	sigMathClamp = "math.clamp(x, min, max)"
	sigMathFloor = "math.floor(x)"
	sigMathCeil  = "math.ceil(x)"
	sigMathRound = "math.round(x)"
	sigMathSum   = "math.sum(list)"
)

var mathSpec = nsSpec{name: "math", fns: map[string]rts.NativeFunc{
	"abs":   mathAbs,
	"min":   mathMin,
	"max":   mathMax,
	"clamp": mathClamp,
	"floor": mathFloor,
	"ceil":  mathCeil,
	"round": mathRound,
	"sum":   mathSum,
}}

func mathAbs(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathAbs)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}

	v, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}
	return rts.AbsNum(v), nil
}

func mathMin(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathMin)
	if err := na.Count(2); err != nil {
		return rts.Null(), err
	}

	a, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}

	b, err := na.NumVal(1)
	if err != nil {
		return rts.Null(), err
	}
	return rts.MinNum(a, b), nil
}

func mathMax(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathMax)
	if err := na.Count(2); err != nil {
		return rts.Null(), err
	}

	a, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}

	b, err := na.NumVal(1)
	if err != nil {
		return rts.Null(), err
	}
	return rts.MaxNum(a, b), nil
}

func mathClamp(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathClamp)
	if err := na.Count(3); err != nil {
		return rts.Null(), err
	}

	x, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}

	lo, err := na.NumVal(1)
	if err != nil {
		return rts.Null(), err
	}

	hi, err := na.NumVal(2)
	if err != nil {
		return rts.Null(), err
	}
	if !math.IsNaN(lo.N) && !math.IsNaN(hi.N) && rts.CompareNum(lo, hi) > 0 {
		return rts.Null(), rts.Errf(ctx, pos, "%s expects min <= max", sigMathClamp)
	}
	if !math.IsNaN(x.N) && !math.IsNaN(lo.N) && rts.CompareNum(x, lo) < 0 {
		return lo, nil
	}
	if !math.IsNaN(x.N) && !math.IsNaN(hi.N) && rts.CompareNum(x, hi) > 0 {
		return hi, nil
	}
	return x, nil
}

func mathFloor(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathFloor)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}

	v, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}
	if v.IsExactInt() {
		return v, nil
	}
	return rts.Num(math.Floor(v.N)), nil
}

func mathCeil(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathCeil)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}

	v, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}
	if v.IsExactInt() {
		return v, nil
	}
	return rts.Num(math.Ceil(v.N)), nil
}

func mathRound(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathRound)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}

	v, err := na.NumVal(0)
	if err != nil {
		return rts.Null(), err
	}
	if v.IsExactInt() {
		return v, nil
	}
	return rts.Num(math.Round(v.N)), nil
}

func mathSum(ctx *rts.Ctx, pos rts.Pos, args []rts.Value) (rts.Value, error) {
	na := rts.NewArgs(ctx, pos, args, sigMathSum)
	if err := na.Count(1); err != nil {
		return rts.Null(), err
	}

	items, err := na.List(0)
	if err != nil {
		return rts.Null(), err
	}

	var n float64
	for _, it := range items {
		if it.K != rts.VNum {
			return rts.Null(), rts.Errf(ctx, pos, "%s expects numbers", sigMathSum)
		}
		n += it.N
	}
	return rts.Num(n), nil
}
