package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type rulePlugin struct {
	measuredAt        *time.Time
	values            map[string]any
	unit              string
	reads             map[string]int
	writes            []api.Command
	readErr, writeErr error
	wrongSource       bool
}

func (p *rulePlugin) ListDevices(context.Context) ([]api.Device, error) {
	return nil, api.ErrNotImplemented
}
func (p *rulePlugin) DeviceDetails(context.Context, string) (api.DeviceDetails, error) {
	return api.DeviceDetails{}, api.ErrNotImplemented
}
func (p *rulePlugin) ReadMeasurement(ctx context.Context, r api.ReadRequest) (api.Measurement, error) {
	if err := ctx.Err(); err != nil {
		return api.Measurement{}, err
	}
	p.reads[r.Source]++
	if p.readErr != nil {
		return api.Measurement{}, p.readErr
	}
	source := r.Source
	if p.wrongSource {
		source = "other-source"
	}
	return api.Measurement{DeviceID: source, Measurement: r.Measurement, Value: p.values[r.Source], Unit: p.unit, MeasuredAt: p.measuredAt}, nil
}
func (p *rulePlugin) Write(_ context.Context, command api.Command) error {
	p.writes = append(p.writes, command)
	return p.writeErr
}
func threshold(value float64) *float64 { return &value }
func comparison(source, operator string, value float64) controller.ConditionSpec {
	return controller.ConditionSpec{Read: &controller.ReadSpec{Plugin: "reader", Source: source, Measurement: "radon"}, Operator: operator, Value: threshold(value), Unit: "pCi/L"}
}
func rules() []controller.Interaction {
	return []controller.Interaction{
		{Name: "synthetic-on", Enabled: true, Interval: "5m", Condition: controller.ConditionSpec{Any: []controller.ConditionSpec{comparison("living-source", "greater_than", 10), comparison("basement-source", "greater_than", 20)}}, Write: controller.WriteSpec{Plugin: "writer", Destination: "synthetic-plug", Action: "turn_on"}},
		{Name: "synthetic-off", Enabled: true, Interval: "5m", Condition: controller.ConditionSpec{All: []controller.ConditionSpec{comparison("living-source", "less_than", 8), comparison("basement-source", "less_than", 18)}}, Write: controller.WriteSpec{Plugin: "writer", Destination: "synthetic-plug", Action: "turn_off"}},
	}
}
func ruleController(living, basement any) (controller.Controller, *rulePlugin, *rulePlugin) {
	reader := &rulePlugin{values: map[string]any{"living-source": living, "basement-source": basement}, reads: map[string]int{}, unit: "pCi/L"}
	writer := &rulePlugin{}
	return controller.Controller{Plugins: map[string]api.Plugin{"reader": reader, "writer": writer}}, reader, writer
}
func TestCompoundRulesAndHysteresis(t *testing.T) {
	for _, tc := range []struct {
		name             string
		living, basement float64
		action           string
	}{
		{"living high", 11, 19, "turn_on"}, {"basement high", 9, 21, "turn_on"}, {"both high", 11, 21, "turn_on"},
		{"both low", 7, 17, "turn_off"}, {"living low alone", 7, 19, ""}, {"basement low alone", 9, 17, ""},
		{"dead band", 9, 19, ""}, {"on equality", 10, 20, ""}, {"living off equality", 8, 17, ""}, {"basement off equality", 7, 18, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, reader, writer := ruleController(tc.living, tc.basement)
			if err := c.RunInteractions(context.Background(), rules()); err != nil {
				t.Fatal(err)
			}
			if reader.reads["living-source"] != 1 || reader.reads["basement-source"] != 1 {
				t.Error("both logical rules must use one shared reading per sensor in a batch")
			}
			if tc.action == "" {
				if len(writer.writes) != 0 {
					t.Error("neither matched rule must leave the current plug state untouched")
				}
				return
			}
			if len(writer.writes) != 1 || writer.writes[0].Action != tc.action || writer.writes[0].Destination != "synthetic-plug" {
				t.Errorf("OR-on/AND-off must issue only the expected absolute command %q; got %v", tc.action, writer.writes)
			}
		})
	}
}
func TestNestedRulesLegacyReadAndPreview(t *testing.T) {
	c, reader, writer := ruleController(11, 17)
	configured := rules()[:1]
	configured[0].Enabled = false
	configured[0].Read = &controller.ReadSpec{Plugin: "reader", Source: "living-source", Measurement: "radon"}
	configured[0].Condition = controller.ConditionSpec{All: []controller.ConditionSpec{
		{Operator: "greater_than", Value: threshold(10), Unit: "pCi/L"},
		{Any: []controller.ConditionSpec{comparison("basement-source", "less_than", 18), comparison("living-source", "less_than", 8)}},
	}}
	decisions, err := c.EvaluateInteractions(context.Background(), configured)
	if err != nil || len(decisions) != 1 || !decisions[0].Matched || len(writer.writes) != 0 {
		t.Fatalf("read-only preview must evaluate nested any/all and inherited legacy reads even for disabled rules: %v", err)
	}
	reader.reads = map[string]int{}
	if err := c.RunInteractions(context.Background(), configured); err != nil || len(reader.reads) != 0 || len(writer.writes) != 0 {
		t.Error("disabled interactions must perform no reads or writes")
	}
	// The original single-read, single-comparison JSON remains valid.
	var legacy controller.Interaction
	raw := `{"name":"legacy","enabled":true,"interval":"5m","read":{"plugin":"reader","source":"living-source","measurement":"radon"},"condition":{"operator":"greater_than","value":0,"unit":"pCi/L"},"write":{"plugin":"writer","destination":"synthetic-plug","action":"turn_on"}}`
	if json.Unmarshal([]byte(raw), &legacy) != nil {
		t.Fatal("legacy config must decode")
	}
	if err := c.RunInteractions(context.Background(), []controller.Interaction{legacy}); err != nil || len(writer.writes) != 1 {
		t.Fatalf("legacy zero threshold must remain valid and retain controller behavior: %v", err)
	}
}
func TestEvaluationFailuresPreventAllWrites(t *testing.T) {
	sentinel := errors.New("synthetic-read-failure")
	for _, tc := range []struct {
		name   string
		change func(*rulePlugin)
	}{
		{"read failure", func(p *rulePlugin) { p.readErr = sentinel }},
		{"unit mismatch", func(p *rulePlugin) { p.unit = "Bq/m³" }},
		{"wrong source", func(p *rulePlugin) { p.wrongSource = true }},
		{"null value", func(p *rulePlugin) { p.values["basement-source"] = nil }},
		{"boolean value", func(p *rulePlugin) { p.values["basement-source"] = false }},
		{"string value", func(p *rulePlugin) { p.values["basement-source"] = "21" }},
		{"nonfinite value", func(p *rulePlugin) { p.values["basement-source"] = math.Inf(1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, reader, writer := ruleController(11, 21)
			tc.change(reader)
			err := c.RunInteractions(context.Background(), rules())
			if err == nil || len(writer.writes) != 0 {
				t.Fatal("any read/comparison error, including an OR operand after an already true operand, must stop every write")
			}
			if tc.name == "read failure" && !errors.Is(err, sentinel) {
				t.Error("provider errors must retain their cause")
			}
		})
	}
}
func TestConflictAndDuplicateCommands(t *testing.T) {
	c, _, writer := ruleController(30, 30)
	configured := rules()
	configured[1].Condition = configured[0].Condition
	if err := c.RunInteractions(context.Background(), configured); err == nil || len(writer.writes) != 0 {
		t.Error("conflicting matched commands for one writer/destination must prevent every write")
	}
	configured[1].Write.Action = "turn_on"
	if err := c.RunInteractions(context.Background(), configured); err != nil || len(writer.writes) != 1 {
		t.Fatalf("duplicate matching absolute commands must be coalesced within a batch: %v", err)
	}
	c, _, writer = ruleController(30, 30)
	failure := errors.New("synthetic-command-rejection")
	writer.writeErr = failure
	if err := c.RunInteractions(context.Background(), rules()); !errors.Is(err, failure) || len(writer.writes) != 1 {
		t.Error("write failure must preserve its cause without retrying the command")
	}
}
func TestRawNumericValuesAndCancellation(t *testing.T) {
	c, reader, writer := ruleController(json.RawMessage(`11`), json.Number("19"))
	if err := c.RunInteractions(context.Background(), rules()); err != nil || len(writer.writes) != 1 {
		t.Fatalf("numeric values reported through the common API must support both native numbers and raw JSON numbers: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader.reads = map[string]int{}
	writer.writes = nil
	if err := c.RunInteractions(ctx, rules()); !errors.Is(err, context.Canceled) || len(reader.reads) != 0 || len(writer.writes) != 0 {
		t.Error("canceled evaluations must stop before plugin I/O")
	}
}

func TestFalseAndOperandDoesNotHideReadFailure(t *testing.T) {
	c, _, writer := ruleController(9, nil)
	// The first OFF comparison is already false; the second still must be valid.
	if err := c.RunInteractions(context.Background(), rules()[1:]); err == nil || len(writer.writes) != 0 {
		t.Error("a false AND operand must not suppress an invalid later reading or permit writes")
	}
}

func TestFreshnessPolicyBlocksMissingStaleAndFutureSamples(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stale := now.Add(-2 * time.Hour)
	future := now.Add(time.Second)
	boundary := now.Add(-time.Hour)
	for _, tc := range []struct {
		name  string
		at    *time.Time
		valid bool
	}{{"missing", nil, false}, {"stale", &stale, false}, {"future", &future, false}, {"inclusive freshness boundary", &boundary, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c, reader, writer := ruleController(30, 30)
			reader.measuredAt = tc.at
			c.MaxReadingAge = time.Hour
			c.Now = func() time.Time { return now }
			err := c.RunInteractions(context.Background(), rules())
			if tc.valid {
				if err != nil || len(writer.writes) != 1 {
					t.Fatalf("a reading exactly at the maximum age must remain valid: %v", err)
				}
				return
			}
			if err == nil || len(writer.writes) != 0 {
				t.Error("missing, stale and future timestamps must prevent freshness-protected writes")
			}
		})
	}
}
