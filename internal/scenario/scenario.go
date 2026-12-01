// Package scenario parses and validates versioned Faultline scenarios.
package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"go.yaml.in/yaml/v3"
)

const MaxBytes = 256 * 1024

type Scenario struct {
	Version         decimal          `yaml:"version"`
	Target          yamlText         `yaml:"target"`
	Request         Request          `yaml:"request"`
	Execution       Execution        `yaml:"execution"`
	Verification    *Verification    `yaml:"verification"`
	StateAssertions []StateAssertion `yaml:"state_assertions"`
}

type Request struct {
	ExpectedStatuses []decimal  `yaml:"expected_statuses"`
	Method           yamlText   `yaml:"method"`
	Path             yamlText   `yaml:"path"`
	Headers          Headers    `yaml:"headers"`
	Body             *yamlText  `yaml:"body"`
	EventBodies      []yamlText `yaml:"event_bodies"`
}

type Execution struct {
	RequestCount    decimal   `yaml:"request_count"`
	Concurrency     decimal   `yaml:"concurrency"`
	InitialDelay    duration  `yaml:"initial_delay"`
	BetweenRequests duration  `yaml:"between_requests"`
	Schedule        Schedule  `yaml:"schedule"`
	RequireOverlap  bool      `yaml:"require_overlap"`
	DispatchWindow  *duration `yaml:"dispatch_window"`
	Limits          Limits    `yaml:"limits"`
}

type Limits struct {
	RequestTimeout   duration `yaml:"request_timeout"`
	OverallTimeout   duration `yaml:"overall_timeout"`
	MaxResponseBytes decimal  `yaml:"max_response_bytes"`
}

type Verification struct {
	Path    yamlText `yaml:"path"`
	Headers Headers  `yaml:"headers"`
}

type Headers map[string]yamlText

type yamlText string
type decimal int
type duration time.Duration

func (d duration) String() string { return time.Duration(d).String() }

type fieldError struct {
	line int
	rule string
}

func (e fieldError) Error() string {
	return fmt.Sprintf("scenario line %d: %s", e.line, e.rule)
}

func (s *yamlText) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return fieldError{n.Line, "expected a string"}
	}
	*s = yamlText(n.Value)
	return nil
}

func (d *decimal) UnmarshalYAML(n *yaml.Node) error {
	v, err := strconv.Atoi(n.Value)
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || err != nil || strconv.Itoa(v) != n.Value {
		return fieldError{n.Line, "expected a decimal integer"}
	}
	*d = decimal(v)
	return nil
}

func (d *duration) UnmarshalYAML(n *yaml.Node) error {
	var s yamlText
	if err := s.UnmarshalYAML(n); err != nil {
		return err
	}
	v, err := time.ParseDuration(string(s))
	if err != nil {
		return fieldError{n.Line, "expected a Go duration such as 250ms or 2s"}
	}
	*d = duration(v)
	return nil
}

// Parse checks the document before decoding its typed fields. Errors never
// interpolate YAML values or keys.
func Parse(r io.Reader) (Scenario, error) {
	var s Scenario
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return s, errors.New("could not read scenario")
	}
	if len(data) > MaxBytes {
		return s, fmt.Errorf("scenario exceeds %d bytes", MaxBytes)
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return s, errors.New("scenario must contain a valid YAML mapping")
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return s, errors.New("scenario must contain exactly one YAML document")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return s, errors.New("scenario must be a YAML mapping")
	}
	if err := checkNode(doc.Content[0], 0, ordinaryField); err != nil {
		return s, err
	}

	dec = yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		var fieldErr fieldError
		if errors.As(err, &fieldErr) {
			return Scenario{}, fieldErr
		}
		return Scenario{}, errors.New("scenario has an unknown field or invalid field type")
	}
	if err := s.Validate(); err != nil {
		return Scenario{}, err
	}
	return s, nil
}

type yamlLocation int

const (
	ordinaryField yamlLocation = iota
	assertionList
	assertionMapping
	assertionEquals
	executionMapping
	requireOverlap
)

func checkNode(n *yaml.Node, depth int, location yamlLocation) error {
	if depth > 16 {
		return fieldError{n.Line, "YAML nesting exceeds 16 levels"}
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 {
		return fieldError{n.Line, "YAML aliases, anchors, and explicit type tags are unsupported"}
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.Tag != "!!map" {
			return fieldError{n.Line, "expected a plain YAML mapping"}
		}
		keys := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "<<" {
				return fieldError{key.Line, "mapping keys must be strings and cannot be merge keys"}
			}
			if _, exists := keys[key.Value]; exists {
				return fieldError{key.Line, "duplicate mapping key"}
			}
			keys[key.Value] = struct{}{}
		}
	case yaml.SequenceNode:
		if n.Tag != "!!seq" {
			return fieldError{n.Line, "expected a plain YAML sequence"}
		}
	case yaml.ScalarNode:
		if location == requireOverlap && n.Tag != "!!bool" {
			return fieldError{n.Line, "execution.require_overlap must be a boolean"}
		}
		if location != assertionEquals && location != requireOverlap && n.Tag != "!!str" && n.Tag != "!!int" {
			return fieldError{n.Line, "expected a string or decimal integer"}
		}
	default:
		return fieldError{n.Line, "unsupported YAML node"}
	}
	for i, child := range n.Content {
		next := ordinaryField
		isValue := n.Kind == yaml.MappingNode && i%2 == 1
		switch {
		case depth == 0 && isValue && n.Content[i-1].Value == "execution":
			next = executionMapping
		case location == executionMapping && isValue && n.Content[i-1].Value == "require_overlap":
			if child.Kind != yaml.ScalarNode {
				return fieldError{child.Line, "execution.require_overlap must be a boolean"}
			}
			next = requireOverlap
		case depth == 0 && isValue && n.Content[i-1].Value == "state_assertions":
			next = assertionList
		case location == assertionList && n.Kind == yaml.SequenceNode:
			next = assertionMapping
		case location == assertionMapping && isValue && n.Content[i-1].Value == "equals":
			next = assertionEquals
		}
		if err := checkNode(child, depth+1, next); err != nil {
			return err
		}
	}
	return nil
}
