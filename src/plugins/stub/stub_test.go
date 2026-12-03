package stub_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/stub"
)

func TestReaderContract(t *testing.T) {
	request := api.ReadRequest{Source: "test-source", Measurement: "radon"}
	reading := api.Reading{
		Source: request.Source, Measurement: request.Measurement,
		Value: 2.5, Unit: "pCi/L", MeasuredAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	failure := errors.New("sample read failure")
	for _, wantErr := range []error{nil, failure} {
		name := "success"
		if wantErr != nil {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			reader := &stub.Reader{Result: reading, Err: wantErr}
			got, err := reader.Read(context.Background(), request)
			if !errors.Is(err, wantErr) {
				t.Fatalf("reader must return its configured error (%v); got %v: stub Read is not implemented", wantErr, err)
			}
			if got != reading {
				t.Errorf("reader must preserve configured value, units, source and measurement timestamp: got %+v", got)
			}
			if !reflect.DeepEqual(reader.Requests, []api.ReadRequest{request}) {
				t.Error("reader must record the requested source and measurement")
			}
		})
	}
}

func TestConditionContract(t *testing.T) {
	failure := errors.New("sample evaluation failure")
	for _, tc := range []struct {
		name    string
		matches bool
		err     error
	}{
		{name: "match", matches: true},
		{name: "no match"},
		{name: "failure", err: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			condition := &stub.Condition{Matches: tc.matches, Err: tc.err}
			reading := api.Reading{Value: 2.5, Unit: "pCi/L"}
			got, err := condition.Evaluate(context.Background(), reading)
			if !errors.Is(err, tc.err) || got != tc.matches {
				t.Fatalf("condition must return configured match and error (%v, %v); got (%v, %v): stub Evaluate is not implemented", tc.matches, tc.err, got, err)
			}
			if !reflect.DeepEqual(condition.Readings, []api.Reading{reading}) {
				t.Error("condition must record the reading being evaluated")
			}
		})
	}
}

func TestWriterContract(t *testing.T) {
	failure := errors.New("sample write failure")
	for _, wantErr := range []error{nil, failure} {
		name := "success"
		if wantErr != nil {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			writer := &stub.Writer{Err: wantErr}
			commands := []api.Command{
				{Destination: "test-target", Action: "turn_on"},
				{Destination: "test-target", Action: "turn_off"},
			}
			for _, command := range commands {
				if err := writer.Write(context.Background(), command); !errors.Is(err, wantErr) {
					t.Fatalf("writer must return its configured error (%v); got %v: stub Write is not implemented", wantErr, err)
				}
			}
			if !reflect.DeepEqual(writer.Commands, commands) {
				t.Error("writer must record attempted commands in order, including failed attempts")
			}
		})
	}
}

func TestCanceledStubsDoNotRecordOperations(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader := &stub.Reader{}
	condition := &stub.Condition{}
	writer := &stub.Writer{}
	if _, err := reader.Read(ctx, api.ReadRequest{}); !errors.Is(err, context.Canceled) || len(reader.Requests) != 0 {
		t.Error("canceled stub reads must stop before recording")
	}
	if _, err := condition.Evaluate(ctx, api.Reading{}); !errors.Is(err, context.Canceled) || len(condition.Readings) != 0 {
		t.Error("canceled stub evaluation must stop before recording")
	}
	if err := writer.Write(ctx, api.Command{}); !errors.Is(err, context.Canceled) || len(writer.Commands) != 0 {
		t.Error("canceled stub writes must stop before recording")
	}
}
