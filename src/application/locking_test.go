package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAllActiveEntryPointsShareConfigurationLock(t *testing.T) {
	directory := t.TempDir()
	configPath := filepath.Join(directory, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"plugins":{"readers":{"reader":{"implementation":"airthings","settings":{"client_id":"synthetic","client_secret":"synthetic"}}}},"interactions":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := Load(configPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(app.lockPath), 0700); err != nil {
		t.Fatal(err)
	}
	held, err := lockPrivateFile(app.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	state := privateStatePath(t)
	operations := []func() error{
		func() error { return app.Once(context.Background()) },
		func() error { return app.Run(context.Background()) },
		func() error { return app.OnceWithState(context.Background(), state) },
		func() error { return app.RunWithState(context.Background(), state) },
		func() error { return app.CancelPending(state, PendingTarget{"writer", "device"}) },
	}
	for _, operation := range operations {
		if err := operation(); !errors.Is(err, ErrControllerActive) {
			t.Fatalf("every active entry point must reject an existing configuration lock: %v", err)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := app.Once(context.Background()); err != nil {
		t.Fatalf("instance lock must be released after the previous owner exits: %v", err)
	}
	alias := filepath.Join(directory, "alias.json")
	if err := os.Symlink(configPath, alias); err != nil {
		t.Fatal(err)
	}
	aliasPath, err := configurationLockPath(alias)
	if err != nil || aliasPath != app.lockPath {
		t.Fatal("symlink aliases must resolve to the same configuration lock")
	}
}

func TestUnsafeConfigurationLockDirectoryFailsClosed(t *testing.T) {
	app, p, _ := testApplication(t, true)
	app.lockPath = filepath.Join(t.TempDir(), "unsafe", "controller.lock")
	if err := os.Mkdir(filepath.Dir(app.lockPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := app.Once(context.Background()); err == nil || p.reads != 0 || p.writes != 0 {
		t.Fatal("public lock directories must prevent provider I/O")
	}
}
