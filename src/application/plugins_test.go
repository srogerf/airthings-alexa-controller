package application

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/src/config"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

func assemblyConfig() config.File {
	return config.File{Plugins: config.Instances{
		Readers: map[string]config.Instance{"reader": {Implementation: "airthings", Settings: json.RawMessage(`{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid"}`)}},
		Writers: map[string]config.Instance{"writer": {Implementation: "topgreener", Settings: json.RawMessage(`{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid"}`)}},
	}}
}

func TestApplicationAssemblesConfiguredProvidersOffline(t *testing.T) {
	loaded, err := LoadPlugins(assemblyConfig())
	if err != nil {
		t.Fatalf("valid configured providers must construct without authenticating or accessing devices: %v", err)
	}
	if _, ok := loaded["reader"].(*airthings.Plugin); !ok {
		t.Fatal("reader instance must use the configured Airthings implementation")
	}
	if _, ok := loaded["writer"].(*topgreener.Plugin); !ok || len(loaded) != 2 {
		t.Fatal("writer instance must use the configured TOPGREENER implementation")
	}
}

func TestApplicationAssemblyRejectsInvalidDeclarationsAndProviders(t *testing.T) {
	for _, scenario := range []string{"empty", "duplicate", "missing name", "unknown provider", "bad settings"} {
		t.Run(scenario, func(t *testing.T) {
			cfg := assemblyConfig()
			switch scenario {
			case "empty":
				cfg = config.File{}
			case "duplicate":
				cfg.Plugins.Writers = cfg.Plugins.Readers
			case "missing name":
				cfg.Plugins.Readers = map[string]config.Instance{"": {Implementation: "airthings"}}
			case "unknown provider":
				cfg.Plugins.Writers["writer"] = config.Instance{Implementation: "unknown-provider", Settings: json.RawMessage(`{}`)}
			case "bad settings":
				cfg.Plugins.Writers["writer"] = config.Instance{Implementation: "topgreener", Settings: json.RawMessage(`{"mobile":"synthetic-sensitive-value"}`)}
			}
			loaded, err := LoadPlugins(cfg)
			if err == nil || loaded != nil || strings.Contains(err.Error(), "synthetic-sensitive-value") {
				t.Fatalf("invalid assembly must fail without returning partial clients or exposing settings: %v", err)
			}
		})
	}
}
