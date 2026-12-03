// evaluate.go evaluates conditions using shared readings and freshness checks.

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// EvaluateInteractions is read-only and previews even disabled interactions.
// Every required source/measurement is read at most once across the entire batch.
// All operands are evaluated: a matching OR branch never hides a failed reading.
func (c Controller) EvaluateInteractions(ctx context.Context, rules []Interaction) ([]Decision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.ValidateInteractions(rules); err != nil {
		return nil, err
	}
	cache := map[ReadSpec]api.Measurement{}
	decisions := make([]Decision, 0, len(rules))
	for _, rule := range rules {
		matched, err := c.evaluateCondition(ctx, rule.Condition, rule.Read, cache)
		if err != nil {
			return nil, err
		}
		decisions = append(decisions, Decision{Name: rule.Name, Matched: matched})
	}
	return decisions, nil
}

func (c Controller) evaluateCondition(ctx context.Context, condition ConditionSpec, fallback *ReadSpec, cache map[ReadSpec]api.Measurement) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if condition.Any != nil || condition.All != nil {
		children := condition.Any
		matched := false
		if condition.All != nil {
			children = condition.All
			matched = true
		}
		for _, child := range children {
			value, err := c.evaluateCondition(ctx, child, fallback, cache)
			if err != nil {
				return false, err
			}
			if condition.All != nil {
				matched = matched && value
			} else {
				matched = matched || value
			}
		}
		return matched, nil
	}
	source := condition.Read
	if source == nil {
		source = fallback
	}
	reading, ok := cache[*source]
	if !ok {
		var err error
		reading, err = c.Plugins[source.Plugin].ReadMeasurement(ctx, api.ReadRequest{Source: source.Source, Measurement: source.Measurement})
		if err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		cache[*source] = reading
	}
	if c.MaxReadingAge > 0 {
		now := time.Now()
		if c.Now != nil {
			now = c.Now()
		}
		if reading.MeasuredAt == nil || reading.MeasuredAt.IsZero() {
			return false, errors.New("condition reading requires a measurement timestamp")
		}
		age := now.Sub(*reading.MeasuredAt)
		if age < 0 || age > c.MaxReadingAge {
			return false, errors.New("condition reading is stale or has a future timestamp")
		}
	}
	if reading.DeviceID != source.Source || reading.Measurement != source.Measurement {
		return false, errors.New("plugin reading does not match the requested source and measurement")
	}
	if reading.Unit != condition.Unit {
		return false, errors.New("measurement and condition units do not match")
	}
	value, err := comparisonValue(reading.Value)
	if err != nil {
		return false, err
	}
	if condition.Operator == "greater_than" {
		return value > *condition.Value, nil
	}
	return value < *condition.Value, nil
}

func comparisonValue(value any) (float64, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, errors.New("condition requires a finite numeric reading")
	}
	var number *float64
	if json.Unmarshal(raw, &number) != nil || number == nil || math.IsNaN(*number) || math.IsInf(*number, 0) {
		return 0, errors.New("condition requires a finite numeric reading")
	}
	return *number, nil
}
