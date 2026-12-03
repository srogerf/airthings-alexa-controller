// api.go defines the reader, condition, and writer contracts and their request types.

// Package api defines the contracts for a read, evaluate, write cycle.
package api

import (
	"context"
	"errors"
	"time"
)

// ErrNotImplemented marks unsupported operations and behavior not yet implemented.
var ErrNotImplemented = errors.New("not yet implemented")

// ReadRequest selects data within a reader integration.
type ReadRequest struct {
	Source      string
	Measurement string
}

// Reading carries the measurement time, rather than the time it was fetched.
type Reading struct {
	Source      string
	Measurement string
	Value       float64
	Unit        string
	MeasuredAt  time.Time
}

// Command identifies an action within a writer integration.
type Command struct {
	Destination string
	Action      string
}

// Reader obtains the configured measurement or returns an error.
type Reader interface {
	Read(context.Context, ReadRequest) (Reading, error)
}

// Condition evaluates a reading; an error must never be treated as a match.
type Condition interface {
	Evaluate(context.Context, Reading) (bool, error)
}

// Writer performs an action or returns an error.
type Writer interface {
	Write(context.Context, Command) error
}
