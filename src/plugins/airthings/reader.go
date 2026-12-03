// reader.go adapts the Airthings client to the controller reader contract.

// Package airthings adapts Airthings measurements to the reader API.
package airthings

import (
	"context"
	"errors"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// ErrClientRequired indicates that the reader has no provider client configured.
var ErrClientRequired = errors.New("airthings reader requires a client")

// Client is the boundary to an Airthings API client. HTTPClient implements the
// consumer protocol; tests can also supply an in-memory client.
type Client interface {
	FetchReading(ctx context.Context, source, measurement string) (api.Reading, error)
}

// Reader fetches measurements through Client without embedding device IDs.
type Reader struct {
	Client Client
}

func (r *Reader) Read(ctx context.Context, request api.ReadRequest) (api.Reading, error) {
	if err := ctx.Err(); err != nil {
		return api.Reading{}, err
	}
	if r.Client == nil {
		return api.Reading{}, ErrClientRequired
	}
	return r.Client.FetchReading(ctx, request.Source, request.Measurement)
}

var _ api.Reader = (*Reader)(nil)
