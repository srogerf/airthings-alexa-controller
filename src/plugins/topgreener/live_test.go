//go:build integration

package topgreener

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
	"time"
)

var liveConfigPath = flag.String("topgreener-config", "../../../.private/config.json", "private application configuration path")
var liveWriterName = flag.String("topgreener-writer", "topgreener_writer", "configured TOPGREENER writer instance")
var liveInteractionName = flag.String("topgreener-interaction", "", "interaction name when multiple interactions reference the writer")

type liveTestConfig struct {
	Plugins struct {
		Writers map[string]struct {
			Implementation string `json:"implementation"`
			Settings       Config `json:"settings"`
		} `json:"writers"`
	} `json:"plugins"`
	Interactions []struct {
		Name  string `json:"name"`
		Write struct {
			Plugin      string `json:"plugin"`
			Destination string `json:"destination"`
		} `json:"write"`
	} `json:"interactions"`
}

func liveClient(t *testing.T) (*HTTPClient, string) {
	t.Helper()
	contents, err := os.ReadFile(*liveConfigPath)
	if err != nil {
		t.Fatal("TOPGREENER live test requires readable private application configuration")
	}
	var config liveTestConfig
	if json.Unmarshal(contents, &config) != nil {
		t.Fatal("private configuration must contain valid typed TOPGREENER settings")
	}
	selected, ok := config.Plugins.Writers[*liveWriterName]
	if !ok || selected.Implementation != "topgreener" {
		t.Fatal("selected writer must exist and use the topgreener implementation")
	}
	client, err := NewClient(selected.Settings, nil)
	if err != nil {
		t.Fatalf("TOPGREENER client configuration is invalid: %v", err)
	}
	destination := ""
	matches := 0
	for _, interaction := range config.Interactions {
		if interaction.Write.Plugin != *liveWriterName || (*liveInteractionName != "" && interaction.Name != *liveInteractionName) {
			continue
		}
		matches++
		destination = interaction.Write.Destination
	}
	if matches != 1 || !validID(destination) {
		t.Fatal("configure one interaction with a valid write.destination or select it with -topgreener-interaction")
	}
	return client, destination
}

// This diagnostic only inspects functions and status. It never invokes Writer or
// Execute, even for an enabled interaction with a configured action.
func TestLiveConfiguredDevice(t *testing.T) {
	client, destination := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	functions, err := client.Functions(ctx, destination)
	if err != nil {
		t.Fatalf("configured plug must expose its supported commands: %v", err)
	}
	var booleanCodes []string
	configured := client.config.SwitchCode == ""
	for _, function := range functions {
		if strings.EqualFold(function.Type, "Boolean") {
			booleanCodes = append(booleanCodes, function.Code)
			if function.Code == client.config.SwitchCode {
				configured = true
			}
		}
	}
	if len(booleanCodes) == 0 || !configured {
		t.Fatal("plug must support a Boolean command matching switch_code, or leave switch_code empty to inspect candidates")
	}
	status, err := client.Status(ctx, destination)
	if err != nil {
		t.Fatalf("configured plug must return its reported status: %v", err)
	}
	t.Logf("supported_boolean_commands=%v status_fields=%d; no command sent", booleanCodes, len(status))
}

// TestLiveMobileDevices uses the production mobile client with application
// settings, then inspects every discovered device. It never calls Execute.
func TestLiveMobileDevices(t *testing.T) {
	contents, err := os.ReadFile(*liveConfigPath)
	if err != nil {
		t.Fatal("mobile integration requires readable private application configuration")
	}
	var config liveTestConfig
	if json.Unmarshal(contents, &config) != nil {
		t.Fatal("mobile integration requires valid application configuration")
	}
	selected, ok := config.Plugins.Writers[*liveWriterName]
	if !ok || selected.Implementation != "topgreener" || selected.Settings.Mobile == nil {
		t.Fatal("selected writer requires settings.mobile for the TOPGREENER app account")
	}
	client, err := NewMobileClient(*selected.Settings.Mobile, nil)
	if err != nil {
		t.Fatalf("mobile client configuration is invalid: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	devices, err := client.Discover(ctx)
	if err != nil {
		t.Fatalf("production mobile client must authenticate and discover devices: %v", err)
	}
	if len(devices) == 0 {
		t.Fatal("configured mobile account must expose at least one device")
	}
	t.Logf("authenticated; discovered_devices=%d", len(devices))
	for index, device := range devices {
		status, err := client.Status(ctx, device.ID)
		if err != nil {
			t.Fatalf("discovered device %d must expose reported status: %v", index+1, err)
		}
		booleanDPs := []string{}
		for _, field := range status {
			if string(field.Value) == "true" || string(field.Value) == "false" {
				booleanDPs = append(booleanDPs, field.Code)
			}
		}
		t.Logf("device_index=%d reported_fields=%d boolean_dp_candidates=%v; no command sent", index+1, len(status), booleanDPs)
	}
}
