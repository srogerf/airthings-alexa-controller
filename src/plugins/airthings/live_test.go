//go:build integration

package airthings

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

var liveConfigPath = flag.String("airthings-config", "../../../.private/config.json", "path to private application configuration")
var liveReaderName = flag.String("airthings-reader", "airthings_reader", "configured Airthings reader instance")
var liveInteractionName = flag.String("airthings-interaction", "", "interaction name (required if the reader has multiple interactions)")

type liveTestConfig struct {
	Plugins struct {
		Readers map[string]struct {
			Implementation string `json:"implementation"`
			Settings       Config `json:"settings"`
		} `json:"readers"`
	} `json:"plugins"`
	Interactions []struct {
		Name string `json:"name"`
		Read struct {
			Plugin      string `json:"plugin"`
			Source      string `json:"source"`
			Measurement string `json:"measurement"`
		} `json:"read"`
	} `json:"interactions"`
}

// This test owns file loading; the plugin receives typed configuration only.
// It is opt-in because it uses real credentials and the account's API quota.
func loadLiveClient(t *testing.T) (*HTTPClient, liveTestConfig) {
	t.Helper()
	contents, err := os.ReadFile(*liveConfigPath)
	if err != nil {
		t.Fatal("live Airthings test requires a readable private config; copy config/config.example.json to .private/config.json and supply credentials")
	}
	var config liveTestConfig
	if err := json.Unmarshal(contents, &config); err != nil {
		t.Fatal("private application configuration must be valid JSON with typed Airthings settings")
	}
	selected, ok := config.Plugins.Readers[*liveReaderName]
	if !ok || selected.Implementation != "airthings" {
		t.Fatal("selected reader must exist in configuration and use the airthings implementation")
	}
	client, err := NewClient(selected.Settings, nil)
	if err != nil {
		t.Fatalf("live Airthings client configuration is invalid: %v", err)
	}
	return client, config
}

func TestLiveDevicesAndRadon(t *testing.T) {
	client, _ := loadLiveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	devices, err := client.ListDevices(ctx)
	if err != nil {
		t.Fatalf("live client must authenticate and list devices: %v", err)
	}
	reader := &Reader{Client: client}
	var read, unsupported, unavailable int
	for i, device := range devices {
		if !hasRadon(device) {
			unsupported++
			continue
		}
		reading, err := reader.Read(ctx, readRequest(device.SerialNumber))
		if errors.Is(err, ErrMeasurementUnavailable) {
			unavailable++
			continue
		}
		if err != nil {
			t.Errorf("radon-capable device %d must return a reading or explicit unavailability: %v", i+1, err)
			continue
		}
		if reading.Source != device.SerialNumber || reading.Measurement != "radon" || reading.MeasuredAt.IsZero() || reading.Unit == "" {
			t.Errorf("radon-capable device %d must return identified, timestamped data with units", i+1)
			continue
		}
		read++
	}
	// Do not print serial numbers, device names, tokens, or household measurements.
	t.Logf("devices=%d radon_readings=%d without_radon_sensor=%d radon_unavailable=%d", len(devices), read, unsupported, unavailable)
}

// This read-only diagnostic also works with a disabled interaction. It does not
// evaluate conditions or invoke writers, and does not enumerate other devices.
func TestLiveConfiguredReading(t *testing.T) {
	client, config := loadLiveClient(t)
	var request api.ReadRequest
	matches := 0
	for _, interaction := range config.Interactions {
		if interaction.Read.Plugin != *liveReaderName ||
			(*liveInteractionName != "" && interaction.Name != *liveInteractionName) {
			continue
		}
		matches++
		request = api.ReadRequest{Source: interaction.Read.Source, Measurement: interaction.Read.Measurement}
	}
	if matches != 1 {
		t.Fatal("configured reading test requires exactly one matching interaction; select its name with -airthings-interaction")
	}
	if request.Source == "" || request.Measurement == "" {
		t.Fatal("selected interaction must configure read.source and read.measurement")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	reader := &Reader{Client: client}
	reading, err := reader.Read(ctx, request)
	if err != nil {
		t.Fatalf("configured source must return its requested measurement: %v", err)
	}
	if reading.Source != request.Source || reading.Measurement != request.Measurement ||
		reading.Unit == "" || reading.MeasuredAt.IsZero() {
		t.Fatal("configured read must return the requested source and measurement with units and a measurement timestamp")
	}
	t.Logf("%s: %g %s (measured %s)", reading.Measurement, reading.Value, reading.Unit,
		reading.MeasuredAt.Format(time.RFC3339))
}
