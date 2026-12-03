package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

func TestCommandLifecycleWorksWithoutTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	lifecycle := newCommandLifecycle(time.Minute)
	lifecycle.now = func() time.Time { return now }
	plugin := &observedFake{}
	command := api.Command{Destination: "synthetic-plug", Action: "turn_on"}
	target := writeTarget{"writer", command.Destination}
	expected, waiting, err := lifecycle.prepare(target, plugin, command)
	if err != nil || waiting || string(expected.Value) != "true" {
		t.Fatalf("a new valid command must be eligible for execution without telemetry: %v", err)
	}
	lifecycle.accepted(target, expected)
	original := lifecycle.pending[target]
	expected, waiting, err = lifecycle.prepare(target, plugin, command)
	if err != nil || !waiting || lifecycle.pending[target].Deadline != original.Deadline {
		t.Fatal("pending command suppression must be owned by lifecycle policy and preserve the original deadline")
	}
	opposite := command
	opposite.Action = "turn_off"
	if _, waiting, err := lifecycle.prepare(target, plugin, opposite); err != nil || waiting {
		t.Fatal("a superseding opposite command must remain eligible")
	}
	if _, confirmed := lifecycle.confirm(target, []api.Property{{Code: expected.Code, Value: []byte("false")}}); confirmed {
		t.Fatal("a mismatched reported value must not confirm a pending command")
	}
	if code, confirmed := lifecycle.confirm(target, []api.Property{expected}); !confirmed || code != expected.Code || len(lifecycle.pending) != 0 {
		t.Fatal("matching reported state must clear the pending command without a telemetry dependency")
	}
	if plugin.reads != 0 || plugin.writes != 0 || plugin.statusReads != 0 {
		t.Fatal("command lifecycle decisions must not perform provider I/O")
	}
}

func TestCommandLifecycleDeadlineBoundaryAndTargetIsolation(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	lifecycle := newCommandLifecycle(time.Minute)
	lifecycle.now = func() time.Time { return now }
	first, second := writeTarget{"writer", "first"}, writeTarget{"writer", "second"}
	expected := api.Property{Code: "synthetic-switch", Value: []byte("true")}
	lifecycle.accepted(first, expected)
	lifecycle.accepted(second, expected)
	if _, expired, changed := lifecycle.checkDeadline(first, now.Add(time.Minute-time.Nanosecond)); expired || changed {
		t.Fatal("confirmation must remain within its deadline immediately before the boundary")
	}
	if pending, expired, changed := lifecycle.checkDeadline(first, now.Add(time.Minute)); !expired || !changed || !pending.Warned {
		t.Fatal("confirmation must expire exactly at the deadline and report its first transition")
	}
	if _, expired, changed := lifecycle.checkDeadline(first, now.Add(2*time.Minute)); !expired || changed {
		t.Fatal("an overdue command must stay overdue without repeated transition notifications")
	}
	lifecycle.confirm(second, []api.Property{expected})
	if _, exists := lifecycle.pending[first]; !exists {
		t.Fatal("confirming another destination must not clear this target's pending command")
	}
	if _, expired, changed := lifecycle.checkDeadline(second, now.Add(2*time.Minute)); expired || changed {
		t.Fatal("a confirmed target must have no overdue lifecycle state")
	}
}

type rejectedCommandPlugin struct {
	fakePlugin
	err error
}

func (p *rejectedCommandPlugin) DescribeCommand(api.Command) (api.Property, error) {
	return api.Property{}, p.err
}

func TestCommandLifecyclePreservesDescriptionErrorsAndLegacyPlugins(t *testing.T) {
	lifecycle := newCommandLifecycle(time.Minute)
	sentinel := errors.New("synthetic-description-rejection")
	plugin := &rejectedCommandPlugin{err: sentinel}
	target := writeTarget{"writer", "synthetic-plug"}
	command := api.Command{Destination: target.destination, Action: "turn_on"}
	if _, waiting, err := lifecycle.prepare(target, plugin, command); !errors.Is(err, sentinel) || waiting || len(lifecycle.pending) != 0 {
		t.Fatal("command description failures must propagate without creating pending state")
	}
	if expected, waiting, err := lifecycle.prepare(target, &fakePlugin{}, command); err != nil || waiting || expected.Code != "" {
		t.Fatal("plugins without the optional description contract must retain their existing execution behavior")
	}
}

func TestMonitorExecutionBoundaryCannotWriteOrConfirmControlCommands(t *testing.T) {
	app, plugin, _ := observedApplication(t, true)
	plugin.lag = true
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	batch := app.newBatch(app.Rules, true)
	if err := batch.controller.Plugins["writer"].Write(context.Background(), api.Command{Destination: app.Rules[0].Write.Destination, Action: "turn_on"}); err == nil {
		t.Fatal("the application execution boundary must reject writes in monitor mode")
	}
	plugin.on = true
	if err := app.observedCycle(context.Background(), app.Rules, true); err != nil {
		t.Fatal(err)
	}
	if plugin.writes != 1 || len(app.commands.pending) != 1 {
		t.Fatal("read-only monitoring must neither issue a command nor modify active-control confirmation state")
	}
}
