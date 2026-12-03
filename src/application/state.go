// state.go locks, restores, and atomically saves private controller runtime state.

package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

type savedHealth struct {
	Rule    string `json:"rule"`
	Monitor bool   `json:"monitor_only"`
	ruleHealth
}
type savedPending struct {
	Plugin      string `json:"plugin"`
	Destination string `json:"destination"`
	pendingCommand
}
type runtimeState struct {
	Version int            `json:"version"`
	Health  []savedHealth  `json:"health"`
	Pending []savedPending `json:"pending"`
}

// OnceWithState preserves outage timing and unconfirmed commands across cron
// processes. Locking covers load, provider calls, and atomic replacement.
func (a *Application) OnceWithState(ctx context.Context, path string) error {
	return a.withActiveLock(func() error {
		return a.withState(path, func() error { return a.cycle(ctx, a.Rules) })
	})
}

func (a *Application) RunWithState(ctx context.Context, path string) error {
	return a.withActiveLock(func() error {
		return a.withState(path, func() error {
			a.statePath = path
			defer func() { a.statePath = "" }()
			return a.run(ctx, false)
		})
	})
}

func (a *Application) withState(path string, operation func() error) error {
	lock, err := lockState(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := a.loadState(path); err != nil {
		return err
	}
	runErr := operation()
	return errors.Join(runErr, a.saveState(path))
}

func lockState(path string) (*os.File, error) {
	if err := checkPrivateDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	return lockPrivateFile(path + ".lock")
}

func readRuntimeState(path string) (runtimeState, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // #nosec G304 -- Local operator selects state; no symlinks, private regular file, bounded strict JSON only.
	if os.IsNotExist(err) {
		return runtimeState{Version: 1}, nil
	}
	if err != nil {
		return runtimeState{}, errors.New("cannot read runtime state")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return runtimeState{}, errors.New("runtime state must be a private regular file")
	}
	decoder := json.NewDecoder(io.LimitReader(file, (1<<20)+1))
	decoder.DisallowUnknownFields()
	var state runtimeState
	if info.Size() > 1<<20 || decoder.Decode(&state) != nil || decoder.Decode(new(any)) != io.EOF || state.Version != 1 {
		return runtimeState{}, errors.New("runtime state is invalid; preserve it for diagnosis before resetting")
	}
	return state, nil
}

func (a *Application) loadState(path string) error {
	state, err := readRuntimeState(path)
	if err != nil {
		return err
	}
	a.health = map[healthKey]ruleHealth{}
	for _, item := range state.Health {
		a.health[healthKey{item.Rule, item.Monitor}] = item.ruleHealth
	}
	a.commands.pending = map[writeTarget]pendingCommand{}
	for _, item := range state.Pending {
		for _, rule := range a.Rules {
			if rule.Enabled && rule.Write.Plugin == item.Plugin && rule.Write.Destination == item.Destination {
				a.commands.pending[writeTarget{item.Plugin, item.Destination}] = item.pendingCommand
			}
		}
	}
	return nil
}

func (a *Application) saveState(path string) error {
	state := runtimeState{Version: 1}
	for key, health := range a.health {
		state.Health = append(state.Health, savedHealth{key.rule, key.monitor, health})
	}
	for target, pending := range a.commands.pending {
		state.Pending = append(state.Pending, savedPending{target.plugin, target.destination, pending})
	}
	return saveRuntimeState(path, state)
}

func saveRuntimeState(path string, state runtimeState) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".controller-state-*")
	if err != nil {
		return errors.New("cannot create runtime state")
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(state)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil || os.Rename(file.Name(), path) != nil {
		return errors.New("cannot save runtime state atomically")
	}
	return nil
}
