// conditions.go defines interaction rules and validates their condition trees.

package controller

import (
	"errors"
	"math"
	"time"
)

type ReadSpec struct {
	Plugin      string `json:"plugin"`
	Source      string `json:"source"`
	Measurement string `json:"measurement"`
}
type WriteSpec struct {
	Plugin      string `json:"plugin"`
	Destination string `json:"destination"`
	Action      string `json:"action"`
}

// ConditionSpec is either one comparison or a nonempty any/all group. A leaf
// may override the legacy interaction-level read; groups cannot contain leaves.
type ConditionSpec struct {
	Any      []ConditionSpec `json:"any,omitempty"`
	All      []ConditionSpec `json:"all,omitempty"`
	Read     *ReadSpec       `json:"read,omitempty"`
	Operator string          `json:"operator,omitempty"`
	Value    *float64        `json:"value,omitempty"`
	Unit     string          `json:"unit,omitempty"`
}
type Interaction struct {
	Name      string        `json:"name"`
	Enabled   bool          `json:"enabled"`
	Interval  string        `json:"interval"`
	Read      *ReadSpec     `json:"read,omitempty"`
	Condition ConditionSpec `json:"condition"`
	Write     WriteSpec     `json:"write"`
}
type Decision struct {
	Name    string `json:"name"`
	Matched bool   `json:"matched"`
}

// ValidateInteractions checks structure, limits and loaded references without plugin I/O.
func (c Controller) ValidateInteractions(rules []Interaction) error {
	if len(rules) > 100 {
		return errors.New("controller supports at most 100 interactions per evaluation")
	}
	names := map[string]bool{}
	for _, rule := range rules {
		if rule.Name == "" || names[rule.Name] {
			return errors.New("interaction names must be nonempty and unique")
		}
		names[rule.Name] = true
		interval, err := time.ParseDuration(rule.Interval)
		if err != nil || interval <= 0 {
			return errors.New("interaction interval must be a positive duration")
		}
		if c.Plugins[rule.Write.Plugin] == nil || rule.Write.Destination == "" || rule.Write.Action == "" {
			return errors.New("interaction requires a loaded writer, destination and action")
		}
		nodes := 0
		if err := c.validateCondition(rule.Condition, rule.Read, 0, &nodes); err != nil {
			return err
		}
	}
	return nil
}

func (c Controller) validateCondition(condition ConditionSpec, fallback *ReadSpec, depth int, nodes *int) error {
	*nodes = *nodes + 1
	if depth > 16 || *nodes > 128 {
		return errors.New("condition tree exceeds depth 16 or 128 nodes")
	}
	group := condition.Any != nil || condition.All != nil
	if group {
		if (condition.Any != nil && condition.All != nil) || condition.Read != nil || condition.Operator != "" || condition.Value != nil || condition.Unit != "" {
			return errors.New("a condition group must contain only one any/all array")
		}
		children := condition.Any
		if condition.All != nil {
			children = condition.All
		}
		if len(children) == 0 {
			return errors.New("any/all conditions must not be empty")
		}
		for _, child := range children {
			if err := c.validateCondition(child, fallback, depth+1, nodes); err != nil {
				return err
			}
		}
		return nil
	}
	if condition.Operator != "greater_than" && condition.Operator != "less_than" {
		return errors.New("comparison operator must be greater_than or less_than")
	}
	if condition.Value == nil || math.IsNaN(*condition.Value) || math.IsInf(*condition.Value, 0) {
		return errors.New("comparison value must be a finite number")
	}
	source := condition.Read
	if source == nil {
		source = fallback
	}
	if source == nil || c.Plugins[source.Plugin] == nil || source.Source == "" || source.Measurement == "" {
		return errors.New("comparison requires a loaded plugin, source and measurement")
	}
	return nil
}
