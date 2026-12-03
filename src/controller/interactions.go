// interactions.go executes enabled rules after evaluating the batch and rejecting command conflicts.

package controller

import (
	"context"
	"errors"

	"github.com/srogerf/airthings-alexa-controller/api"
)

type target struct{ plugin, destination string }

// RunInteractions evaluates a batch before sending commands. Disabled rules
// perform no I/O. A read/evaluation failure or conflicting matched actions means
// no command is sent. Matching cycles write; scheduling/state persistence remain
// the caller's responsibility. Writes are never retried or transactionally undone.
func (c Controller) RunInteractions(ctx context.Context, rules []Interaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ValidateInteractions(rules); err != nil {
		return err
	}
	enabled := make([]Interaction, 0, len(rules))
	for _, rule := range rules {
		if rule.Enabled {
			enabled = append(enabled, rule)
		}
	}
	decisions, err := c.EvaluateInteractions(ctx, enabled)
	if err != nil {
		return err
	}
	actions := map[target]string{}
	for index, decision := range decisions {
		if !decision.Matched {
			continue
		}
		write := enabled[index].Write
		key := target{write.Plugin, write.Destination}
		if action, exists := actions[key]; exists && action != write.Action {
			return errors.New("matching interactions request conflicting actions for one destination")
		}
		actions[key] = write.Action
	}
	sent := map[target]bool{}
	for index, decision := range decisions {
		if !decision.Matched {
			continue
		}
		write := enabled[index].Write
		key := target{write.Plugin, write.Destination}
		if sent[key] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.Plugins[write.Plugin].Write(ctx, api.Command{Destination: write.Destination, Action: write.Action}); err != nil {
			return err
		}
		sent[key] = true
	}
	return nil
}
