package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHealthTwoHourFailureAndChangeOnlyRecovery(t *testing.T) {
	app, _, logs := testApplication(t, true)
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	failure := errors.New("synthetic-failure")
	app.recordHealth(app.Rules, false, nil, now)
	for _, elapsed := range []time.Duration{time.Minute, time.Hour, 2 * time.Hour, 2*time.Hour + time.Minute, 3 * time.Hour} {
		app.recordHealth(app.Rules, false, failure, now.Add(elapsed))
		if elapsed <= 2*time.Hour && len(logEvents(t, logs, "controller_unhealthy")) != 0 {
			t.Fatal("failure notification must wait two full hours after the first failed attempt")
		}
	}
	if len(logEvents(t, logs, "controller_unhealthy")) != 1 {
		t.Fatal("a continuing failure must produce exactly one unhealthy transition")
	}
	app.recordHealth(app.Rules, false, nil, now.Add(4*time.Hour))
	app.recordHealth(app.Rules, false, nil, now.Add(5*time.Hour))
	if len(logEvents(t, logs, "controller_recovered")) != 1 {
		t.Fatal("only recovery from an alerted outage must emit a recovery event")
	}
	events := logEvents(t, logs, "cycle_health")
	last := events[len(events)-1]
	if last["consecutive_failures"] != float64(0) || last["first_failure_at"] != nil || last["last_successful_cycle"] == nil {
		t.Fatal("successful cycles must reset failure duration/count and expose their success timestamp")
	}
}

func TestHealthSeparatesRulesModesAndDisabledWork(t *testing.T) {
	app, _, logs := testApplication(t, true)
	now := time.Now()
	failure := errors.New("synthetic-failure")
	app.recordHealth(app.Rules, false, failure, now)
	other := append(app.Rules[:0:0], app.Rules...)
	other[0].Name = "other-rule"
	app.recordHealth(other, false, nil, now.Add(time.Hour))
	app.recordHealth(app.Rules, true, nil, now.Add(time.Hour))
	app.recordHealth(app.Rules, false, failure, now.Add(2*time.Hour))
	if len(logEvents(t, logs, "controller_unhealthy")) != 1 {
		t.Fatal("another rule or monitor success must not clear a failing control rule's outage")
	}
	other[0].Enabled = false
	before := len(logEvents(t, logs, "cycle_health"))
	app.recordHealth(other, false, nil, now)
	if len(logEvents(t, logs, "cycle_health")) != before {
		t.Fatal("disabled control rules must not claim a successful cycle")
	}
}

func TestCycleHealthTracksErrorsAndIgnoresShutdown(t *testing.T) {
	app, p, logs := testApplication(t, true)
	p.readErr = errors.New("synthetic-read-failure")
	if err := app.Once(context.Background()); err == nil {
		t.Fatal("read failure must still propagate to the caller")
	}
	events := logEvents(t, logs, "cycle_health")
	if len(events) != 1 || events[0]["consecutive_failures"] != float64(1) || events[0]["last_successful_cycle"] != nil {
		t.Fatal("the first failed cycle must expose one failure and no fabricated prior success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = app.Once(ctx)
	if len(logEvents(t, logs, "cycle_health")) != 1 {
		t.Fatal("operator shutdown must not advance outage state")
	}
	p.readErr = nil
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(logEvents(t, logs, "controller_recovered")) != 0 {
		t.Fatal("a short unalerted failure must recover without a notification")
	}
}
