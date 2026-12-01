package execute

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/orivstelq/faultline/internal/scenario"
)

func TestEvidenceSyntax(t *testing.T) {
	tests := []struct {
		name, document string
		valid          bool
	}{
		{"object", `{"a":1,"A":2}`, true},
		{"null root", `null`, true},
		{"array root", `[false, null, "value"]`, true},
		{"surrogate pair", `{"\uD83D\uDE00":"\uD834\uDD1E","escaped":"\\uD800"}`, true},
		{"escaped quote", `"a\"b"`, true},
		{"replacement character", `"\uFFFD"`, true},
		{"nested duplicate", `[{"a":1,"a":2}]`, false},
		{"equivalent keys", `{"a":1,"\u0061":2}`, false},
		{"duplicate after null", `{"a":null,"a":false}`, false},
		{"two documents", `null {}`, false},
		{"truncated", `{"value":`, false},
		{"empty", "  \n", false},
		{"invalid UTF-8", "\"\xff\"", false},
		{"unpaired high surrogate", `"\uD800"`, false},
		{"unpaired low surrogate", `"\uDC00"`, false},
		{"bad surrogate pair", `"\uD800\u0000"`, false},
		{"bad escape", `"\u00ZZ"`, false},
		{"leading zero", `01`, false},
		{"trailing comma", `[1,]`, false},
		{"excessive nesting", strings.Repeat("[", maxJSONDepth+1) + "true" + strings.Repeat("]", maxJSONDepth+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := parseEvidence(context.Background(), []byte(tt.document)); ok != tt.valid {
				t.Fatalf("parse validity %t, want %t", ok, tt.valid)
			}
		})
	}
}

func TestPointerResolutionAndScalarEquality(t *testing.T) {
	document, ok := parseEvidence(context.Background(), []byte(`{"a/b":{"~":{"~1":[null,true,"1",1,{},[]]}},"":false,"01":"object key"}`))
	if !ok {
		t.Fatal("invalid test document")
	}
	tests := []struct {
		path  string
		want  any
		found bool
		match bool
	}{
		{"/a~1b/~0/~01/0", nil, true, true},
		{"/a~1b/~0/~01/1", true, true, true},
		{"/a~1b/~0/~01/2", "1", true, true},
		{"/a~1b/~0/~01/3", json.Number("1.00"), true, true},
		{"/a~1b/~0/~01/3", "1", true, false},
		{"/a~1b/~0/~01/4", nil, true, false},
		{"/a~1b/~0/~01/5", false, true, false},
		{"/a~1b/~0/~01/0/child", nil, false, false},
		{"/a~1b/~0/~01/01", nil, false, false},
		{"/a~1b/~0/~01/-", nil, false, false},
		{"/a~1b/~0/~01/+1", nil, false, false},
		{"/a~1b/~0/~01/12345678901234567890123456", nil, false, false},
		{"/a~1b/~0/~01/6", nil, false, false},
		{"/missing", nil, false, false},
		{"/", false, true, true},
		{"/01", "object key", true, true},
		{"", nil, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			tokens, ok := scenario.PointerTokens(tt.path)
			if !ok {
				t.Fatal("invalid test pointer")
			}
			value, found := resolvePointer(document, tokens)
			if found != tt.found || (found && scalarEqual(tt.want, value)) != tt.match {
				t.Fatalf("value %v found %t, want found %t and match %t", value, found, tt.found, tt.match)
			}
		})
	}
}

func TestNumberPrecision(t *testing.T) {
	tests := []struct {
		a, b  string
		equal bool
	}{
		{"9007199254740992", "9007199254740993", false},
		{"9007199254740993", "9.007199254740993e15", true},
		{"0.10000000000000000001", "0.10000000000000000002", false},
		{"-12.34000", "-1234e-2", true},
		{"12.34", "-12.34", false},
		{"-0", "0.000e999999999999999999999", true},
		{"0.01e1", "1e-1", true},
		{"1e-1", "0.01e1", true},
		{"10e-7", "100e-8", true},
		{"10e999999999999999999999", "1e1000000000000000000000", true},
		{"1e-999999999999999999999", "10e-1000000000000000000000", true},
		{"1e-999999999999999999999", "10e-1000000000000000000001", false},
		{"100", "1e+0000000000000000002", true},
	}
	for _, tt := range tests {
		for _, pair := range [][2]string{{tt.a, tt.b}, {tt.b, tt.a}} {
			if got := numbersEqual(pair[0], pair[1]); got != tt.equal {
				t.Errorf("numbersEqual(%s, %s) = %t, want %t", pair[0], pair[1], got, tt.equal)
			}
		}
	}
}
