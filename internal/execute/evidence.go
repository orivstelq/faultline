package execute

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

const maxJSONDepth = 128

func parseEvidence(ctx context.Context, data []byte) (any, bool) {
	if ctx.Err() != nil || !json.Valid(data) || !validJSONUnicode(data) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return readValue(ctx, decoder, 0)
}

func readValue(ctx context.Context, decoder *json.Decoder, depth int) (any, bool) {
	if depth > maxJSONDepth || ctx.Err() != nil {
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
			value, valid := readValue(ctx, decoder, depth+1)
			if !valid {
				return nil, false
			}
			object[name] = value
		}
		_, err := decoder.Token()
		return object, err == nil
	case json.Delim('['):
		var array []any
		for decoder.More() {
			value, valid := readValue(ctx, decoder, depth+1)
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

func resolvePointer(value any, tokens []string) (any, bool) {
	for _, token := range tokens {
		switch container := value.(type) {
		case map[string]any:
			var found bool
			value, found = container[token]
			if !found {
				return nil, false
			}
		case []any:
			if len(token) == 0 || (len(token) > 1 && token[0] == '0') {
				return nil, false
			}
			for i := range len(token) {
				if token[i] < '0' || token[i] > '9' {
					return nil, false
				}
			}
			index, err := strconv.Atoi(token)
			if err != nil || index >= len(container) {
				return nil, false
			}
			value = container[index]
		default:
			return nil, false
		}
	}
	return value, true
}

func scalarEqual(expected, actual any) bool {
	switch expected := expected.(type) {
	case nil:
		return actual == nil
	case string:
		value, ok := actual.(string)
		return ok && expected == value
	case bool:
		value, ok := actual.(bool)
		return ok && expected == value
	case json.Number:
		value, ok := actual.(json.Number)
		return ok && numbersEqual(string(expected), string(value))
	default:
		return false
	}
}
