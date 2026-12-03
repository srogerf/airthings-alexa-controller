package application

import (
	"context"
	"errors"
	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins"
	"testing"
	"time"
)

func TestEnabledCommandsAreValidatedOffline(t *testing.T) {
	for _, scenario := range []string{"unknown action", "no switch", "read-only writer", "invalid destination"} {
		t.Run(scenario, func(t *testing.T) {
			cfg := applicationConfig(true)
			provider, settings := "topgreener", `{"client_id":"synthetic","client_secret":"synthetic","base_url":"https://example.invalid","switch_code":"switch_1"}`
			switch scenario {
			case "unknown action":
				cfg.Interactions[0].Write.Action = "typo"
			case "no switch":
				settings = `{"client_id":"synthetic","client_secret":"synthetic","base_url":"https://example.invalid"}`
			case "read-only writer":
				provider, settings = "airthings", `{"client_id":"synthetic","client_secret":"synthetic"}`
			case "invalid destination":
				cfg.Interactions[0].Write.Destination = "../unsafe"
			}
			writer, err := plugins.Load(provider, []byte(settings))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := New(cfg, map[string]api.Plugin{"reader": &fakePlugin{}, "writer": writer}, nil); err == nil {
				t.Fatal("enabled invalid commands must prevent startup without authenticating")
			}
			cfg.Interactions[0].Enabled = false
			if _, err := New(cfg, map[string]api.Plugin{"reader": &fakePlugin{}, "writer": writer}, nil); err != nil {
				t.Fatalf("disabled rules must permit read-only setup: %v", err)
			}
		})
	}
}

func TestUnconfirmedCommandsKeepTheirDeadlineAndBecomeUnhealthy(t *testing.T) {
	app, p, logs := observedApplication(t, true)
	p.lag = true
	accepted := time.Now().Add(-time.Hour)
	app.commands.now = func() time.Time { return accepted }
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.writes != 1 || len(logEvents(t, logs, "command_confirmation_overdue")) != 1 {
		t.Fatal("an unconfirmed command must expire once without resending or refreshing its deadline")
	}
	health := app.health[healthKey{app.Rules[0].Name, false}]
	if health.ConsecutiveFailures != 2 {
		t.Fatal("overdue confirmation must count as a failed control cycle")
	}
	p.on = true
	// Stop matching to confirm by observation alone, without sending another command.
	p.value = 5
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(app.commands.pending) != 0 || app.health[healthKey{app.Rules[0].Name, false}].ConsecutiveFailures != 0 || p.writes != 1 {
		t.Fatal("late reported confirmation must clear the pending command and restore rule health without a retry")
	}
}

func TestUnknownReportedStateDoesNotConfirmAndShutdownDoesNotWrite(t *testing.T) {
	app, p, _ := observedApplication(t, true)
	p.lag, p.stateErr = true, errors.New("synthetic-status-error")
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(app.commands.pending) != 1 {
		t.Fatal("missing reported state must remain unconfirmed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = app.Once(ctx)
	if p.writes != 1 {
		t.Fatal("shutdown must not resend a pending command")
	}
}

func TestConfirmationPollDoesNotResendWhenRuleStillMatches(t *testing.T) {
	app, p, _ := observedApplication(t, true)
	p.lag = true
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	target := writeTarget{"writer", app.Rules[0].Write.Destination}
	app.commands.confirm(target, []api.Property{{Code: "unrelated", Value: []byte("true")}})
	if len(app.commands.pending) != 1 {
		t.Fatal("another Boolean property must not confirm the configured outlet")
	}
	p.on = true
	if err := app.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.writes != 1 || len(app.commands.pending) != 0 {
		t.Fatal("observing delayed confirmation must not resend even when the rule still matches")
	}
}
