// plugin.go defines the shared plugin interface, device data, and command inspection contract.

package api

import (
	"context"
	"encoding/json"
	"time"
)

// Plugin is the provider-independent interface used by loaded-plugin callers.
// Unsupported operations return an error matching ErrNotImplemented. Errors
// preserve context cancellation and provider causes without exposing credentials.
// A successful Write reports provider acceptance, not physical-state confirmation.
// Reader and Writer remain the narrower controller contracts.
type Plugin interface {
	ListDevices(context.Context) ([]Device, error)
	DeviceDetails(context.Context, string) (DeviceDetails, error)
	ReadMeasurement(context.Context, ReadRequest) (Measurement, error)
	Writer
}

// CommandInspector is an optional, offline contract. DescribeCommand validates
// a command and returns the exact property/value expected in reported status.
// It must not authenticate or access devices. Existing Plugin implementations
// remain compatible; compiled-in providers implement this additional contract.
type CommandInspector interface {
	DescribeCommand(Command) (Property, error)
}

// Device contains explicitly requested inventory metadata, never account secrets.
type Device struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Sensors []string `json:"sensors,omitempty"`
}

// Property preserves provider-reported value types without dumping raw metadata.
type Property struct {
	Code  string          `json:"code"`
	Value json.RawMessage `json:"value"`
}
type Function struct {
	Code string `json:"code"`
	Type string `json:"type"`
}
type DeviceDetails struct {
	Device
	Functions []Function `json:"functions,omitempty"`
	Status    []Property `json:"status,omitempty"`
}

// Measurement supports Boolean and numeric provider values. Missing readings
// return errors; zero and false are valid values. Units and sample timestamps
// are omitted when the provider supplies neither. Reading remains the numeric,
// timestamped contract used by controller conditions.
type Measurement struct {
	DeviceID    string     `json:"device_id"`
	Measurement string     `json:"measurement"`
	Value       any        `json:"value"`
	Unit        string     `json:"unit,omitempty"`
	MeasuredAt  *time.Time `json:"measured_at,omitempty"`
}
