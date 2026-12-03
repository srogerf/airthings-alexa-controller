// main.go dispatches controller and plugin commands and handles process shutdown.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/srogerf/airthings-alexa-controller/src/application"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
	"github.com/srogerf/airthings-alexa-controller/src/logging"
	"github.com/srogerf/airthings-alexa-controller/src/tools"
)

var version = "dev"
var commit = "unknown"
var sourceHash = "unknown"

const usage = `Usage: airthings-controller COMMAND [flags]

Controller commands:
  validate-config  Validate and construct plugins without provider calls
  evaluate         Read-only preview of all rules, including disabled rules
  run-once         Execute one batch of enabled rules
  run              Run enabled rules on their configured intervals
  monitor          Observe all rules and device state without switching devices
  pending          List saved pending commands (read-only)
  retry-pending    Explicitly retry one saved command after reading device state
  cancel-pending   Remove one saved pending command without device I/O
  version          Print version/build metadata

Controller flags:
  --config PATH    Application configuration (default .private/config.json)
  --state-file PATH  Persist health/confirmation state for control or pending-command recovery
  --instance NAME --device ID  Select a saved pending command for retry/cancel
  --log-file PATH  Private rotating JSON log for run (default: stderr)
  --log-max-bytes N --log-backups N  Rotation threshold/retention (1048576/3)

run/run-once can switch devices when interactions are enabled.
Release defaults remain disabled. Enabled rules require runtime.max_reading_age.

Plugin commands are included in this same binary:
`

type runner interface {
	Evaluate(context.Context) ([]controller.Decision, error)
	Once(context.Context) error
	Run(context.Context) error
	Monitor(context.Context) error
}
type streams struct{ out, logs io.Writer }

type factory func(string, *slog.Logger) (runner, error)

func run(ctx context.Context, args []string, out, logs io.Writer) error {
	load := func(path string, log *slog.Logger) (runner, error) { return application.Load(path, log) }
	return execute(ctx, args, streams{out: out, logs: logs}, load)
}

func execute(ctx context.Context, args []string, stream streams, load factory) (resultErr error) {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(stream.out, usage+tools.Usage)
		return err
	}
	command := args[0]
	if command == "version" || command == "--version" {
		return json.NewEncoder(stream.out).Encode(map[string]string{"version": version, "commit": commit, "source_sha256": sourceHash, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH})
	}
	switch command {
	case "validate-config", "evaluate", "run-once", "run", "monitor", "pending", "retry-pending", "cancel-pending":
	default:
		return tools.Run(ctx, args, stream.out)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", ".private/config.json", "application config")
	statePath := flags.String("state-file", "", "persistent control state")
	instance := flags.String("instance", "", "named plugin instance for pending recovery")
	device := flags.String("device", "", "exact device for pending recovery")
	logPath := flags.String("log-file", "", "private rotating controller log")
	logBytes := flags.Int64("log-max-bytes", 1048576, "log rotation size")
	logBackups := flags.Int("log-backups", 3, "retained log backups")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(stream.out, usage)
			return err
		}
		return errors.New("invalid controller flags; use --help")
	}
	pendingCommand := command == "pending" || command == "retry-pending" || command == "cancel-pending"
	mutation := command == "retry-pending" || command == "cancel-pending"
	if flags.NArg() != 0 || *path == "" || (*statePath != "" && command != "run-once" && command != "run" && !pendingCommand) || (pendingCommand && *statePath == "") || (mutation && (*instance == "" || *device == "")) || (!mutation && (*instance != "" || *device != "")) {
		return errors.New("invalid controller arguments; pending commands require --state-file, and retry/cancel also require --instance and --device")
	}
	if (*logPath != "" && command != "run") || *logBytes < 1 || *logBackups < 1 || *logBackups > 20 {
		return errors.New("invalid rotating log options; --log-file is supported for run only")
	}
	if *logPath != "" {
		writer, err := logging.Open(*logPath, *logBytes, *logBackups)
		if err != nil {
			return err
		}
		defer writer.Close()
		defer func() {
			if resultErr != nil {
				slog.New(slog.NewJSONHandler(writer, nil)).Error("controller_failed", "error", resultErr)
			}
		}()
		stream.logs = writer
	}
	app, err := load(*path, slog.New(slog.NewJSONHandler(stream.logs, nil)))
	if err != nil {
		return err
	}
	if pendingCommand {
		recovery, ok := app.(interface {
			Pending(string) ([]application.PendingStatus, error)
			RetryPending(context.Context, string, application.PendingTarget) (application.PendingRetryResult, error)
			CancelPending(string, application.PendingTarget) error
		})
		if !ok {
			return errors.New("runner does not support pending command recovery")
		}
		target := application.PendingTarget{Instance: *instance, Device: *device}
		switch command {
		case "pending":
			result, err := recovery.Pending(*statePath)
			if err != nil {
				return err
			}
			return json.NewEncoder(stream.out).Encode(result)
		case "retry-pending":
			result, err := recovery.RetryPending(ctx, *statePath, target)
			if err != nil {
				return err
			}
			return json.NewEncoder(stream.out).Encode(result)
		default:
			if err := recovery.CancelPending(*statePath, target); err != nil {
				return err
			}
			return json.NewEncoder(stream.out).Encode(map[string]bool{"cancelled": true})
		}
	}
	switch command {
	case "validate-config":
		return json.NewEncoder(stream.out).Encode(map[string]bool{"valid": true})
	case "evaluate":
		decisions, err := app.Evaluate(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(stream.out).Encode(decisions)
	case "run-once":
		var err error
		if *statePath == "" {
			err = app.Once(ctx)
		} else if persistent, ok := app.(interface {
			OnceWithState(context.Context, string) error
		}); ok {
			err = persistent.OnceWithState(ctx, *statePath)
		} else {
			err = errors.New("runner does not support persistent one-shot state")
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(stream.out).Encode(map[string]bool{"completed": true})
	case "monitor":
		return app.Monitor(ctx)
	default:
		if *statePath != "" {
			if persistent, ok := app.(interface {
				RunWithState(context.Context, string) error
			}); ok {
				return persistent.RunWithState(ctx, *statePath)
			}
			return errors.New("runner does not support persistent foreground state")
		}
		return app.Run(ctx)
	}
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
