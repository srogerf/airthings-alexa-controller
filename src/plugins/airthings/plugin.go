// plugin.go exposes Airthings discovery and measurements through the shared plugin interface.

package airthings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// DeviceClient adds inspection to the existing reading boundary.
type DeviceClient interface {
	Client
	ListDevices(context.Context) ([]Device, error)
}

// Plugin implements the shared loaded-plugin API through the Airthings client.
type Plugin struct{ Client DeviceClient }

func NewPlugin(config Config, transport *http.Client) (*Plugin, error) {
	client, err := NewClient(config, transport)
	if err != nil {
		return nil, err
	}
	return &Plugin{Client: client}, nil
}

func (p *Plugin) ListDevices(ctx context.Context) ([]api.Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.Client == nil {
		return nil, ErrClientRequired
	}
	devices, err := p.Client.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]api.Device, 0, len(devices))
	for _, d := range devices {
		result = append(result, api.Device{ID: d.SerialNumber, Name: d.Name, Sensors: d.Sensors})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}
func (p *Plugin) DeviceDetails(ctx context.Context, id string) (api.DeviceDetails, error) {
	if !validID(id) {
		return api.DeviceDetails{}, errors.New("airthings device identifier is invalid")
	}
	devices, err := p.ListDevices(ctx)
	if err != nil {
		return api.DeviceDetails{}, err
	}
	for _, device := range devices {
		if device.ID == id {
			return api.DeviceDetails{Device: device}, nil
		}
	}
	return api.DeviceDetails{}, errors.New("requested Airthings device is not in the selected account")
}
func (p *Plugin) ReadMeasurement(ctx context.Context, request api.ReadRequest) (api.Measurement, error) {
	reader := Reader{Client: p.Client}
	reading, err := reader.Read(ctx, request)
	if err != nil {
		return api.Measurement{}, err
	}
	return api.Measurement{DeviceID: reading.Source, Measurement: reading.Measurement, Value: reading.Value, Unit: reading.Unit, MeasuredAt: &reading.MeasuredAt}, nil
}
func (p *Plugin) Write(ctx context.Context, _ api.Command) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("airthings write: %w", api.ErrNotImplemented)
}

var _ api.Plugin = (*Plugin)(nil)

func (p *Plugin) DescribeCommand(api.Command) (api.Property, error) {
	return api.Property{}, fmt.Errorf("airthings write: %w", api.ErrNotImplemented)
}
