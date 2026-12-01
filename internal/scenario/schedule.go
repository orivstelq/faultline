package scenario

import (
	"errors"
	"strconv"
	"time"

	"go.yaml.in/yaml/v3"
)

type Schedule struct {
	Order     yamlText   `yaml:"order"`
	Seed      *seed      `yaml:"seed"`
	Delays    []duration `yaml:"delays"`
	MaxJitter *duration  `yaml:"max_jitter"`
}

type seed uint64

func (s *seed) UnmarshalYAML(n *yaml.Node) error {
	value, err := strconv.ParseUint(n.Value, 10, 64)
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || err != nil || strconv.FormatUint(value, 10) != n.Value {
		return fieldError{n.Line, "schedule seed must be an unsigned decimal integer"}
	}
	*s = seed(value)
	return nil
}

func (e Execution) validateSchedule(events int) error {
	s := e.Schedule
	switch s.Order {
	case "", "listed":
	case "shuffle":
		if events < 2 {
			return errors.New("schedule shuffle requires at least two request.event_bodies")
		}
	default:
		return errors.New("schedule order must be listed or shuffle")
	}
	randomized := s.Order == "shuffle" || s.MaxJitter != nil
	if randomized != (s.Seed != nil) {
		return errors.New("schedule seed is required for shuffle or max_jitter and only valid with either")
	}
	if s.Delays != nil && s.MaxJitter != nil {
		return errors.New("schedule delays and max_jitter are mutually exclusive")
	}
	if s.Delays != nil && len(s.Delays) != int(e.RequestCount) {
		return errors.New("schedule delays must have exactly request_count entries")
	}
	if s.MaxJitter != nil && (*s.MaxJitter <= 0 || !e.validScheduleDelay(*s.MaxJitter)) {
		return errors.New("schedule max_jitter must be positive, at most 30s, and less than overall_timeout")
	}
	for _, delay := range s.Delays {
		if !e.validScheduleDelay(delay) {
			return errors.New("schedule delays must be between 0s and 30s and less than overall_timeout")
		}
	}
	return nil
}

func (e Execution) validScheduleDelay(delay duration) bool {
	return delay >= 0 && delay <= duration(30*time.Second) && delay < e.Limits.OverallTimeout
}
