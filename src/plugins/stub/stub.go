// stub.go provides configurable in-memory readers, conditions, and writers for development.

// Package stub provides in-memory implementations for developing the contracts.
// Instances are intended for sequential use, not concurrent calls.
package stub

import (
	"context"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// Reader returns Result and Err, recording each request in Requests.
type Reader struct {
	Result   api.Reading
	Err      error
	Requests []api.ReadRequest
}

func (r *Reader) Read(ctx context.Context, request api.ReadRequest) (api.Reading, error) {
	if err := ctx.Err(); err != nil {
		return api.Reading{}, err
	}
	r.Requests = append(r.Requests, request)
	return r.Result, r.Err
}

// Condition returns Matches and Err, recording each reading in Readings.
type Condition struct {
	Matches  bool
	Err      error
	Readings []api.Reading
}

func (c *Condition) Evaluate(ctx context.Context, reading api.Reading) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	c.Readings = append(c.Readings, reading)
	return c.Matches, c.Err
}

// Writer records each attempted command in Commands and returns Err.
type Writer struct {
	Err      error
	Commands []api.Command
}

func (w *Writer) Write(ctx context.Context, command api.Command) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.Commands = append(w.Commands, command)
	return w.Err
}

var (
	_ api.Reader    = (*Reader)(nil)
	_ api.Condition = (*Condition)(nil)
	_ api.Writer    = (*Writer)(nil)
)
