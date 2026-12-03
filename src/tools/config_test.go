package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

func writeConfig(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func configWith(t *testing.T, group string, instances map[string]pluginConfig) string {
	t.Helper()
	config := fileConfig{}
	if group == "readers" {
		config.Plugins.Readers = instances
	} else {
		config.Plugins.Writers = instances
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return writeConfig(t, string(raw))
}
func TestInstanceSelection(t *testing.T) {
	instances := map[string]pluginConfig{
		"synthetic-first":  {Implementation: "airthings", Settings: json.RawMessage(`{"client_id":"first"}`)},
		"synthetic-second": {Implementation: "airthings", Settings: json.RawMessage(`{"client_id":"second"}`)},
		"synthetic-other":  {Implementation: "other", Settings: json.RawMessage(`{}`)},
	}
	path := configWith(t, "readers", instances)
	opts := options{plugin: "airthings", config: path}
	if _, err := loadSelection(opts); err == nil {
		t.Error("ambiguous plugin instances must require --instance instead of choosing by map iteration order")
	}
	opts.instance = "synthetic-second"
	if selected, err := loadSelection(opts); err != nil || !strings.Contains(string(selected.Settings), "second") {
		t.Fatalf("explicit instance selection must use that instance's settings: %v", err)
	}
	for _, name := range []string{"missing", "synthetic-other"} {
		opts.instance = name
		if _, err := loadSelection(opts); err == nil {
			t.Error("missing or mismatched instances must be rejected")
		}
	}
	delete(instances, "synthetic-second")
	opts.instance = ""
	opts.config = configWith(t, "readers", instances)
	if _, err := loadSelection(opts); err != nil {
		t.Fatalf("a sole matching instance must be selected automatically: %v", err)
	}
	opts.plugin = "topgreener"
	if _, err := loadSelection(opts); err == nil {
		t.Error("reader instances must not be selected as writers")
	}
}

func TestConfigurationInputFailures(t *testing.T) {
	for _, raw := range []string{`not-json`, `{"plugins":"synthetic-sensitive-value"}`, `{}`, `null`, strings.Repeat("x", (1<<20)+1)} {
		_, err := loadSelection(options{plugin: "airthings", config: writeConfig(t, raw)})
		if err == nil || strings.Contains(err.Error(), "synthetic-sensitive-value") {
			t.Errorf("invalid, missing, or oversized plugin settings must fail without echoing contents: %v", err)
		}
	}
	if _, err := loadSelection(options{config: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Error("unreadable configuration must fail")
	}
}

func TestConfiguredInspectorModes(t *testing.T) {
	mobile := `{"device_id":"0123456789abcdef0123456789abcdef","package_name":"example.synthetic","app_ttid":"synthetic-ttid","app_version":"1.0","client_id":"synthetic-client","app_secret":"synthetic-secret","super_secret":"synthetic-extra","app_certhash":"SYNTHETIC-CERT","email":"synthetic@example.invalid","password":"synthetic-password"}`
	for _, tc := range []struct{ plugin, group, command, settings, kind string }{
		{"airthings", "readers", "list-devices", `{"client_id":"synthetic-id","client_secret":"synthetic-secret"}`, "airthings"},
		{"topgreener", "writers", "list-devices", `{"mobile":` + mobile + `}`, "mobile"},
		{"topgreener", "writers", "device-details", `{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid"}`, "cloud"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			path := configWith(t, tc.group, map[string]pluginConfig{"synthetic-instance": {Implementation: tc.plugin, Settings: json.RawMessage(tc.settings)}})
			inspector, err := configuredPlugin(options{plugin: tc.plugin, config: path, command: tc.command})
			if err != nil {
				t.Fatal(err)
			}
			switch tc.kind {
			case "airthings":
				if _, ok := inspector.(*airthings.Plugin); !ok {
					t.Error("Airthings settings must construct the Airthings inspector")
				}
			case "mobile":
				if loaded, ok := inspector.(*topgreener.Plugin); !ok {
					t.Error("mobile settings must construct the OEM inspector without Cloud credentials")
				} else if _, ok := loaded.Client.(*topgreener.MobileClient); !ok {
					t.Error("mobile configuration must select the mobile protocol client")
				}
			case "cloud":
				if loaded, ok := inspector.(*topgreener.Plugin); !ok {
					t.Error("Cloud settings must preserve the alternate Cloud inspection path")
				} else if _, ok := loaded.Client.(*topgreener.HTTPClient); !ok {
					t.Error("Cloud configuration must select the Cloud protocol client")
				}
			}
		})
	}
}

func TestInvalidProviderSettings(t *testing.T) {
	for _, tc := range []struct{ plugin, group, command, settings string }{
		{"airthings", "readers", "list-devices", `{}`},
		{"airthings", "readers", "list-devices", `{"client_id":42}`},
		{"topgreener", "writers", "device-details", `{}`},
		{"topgreener", "writers", "device-details", `{"mobile":42}`},
		{"topgreener", "writers", "device-details", `{"mobile":{}}`},
	} {
		path := configWith(t, tc.group, map[string]pluginConfig{"synthetic-instance": {Implementation: tc.plugin, Settings: json.RawMessage(tc.settings)}})
		if _, err := configuredPlugin(options{plugin: tc.plugin, command: tc.command, config: path}); err == nil {
			t.Error("invalid credentials, wrong setting types, and unsupported Cloud discovery must fail before network access")
		}
	}
}

func TestConfiguredCloudUnsupportedDiscovery(t *testing.T) {
	path := configWith(t, "writers", map[string]pluginConfig{"synthetic-instance": {Implementation: "topgreener", Settings: json.RawMessage(`{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid"}`)}})
	loaded, err := configuredPlugin(options{plugin: "topgreener", command: "list-devices", config: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loaded.ListDevices(context.Background()); !errors.Is(err, api.ErrNotImplemented) {
		t.Fatal("unsupported discovery must come from the loaded plugin as ErrNotImplemented")
	}
}

func TestSelectionIsIndependentOfReaderWriterRole(t *testing.T) {
	path := configWith(t, "readers", map[string]pluginConfig{"synthetic-instance": {Implementation: "topgreener", Settings: json.RawMessage(`{}`)}})
	if _, err := loadSelection(options{plugin: "topgreener", config: path}); err != nil {
		t.Fatalf("plugin selection must use implementation rather than a hardcoded reader/writer role: %v", err)
	}
	raw := `{"plugins":{"readers":{"same":{"implementation":"topgreener","settings":{}}},"writers":{"same":{"implementation":"topgreener","settings":{}}}}}`
	if _, err := loadSelection(options{plugin: "topgreener", config: writeConfig(t, raw), instance: "same"}); err == nil {
		t.Error("duplicate instance names across roles must fail rather than load an arbitrary plugin")
	}
}
