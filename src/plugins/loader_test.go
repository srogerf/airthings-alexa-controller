package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

func TestLoaderReturnsCommonAPIWithoutNetwork(t *testing.T) {
	ctx := context.Background()
	reader, err := plugins.Load("airthings", json.RawMessage(`{"client_id":"synthetic-id","client_secret":"synthetic-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Write(ctx, api.Command{Destination: "synthetic-device", Action: "turn_on"}); !errors.Is(err, api.ErrNotImplemented) {
		t.Fatalf("loaded reader must return ErrNotImplemented for writes without contacting a provider: %v", err)
	}
	writer, err := plugins.Load("topgreener", json.RawMessage(`{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.ListDevices(ctx); !errors.Is(err, api.ErrNotImplemented) {
		t.Fatalf("loaded Cloud writer must report unsupported discovery through the common API: %v", err)
	}
}
func TestLoaderRejectsInvalidSettingsSafely(t *testing.T) {
	for _, tc := range []struct{ name, settings string }{
		{"unknown", `{}`}, {"airthings", `not-json`}, {"airthings", `{"client_id":"synthetic-sensitive-data"}`},
		{"topgreener", `{"mobile":"synthetic-sensitive-data"}`}, {"topgreener", `{"mobile":{}}`}, {"topgreener", `{}`},
		{"airthings", `{"client_id":"synthetic-id","client_secret":"synthetic-secret","synthetic-sensitive-data":true}`},
		{"topgreener", `{"client_id":"synthetic-id","client_secret":"synthetic-secret","base_url":"https://example.invalid","swich_code":"1"}`},
	} {
		loaded, err := plugins.Load(tc.name, json.RawMessage(tc.settings))
		if err == nil || loaded != nil || strings.Contains(err.Error(), "synthetic-sensitive-data") {
			t.Fatalf("invalid plugin settings must fail with a nil plugin and a sanitized error: %v", err)
		}
	}
}
func TestPluginMissingClientsAndCancellation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		plugin  api.Plugin
		missing error
	}{
		{&airthings.Plugin{}, airthings.ErrClientRequired}, {&topgreener.Plugin{}, topgreener.ErrClientRequired},
	} {
		if _, err := tc.plugin.ListDevices(ctx); !errors.Is(err, tc.missing) {
			t.Errorf("unconfigured plugin discovery must report its missing client: %v", err)
		}
		if _, err := tc.plugin.DeviceDetails(ctx, "synthetic-device"); !errors.Is(err, tc.missing) {
			t.Errorf("unconfigured plugin details must report its missing client: %v", err)
		}
		if _, err := tc.plugin.ReadMeasurement(ctx, api.ReadRequest{Source: "synthetic-device", Measurement: "radon"}); !errors.Is(err, tc.missing) {
			t.Errorf("unconfigured plugin reads must report their missing client: %v", err)
		}
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := tc.plugin.ListDevices(cancelCtx); !errors.Is(err, context.Canceled) {
			t.Error("plugin discovery must preserve cancellation before provider access")
		}
		if _, err := tc.plugin.ReadMeasurement(cancelCtx, api.ReadRequest{}); !errors.Is(err, context.Canceled) {
			t.Error("plugin reads must preserve cancellation before provider access")
		}
		if err := tc.plugin.Write(cancelCtx, api.Command{}); !errors.Is(err, context.Canceled) {
			t.Error("plugin writes must preserve cancellation before provider access")
		}
	}
}
func TestPluginBoundaryRejectsInvalidIdentifiers(t *testing.T) {
	for _, plugin := range []api.Plugin{&airthings.Plugin{}, &topgreener.Plugin{}} {
		if _, err := plugin.DeviceDetails(context.Background(), "../unsafe"); err == nil {
			t.Error("plugin details must validate identifiers before provider use")
		}
	}
	cloud := &topgreener.Plugin{}
	if _, err := cloud.ReadMeasurement(context.Background(), api.ReadRequest{Source: "../unsafe", Measurement: "1"}); err == nil {
		t.Error("status reads must reject unsafe identifiers before provider use")
	}
}
