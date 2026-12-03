package application

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/config"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type fakePlugin struct {
	reads, writes     int
	at                time.Time
	readErr, writeErr error
	afterWrite        func()
}

func (p *fakePlugin) ListDevices(context.Context) ([]api.Device, error) {
	return nil, api.ErrNotImplemented
}
func (p *fakePlugin) DeviceDetails(context.Context, string) (api.DeviceDetails, error) {
	return api.DeviceDetails{}, api.ErrNotImplemented
}
func (p *fakePlugin) ReadMeasurement(ctx context.Context, r api.ReadRequest) (api.Measurement, error) {
	p.reads++
	if err := ctx.Err(); err != nil {
		return api.Measurement{}, err
	}
	return api.Measurement{DeviceID: r.Source, Measurement: r.Measurement, Value: 12.0, Unit: "synthetic-unit", MeasuredAt: &p.at}, p.readErr
}
func (p *fakePlugin) Write(context.Context, api.Command) error {
	p.writes++
	if p.afterWrite != nil {
		p.afterWrite()
	}
	return p.writeErr
}
func applicationConfig(enabled bool) config.File {
	value := 10.0
	return config.File{Runtime: config.Runtime{CycleTimeout: "1s", MaxReadingAge: "1h"}, Interactions: []controller.Interaction{{Name: "synthetic-rule", Enabled: enabled, Interval: "1h", Read: &controller.ReadSpec{Plugin: "reader", Source: "synthetic-source", Measurement: "synthetic-measurement"}, Condition: controller.ConditionSpec{Operator: "greater_than", Value: &value, Unit: "synthetic-unit"}, Write: controller.WriteSpec{Plugin: "writer", Destination: "synthetic-destination", Action: "turn_on"}}}}
}
func testApplication(t *testing.T, enabled bool) (*Application, *fakePlugin, *bytes.Buffer) {
	t.Helper()
	p := &fakePlugin{at: time.Now().Add(-time.Minute)}
	logs := &bytes.Buffer{}
	app, err := New(applicationConfig(enabled), map[string]api.Plugin{"reader": p, "writer": p}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return app, p, logs
}
func TestApplicationPreviewDisabledAndOneShot(t *testing.T) {
	app, p, _ := testApplication(t, false)
	if err := app.Once(context.Background()); err != nil || p.reads != 0 || p.writes != 0 {
		t.Error("disabled one-shot execution must never read or write devices")
	}
	if decisions, err := app.Evaluate(context.Background()); err != nil || len(decisions) != 1 || !decisions[0].Matched || p.reads != 1 || p.writes != 0 {
		t.Fatalf("preview must read disabled rules without issuing a command: %v", err)
	}
	app.Rules[0].Enabled = true
	if err := app.Once(context.Background()); err != nil || p.writes != 1 {
		t.Fatalf("enabled one-shot must execute its matched command once: %v", err)
	}
}
func TestApplicationFailsClosedAndLogsErrors(t *testing.T) {
	app, p, logs := testApplication(t, true)
	sentinel := errors.New("synthetic-read-failure")
	p.readErr = sentinel
	if err := app.Once(context.Background()); !errors.Is(err, sentinel) || p.writes != 0 || !bytes.Contains(logs.Bytes(), []byte("cycle_failed")) {
		t.Error("cycle errors must prevent writes, preserve their cause, and be observable")
	}
	p.readErr = nil
	p.at = time.Now().Add(-2 * time.Hour)
	if err := app.Once(context.Background()); err == nil || p.writes != 0 {
		t.Error("stale enabled-rule measurements must prevent every command")
	}
}
func TestRunReusesPluginAndShutsDown(t *testing.T) {
	app, p, logs := testApplication(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.afterWrite = cancel
	if err := app.Run(ctx); err != nil || p.reads != 1 || p.writes != 1 || !bytes.Contains(logs.Bytes(), []byte("controller_stopped")) {
		t.Error("scheduled startup must run one serialized due batch and stop cleanly on cancellation")
	}
	app, p, _ = testApplication(t, false)
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if err := app.Run(ctx); err != nil || p.reads != 0 || p.writes != 0 {
		t.Error("a disabled/canceled service must not contact providers")
	}
}
func TestApplicationRejectsMissingFreshnessPolicy(t *testing.T) {
	cfg := applicationConfig(true)
	cfg.Runtime.MaxReadingAge = ""
	if _, err := New(cfg, map[string]api.Plugin{}, nil); err == nil {
		t.Error("enabled automation without an explicit maximum reading age must not start")
	}
}
