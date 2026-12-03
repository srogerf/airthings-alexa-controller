package topgreener_test

import (
	"context"
	"errors"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

type clientFunc func(context.Context, string, string) error

func (f clientFunc) Execute(ctx context.Context, destination, action string) error {
	return f(ctx, destination, action)
}

func TestWriter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action string
		err    error
	}{
		{"turn on", "turn_on", nil},
		{"turn off", "turn_off", nil},
		{"API failure", "turn_on", errors.New("sample provider failure")},
		{"cancellation", "turn_on", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if errors.Is(tc.err, context.Canceled) {
				cancel()
			}
			command := api.Command{Destination: "sample-target", Action: tc.action}
			calls := 0
			writer := &topgreener.Writer{Client: clientFunc(func(gotCtx context.Context, destination, action string) error {
				calls++
				if gotCtx != ctx || destination != command.Destination || action != command.Action {
					t.Error("TOPGREENER writer must forward context and configured destination/action to its client")
				}
				return tc.err
			})}
			if err := writer.Write(ctx, command); !errors.Is(err, tc.err) {
				t.Errorf("TOPGREENER writer must preserve client error %v; got %v: plugin Write is not implemented", tc.err, err)
			}
			// A canceled call may stop before invoking the client.
			if tc.err != context.Canceled && calls != 1 {
				t.Errorf("TOPGREENER writer must execute the command exactly once; got %d calls", calls)
			}
		})
	}
}

func TestWriterRequiresClient(t *testing.T) {
	writer := &topgreener.Writer{}
	if err := writer.Write(context.Background(), api.Command{}); !errors.Is(err, topgreener.ErrClientRequired) {
		t.Errorf("unconfigured writer must return ErrClientRequired; got %v", err)
	}
}

func TestCanceledWriterSkipsClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	writer := &topgreener.Writer{Client: clientFunc(func(context.Context, string, string) error {
		t.Error("already-canceled writes must not invoke the provider client")
		return nil
	})}
	if err := writer.Write(ctx, api.Command{}); !errors.Is(err, context.Canceled) {
		t.Errorf("writer must preserve cancellation; got %v", err)
	}
}
