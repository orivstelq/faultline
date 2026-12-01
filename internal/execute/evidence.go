package execute

import (
	"context"
	"encoding/json"
	"github.com/orivstelq/faultline/internal/jsondoc"
	"strconv"
)

const maxJSONDepth = 128

func parseEvidence(ctx context.Context, data []byte) (any, bool) {
	return jsondoc.Parse(ctx, data, maxJSONDepth)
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
