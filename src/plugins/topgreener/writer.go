// writer.go forwards controller commands to the configured TOPGREENER client.

// Package topgreener controls TOPGREENER plugs through mobile or Tuya Cloud APIs.
package topgreener

import (
	"context"
	"errors"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// Client is the boundary to the provider API, implemented by HTTPClient and MobileClient.
type Client interface {
	Execute(ctx context.Context, destination, action string) error
}

var ErrClientRequired = errors.New("topgreener writer requires a client")

// Writer sends commands through Client without embedding destination IDs.
type Writer struct {
	Client Client
}

func (w *Writer) Write(ctx context.Context, command api.Command) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.Client == nil {
		return ErrClientRequired
	}
	return w.Client.Execute(ctx, command.Destination, command.Action)
}

var _ api.Writer = (*Writer)(nil)
