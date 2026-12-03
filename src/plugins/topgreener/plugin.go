// plugin.go exposes mobile and Cloud device operations through the shared plugin interface.

package topgreener

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/srogerf/airthings-alexa-controller/api"
)

// DeviceClient is the existing control/status boundary shared by both clients.
type DeviceClient interface {
	Client
	Status(context.Context, string) ([]Status, error)
}
type discoverer interface {
	Discover(context.Context) ([]MobileDevice, error)
}
type functionInspector interface {
	Functions(context.Context, string) ([]Function, error)
}

// Plugin owns provider-specific inspection and mapping for loaded-plugin users.
// Client may be the mobile or Cloud client; capability gaps return ErrNotImplemented.
type Plugin struct{ Client DeviceClient }

func NewPlugin(config Config, transport *http.Client) (*Plugin, error) {
	if config.Mobile != nil {
		client, err := NewMobileClient(*config.Mobile, transport)
		if err != nil {
			return nil, err
		}
		return &Plugin{Client: client}, nil
	}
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
	client, ok := p.Client.(discoverer)
	if !ok {
		return nil, fmt.Errorf("topgreener Cloud device discovery: %w", api.ErrNotImplemented)
	}
	devices, err := client.Discover(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]api.Device, 0, len(devices))
	for _, d := range devices {
		result = append(result, api.Device{ID: d.ID, Name: d.Name})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}
func (p *Plugin) DeviceDetails(ctx context.Context, id string) (api.DeviceDetails, error) {
	if err := ctx.Err(); err != nil {
		return api.DeviceDetails{}, err
	}
	if !validID(id) {
		return api.DeviceDetails{}, errors.New("topgreener device identifier is invalid")
	}
	if p.Client == nil {
		return api.DeviceDetails{}, ErrClientRequired
	}
	detail := api.DeviceDetails{Device: api.Device{ID: id}}
	if _, ok := p.Client.(discoverer); ok {
		devices, err := p.ListDevices(ctx)
		if err != nil {
			return api.DeviceDetails{}, err
		}
		found := false
		for _, device := range devices {
			if device.ID == id {
				detail.Device = device
				found = true
				break
			}
		}
		if !found {
			return api.DeviceDetails{}, errors.New("requested TOPGREENER device is not in the selected account")
		}
	} else {
		client, ok := p.Client.(functionInspector)
		if !ok {
			return api.DeviceDetails{}, fmt.Errorf("topgreener device details: %w", api.ErrNotImplemented)
		}
		functions, err := client.Functions(ctx, id)
		if err != nil {
			return api.DeviceDetails{}, err
		}
		detail.Functions = functions
	}
	status, err := p.Client.Status(ctx, id)
	if err != nil {
		return api.DeviceDetails{}, err
	}
	detail.Status = status
	return detail, nil
}
func (p *Plugin) ReadMeasurement(ctx context.Context, request api.ReadRequest) (api.Measurement, error) {
	if err := ctx.Err(); err != nil {
		return api.Measurement{}, err
	}
	if !validID(request.Source) || !validID(request.Measurement) {
		return api.Measurement{}, errors.New("topgreener device and measurement identifiers are required and must be valid")
	}
	if p.Client == nil {
		return api.Measurement{}, ErrClientRequired
	}
	status, err := p.Client.Status(ctx, request.Source)
	if err != nil {
		return api.Measurement{}, err
	}
	for _, field := range status {
		if field.Code == request.Measurement {
			return api.Measurement{DeviceID: request.Source, Measurement: request.Measurement, Value: field.Value}, nil
		}
	}
	return api.Measurement{}, errors.New("requested TOPGREENER measurement is not in reported status")
}
func (p *Plugin) Write(ctx context.Context, command api.Command) error {
	writer := Writer{Client: p.Client}
	return writer.Write(ctx, command)
}

var _ api.Plugin = (*Plugin)(nil)
