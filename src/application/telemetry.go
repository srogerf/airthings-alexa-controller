// telemetry.go records readings, decisions, command outcomes, and reported state changes.

package application

import (
	"encoding/json"
	"log/slog"
	"sort"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type readingChange struct {
	Plugin string `json:"plugin"`
	api.Measurement
	Previous any      `json:"previous_value,omitempty"`
	Delta    *float64 `json:"delta,omitempty"`
}

// Telemetry retains observation history only; it never invokes a provider or
// decides whether to send, suppress, confirm, or expire a command.
type telemetry struct {
	log              *slog.Logger
	readings         map[controller.ReadSpec]api.Measurement
	states           map[writeTarget]map[string]bool
	decisions        map[string]bool
	acceptedCommands map[writeTarget]commandEvidence
}

type commandEvidence struct {
	Action     string                     `json:"action"`
	Readings   []readingChange            `json:"readings"`
	Conditions []controller.ConditionSpec `json:"configured_conditions"`
}

func newTelemetry(log *slog.Logger) *telemetry {
	return &telemetry{log: log, readings: map[controller.ReadSpec]api.Measurement{}, states: map[writeTarget]map[string]bool{}, decisions: map[string]bool{}, acceptedCommands: map[writeTarget]commandEvidence{}}
}

type batchTelemetry struct {
	*telemetry
	rules    []controller.Interaction
	monitor  bool
	readings []readingChange
}

func (t *telemetry) beginBatch(rules []controller.Interaction, monitor bool) *batchTelemetry {
	return &batchTelemetry{telemetry: t, rules: rules, monitor: monitor}
}

func (b *batchTelemetry) recordCommand(target writeTarget, command api.Command) {
	conditions := b.commandConditions(target, command.Action)
	b.acceptedCommands[target] = commandEvidence{Action: command.Action, Readings: append([]readingChange(nil), b.readings...), Conditions: conditions}
	b.log.Info("command_accepted", "plugin", target.plugin, "destination", target.destination,
		"action", command.Action, "readings", b.readings,
		"configured_conditions", conditions, "physical_confirmation", false)
}

func (t *telemetry) recordConfirmation(target writeTarget, code string) {
	t.log.Info("command_state_confirmed", "plugin", target.plugin, "destination", target.destination, "code", code)
}

func (t *telemetry) recordOverdue(target writeTarget, pending pendingCommand) {
	t.log.Warn("command_confirmation_overdue", "plugin", target.plugin, "destination", target.destination,
		"code", pending.Expected.Code, "accepted_at", pending.AcceptedAt, "deadline", pending.Deadline)
}

func (t *telemetry) recordUnavailable(target writeTarget, reason string) {
	t.log.Warn("device_state_unavailable", "plugin", target.plugin, "destination", target.destination, "reason", reason)
}

func (b *batchTelemetry) recordReading(plugin string, request api.ReadRequest, reading api.Measurement) {
	key := controller.ReadSpec{Plugin: plugin, Source: request.Source, Measurement: request.Measurement}
	change := readingChange{Plugin: plugin, Measurement: reading}
	previous, exists := b.telemetry.readings[key]
	if exists {
		change.Previous = previous.Value
		if old, ok := numericValue(previous.Value); ok && previous.Unit == reading.Unit {
			if current, ok := numericValue(reading.Value); ok {
				delta := current - old
				change.Delta = &delta
			}
		}
	} else {
		b.log.Info("initial_reading", "reading", change)
	}
	b.telemetry.readings[key] = reading
	b.readings = append(b.readings, change)
}

func numericValue(value any) (float64, bool) {
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, false
	}
	var number *float64
	if json.Unmarshal(raw, &number) != nil || number == nil {
		return 0, false
	}
	return *number, true
}

func (b *batchTelemetry) commandConditions(target writeTarget, action string) []controller.ConditionSpec {
	var conditions []controller.ConditionSpec
	for _, rule := range b.rules {
		if rule.Enabled && rule.Write.Plugin == target.plugin && rule.Write.Destination == target.destination && rule.Write.Action == action {
			conditions = append(conditions, rule.Condition)
		}
	}
	return conditions
}

func (b *batchTelemetry) logDecisions(decisions []controller.Decision) {
	for i, decision := range decisions {
		previous, exists := b.decisions[decision.Name]
		b.decisions[decision.Name] = decision.Matched
		if exists && previous == decision.Matched {
			continue
		}
		event := "condition_changed"
		if !exists {
			event = "initial_condition"
		}
		rule := b.rules[i]
		b.log.Info(event, "rule", decision.Name, "previous_matched", previous, "matched", decision.Matched,
			"action_if_matched", rule.Write.Action, "condition", rule.Condition, "readings", b.readings, "monitor_only", true)
	}
}

func (b *batchTelemetry) recordState(target writeTarget, state map[string]bool) {
	previous, exists := b.states[target]
	b.states[target] = state
	if !exists {
		b.log.Info("initial_state", "plugin", target.plugin, "destination", target.destination, "boolean_status", state)
		return
	}
	changes := changedStatus(previous, state)
	if len(changes) > 0 {
		var lastCommand *commandEvidence
		if command, ok := b.acceptedCommands[target]; ok {
			lastCommand = &command
		}
		b.log.Info("device_state_changed", "plugin", target.plugin, "destination", target.destination,
			"changes", changes, "readings", b.readings, "last_accepted_command", lastCommand,
			"cause", "observed", "monitor_only", b.monitor)
	}
}

type statusChange struct {
	Code     string `json:"code"`
	Previous *bool  `json:"previous"`
	Current  *bool  `json:"current"`
}

func changedStatus(previous, current map[string]bool) []statusChange {
	keys := map[string]bool{}
	for key := range previous {
		keys[key] = true
	}
	for key := range current {
		keys[key] = true
	}
	var changes []statusChange
	for key := range keys {
		old, had := previous[key]
		now, has := current[key]
		if had == has && old == now {
			continue
		}
		change := statusChange{Code: key}
		if had {
			change.Previous = &old
		}
		if has {
			change.Current = &now
		}
		changes = append(changes, change)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Code < changes[j].Code })
	return changes
}
