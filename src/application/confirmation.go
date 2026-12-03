// confirmation.go owns pending commands, write suppression, and confirmation deadlines.

package application

import (
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

type writeTarget struct{ plugin, destination string }

type pendingCommand struct {
	Expected   api.Property `json:"expected"`
	AcceptedAt time.Time    `json:"accepted_at"`
	Deadline   time.Time    `json:"deadline"`
	Warned     bool         `json:"warned"`
}

// Command lifecycle policy is independent of telemetry and provider I/O.
type commandLifecycle struct {
	pending map[writeTarget]pendingCommand
	timeout time.Duration
	now     func() time.Time
}

func newCommandLifecycle(timeout time.Duration) *commandLifecycle {
	return &commandLifecycle{pending: map[writeTarget]pendingCommand{}, timeout: timeout, now: time.Now}
}

func (c *commandLifecycle) prepare(target writeTarget, plugin api.Plugin, command api.Command) (api.Property, bool, error) {
	inspector, ok := plugin.(api.CommandInspector)
	if !ok {
		return api.Property{}, false, nil
	}
	expected, err := inspector.DescribeCommand(command)
	if err != nil {
		return api.Property{}, false, err
	}
	pending, exists := c.pending[target]
	waiting := exists && pending.Expected.Code == expected.Code && string(pending.Expected.Value) == string(expected.Value)
	return expected, waiting, nil
}

func (c *commandLifecycle) accepted(target writeTarget, expected api.Property) {
	now := c.now()
	c.pending[target] = pendingCommand{Expected: expected, AcceptedAt: now, Deadline: now.Add(c.timeout)}
}

func (c *commandLifecycle) confirm(target writeTarget, properties []api.Property) (string, bool) {
	pending, ok := c.pending[target]
	if !ok {
		return "", false
	}
	for _, property := range properties {
		if property.Code == pending.Expected.Code && string(property.Value) == string(pending.Expected.Value) {
			delete(c.pending, target)
			return property.Code, true
		}
	}
	return "", false
}

func (c *commandLifecycle) checkDeadline(target writeTarget, now time.Time) (pending pendingCommand, overdue, newlyOverdue bool) {
	pending, exists := c.pending[target]
	if !exists || now.Before(pending.Deadline) {
		return pending, false, false
	}
	newlyOverdue = !pending.Warned
	if newlyOverdue {
		pending.Warned = true
		c.pending[target] = pending
	}
	return pending, true, newlyOverdue
}
