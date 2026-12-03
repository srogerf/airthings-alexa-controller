package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

type fakeAirthings struct {
	devices []airthings.Device
	err     error
}

func (f fakeAirthings) ListDevices(context.Context) ([]airthings.Device, error) {
	return f.devices, f.err
}

type fakeMobile struct {
	commands       []string
	devices        []topgreener.MobileDevice
	status         []topgreener.Status
	err, statusErr error
	statusCalls    int
}

func (f *fakeMobile) Discover(context.Context) ([]topgreener.MobileDevice, error) {
	return f.devices, f.err
}
func (f *fakeMobile) Status(context.Context, string) ([]topgreener.Status, error) {
	f.statusCalls++
	return f.status, f.statusErr
}

type fakeCloud struct {
	commands                []string
	functionsErr, statusErr error
	statusCalls             int
}

func (f *fakeCloud) Functions(context.Context, string) ([]topgreener.Function, error) {
	return []topgreener.Function{{Code: "switch_1", Type: "Boolean"}}, f.functionsErr
}
func (f *fakeCloud) Status(context.Context, string) ([]topgreener.Status, error) {
	f.statusCalls++
	return []topgreener.Status{{Code: "switch_1", Value: json.RawMessage(`false`)}}, f.statusErr
}

func TestAirthingsInspection(t *testing.T) {
	ctx := context.Background()
	client := fakeAirthings{devices: []airthings.Device{{SerialNumber: "synthetic-b", Name: "Synthetic room", Sensors: []string{"radonShortTermAvg"}}, {SerialNumber: "synthetic-a"}}}
	inspector := &airthings.Plugin{Client: client}
	devices, err := inspector.ListDevices(ctx)
	if err != nil || len(devices) != 2 || devices[0].ID != "synthetic-a" || devices[1].Name != "Synthetic room" {
		t.Fatalf("Airthings listing must return sorted IDs, names, and advertised sensor types: %v", err)
	}
	result, err := inspector.DeviceDetails(ctx, "synthetic-b")
	if err != nil {
		t.Fatal(err)
	}
	detail := result.Device
	if len(detail.Sensors) != 1 {
		t.Error("Airthings details must preserve advertised sensor metadata")
	}
	if _, err := inspector.DeviceDetails(ctx, "missing"); err == nil {
		t.Error("an unlisted Airthings device must not produce fabricated details")
	}
	sentinel := errors.New("synthetic-provider-failure")
	inspector.Client = fakeAirthings{err: sentinel}
	if _, err := inspector.DeviceDetails(ctx, "synthetic-b"); !errors.Is(err, sentinel) {
		t.Error("device discovery errors must be preserved")
	}
}

func TestMobileInspectionExcludesHomeMetadata(t *testing.T) {
	ctx := context.Background()
	client := &fakeMobile{devices: []topgreener.MobileDevice{{ID: "synthetic-b", Name: "Synthetic plug", GroupID: "synthetic-private-home"}, {ID: "synthetic-a"}}, status: []topgreener.Status{{Code: "1", Value: json.RawMessage(`true`)}}}
	inspector := &topgreener.Plugin{Client: client}
	devices, err := inspector.ListDevices(ctx)
	if err != nil || len(devices) != 2 || devices[0].ID != "synthetic-a" || devices[1].Name != "Synthetic plug" {
		t.Fatalf("mobile listing must preserve names and stable sorted device IDs: %v", err)
	}
	result, err := inspector.DeviceDetails(ctx, "synthetic-b")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"code":"1","value":true`) || strings.Contains(string(raw), "synthetic-private-home") {
		t.Error("device details must expose selected reported status while excluding home/account metadata")
	}
	calls := client.statusCalls
	if _, err := inspector.DeviceDetails(ctx, "missing"); err == nil || client.statusCalls != calls {
		t.Error("unlisted devices must fail before any status lookup")
	}
	sentinel := errors.New("synthetic-status-failure")
	client.statusErr = sentinel
	if _, err := inspector.DeviceDetails(ctx, "synthetic-b"); !errors.Is(err, sentinel) {
		t.Error("mobile status errors must prevent a partial details result")
	}
	client.err = sentinel
	if _, err := inspector.DeviceDetails(ctx, "synthetic-b"); !errors.Is(err, sentinel) {
		t.Error("mobile discovery errors must reach the caller")
	}
}

func TestCloudInspection(t *testing.T) {
	client := &fakeCloud{}
	inspector := &topgreener.Plugin{Client: client}
	result, err := inspector.DeviceDetails(context.Background(), "synthetic-plug")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"functions"`) || !strings.Contains(string(raw), `"status"`) {
		t.Error("Cloud details must expose functions and reported status")
	}
	if _, err := inspector.ListDevices(context.Background()); !errors.Is(err, api.ErrNotImplemented) {
		t.Error("unsupported Cloud enumeration must fail explicitly")
	}
	sentinel := errors.New("synthetic-provider-failure")
	client.functionsErr = sentinel
	client.statusCalls = 0
	if _, err := inspector.DeviceDetails(context.Background(), "synthetic-plug"); !errors.Is(err, sentinel) || client.statusCalls != 0 {
		t.Error("failed function inspection must stop before status lookup")
	}
	client.functionsErr = nil
	client.statusErr = sentinel
	if _, err := inspector.DeviceDetails(context.Background(), "synthetic-plug"); !errors.Is(err, sentinel) {
		t.Error("failed Cloud status lookup must prevent partial success")
	}
}

func (f fakeAirthings) FetchReading(context.Context, string, string) (api.Reading, error) {
	return api.Reading{Source: "synthetic-device", Measurement: "radon", Value: 0, Unit: "pCi/L"}, f.err
}
func (f *fakeMobile) Execute(_ context.Context, id, action string) error {
	f.commands = append(f.commands, id+":"+action)
	return f.err
}
func (f *fakeCloud) Execute(_ context.Context, id, action string) error {
	f.commands = append(f.commands, id+":"+action)
	return f.functionsErr
}

type readingAirthings struct {
	fakeAirthings
	request api.ReadRequest
	result  api.Reading
}

func (f *readingAirthings) FetchReading(_ context.Context, id, measurement string) (api.Reading, error) {
	f.request = api.ReadRequest{Source: id, Measurement: measurement}
	return f.result, f.err
}
func TestAirthingsMeasurementRead(t *testing.T) {
	timestamp := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	client := &readingAirthings{result: api.Reading{Source: "synthetic-device", Measurement: "radon", Value: 0, Unit: "pCi/L", MeasuredAt: timestamp}}
	inspector := &airthings.Plugin{Client: client}
	result, err := inspector.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "radon"})
	if err != nil {
		t.Fatal(err)
	}
	reading := result
	if reading.Value != float64(0) || reading.Unit != "pCi/L" || reading.MeasuredAt == nil || !reading.MeasuredAt.Equal(timestamp) || client.request.Measurement != "radon" {
		t.Error("read must preserve a genuine zero reading, units, source and measurement time through the existing Reader contract")
	}
	client.err = airthings.ErrMeasurementUnavailable
	if _, err := inspector.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "radon"}); !errors.Is(err, airthings.ErrMeasurementUnavailable) {
		t.Error("absent Airthings samples must remain errors rather than fabricated zero readings")
	}
	if err := inspector.Write(context.Background(), api.Command{Destination: "synthetic-device", Action: "turn_on"}); !errors.Is(err, api.ErrNotImplemented) {
		t.Error("Airthings must reject device-control operations")
	}
}
func TestReportedStatusMeasurements(t *testing.T) {
	client := &fakeMobile{status: []topgreener.Status{{Code: "1", Value: json.RawMessage(`false`)}}}
	inspector := &topgreener.Plugin{Client: client}
	result, err := inspector.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "1"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"value":false`) || strings.Contains(string(raw), "measured_at") || strings.Contains(string(raw), "unit") {
		t.Error("TOPGREENER reads must preserve Boolean values without inventing measurement timestamps or units")
	}
	if _, err := inspector.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "missing"}); err == nil {
		t.Error("absent measurement codes must fail explicitly")
	}
	sentinel := errors.New("synthetic-status-failure")
	client.statusErr = sentinel
	if _, err := inspector.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "1"}); !errors.Is(err, sentinel) {
		t.Error("status read failures must be preserved")
	}
	cloud := &topgreener.Plugin{Client: &fakeCloud{}}
	if _, err := cloud.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-device", Measurement: "switch_1"}); err != nil {
		t.Fatalf("Cloud reads must select an existing status code: %v", err)
	}
}
func TestControlUsesExistingWriterOnce(t *testing.T) {
	ctx := context.Background()
	mobile := &fakeMobile{}
	cloud := &fakeCloud{}
	for _, action := range []string{"turn_on", "turn_off"} {
		if err := (&topgreener.Plugin{Client: mobile}).Write(ctx, api.Command{Destination: "synthetic-device", Action: action}); err != nil {
			t.Fatal(err)
		}
		if err := (&topgreener.Plugin{Client: cloud}).Write(ctx, api.Command{Destination: "synthetic-device", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	for _, commands := range [][]string{mobile.commands, cloud.commands} {
		if len(commands) != 2 || commands[0] != "synthetic-device:turn_on" || commands[1] != "synthetic-device:turn_off" {
			t.Errorf("on/off must pass each absolute command to the existing writer exactly once; got %v", commands)
		}
	}
	sentinel := errors.New("synthetic-command-rejection")
	mobile.err = sentinel
	cloud.functionsErr = sentinel
	if err := (&topgreener.Plugin{Client: mobile}).Write(ctx, api.Command{Destination: "synthetic-device", Action: "turn_on"}); !errors.Is(err, sentinel) || len(mobile.commands) != 3 {
		t.Error("mobile command rejection must be preserved without retry")
	}
	if err := (&topgreener.Plugin{Client: cloud}).Write(ctx, api.Command{Destination: "synthetic-device", Action: "turn_on"}); !errors.Is(err, sentinel) || len(cloud.commands) != 3 {
		t.Error("Cloud command rejection must be preserved without retry")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := (&topgreener.Plugin{Client: mobile}).Write(cancelCtx, api.Command{Destination: "synthetic-device", Action: "turn_on"}); !errors.Is(err, context.Canceled) || len(mobile.commands) != 3 {
		t.Error("canceled commands must be stopped by the writer before provider execution")
	}
}
