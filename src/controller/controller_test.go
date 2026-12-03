package controller_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

// Function adapters isolate controller tests from the unfinished stub package.
type readerFunc func(context.Context, api.ReadRequest) (api.Reading, error)

func (f readerFunc) Read(ctx context.Context, r api.ReadRequest) (api.Reading, error) {
	return f(ctx, r)
}

type conditionFunc func(context.Context, api.Reading) (bool, error)

func (f conditionFunc) Evaluate(ctx context.Context, r api.Reading) (bool, error) {
	return f(ctx, r)
}

type writerFunc func(context.Context, api.Command) error

func (f writerFunc) Write(ctx context.Context, c api.Command) error {
	return f(ctx, c)
}

func TestControllerCycle(t *testing.T) {
	failure := errors.New("sample integration failure")
	for _, tc := range []struct {
		name       string
		matches    bool
		failAt     string
		wantStages []string
	}{
		{"matching condition writes", true, "", []string{"read", "evaluate", "write"}},
		{"nonmatching condition does not write", false, "", []string{"read", "evaluate"}},
		{"read error stops cycle", true, "read", []string{"read"}},
		{"evaluation error stops cycle even with match", true, "evaluate", []string{"read", "evaluate"}},
		{"write error is returned", true, "write", []string{"read", "evaluate", "write"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stages []string
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := api.ReadRequest{Source: "test-source", Measurement: "radon"}
			reading := api.Reading{Source: request.Source, Measurement: request.Measurement, Value: 2.5, Unit: "pCi/L"}
			command := api.Command{Destination: "test-target", Action: "turn_on"}
			step := func(gotCtx context.Context, stage string) error {
				stages = append(stages, stage)
				if gotCtx != ctx {
					t.Errorf("controller must forward the caller context to %s", stage)
				}
				if tc.failAt == stage {
					return failure
				}
				return nil
			}
			c := controller.Controller{
				Reader: readerFunc(func(ctx context.Context, got api.ReadRequest) (api.Reading, error) {
					if got != request {
						t.Error("controller must forward the configured read request")
					}
					return reading, step(ctx, "read")
				}),
				Condition: conditionFunc(func(ctx context.Context, got api.Reading) (bool, error) {
					if got != reading {
						t.Error("controller must evaluate the reading returned by the reader")
					}
					return tc.matches, step(ctx, "evaluate")
				}),
				Writer: writerFunc(func(ctx context.Context, got api.Command) error {
					if got != command {
						t.Error("controller must forward the configured destination and action")
					}
					return step(ctx, "write")
				}),
			}
			var wantErr error
			if tc.failAt != "" {
				wantErr = failure
			}
			if err := c.RunOnce(ctx, request, command); !errors.Is(err, wantErr) {
				t.Errorf("cycle must return the failing step's error or nil (%v); got %v: RunOnce is not implemented", wantErr, err)
			}
			if !reflect.DeepEqual(stages, tc.wantStages) {
				t.Errorf("cycle must execute stages %v; got %v: RunOnce must coordinate read/evaluate/write", tc.wantStages, stages)
			}
		})
	}
}

func TestControllerRequiresDependenciesAndStopsOnCancellation(t *testing.T) {
	if err := (controller.Controller{}).RunOnce(context.Background(), api.ReadRequest{}, api.Command{}); err == nil {
		t.Error("an unconfigured controller must return an error rather than panic")
	}
	for _, cancelAt := range []string{"read", "evaluate"} {
		t.Run(cancelAt, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := controller.Controller{
				Reader: readerFunc(func(context.Context, api.ReadRequest) (api.Reading, error) {
					if cancelAt == "read" {
						cancel()
					}
					return api.Reading{}, nil
				}),
				Condition: conditionFunc(func(context.Context, api.Reading) (bool, error) {
					if cancelAt == "read" {
						t.Error("cancellation after read must prevent evaluation")
					}
					cancel()
					return true, nil
				}),
				Writer: writerFunc(func(context.Context, api.Command) error { t.Error("canceled cycles must never write"); return nil }),
			}
			if err := c.RunOnce(ctx, api.ReadRequest{}, api.Command{}); !errors.Is(err, context.Canceled) {
				t.Errorf("cycle cancellation must remain identifiable: %v", err)
			}
		})
	}
}
