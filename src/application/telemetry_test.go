package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type observedFake struct {
	fakePlugin
	value       float64
	values      map[string]float64
	on          bool
	lag         bool
	stateErr    error
	statusReads int
	afterRead   func()
	inspect     func(context.Context) error
}

func (p *observedFake) DescribeCommand(command api.Command) (api.Property, error) {
	value, _ := json.Marshal(command.Action == "turn_on")
	return api.Property{Code: "synthetic-switch", Value: value}, nil
}

func (p *observedFake) ReadMeasurement(ctx context.Context, r api.ReadRequest) (api.Measurement, error) {
	reading, err := p.fakePlugin.ReadMeasurement(ctx, r)
	reading.Value = p.value
	if value, ok := p.values[r.Source]; ok {
		reading.Value = value
	}
	if p.afterRead != nil {
		p.afterRead()
	}
	return reading, err
}
func (p *observedFake) DeviceDetails(ctx context.Context, id string) (api.DeviceDetails, error) {
	p.statusReads++
	if p.inspect != nil {
		if err := p.inspect(ctx); err != nil {
			return api.DeviceDetails{}, err
		}
	}
	raw, _ := json.Marshal(p.on)
	return api.DeviceDetails{Device: api.Device{ID: id}, Status: []api.Property{{Code: "synthetic-switch", Value: raw}}}, p.stateErr
}
func (p *observedFake) Write(ctx context.Context, command api.Command) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := p.fakePlugin.Write(ctx, command)
	if err == nil && !p.lag {
		p.on = command.Action == "turn_on"
	}
	return err
}

func TestSlowOptionalInspectionReservesTimeForEveryWrite(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	app.timeout = time.Second
	second := app.Rules[0]
	second.Name, second.Write.Destination = "second-rule", "second-plug"
	app.Rules = append(app.Rules, second)
	p.inspect = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	if err := app.Once(context.Background()); err != nil || p.writes != 2 {
		t.Fatalf("optional inspection must leave the cycle deadline available for both matched writes: writes=%d error=%v", p.writes, err)
	}
	if p.statusReads != 1 || len(logEvents(t, logs, "device_state_unavailable")) == 0 {
		t.Fatal("all optional inspections must share one budget and report unavailable state after it is exhausted")
	}
}
func observedApplication(t *testing.T, enabled bool) (*Application, *observedFake, *bytes.Buffer) {
	t.Helper()
	p := &observedFake{fakePlugin: fakePlugin{at: time.Now().Add(-time.Minute)}, value: 12}
	logs := &bytes.Buffer{}
	app, err := New(applicationConfig(enabled), map[string]api.Plugin{"reader": p, "writer": p}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return app, p, logs
}
func logEvents(t *testing.T, logs *bytes.Buffer, name string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("controller logs must remain valid JSON: %v", err)
		}
		if event["msg"] == name {
			events = append(events, event)
		}
	}
	return events
}

func TestStartupAndConfirmedStateChangeEvidence(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(logEvents(t, logs, "initial_reading")) != 1 || len(logEvents(t, logs, "initial_state")) != 1 {
		t.Fatal("startup must print the initial sensor reading and reported plug state")
	}
	changes := logEvents(t, logs, "device_state_changed")
	if len(changes) != 1 || p.reads != 1 || p.writes != 1 {
		t.Fatal("one evaluated snapshot must drive one command and one reported state change")
	}
	status := changes[0]["changes"].([]any)[0].(map[string]any)
	if status["previous"] != false || status["current"] != true {
		t.Error("state-change output must show the actual old and new reported values")
	}
	evidence := changes[0]["last_accepted_command"].(map[string]any)
	if evidence["action"] != "turn_on" || evidence["readings"].([]any)[0].(map[string]any)["value"] != float64(12) {
		t.Error("a reported transition must include the accepted action and the exact reading used to trigger it")
	}
	p.value = 13
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(logEvents(t, logs, "device_state_changed")) != 1 || len(logEvents(t, logs, "initial_reading")) != 1 {
		t.Error("unchanged state must not repeat startup or state-change events")
	}
	commands := logEvents(t, logs, "command_accepted")
	reading := commands[1]["readings"].([]any)[0].(map[string]any)
	if reading["previous_value"] != float64(12) || reading["value"] != float64(13) || reading["delta"] != float64(1) {
		t.Error("accepted commands must show previous/current readings and their numeric change")
	}
}

func TestDelayedStateConfirmationRetainsTriggerSnapshot(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	p.lag = true
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(logEvents(t, logs, "device_state_changed")) != 0 {
		t.Fatal("provider acceptance must never be mislabeled as a reported state transition")
	}
	p.on, p.value = true, 5 // Reported state catches up after the triggering sample.
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	changes := logEvents(t, logs, "device_state_changed")
	if len(changes) != 1 {
		t.Fatal("the next scheduled observation must detect delayed confirmation")
	}
	evidence := changes[0]["last_accepted_command"].(map[string]any)
	if evidence["readings"].([]any)[0].(map[string]any)["value"] != float64(12) || p.writes != 1 {
		t.Error("delayed confirmation must retain the original trigger values without resending commands")
	}
}

func TestFailedWriteAndUnavailableStateNeverClaimTransition(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	p.writeErr = errors.New("synthetic-write-failure")
	if err := app.Once(context.Background()); !errors.Is(err, p.writeErr) {
		t.Fatal("failed writes must preserve their cause")
	}
	if len(logEvents(t, logs, "command_accepted")) != 0 || len(logEvents(t, logs, "device_state_changed")) != 0 {
		t.Error("failed writes must never claim command acceptance or state changes")
	}
	p.stateErr = api.ErrNotImplemented
	p.writeErr = nil
	if err := app.Once(context.Background()); err != nil {
		t.Fatal("optional state inspection must not break plugins with unsupported read APIs")
	}
	if len(logEvents(t, logs, "device_state_unavailable")) == 0 {
		t.Error("unavailable state must be explicit rather than inferred from the command")
	}
}

func TestMonitorConditionChangesAndNoWrites(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	for _, value := range []float64{5, 12, 12, 5} {
		p.value = value
		if err := app.observedCycle(context.Background(), app.Rules, true); err != nil {
			t.Fatal(err)
		}
	}
	changes := logEvents(t, logs, "condition_changed")
	if len(changes) != 2 || p.writes != 0 || p.reads != 4 {
		t.Fatal("monitoring must evaluate once per cycle and log only condition transitions without any writes")
	}
	reading := changes[0]["readings"].([]any)[0].(map[string]any)
	condition := changes[0]["condition"].(map[string]any)
	if changes[0]["previous_matched"] != false || changes[0]["matched"] != true || reading["previous_value"] != float64(5) || reading["value"] != float64(12) || condition["value"] != float64(10) {
		t.Error("condition transitions must include old/new decisions, readings, and configured thresholds")
	}
}

func TestMonitorSchedulesDisabledRulesAndCancels(t *testing.T) {
	app, p, logs := observedApplication(t, false)
	app.Rules[0].Interval = "1ms"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.afterRead = func() {
		if p.reads == 2 {
			cancel()
		}
	}
	if err := app.Monitor(ctx); err != nil || p.reads != 2 || p.writes != 0 || app.Rules[0].Enabled {
		t.Error("monitor must poll disabled rules at their configured interval, preserve enabled flags, and stop without writes")
	}
	if len(logEvents(t, logs, "controller_stopped")) != 1 {
		t.Error("monitor cancellation must log a clean shutdown")
	}
}

func TestMonitorErrorsDoNotProduceDecisionsOrWrites(t *testing.T) {
	for _, scenario := range []string{"stale", "read failure", "invalid rule"} {
		t.Run(scenario, func(t *testing.T) {
			app, p, logs := observedApplication(t, false)
			switch scenario {
			case "stale":
				p.at = time.Now().Add(-2 * time.Hour)
			case "read failure":
				p.readErr = errors.New("synthetic-read-failure")
			case "invalid rule":
				app.Rules[0].Write.Plugin = "missing-writer"
			}
			if err := app.observedCycle(context.Background(), app.Rules, true); err == nil {
				t.Fatal("invalid monitor samples/configuration must fail the cycle rather than report a decision")
			}
			if p.writes != 0 || p.statusReads != 0 || len(logEvents(t, logs, "initial_condition")) != 0 {
				t.Error("failed evaluation must not write, report a successful decision, or inspect unrelated state")
			}
		})
	}
}

func TestChangedStatusHandlesAddedRemovedAndFalseValues(t *testing.T) {
	changes := changedStatus(map[string]bool{"removed": false, "same": true}, map[string]bool{"added": false, "same": true})
	if len(changes) != 2 || changes[0].Code != "added" || changes[0].Previous != nil || changes[0].Current == nil || *changes[0].Current || changes[1].Code != "removed" || changes[1].Current != nil || changes[1].Previous == nil {
		t.Error("status diffs must distinguish false from missing and use stable ordering")
	}
}

func TestCompoundOnOffChangesIncludeEverySourceAndThreshold(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	upper, lower := 10.0, 8.0
	leaf := func(source, operator string, threshold *float64) controller.ConditionSpec {
		return controller.ConditionSpec{Read: &controller.ReadSpec{Plugin: "reader", Source: source, Measurement: "synthetic-measurement"}, Operator: operator, Value: threshold, Unit: "synthetic-unit"}
	}
	on := app.Rules[0]
	on.Name, on.Read = "synthetic-on", nil
	on.Condition = controller.ConditionSpec{Any: []controller.ConditionSpec{leaf("first", "greater_than", &upper), leaf("second", "greater_than", &upper)}}
	off := on
	off.Name, off.Write.Action = "synthetic-off", "turn_off"
	off.Condition = controller.ConditionSpec{All: []controller.ConditionSpec{leaf("first", "less_than", &lower), leaf("second", "less_than", &lower)}}
	app.Rules = []controller.Interaction{on, off}
	p.values = map[string]float64{"first": 5, "second": 12}
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.values["second"] = 6
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	changes := logEvents(t, logs, "device_state_changed")
	if len(changes) != 2 || p.reads != 4 || p.writes != 2 {
		t.Fatal("compound on/off rules must reuse both source readings per batch and log both actual state transitions")
	}
	evidence := changes[1]["last_accepted_command"].(map[string]any)
	readings := evidence["readings"].([]any)
	conditions := evidence["configured_conditions"].([]any)[0].(map[string]any)["all"].([]any)
	if evidence["action"] != "turn_off" || len(readings) != 2 || len(conditions) != 2 || conditions[0].(map[string]any)["value"] != float64(8) {
		t.Error("an off transition must include both AND thresholds and both source values")
	}
	second := readings[1].(map[string]any)
	if second["previous_value"] != float64(12) || second["value"] != float64(6) || second["delta"] != float64(-6) {
		t.Error("the second source must retain the actual decrease that triggered the off transition")
	}
}
