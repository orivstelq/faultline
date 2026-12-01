package execute

import (
	"encoding/json"
	"math/big"
	"regexp"
	"strconv"
	"testing"
)

var boundedDecimal = regexp.MustCompile(`^-?(?:0|[1-9][0-9]{0,31})(?:\.[0-9]{1,32})?(?:[eE][+-]?[0-9]{1,3})?$`)

func FuzzNumbersEqual(f *testing.F) {
	for _, pair := range [][2]string{
		{"1.000", "1"}, {"-0.0E-100", "0"}, {"9007199254740993", "9.007199254740993e15"},
		{"123450e-1", "1234.500e+1"}, {"1e-99", "0.1e-98"}, {"1e9", "9e8"}, {"-12.3", "12.3"},
	} {
		f.Add(pair[0], pair[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a) > 72 || len(b) > 72 || !boundedDecimal.MatchString(a) || !boundedDecimal.MatchString(b) {
			return
		}
		x, okX := new(big.Rat).SetString(a)
		y, okY := new(big.Rat).SetString(b)
		if !okX || !okY {
			t.Fatal("bounded reference rejected a decimal")
		}
		want := x.Cmp(y) == 0
		if numbersEqual(a, b) != want || numbersEqual(b, a) != want || !numbersEqual(a, a) {
			t.Fatalf("exact equality of %q and %q should be %v", a, b, want)
		}
	})
}

func FuzzEquivalentDecimalForms(f *testing.F) {
	f.Add(int32(-123450), int8(-5))
	f.Add(int32(0), int8(20))
	f.Fuzz(func(t *testing.T, coefficient int32, exponent int8) {
		a := strconv.FormatInt(int64(coefficient), 10) + "e" + strconv.Itoa(int(exponent))
		b := strconv.FormatInt(int64(coefficient)*100, 10) + "e" + strconv.Itoa(int(exponent)-2)
		c := strconv.FormatInt(int64(coefficient)*100+1, 10) + "e" + strconv.Itoa(int(exponent)-2)
		if !scalarEqual(json.Number(a), json.Number(b)) || scalarEqual(json.Number(a), json.Number(c)) {
			t.Fatalf("unexpected comparison of %s with %s and %s", a, b, c)
		}
	})
}
