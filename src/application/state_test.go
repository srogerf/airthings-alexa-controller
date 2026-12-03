package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOneShotStatePreservesConfirmationAndFailuresAcrossProcesses(t *testing.T) {
	path := privateStatePath(t)
	app, p, _ := observedApplication(t, true)
	p.lag = true
	app.commands.now = func() time.Time { return time.Now().Add(-time.Hour) }
	if err := app.OnceWithState(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	second, next, _ := observedApplication(t, true)
	next.lag = true
	if err := second.OnceWithState(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if next.writes != 0 || second.health[healthKey{app.Rules[0].Name, false}].ConsecutiveFailures != 2 {
		t.Fatal("a fresh cron process must retain the overdue command and failure streak without resending")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("runtime state must be saved with private permissions")
	}
}

func TestStateRejectsCorruptionSymlinksAndConcurrentExecution(t *testing.T) {
	app, p, _ := observedApplication(t, true)
	path := privateStatePath(t)
	lock, err := lockState(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.OnceWithState(context.Background(), path); err == nil {
		t.Fatal("overlapping stateful controllers must fail before contacting providers")
	}
	lock.Close()
	for _, raw := range []string{`not-json`, `{"version":999}`, `{"version":1,"unknown":true}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := app.OnceWithState(context.Background(), path); err == nil {
			t.Fatal("corrupt state must fail without operating devices or resetting outage timing")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), path); err != nil {
		t.Fatal(err)
	}
	if err := app.OnceWithState(context.Background(), path); err == nil || p.reads != 0 || p.writes != 0 {
		t.Fatal("unsafe state paths must fail before provider I/O")
	}
}

func privateStatePath(t *testing.T) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(directory, "state.json")
}

func TestPreviousVersionOneStateRestoresLifecycleWithoutResettingOutage(t *testing.T) {
	path := privateStatePath(t)
	// This literal is the pre-refactor schema, independent of current Go structs.
	raw := `{"version":1,"health":[{"rule":"synthetic-rule","monitor_only":false,"checked_at":"2026-01-01T00:10:00Z","last_successful_cycle":null,"first_failure_at":"2026-01-01T00:00:00Z","consecutive_failures":4,"alerted":true}],"pending":[{"plugin":"writer","destination":"synthetic-destination","expected":{"code":"synthetic-switch","value":true},"accepted_at":"2026-01-01T00:00:00Z","deadline":"2026-01-01T00:10:00Z","warned":true}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	app, plugin, logs := observedApplication(t, true)
	plugin.lag = true
	if err := app.OnceWithState(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	pending := app.commands.pending[writeTarget{"writer", "synthetic-destination"}]
	health := app.health[healthKey{"synthetic-rule", false}]
	if plugin.writes != 0 || pending.Deadline.Format(time.RFC3339) != "2026-01-01T00:10:00Z" || health.ConsecutiveFailures != 5 {
		t.Fatal("existing version-one state must restore suppression, the original deadline, and the ongoing failure streak")
	}
	if len(logEvents(t, logs, "command_confirmation_overdue")) != 0 || len(logEvents(t, logs, "controller_unhealthy")) != 0 {
		t.Fatal("restoring an already alerted outage must not repeat its warning or unhealthy transition")
	}
}
