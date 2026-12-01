package scenario

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type StateAssertion struct {
	Path   string
	Equals any // string, json.Number, bool, or nil (JSON null)
}

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func (a *StateAssertion) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fieldError{n.Line, "state assertion must be a mapping"}
	}
	var hasPath, hasEquals bool
	for i := 0; i < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		switch key.Value {
		case "path":
			var path yamlText
			if err := path.UnmarshalYAML(value); err != nil {
				return err
			}
			a.Path, hasPath = string(path), true
		case "equals":
			expected, err := assertionScalar(value)
			if err != nil {
				return err
			}
			a.Equals, hasEquals = expected, true
		default:
			return fieldError{key.Line, "unknown field in state assertion"}
		}
	}
	if !hasPath || !hasEquals {
		return fieldError{n.Line, "state assertion requires path and equals"}
	}
	return nil
}

func assertionScalar(n *yaml.Node) (any, error) {
	if n.Kind == yaml.ScalarNode {
		// The YAML resolver can label numbers outside float range as strings.
		if n.Style == 0 && jsonNumber.MatchString(n.Value) {
			return json.Number(n.Value), nil
		}
		switch n.Tag {
		case "!!str":
			return n.Value, nil
		case "!!bool":
			return strings.EqualFold(n.Value, "true"), nil
		case "!!null":
			if n.Value != "" {
				return nil, nil
			}
		}
	}
	return nil, fieldError{n.Line, "state assertion equals requires a string, JSON number, boolean, or explicit null"}
}

func validAssertionScalar(value any) bool {
	switch value := value.(type) {
	case string:
		return utf8.ValidString(value)
	case json.Number:
		return jsonNumber.MatchString(string(value))
	case bool, nil:
		return true
	default:
		return false
	}
}

// PointerTokens decodes the string representation of an RFC 6901 JSON Pointer.
func PointerTokens(path string) ([]string, bool) {
	if path == "" {
		return nil, true
	}
	if path[0] != '/' || !utf8.ValidString(path) {
		return nil, false
	}
	tokens := strings.Split(path[1:], "/")
	for i, token := range tokens {
		for j := 0; j < len(token); j++ {
			if token[j] == '~' {
				j++
				if j == len(token) || (token[j] != '0' && token[j] != '1') {
					return nil, false
				}
			}
		}
		// Decode ~1 before ~0 so ~01 yields a literal ~1.
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
	}
	return tokens, true
}
