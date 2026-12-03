package controller_test

import (
	"context"
	"math"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

func TestMalformedConditionsFailBeforePluginIO(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*controller.Interaction)
	}{
		{"empty any", func(r *controller.Interaction) {
			r.Condition = controller.ConditionSpec{Any: []controller.ConditionSpec{}}
		}},
		{"empty all", func(r *controller.Interaction) {
			r.Condition = controller.ConditionSpec{All: []controller.ConditionSpec{}}
		}},
		{"both group modes", func(r *controller.Interaction) { r.Condition.All = r.Condition.Any }},
		{"mixed group and leaf", func(r *controller.Interaction) { r.Condition.Operator = "greater_than" }},
		{"missing comparison value", func(r *controller.Interaction) { r.Condition.Any[0].Value = nil }},
		{"invalid operator", func(r *controller.Interaction) { r.Condition.Any[0].Operator = "equals" }},
		{"no reader", func(r *controller.Interaction) { r.Condition.Any[0].Read.Plugin = "missing" }},
		{"no source", func(r *controller.Interaction) { r.Condition.Any[0].Read.Source = "" }},
		{"no measurement", func(r *controller.Interaction) { r.Condition.Any[0].Read.Measurement = "" }},
		{"no writer", func(r *controller.Interaction) { r.Write.Plugin = "missing" }},
		{"no destination", func(r *controller.Interaction) { r.Write.Destination = "" }},
		{"no action", func(r *controller.Interaction) { r.Write.Action = "" }},
		{"no name", func(r *controller.Interaction) { r.Name = "" }},
		{"invalid interval", func(r *controller.Interaction) { r.Interval = "bad" }},
		{"nonpositive interval", func(r *controller.Interaction) { r.Interval = "0s" }},
		{"nonfinite threshold", func(r *controller.Interaction) { r.Condition.Any[0].Value = threshold(math.NaN()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, reader, writer := ruleController(30, 30)
			configured := rules()
			tc.change(&configured[0])
			if err := c.RunInteractions(context.Background(), configured); err == nil || len(reader.reads) != 0 || len(writer.writes) != 0 {
				t.Fatal("malformed condition/configuration must fail validation before plugin reads or writes")
			}
		})
	}
}
func TestConditionLimitsAndDuplicateNames(t *testing.T) {
	c, reader, writer := ruleController(30, 30)
	configured := rules()
	configured[1].Name = configured[0].Name
	if _, err := c.EvaluateInteractions(context.Background(), configured); err == nil {
		t.Error("duplicate names must fail")
	}
	condition := comparison("living-source", "greater_than", 10)
	for i := 0; i < 18; i++ {
		condition = controller.ConditionSpec{All: []controller.ConditionSpec{condition}}
	}
	configured = rules()[:1]
	configured[0].Condition = condition
	if _, err := c.EvaluateInteractions(context.Background(), configured); err == nil {
		t.Error("excessively nested trees must fail before recursive evaluation")
	}
	configured = rules()[:1]
	configured[0].Condition = controller.ConditionSpec{Any: make([]controller.ConditionSpec, 129)}
	for i := range configured[0].Condition.Any {
		configured[0].Condition.Any[i] = comparison("living-source", "greater_than", 10)
	}
	if _, err := c.EvaluateInteractions(context.Background(), configured); err == nil {
		t.Error("oversized trees must fail")
	}
	if _, err := c.EvaluateInteractions(context.Background(), make([]controller.Interaction, 101)); err == nil {
		t.Error("oversized interaction batches must fail")
	}
	if len(reader.reads) != 0 || len(writer.writes) != 0 {
		t.Error("invalid rule collections must not contact plugins")
	}
}
