package airthings_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
)

type clientFunc func(context.Context, string, string) (api.Reading, error)

func (f clientFunc) FetchReading(ctx context.Context, source, measurement string) (api.Reading, error) {
	return f(ctx, source, measurement)
}

func TestReader(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"measurement", nil},
		{"API failure", errors.New("sample provider failure")},
		{"client deadline exceeded", context.DeadlineExceeded},
		{"cancellation", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkRead(t, tc.err)
		})
	}
}

func TestReaderRequiresClient(t *testing.T) {
	reader := &airthings.Reader{}
	reading, err := reader.Read(context.Background(), api.ReadRequest{Source: "sample-source", Measurement: "radon"})
	if !errors.Is(err, airthings.ErrClientRequired) {
		t.Fatalf("unconfigured Airthings reader must return an actionable missing-client error; got %v", err)
	}
	if reading != (api.Reading{}) {
		t.Error("unconfigured Airthings reader must not return a measurement")
	}
}

func TestReaderCancellationSkipsClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader := &airthings.Reader{Client: clientFunc(func(context.Context, string, string) (api.Reading, error) {
		t.Error("already-canceled Airthings read must stop before calling the provider client")
		return api.Reading{Value: 2.5}, nil
	})}
	reading, err := reader.Read(ctx, api.ReadRequest{Source: "sample-source", Measurement: "radon"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("already-canceled Airthings read must return context.Canceled; got %v", err)
	}
	if reading != (api.Reading{}) {
		t.Error("already-canceled Airthings read must not return a measurement")
	}
}

func checkRead(t *testing.T, wantErr error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if errors.Is(wantErr, context.Canceled) {
		cancel()
	}
	request := api.ReadRequest{Source: "sample-source", Measurement: "radon"}
	want := api.Reading{}
	if wantErr == nil {
		want = api.Reading{Source: request.Source, Measurement: request.Measurement,
			Value: 2.5, Unit: "pCi/L", MeasuredAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	}
	calls := 0
	reader := &airthings.Reader{Client: clientFunc(func(gotCtx context.Context, source, measurement string) (api.Reading, error) {
		calls++
		if gotCtx != ctx || source != request.Source || measurement != request.Measurement {
			t.Error("Airthings reader must forward context and configured source/measurement to its client")
		}
		return want, wantErr
	})}
	got, err := reader.Read(ctx, request)
	if !errors.Is(err, wantErr) {
		t.Errorf("Airthings reader must preserve client error %v; got %v: plugin Read is not implemented", wantErr, err)
	}
	if got != want {
		t.Error("Airthings reader must preserve measurement value, units, identifiers, and timestamp")
	}
	// A canceled call may stop before invoking the client.
	if wantErr != context.Canceled && calls != 1 {
		t.Errorf("Airthings reader must call its client exactly once; got %d calls", calls)
	}
}
