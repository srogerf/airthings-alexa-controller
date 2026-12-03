package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/srogerf/airthings-alexa-controller/src/application"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type fakeRunner struct {
	evaluate, once, run, monitor int
	err                          error
	statePath                    string
	pendingAction                string
	pendingTarget                application.PendingTarget
}

func (f *fakeRunner) Evaluate(context.Context) ([]controller.Decision, error) {
	f.evaluate++
	return []controller.Decision{{Name: "synthetic-rule", Matched: true}}, f.err
}
func (f *fakeRunner) Once(context.Context) error    { f.once++; return f.err }
func (f *fakeRunner) Run(context.Context) error     { f.run++; return f.err }
func (f *fakeRunner) Monitor(context.Context) error { f.monitor++; return f.err }
func (f *fakeRunner) OnceWithState(ctx context.Context, path string) error {
	f.statePath = path
	return f.Once(ctx)
}
func (f *fakeRunner) RunWithState(ctx context.Context, path string) error {
	f.statePath = path
	return f.Run(ctx)
}

func (f *fakeRunner) Pending(path string) ([]application.PendingStatus, error) {
	f.statePath, f.pendingAction = path, "pending"
	return []application.PendingStatus{}, f.err
}
func (f *fakeRunner) RetryPending(_ context.Context, path string, target application.PendingTarget) (application.PendingRetryResult, error) {
	f.statePath, f.pendingAction, f.pendingTarget = path, "retry-pending", target
	return application.PendingRetryResult{Accepted: true}, f.err
}
func (f *fakeRunner) CancelPending(path string, target application.PendingTarget) error {
	f.statePath, f.pendingAction, f.pendingTarget = path, "cancel-pending", target
	return f.err
}

func TestPendingCommandDispatchAndValidation(t *testing.T) {
	for _, command := range []string{"pending", "retry-pending", "cancel-pending"} {
		fake := &fakeRunner{}
		var out bytes.Buffer
		args := []string{command, "--state-file", "synthetic.json"}
		if command != "pending" {
			args = append(args, "--instance", "writer", "--device", "synthetic-plug")
		}
		if err := execute(context.Background(), args, streams{&out, &out}, func(string, *slog.Logger) (runner, error) { return fake, nil }); err != nil {
			t.Fatal(err)
		}
		if fake.pendingAction != command || fake.statePath != "synthetic.json" || fake.once+fake.run != 0 {
			t.Fatal("pending recovery must dispatch its explicit action without scheduling control")
		}
	}
	for _, args := range [][]string{{"pending"}, {"retry-pending", "--state-file", "state.json"}, {"cancel-pending", "--instance", "writer", "--device", "device"}, {"run", "--device", "device"}, {"monitor", "--log-file", "private.log"}} {
		var out bytes.Buffer
		if err := execute(context.Background(), args, streams{&out, &out}, func(string, *slog.Logger) (runner, error) {
			t.Fatal("invalid recovery/log options must be rejected before loading")
			return nil, nil
		}); err == nil {
			t.Fatal("invalid recovery/log options must fail")
		}
	}
}

func TestRotatingLogRecordsControllerFailureBeforeClose(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "controller.log")
	sentinel := errors.New("synthetic-control-error")
	var out bytes.Buffer
	err := execute(context.Background(), []string{"run", "--log-file", path}, streams{&out, &out}, func(string, *slog.Logger) (runner, error) { return &fakeRunner{err: sentinel}, nil })
	if !errors.Is(err, sentinel) {
		t.Fatal("log setup must preserve the controller failure")
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "controller_failed") || !strings.Contains(string(raw), "synthetic-control-error") {
		t.Fatal("terminal controller errors must reach the current rotating log before it closes")
	}
}

func TestPersistentStateDispatchIsExplicitAndNeverAllowedForMonitor(t *testing.T) {
	for _, command := range []string{"run", "run-once"} {
		fake := &fakeRunner{}
		var out bytes.Buffer
		if err := execute(context.Background(), []string{command, "--state-file", "synthetic.json"}, streams{&out, &out}, func(string, *slog.Logger) (runner, error) { return fake, nil }); err != nil || fake.statePath != "synthetic.json" {
			t.Fatalf("persistent control must dispatch through its stateful runner: %v", err)
		}
	}
	var out bytes.Buffer
	if err := execute(context.Background(), []string{"monitor", "--state-file", "synthetic.json"}, streams{&out, &out}, func(string, *slog.Logger) (runner, error) {
		t.Fatal("monitor must reject active state before loading")
		return nil, nil
	}); err == nil {
		t.Fatal("read-only monitoring must not open persistent active-control state")
	}
}
func TestUnifiedControllerCommands(t *testing.T) {
	for _, command := range []string{"validate-config", "evaluate", "run-once", "run", "monitor"} {
		t.Run(command, func(t *testing.T) {
			fake := &fakeRunner{}
			var out, logs bytes.Buffer
			loads := 0
			load := func(path string, _ *slog.Logger) (runner, error) {
				loads++
				if path != "synthetic.json" {
					t.Error("controller must pass the selected config path")
				}
				return fake, nil
			}
			if err := execute(context.Background(), []string{command, "--config", "synthetic.json"}, streams{&out, &logs}, load); err != nil {
				t.Fatal(err)
			}
			if loads != 1 {
				t.Fatal("each command must construct configured plugin instances once")
			}
			if command == "validate-config" && (fake.evaluate+fake.once+fake.run+fake.monitor) != 0 {
				t.Error("validation must never call provider/controller execution")
			}
			if command == "evaluate" && (fake.evaluate != 1 || fake.once != 0) {
				t.Error("preview must use only the read-only evaluator")
			}
			if command == "run-once" && fake.once != 1 {
				t.Error("one-shot must run exactly one configured batch")
			}
			if command == "run" && fake.run != 1 {
				t.Error("run must enter the scheduled foreground runner")
			}
			if command == "monitor" && (fake.monitor != 1 || fake.run != 0 || fake.once != 0) {
				t.Error("monitor must enter only the read-only scheduled observer")
			}
		})
	}
}
func TestHelpVersionAndInvalidFlags(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}, {"version"}, {"evaluate", "--help"}} {
		var out bytes.Buffer
		if err := execute(context.Background(), args, streams{&out, &out}, func(string, *slog.Logger) (runner, error) {
			t.Error("help/version must not load credentials")
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		if out.Len() == 0 {
			t.Error("help/version must produce output")
		}
		if len(args) > 0 && args[0] == "version" {
			var data map[string]string
			if json.Unmarshal(out.Bytes(), &data) != nil || data["go"] == "" || data["version"] == "" {
				t.Error("version must identify the actual compiler and build")
			}
		}
	}
	for _, args := range [][]string{{"run", "--unknown", "synthetic-sensitive-value"}, {"evaluate", "extra"}, {"run", "--config", ""}} {
		var out bytes.Buffer
		err := execute(context.Background(), args, streams{&out, &out}, func(string, *slog.Logger) (runner, error) {
			t.Error("invalid flags must prevent config loading")
			return nil, nil
		})
		if err == nil || strings.Contains(err.Error(), "synthetic-sensitive-value") {
			t.Error("invalid controller flags must fail without echoing sensitive values")
		}
	}
}
func TestControllerErrorPreservation(t *testing.T) {
	sentinel := errors.New("synthetic-operation-failure")
	for _, command := range []string{"evaluate", "run-once", "run", "monitor"} {
		var out bytes.Buffer
		err := execute(context.Background(), []string{command}, streams{&out, &out}, func(string, *slog.Logger) (runner, error) { return &fakeRunner{err: sentinel}, nil })
		if !errors.Is(err, sentinel) || out.Len() != 0 {
			t.Error("failed operations must preserve errors and never report successful completion")
		}
	}
}
