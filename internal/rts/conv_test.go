package rts

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestFromIfaceChecksDictionaryKeyLimit(t *testing.T) {
	ctx := NewCtx(context.Background(), Limits{MaxStr: 1, MaxDict: 8})
	_, err := FromIface(ctx, Pos{}, map[string]any{"ab": true})
	if err == nil || !strings.Contains(err.Error(), "string too long") {
		t.Fatalf("FromIface error = %v, want string limit", err)
	}
}

func TestFromIfaceValidatesDictionaryKeysDeterministically(t *testing.T) {
	ctx := NewCtx(context.Background(), Limits{MaxStr: 2, MaxDict: 8})
	in := map[string]any{"zzzz": true, "aaaa": true}
	for range 8 {
		_, err := FromIface(ctx, Pos{}, in)
		if err == nil || !strings.Contains(err.Error(), `dictionary key "aaaa": string too long`) {
			t.Fatalf("FromIface error = %v, want the first key in lexical order", err)
		}
	}
}

func doubled(n int) Value {
	v := List([]Value{Num(0)})
	for range n {
		v = List([]Value{v, v})
	}
	return v
}

// Shared children expand to 2^60 lists unless encoding stops at the size limit.
func TestToStrStopsAtStringLimit(t *testing.T) {
	ctx := NewCtx(t.Context(), Limits{MaxStr: defaultMaxStr})
	got, err := ToStr(ctx, Pos{}, doubled(2))
	if err != nil || got != "[[[0],[0]],[[0],[0]]]" {
		t.Fatalf("ToStr(doubled(2)) = %q, %v", got, err)
	}
	for _, v := range []Value{doubled(60), newResult(true, doubled(60), nil)} {
		if _, err := ToStr(ctx, Pos{}, v); err == nil || !strings.Contains(err.Error(), "string too long") {
			t.Fatalf("ToStr error = %v, want string too long", err)
		}
	}
}

func TestToStrWritesResultsAndRejectsNaN(t *testing.T) {
	ctx := NewCtx(t.Context(), Limits{MaxStr: defaultMaxStr})
	got, err := ToStr(ctx, Pos{}, newResult(false, Null(), errors.New("bad <id>")))
	if want := `{"error":"bad \u003cid\u003e","ok":false,"value":null}`; err != nil || got != want {
		t.Fatalf("ToStr(result) = %s, %v, want %s", got, err, want)
	}
	_, err = ToStr(ctx, Pos{}, List([]Value{Num(math.NaN())}))
	if err == nil || !strings.Contains(err.Error(), "json encode failed") {
		t.Fatalf("ToStr([NaN]) error = %v, want json encode failed", err)
	}
}

func TestParseNum(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"9007199254740991", "9007199254740991"},
		{"9007199254740993", "9007199254740993"},
		{"-9007199254740993", "-9007199254740993"},
		{"1152921504606846976", "1152921504606846976"},
		{"+0001234567890123456789", "1234567890123456789"},
		{"1234567890123456789.0", "1234567890123456800"},
		{"1e21", "1e+21"},
		{"0.12345678901234567890", "0.12345678901234568"},
		{"0x1p60", "1152921504606847000"},
		{"inf", "+Inf"},
	}
	for _, tt := range tests {
		v, err := ParseNum(tt.in)
		if err != nil {
			t.Errorf("ParseNum(%q) error = %v", tt.in, err)
			continue
		}
		if got, err := ToStr(nil, Pos{}, v); err != nil || got != tt.want {
			t.Errorf("ToStr(ParseNum(%q)) = %q, %v, want %q", tt.in, got, err, tt.want)
		}
	}
	for _, in := range []string{"", "x", "1 2", "1e400", "1_000", "1_234_567_890_123_456_789"} {
		if v, err := ParseNum(in); err == nil {
			t.Errorf("ParseNum(%q) = %v, want an error", in, v)
		}
	}
}

func TestParseIntAndGoIntConstructors(t *testing.T) {
	for in, want := range map[string]string{
		"0":                              "0",
		"-0":                             "0",
		"+00042":                         "42",
		"-0009007199254740993":           "-9007199254740993",
		"9223372036854775808":            "9223372036854775808",
		"-9223372036854775808":           "-9223372036854775808",
		"123456789012345678901234567890": "123456789012345678901234567890",
	} {
		v, err := ParseInt(in)
		if err != nil {
			t.Fatalf("ParseInt(%q) error = %v", in, err)
		}
		if got, err := ToStr(nil, Pos{}, v); err != nil || got != want {
			t.Errorf("ToStr(ParseInt(%q)) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "+", "-", "1.5", "1e5", "1_000", "inf", "NaN", "1e400"} {
		if v, err := ParseInt(in); err == nil {
			t.Errorf("ParseInt(%q) = %v, want an error", in, v)
		}
	}
	if got, _ := ToStr(nil, Pos{}, Int64(math.MaxInt64)); got != "9223372036854775807" {
		t.Errorf("Int64(MaxInt64) = %q", got)
	}
	if got, _ := ToStr(nil, Pos{}, Int64(math.MinInt64)); got != "-9223372036854775808" {
		t.Errorf("Int64(MinInt64) = %q", got)
	}
	if got, _ := ToStr(nil, Pos{}, Uint64(math.MaxUint64)); got != "18446744073709551615" {
		t.Errorf("Uint64(MaxUint64) = %q", got)
	}
}

func TestNumberEqualityOrderingAndKeys(t *testing.T) {
	mustNum := func(s string) Value {
		t.Helper()
		v, err := ParseNum(s)
		if err != nil {
			t.Fatalf("ParseNum(%q): %v", s, err)
		}
		return v
	}

	a := mustNum("9007199254740992")
	b := mustNum("9007199254740993")
	c := Num(9007199254740992) // exact float64(2^53) without S
	if !ValueEqual(a, c) || ValueEqual(c, b) || ValueEqual(a, b) {
		t.Fatalf("equality broken: a==c:%v c==b:%v a==b:%v", ValueEqual(a, c), ValueEqual(c, b), ValueEqual(a, b))
	}
	if CompareNum(a, b) >= 0 || CompareNum(b, a) <= 0 || CompareNum(c, b) >= 0 {
		t.Fatalf("ordering broken: a<b=%d b>a=%d c<b=%d", CompareNum(a, b), CompareNum(b, a), CompareNum(c, b))
	}

	// 1e23 is not exact in binary64 (rounds down to 99999999999999991611392).
	e23Float := mustNum("1e23")
	e23Exact := mustNum("100000000000000000000000")
	if ValueEqual(e23Float, e23Exact) || CompareNum(e23Float, e23Exact) >= 0 {
		t.Fatalf("1e23 vs exact 10^23: eq=%v cmp=%d", ValueEqual(e23Float, e23Exact), CompareNum(e23Float, e23Exact))
	}
	k1, ok1 := NumKey(e23Float)
	k2, ok2 := NumKey(e23Exact)
	if !ok1 || !ok2 || k1 == k2 {
		t.Fatalf("NumKey(1e23)=%q, NumKey(10^23)=%q, want distinct", k1, k2)
	}

	// -0 and 0 must share one NumKey.
	kz, _ := NumKey(Num(0))
	knz, _ := NumKey(Num(math.Copysign(0, -1)))
	if kz != "0" || knz != "0" {
		t.Fatalf("NumKey(0)=%q, NumKey(-0)=%q, want both \"0\"", kz, knz)
	}
}

func TestDecodeJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"b":[1234567890123456789,1.50],"a":null}`: `{"a":null,"b":[1234567890123456789,1.5]}`,
		` 1234567890123456789 `:                     "1234567890123456789",
		"null":                                      "",
	} {
		v, err := DecodeJSON([]byte(in))
		if err != nil {
			t.Fatalf("DecodeJSON(%s) error = %v", in, err)
		}
		val, err := FromIface(nil, Pos{}, v)
		if err != nil {
			t.Fatalf("FromIface(%s) error = %v", in, err)
		}
		if got, err := ToStr(nil, Pos{}, val); err != nil || got != want {
			t.Errorf("DecodeJSON(%s) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "{", "{} {}", "[1] x", "01"} {
		if v, err := DecodeJSON([]byte(in)); err == nil {
			t.Errorf("DecodeJSON(%q) = %v, want an error", in, v)
		}
	}
	if v, err := FromIface(nil, Pos{}, json.Number("1e400")); err == nil ||
		!strings.Contains(err.Error(), "json number out of range") {
		t.Errorf("FromIface(1e400) = %v, %v, want out of range", v, err)
	}
	for _, bad := range []json.Number{"abc", "NaN", "Inf", "-Inf", "1_000"} {
		if v, err := FromIface(nil, Pos{}, bad); err == nil ||
			!strings.Contains(err.Error(), "invalid json number") {
			t.Errorf("FromIface(%q) = %v, %v, want invalid json number", bad, v, err)
		}
	}
}

func TestToStrWritesNumbersAsJSONDoes(t *testing.T) {
	tests := []struct {
		n    float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "-0"},
		{1, "1"},
		{42.5, "42.5"},
		{-3.25, "-3.25"},
		{0.30000000000000004, "0.30000000000000004"},
		{1e6, "1000000"},
		{1234567, "1234567"},
		{1234567.89, "1234567.89"},
		{1792164490814, "1792164490814"},
		{1 << 53, "9007199254740992"},
		{1 << 60, "1152921504606847000"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{0.000001, "0.000001"},
		{0.00001, "0.00001"},
		{1e-7, "1e-7"},
		{math.MaxFloat64, "1.7976931348623157e+308"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
	}
	for _, tt := range tests {
		got, err := ToStr(nil, Pos{}, Num(tt.n))
		if err != nil || got != tt.want {
			t.Errorf("ToStr(%v) = %q, %v, want %q", tt.n, got, err, tt.want)
		}
	}
}

func TestMinMaxNumMatchMathInfNaN(t *testing.T) {
	posInf := Num(math.Inf(1))
	negInf := Num(math.Inf(-1))
	nan := Num(math.NaN())
	zero := Num(0)
	negZero := Num(math.Copysign(0, -1))

	if got := MinNum(negInf, nan); !math.IsInf(got.N, -1) {
		t.Errorf("MinNum(-Inf, NaN) = %v, want -Inf", got.N)
	}
	if got := MinNum(nan, negInf); !math.IsInf(got.N, -1) {
		t.Errorf("MinNum(NaN, -Inf) = %v, want -Inf", got.N)
	}
	if got := MinNum(posInf, nan); !math.IsNaN(got.N) {
		t.Errorf("MinNum(+Inf, NaN) = %v, want NaN", got.N)
	}
	if got := MaxNum(posInf, nan); !math.IsInf(got.N, 1) {
		t.Errorf("MaxNum(+Inf, NaN) = %v, want +Inf", got.N)
	}
	if got := MaxNum(nan, posInf); !math.IsInf(got.N, 1) {
		t.Errorf("MaxNum(NaN, +Inf) = %v, want +Inf", got.N)
	}
	if got := MaxNum(negInf, nan); !math.IsNaN(got.N) {
		t.Errorf("MaxNum(-Inf, NaN) = %v, want NaN", got.N)
	}
	if got := MinNum(zero, negZero); !math.Signbit(got.N) {
		t.Errorf("MinNum(0, -0) signbit = false, want true")
	}
	if got := MaxNum(negZero, zero); math.Signbit(got.N) {
		t.Errorf("MaxNum(-0, 0) signbit = true, want false")
	}
}

func TestValueToInt64ExactBoundaries(t *testing.T) {
	maxI64, err := ParseNum("9223372036854775807")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := maxI64.ToInt64(); err != nil || got != math.MaxInt64 {
		t.Errorf("ToInt64(MaxInt64) = %d, %v, want %d", got, err, int64(math.MaxInt64))
	}

	minI64, err := ParseNum("-9223372036854775808")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := minI64.ToInt64(); err != nil || got != math.MinInt64 {
		t.Errorf("ToInt64(MinInt64) = %d, %v, want %d", got, err, int64(math.MinInt64))
	}

	for _, raw := range []string{"9223372036854775808", "-9223372036854775809"} {
		v, err := ParseNum(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := v.ToInt64(); !errors.Is(err, ErrIntRange) {
			t.Errorf("ToInt64(%s) = %d, %v, want ErrIntRange", raw, got, err)
		}
	}
	if _, err := Num(1.5).ToInt64(); !errors.Is(err, ErrNotInteger) {
		t.Errorf("ToInt64(1.5) = %v, want ErrNotInteger", err)
	}
}
