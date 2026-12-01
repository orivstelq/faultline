// Package jsondoc parses a single strict, depth-bounded JSON document.
package jsondoc

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

func Parse(ctx context.Context, data []byte, maxDepth int) (any, bool) {
	if ctx.Err() != nil || !json.Valid(data) || !validJSONUnicode(data) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return readValue(ctx, decoder, 0, maxDepth)
}

func readValue(ctx context.Context, decoder *json.Decoder, depth, maxDepth int) (any, bool) {
	if depth > maxDepth || ctx.Err() != nil {
		return nil, false
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		object := make(map[string]any)
		for decoder.More() {
			key, err := decoder.Token()
			name, stringKey := key.(string)
			if err != nil || !stringKey {
				return nil, false
			}
			if _, duplicate := object[name]; duplicate {
				return nil, false
			}
			value, valid := readValue(ctx, decoder, depth+1, maxDepth)
			if !valid {
				return nil, false
			}
			object[name] = value
		}
		_, err := decoder.Token()
		return object, err == nil
	case json.Delim('['):
		array := make([]any, 0)
		for decoder.More() {
			value, valid := readValue(ctx, decoder, depth+1, maxDepth)
			if !valid {
				return nil, false
			}
			array = append(array, value)
		}
		_, err := decoder.Token()
		return array, err == nil
	default:
		return token, true
	}
}

// The standard decoder replaces malformed Unicode with U+FFFD. Reject it
// first so distinct wire data cannot be mistaken for the same string or key.
func validJSONUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	inString := false
	for i := 0; i < len(data); i++ {
		switch {
		case data[i] == '"':
			inString = !inString
		case inString && data[i] == '\\':
			i++
			if data[i] != 'u' {
				continue
			}
			// json.Valid has already checked the hex digits and escape length.
			first, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
			i += 4
			switch {
			case first >= 0xdc00 && first <= 0xdfff:
				return false
			case first >= 0xd800 && first <= 0xdbff:
				if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return false
				}
				second, _ := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
				if second < 0xdc00 || second > 0xdfff {
					return false
				}
				i += 6
			}
		}
	}
	return true
}
