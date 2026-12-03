package application

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

func savedPendingFixture(t *testing.T) (*Application, *observedFake, string, runtimeState) {
	t.Helper()
	app, plugin, _ := observedApplication(t, true)
	path := privateStatePath(t)
	old := time.Now().Add(-3 * time.Hour)
	app.commands.now = func() time.Time { return old }
	plugin.lag = true
	if err := app.OnceWithState(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	state, err := readRuntimeState(path)
	if err != nil {
		t.Fatal(err)
	}
	return app, plugin, path, state
}

func TestExplicitRetryPreservesDeadlineAndOutageHistory(t *testing.T) {
	app, plugin, path, before := savedPendingFixture(t)
	target := PendingTarget{"writer", "synthetic-destination"}
	status, err := app.Pending(path)
	if err != nil || len(status) != 1 || !status[0].Overdue {
		t.Fatalf("inspection must expose the saved overdue command without device I/O: %v", err)
	}
	writes, reads := plugin.writes, plugin.statusReads
	result, err := app.RetryPending(context.Background(), path, target)
	if err != nil || !result.Accepted || result.Confirmed || plugin.writes != writes+1 || plugin.statusReads != reads+1 {
		t.Fatalf("explicit retry must read state then send exactly one absolute command: %v", err)
	}
	after, err := readRuntimeState(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("retry must retain the original deadline and outage history instead of restarting the two-hour grace period")
	}
	plugin.on = true
	result, err = app.RetryPending(context.Background(), path, target)
	if err != nil || !result.Confirmed || result.Accepted || plugin.writes != writes+1 {
		t.Fatal("already confirmed state must clear pending without another device write")
	}
	after, _ = readRuntimeState(path)
	if len(after.Pending) != 0 || !reflect.DeepEqual(before.Health, after.Health) {
		t.Fatal("confirmation recovery must preserve health history until the next successful control cycle")
	}
}

func TestPendingCancellationIsOfflineAndDoesNotResetHealth(t *testing.T) {
	app, plugin, path, before := savedPendingFixture(t)
	plugin.readErr, plugin.stateErr, plugin.writeErr = errors.New("read"), errors.New("status"), errors.New("write")
	writes, reads := plugin.writes, plugin.statusReads
	if err := app.CancelPending(path, PendingTarget{"writer", "synthetic-destination"}); err != nil {
		t.Fatal(err)
	}
	after, err := readRuntimeState(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Pending) != 0 || !reflect.DeepEqual(before.Health, after.Health) || plugin.writes != writes || plugin.statusReads != reads {
		t.Fatal("cancel must remove only the saved pending command without provider I/O or a fabricated recovery")
	}
	plugin.readErr, plugin.stateErr, plugin.writeErr = nil, nil, nil
	plugin.lag = false
	if err := app.OnceWithState(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if plugin.writes != writes+1 || app.health[healthKey{app.Rules[0].Name, false}].ConsecutiveFailures != 0 {
		t.Fatal("the next successful matching cycle after cancellation must load cleared suppression and recover normally")
	}
}

func TestPendingRecoveryFailsClosed(t *testing.T) {
	for _, scenario := range []string{"unknown target", "switch changed", "status unavailable", "rejected write", "cancelled", "invalid state", "active lock"} {
		t.Run(scenario, func(t *testing.T) {
			app, plugin, path, saved := savedPendingFixture(t)
			target := PendingTarget{"writer", "synthetic-destination"}
			ctx := context.Background()
			switch scenario {
			case "unknown target":
				target.Device = "unknown"
			case "switch changed":
				saved.Pending[0].Expected.Code = "obsolete-switch"
				if err := saveRuntimeState(path, saved); err != nil {
					t.Fatal(err)
				}
			case "status unavailable":
				plugin.stateErr = errors.New("synthetic-status-error")
			case "rejected write":
				plugin.writeErr = errors.New("synthetic-write-error")
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "invalid state":
				if err := os.WriteFile(path, []byte(`{"version":99}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "active lock":
				app.activeMu.Lock()
				defer app.activeMu.Unlock()
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writes := plugin.writes
			if _, err := app.RetryPending(ctx, path, target); err == nil {
				t.Fatal("unsafe or unsuccessful recovery must return an error")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("failed recovery must not alter saved state")
			}
			if scenario != "rejected write" && plugin.writes != writes {
				t.Fatal("recovery preflight failures must not send a device command")
			}
			if scenario == "rejected write" && plugin.writes != writes+1 {
				t.Fatal("a failed explicit retry must not automatically resend")
			}
		})
	}
}

func TestPendingSnapshotHasNoProviderCredentials(t *testing.T) {
	app, _, path, _ := savedPendingFixture(t)
	status, err := app.Pending(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var fields []map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || len(fields[0]) != 6 {
		t.Fatal("pending inspection must expose only its documented operational metadata")
	}
}
