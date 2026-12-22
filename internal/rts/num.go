package rts

import (
	"cmp"
	"errors"
	"math"
	"strconv"
	"strings"
)

var (
	// ErrNotInteger reports a value that is not a finite integer.
	ErrNotInteger = errors.New("not an integer")
	// ErrIntRange reports an integer outside the target Go integer range.
	ErrIntRange = errors.New("integer out of range")
)

// Above maxExactInt, float64 skips integers.
const maxExactInt = 1 << 53

// Int64 returns v as a VNum, keeping all digits when |v| >= 2^53.
func Int64(v int64) Value {
	n := Num(float64(v))
	if v >= maxExactInt || v <= -maxExactInt {
		n.S = strconv.FormatInt(v, 10)
	}
	return n
}

// Uint64 returns v as a VNum, keeping all digits when v >= 2^53.
func Uint64(v uint64) Value {
	n := Num(float64(v))
	if v >= maxExactInt {
		n.S = strconv.FormatUint(v, 10)
	}
	return n
}

// ParseNum returns the number in s. A base-10 integer of maxExactInt or more
// also keeps its canonical digits, so large IDs stay exact across printing,
// equality, ordering, and JSON encoding. Underscore separators are rejected.
func ParseNum(s string) (Value, error) {
	if strings.ContainsRune(s, '_') {
		return Null(), strconv.ErrSyntax
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return Null(), err
	}
	v := Num(n)
	if math.Abs(n) >= maxExactInt {
		if digits, ok := canonicalIntDigits(s); ok {
			v.S = digits
		}
	}
	return v, nil
}

// ParseInt parses a base-10 integer string within float64's finite range,
// preserving all digits when |n| >= 2^53.
func ParseInt(s string) (Value, error) {
	digits, ok := canonicalIntDigits(s)
	if !ok {
		return Null(), strconv.ErrSyntax
	}
	n, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return Null(), err
	}
	v := Num(n)
	if math.Abs(n) >= maxExactInt {
		v.S = digits
	}
	return v, nil
}

// IsExactInt reports whether v is a VNum carrying exact base-10 integer digits.
func (v Value) IsExactInt() bool {
	return v.K == VNum && v.S != ""
}

// NegNum returns -v for a VNum, preserving exact large-integer digits.
func NegNum(v Value) Value {
	out := Num(-v.N)
	if digits, ok := strings.CutPrefix(v.S, "-"); ok {
		out.S = digits
	} else if v.S != "" {
		out.S = "-" + v.S
	}
	return out
}

// AbsNum returns |v| for a VNum, preserving exact large-integer digits.
func AbsNum(v Value) Value {
	if v.S != "" {
		if v.N < 0 {
			return NegNum(v)
		}
		return v
	}
	return Num(math.Abs(v.N))
}

// CompareNum orders two VNum values, matching cmp.Compare on floats (NaN first,
// -0 equal to 0) while breaking ties on equal finite floats with exact integer
// digits when either side carries them.
func CompareNum(a, b Value) int {
	if c := cmp.Compare(a.N, b.N); c != 0 {
		return c
	}
	if a.S == "" && b.S == "" {
		return 0
	}
	// At least one side carries exact integer digits, so |a.N| == |b.N| >= 2^53:
	// both floats are finite and represent exact mathematical integers.
	as, bs := a.S, b.S
	if as == "" {
		as = strconv.FormatFloat(a.N, 'f', 0, 64)
	}
	if bs == "" {
		bs = strconv.FormatFloat(b.N, 'f', 0, 64)
	}
	return compareIntDigits(as, bs)
}

// MinNum returns the smaller of two VNum values with math.Min's Inf, NaN, and
// -0 semantics while preserving exact large-integer digits.
func MinNum(a, b Value) Value {
	switch {
	case math.IsInf(a.N, -1):
		return a
	case math.IsInf(b.N, -1):
		return b
	case math.IsNaN(a.N):
		return a
	case math.IsNaN(b.N):
		return b
	case a.N == 0 && b.N == 0:
		if math.Signbit(a.N) {
			return a
		}
		return b
	case CompareNum(a, b) <= 0:
		return a
	default:
		return b
	}
}

// MaxNum returns the larger of two VNum values with math.Max's Inf, NaN, and
// -0 semantics while preserving exact large-integer digits.
func MaxNum(a, b Value) Value {
	switch {
	case math.IsInf(a.N, 1):
		return a
	case math.IsInf(b.N, 1):
		return b
	case math.IsNaN(a.N):
		return a
	case math.IsNaN(b.N):
		return b
	case a.N == 0 && b.N == 0:
		if !math.Signbit(a.N) {
			return a
		}
		return b
	case CompareNum(a, b) >= 0:
		return a
	default:
		return b
	}
}

// ToInt64 converts an integral VNum into an int64, preserving exact large
// integer digits near ±2^63. It returns ErrNotInteger for non-integers and
// ErrIntRange when the integer overflows int64.
func (v Value) ToInt64() (int64, error) {
	if v.K != VNum {
		return 0, ErrNotInteger
	}
	if v.S != "" {
		n, err := strconv.ParseInt(v.S, 10, 64)
		if err != nil {
			return 0, ErrIntRange
		}
		return n, nil
	}
	const maxInt64Bound = float64(uint64(1) << 63)
	switch {
	case math.IsNaN(v.N), math.IsInf(v.N, 0), math.Trunc(v.N) != v.N:
		return 0, ErrNotInteger
	case v.N >= maxInt64Bound, v.N < -maxInt64Bound:
		return 0, ErrIntRange
	}
	return int64(v.N), nil
}

// ToInt converts an integral VNum into a native int, returning ErrNotInteger
// for non-integers and ErrIntRange when the integer overflows int.
func (v Value) ToInt() (int, error) {
	n, err := v.ToInt64()
	if err != nil {
		return 0, err
	}
	if n < math.MinInt || n > math.MaxInt {
		return 0, ErrIntRange
	}
	return int(n), nil
}

// NumKey returns a canonical equality key for a finite VNum. Equal finite
// numbers (per ValueEqual) always produce identical keys, including -0 and 0.
func NumKey(v Value) (string, bool) {
	if v.K != VNum || math.IsNaN(v.N) || math.IsInf(v.N, 0) {
		return "", false
	}
	if v.S != "" {
		return v.S, true
	}
	if v.N == 0 {
		return "0", true
	}
	if math.Trunc(v.N) == v.N {
		return strconv.FormatFloat(v.N, 'f', 0, 64), true
	}
	return strconv.FormatFloat(v.N, 'g', -1, 64), true
}

// canonicalIntDigits returns the canonical base-10 form of an ASCII decimal
// integer (optional leading +/-, digits only), without leading zeros or "+".
// For already-canonical inputs it allocates nothing.
func canonicalIntDigits(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	neg := false
	start := 0
	switch s[0] {
	case '-':
		neg = true
		start = 1
	case '+':
		start = 1
	}
	if start >= len(s) {
		return "", false
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	nz := start
	for nz < len(s)-1 && s[nz] == '0' {
		nz++
	}
	digits := s[nz:]
	if digits == "0" {
		return "0", true
	}
	if !neg {
		return digits, true
	}
	if nz == 1 {
		return s, true
	}
	return "-" + digits, true
}

// compareIntDigits orders two canonical base-10 integer strings.
func compareIntDigits(a, b string) int {
	if a == b {
		return 0
	}
	aNeg := a[0] == '-'
	bNeg := b[0] == '-'
	if aNeg != bNeg {
		if aNeg {
			return -1
		}
		return 1
	}
	if aNeg {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(b, a))
	}
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}
