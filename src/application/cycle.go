// cycle.go orchestrates provider calls, command execution, and bounded state inspection.

package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type executionBatch struct {
	controller        controller.Controller
	rules             []controller.Interaction
	monitor           bool
	commands          *commandLifecycle
	telemetry         *batchTelemetry
	polled            map[writeTarget]bool
	inspectionBudget  time.Duration
	inspectionStarted bool
}

func (a *Application) newBatch(rules []controller.Interaction, monitor bool) *executionBatch {
	b := &executionBatch{controller: a.Controller, rules: rules, monitor: monitor, commands: a.commands,
		telemetry: a.telemetry.beginBatch(rules, monitor), polled: map[writeTarget]bool{}}
	b.controller.Plugins = make(map[string]api.Plugin, len(a.Controller.Plugins))
	for name, plugin := range a.Controller.Plugins {
		b.controller.Plugins[name] = &executionPlugin{Plugin: plugin, name: name, batch: b}
	}
	return b
}

// This adapter applies application execution policy around provider calls while
// preserving the shared plugin contract and the controller's per-batch reads.
type executionPlugin struct {
	api.Plugin
	name  string
	batch *executionBatch
}

func (p *executionPlugin) ReadMeasurement(ctx context.Context, request api.ReadRequest) (api.Measurement, error) {
	reading, err := p.Plugin.ReadMeasurement(ctx, request)
	if err == nil {
		p.batch.telemetry.recordReading(p.name, request, reading)
	}
	return reading, err
}

func (p *executionPlugin) Write(ctx context.Context, command api.Command) error {
	b := p.batch
	if b.monitor {
		return errors.New("monitor mode never permits device writes")
	}
	target := writeTarget{p.name, command.Destination}
	expected, waiting, err := b.commands.prepare(target, p.Plugin, command)
	if err != nil {
		return err
	}
	b.observeState(ctx, target)
	if waiting {
		b.polled[target] = true
		return nil // A confirmation poll must not resend or extend the original command.
	}
	if err := p.Plugin.Write(ctx, command); err != nil {
		return err
	}
	if expected.Code != "" {
		b.commands.accepted(target, expected)
	}
	b.telemetry.recordCommand(target, command)
	b.observeState(ctx, target)
	b.polled[target] = true
	return nil
}

func (b *executionBatch) observeRemaining(ctx context.Context) {
	for _, rule := range b.rules {
		if !rule.Enabled && !b.monitor {
			continue
		}
		target := writeTarget{rule.Write.Plugin, rule.Write.Destination}
		if b.polled[target] {
			continue
		}
		b.observeState(ctx, target)
		b.polled[target] = true
	}
	if !b.monitor {
		for target := range b.commands.pending {
			if !b.polled[target] {
				b.observeState(ctx, target)
				b.polled[target] = true
			}
		}
	}
}

var errInspectionBudget = errors.New("optional inspection budget exhausted")

func (b *executionBatch) inspectState(ctx context.Context, target writeTarget) (api.DeviceDetails, error) {
	if !b.inspectionStarted {
		b.inspectionStarted = true
		b.inspectionBudget = 2 * time.Second
		if deadline, ok := ctx.Deadline(); ok {
			b.inspectionBudget = min(b.inspectionBudget, time.Until(deadline)/10)
		}
	}
	if b.inspectionBudget <= 0 {
		return api.DeviceDetails{}, errInspectionBudget
	}
	started := time.Now()
	inspectionCtx, cancel := context.WithTimeout(ctx, b.inspectionBudget)
	detail, err := b.controller.Plugins[target.plugin].DeviceDetails(inspectionCtx, target.destination)
	cancel()
	b.inspectionBudget -= time.Since(started)
	return detail, err
}

func (b *executionBatch) observeState(ctx context.Context, target writeTarget) {
	if ctx.Err() != nil {
		return
	}
	detail, err := b.inspectState(ctx, target)
	if err != nil {
		reason := "read_failed"
		if errors.Is(err, api.ErrNotImplemented) {
			reason = "not_implemented"
		} else if errors.Is(err, errInspectionBudget) {
			reason = "inspection_budget_exhausted"
		}
		b.telemetry.recordUnavailable(target, reason)
		return
	}
	state := reportedBooleans(detail.Status)
	if len(state) == 0 || detail.ID != target.destination {
		b.telemetry.recordUnavailable(target, "no_matching_boolean_status")
		return
	}
	if !b.monitor {
		if code, confirmed := b.commands.confirm(target, detail.Status); confirmed {
			b.telemetry.recordConfirmation(target, code)
		}
	}
	b.telemetry.recordState(target, state)
}

func reportedBooleans(properties []api.Property) map[string]bool {
	state := map[string]bool{}
	for _, property := range properties {
		var value *bool
		if json.Unmarshal(property.Value, &value) == nil && value != nil {
			state[property.Code] = *value
		}
	}
	return state
}
