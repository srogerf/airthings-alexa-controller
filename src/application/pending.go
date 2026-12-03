// pending.go implements explicit inspection, retry, and cancellation of saved pending commands.

package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// PendingTarget identifies a named plugin instance and its exact device ID.
type PendingTarget struct{ Instance, Device string }

// PendingStatus contains private operational metadata, never provider credentials.
type PendingStatus struct {
	Instance   string       `json:"instance"`
	Device     string       `json:"device"`
	Expected   api.Property `json:"expected"`
	AcceptedAt time.Time    `json:"accepted_at"`
	Deadline   time.Time    `json:"deadline"`
	Overdue    bool         `json:"overdue"`
}

type PendingRetryResult struct {
	Accepted  bool `json:"accepted"`
	Confirmed bool `json:"confirmed"`
}

// Pending reads the atomically replaced snapshot without blocking a running controller.
func (a *Application) Pending(path string) ([]PendingStatus, error) {
	state, err := readRuntimeState(path)
	if err != nil {
		return nil, err
	}
	result := make([]PendingStatus, 0, len(state.Pending))
	for _, item := range state.Pending {
		result = append(result, PendingStatus{item.Plugin, item.Destination, item.Expected, item.AcceptedAt, item.Deadline, !time.Now().Before(item.Deadline)})
	}
	return result, nil
}

// CancelPending removes suppression only; future matching cycles can issue a new command.
// It does not operate a device or mark an unsuccessful control cycle as successful.
func (a *Application) CancelPending(path string, target PendingTarget) error {
	err := a.changePending(path, target, func(savedPending) (bool, error) { return true, nil })
	if err == nil {
		a.log.Info("pending_command_cancelled", "plugin", target.Instance, "destination", target.Device)
	}
	return err
}

// RetryPending performs one explicitly requested absolute write, after reading state.
// It keeps the original deadline and failure history until reported confirmation.
func (a *Application) RetryPending(ctx context.Context, path string, target PendingTarget) (PendingRetryResult, error) {
	var result PendingRetryResult
	err := a.changePending(path, target, func(pending savedPending) (bool, error) {
		ctx, cancel := context.WithTimeout(ctx, a.timeout)
		defer cancel()
		var err error
		result, err = a.retryPendingCommand(ctx, pending)
		return result.Confirmed, err
	})
	return result, err
}

func (a *Application) changePending(path string, target PendingTarget, operation func(savedPending) (bool, error)) error {
	if target.Instance == "" || target.Device == "" {
		return errors.New("pending recovery requires --instance and --device")
	}
	return a.withActiveLock(func() error {
		lock, err := lockState(path)
		if err != nil {
			return err
		}
		defer lock.Close()
		state, err := readRuntimeState(path)
		if err != nil {
			return err
		}
		index := -1
		for i, item := range state.Pending {
			if item.Plugin == target.Instance && item.Destination == target.Device {
				if index >= 0 {
					return errors.New("runtime state contains ambiguous pending commands; no recovery performed")
				}
				index = i
			}
		}
		if index < 0 {
			return errors.New("no saved pending command matches --instance and --device")
		}
		remove, err := operation(state.Pending[index])
		if err != nil {
			return err
		}
		if remove {
			state.Pending = append(state.Pending[:index], state.Pending[index+1:]...)
		}
		return saveRuntimeState(path, state)
	})
}

func (a *Application) retryPendingCommand(ctx context.Context, pending savedPending) (PendingRetryResult, error) {
	if err := ctx.Err(); err != nil {
		return PendingRetryResult{}, err
	}
	plugin := a.Controller.Plugins[pending.Plugin]
	command, err := describeSavedCommand(plugin, pending)
	if err != nil {
		return PendingRetryResult{}, err
	}
	detail, err := plugin.DeviceDetails(ctx, pending.Destination)
	if err != nil {
		return PendingRetryResult{}, err
	}
	state := reportedBooleans(detail.Status)
	current, available := state[pending.Expected.Code]
	if detail.ID != pending.Destination || !available {
		return PendingRetryResult{}, errors.New("reported switch state is unavailable or mismatched; no command sent")
	}
	if current == (command.Action == "turn_on") {
		return PendingRetryResult{Confirmed: true}, nil
	}
	if err := ctx.Err(); err != nil {
		return PendingRetryResult{}, err
	}
	if err := plugin.Write(ctx, command); err != nil {
		return PendingRetryResult{}, err
	}
	a.log.Info("pending_command_retried", "plugin", pending.Plugin, "destination", pending.Destination, "action", command.Action, "original_deadline", pending.Deadline)
	return PendingRetryResult{Accepted: true}, nil
}

func describeSavedCommand(plugin api.Plugin, pending savedPending) (api.Command, error) {

	inspector, ok := plugin.(api.CommandInspector)
	if !ok {
		return api.Command{}, errors.New("pending command requires a configured provider with offline command inspection")
	}
	var value *bool
	if json.Unmarshal(pending.Expected.Value, &value) != nil || value == nil {
		return api.Command{}, errors.New("saved pending command is not an absolute Boolean switch command")
	}
	action := "turn_off"
	if *value {
		action = "turn_on"
	}
	command := api.Command{Destination: pending.Destination, Action: action}
	expected, err := inspector.DescribeCommand(command)
	if err != nil {
		return api.Command{}, err
	}
	if expected.Code != pending.Expected.Code || string(expected.Value) != string(pending.Expected.Value) {
		return api.Command{}, errors.New("saved command no longer matches the configured switch; no command sent")
	}
	return command, nil
}
