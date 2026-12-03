package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

func TestLoadRejectsUnknownFieldsWithoutEchoingContents(t *testing.T) {
	for _, raw := range []string{
		`{"interations":[]}`, `{"runtime":{"cycle_timout":"1m"}}`,
		`{"interactions":[{"condition":{"vale":3}}]}`,
		`{"plugins":{"readers":{"reader":{"implementaton":"airthings"}}}}`,
		`{"synthetic-sensitive-field":"synthetic-sensitive-value"}`, `{} {}`,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || strings.Contains(err.Error(), "synthetic-sensitive") {
			t.Fatalf("unknown application fields and trailing JSON must fail without echoing input: %v", err)
		}
	}
}

func TestConfirmationTimeoutPolicy(t *testing.T) {
	for _, value := range []string{"0s", "-1m", "bad"} {
		if _, err := (File{Runtime: Runtime{ConfirmationTimeout: value}}).ConfirmationDuration(); err == nil {
			t.Fatal("nonpositive or invalid confirmation deadlines must prevent startup")
		}
	}
	if duration, err := (File{}).ConfirmationDuration(); err != nil || duration != 10*time.Minute {
		t.Fatal("existing configurations must receive the documented ten-minute confirmation deadline")
	}
}

func TestRuntimePolicy(t *testing.T) {
	for _, tc := range []struct {
		name, timeout, age string
		enabled, invalid   bool
	}{
		{name: "disabled defaults"}, {name: "enabled requires age", enabled: true, invalid: true},
		{name: "zero age cannot enable", age: "0s", enabled: true, invalid: true},
		{name: "explicit policy", timeout: "30s", age: "20m", enabled: true},
		{name: "negative age", age: "-1m", invalid: true}, {name: "invalid age", age: "bad", invalid: true},
		{name: "invalid timeout", timeout: "bad", invalid: true}, {name: "zero timeout", timeout: "0s", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := File{Runtime: Runtime{CycleTimeout: tc.timeout, MaxReadingAge: tc.age}, Interactions: []controller.Interaction{{Enabled: tc.enabled}}}
			timeout, age, err := cfg.Durations()
			if tc.invalid {
				if err == nil {
					t.Error("invalid runtime policy must block startup before any device request")
				}
				return
			}
			if err != nil || timeout <= 0 || age < 0 {
				t.Fatalf("valid runtime policy must yield bounded durations: %v", err)
			}
			if tc.name == "disabled defaults" && timeout != time.Minute {
				t.Error("disabled configuration must retain a one-minute provider-cycle timeout")
			}
		})
	}
}
func TestPluginInstancesValidation(t *testing.T) {
	cfg := File{}
	cfg.Plugins.Readers = map[string]Instance{"reader": {Implementation: "future-provider", Settings: json.RawMessage(`{"arbitrary_provider_setting":true}`)}}
	instances, err := cfg.PluginInstances()
	if err != nil || instances["reader"].Implementation != "future-provider" {
		t.Fatalf("configuration must expose declarations without resolving provider implementations: %v", err)
	}
	cfg.Plugins.Writers = cfg.Plugins.Readers
	if _, err := cfg.PluginInstances(); err == nil {
		t.Error("duplicate global instance names must be rejected")
	}
	if instances, err := (File{}).PluginInstances(); err != nil || len(instances) != 0 {
		t.Fatal("empty declarations must be representable without constructing an application")
	}
	for _, group := range []map[string]Instance{{"": {Implementation: "airthings"}}, {"reader": {}}} {
		cfg := File{Plugins: Instances{Readers: group}}
		if _, err := cfg.PluginInstances(); err == nil {
			t.Error("missing instance names or implementations must be rejected by configuration")
		}
	}
}
