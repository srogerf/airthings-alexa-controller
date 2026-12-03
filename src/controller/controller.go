// controller.go coordinates a single read, condition evaluation, and optional write.

package controller

import (
	"context"
	"errors"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// Controller connects interchangeable implementations of the three contracts.
// Its caller owns the schedule and configuration.
type Controller struct {
	MaxReadingAge time.Duration
	Now           func() time.Time
	Plugins       map[string]api.Plugin
	Reader        api.Reader
	Condition     api.Condition
	Writer        api.Writer
}

// RunOnce reads once, evaluates once, and writes once only if the condition
// matches. It must stop and return the cause when any step fails.
// Every matching cycle writes; transition-only behavior is not defined yet.
func (c Controller) RunOnce(ctx context.Context, request api.ReadRequest, command api.Command) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.Reader == nil || c.Condition == nil || c.Writer == nil {
		return errors.New("controller requires a reader, condition and writer")
	}
	reading, err := c.Reader.Read(ctx, request)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	matched, err := c.Condition.Evaluate(ctx, reading)
	if err != nil {
		return err
	}
	if !matched {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Writer.Write(ctx, command)
}
