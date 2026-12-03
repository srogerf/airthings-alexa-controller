package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

type fakeInspector struct {
	devices []device
	value   any
	err     error
	calls   []string
}

type inspector = api.Plugin
type device = api.Device

func (f *fakeInspector) ListDevices(ctx context.Context) ([]api.Device, error) {
	f.calls = append(f.calls, "list")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return f.devices, f.err
}
func (f *fakeInspector) DeviceDetails(ctx context.Context, id string) (api.DeviceDetails, error) {
	f.calls = append(f.calls, "details:"+id)
	if ctx.Err() != nil {
		return api.DeviceDetails{}, ctx.Err()
	}
	d, _ := f.value.(api.Device)
	return api.DeviceDetails{Device: d}, f.err
}
func (f *fakeInspector) ReadMeasurement(ctx context.Context, r api.ReadRequest) (api.Measurement, error) {
	f.calls = append(f.calls, "read:"+r.Source+":"+r.Measurement)
	return api.Measurement{Value: f.value}, f.err
}
func (f *fakeInspector) Write(ctx context.Context, c api.Command) error {
	f.calls = append(f.calls, "write:"+c.Destination+":"+c.Action)
	return f.err
}

func TestCLICommands(t *testing.T) {
	for _, command := range []string{"list-devices", "device-details"} {
		t.Run(command, func(t *testing.T) {
			fake := &fakeInspector{devices: []device{{ID: "synthetic-device", Name: "Synthetic plug"}}, value: device{ID: "synthetic-device"}}
			args := []string{command, "--plugin", "topgreener", "--instance", "synthetic-writer", "--config", "synthetic.json", "--timeout", "3s"}
			if command == "device-details" {
				args = append(args, "--device", "synthetic-device")
			}
			var out bytes.Buffer
			build := func(opts options) (inspector, error) {
				if opts.plugin != "topgreener" || opts.instance != "synthetic-writer" || opts.config != "synthetic.json" || opts.timeout != 3*time.Second {
					t.Error("CLI must pass the selected plugin, instance, config path, and timeout to construction")
				}
				return fake, nil
			}
			if err := run(context.Background(), args, &out, build); err != nil {
				t.Fatal(err)
			}
			var result map[string]json.RawMessage
			if json.Unmarshal(out.Bytes(), &result) != nil || string(result["plugin"]) != `"topgreener"` {
				t.Fatal("successful inspection must produce a valid JSON envelope identifying the plugin")
			}
			key := "devices"
			if command == "device-details" {
				key = "device"
			}
			if len(result[key]) == 0 || len(fake.calls) != 1 {
				t.Fatal("CLI must invoke exactly the requested read-only operation and include its result")
			}
		})
	}
}

func TestCLIRejectsInvalidInputBeforeConstruction(t *testing.T) {
	for _, args := range [][]string{
		{"switch", "--plugin", "topgreener"},
		{"list-devices"},
		{"device-details", "--plugin", "topgreener"},
		{"list-devices", "--plugin", "topgreener", "--device", "synthetic-device"},
		{"list-devices", "--plugin", "airthings", "--timeout", "0s"},
		{"list-devices", "--plugin", "airthings", "--timeout", "bad"},
		{"list-devices", "--plugin", "airthings", "--config", ""},
		{"list-devices", "--plugin", "airthings", "extra"},
		{"list-devices", "--password", "synthetic-sensitive-value"},
	} {
		var out bytes.Buffer
		err := run(context.Background(), args, &out, func(options) (inspector, error) {
			t.Error("invalid CLI input must not load credentials or construct a provider")
			return nil, nil
		})
		if err == nil || out.Len() != 0 {
			t.Errorf("invalid input must fail without a partial success result: %v", args)
		}
		if err != nil && strings.Contains(err.Error(), "synthetic-sensitive-value") {
			t.Error("flag errors must not repeat potentially sensitive flag values")
		}
	}
}

func TestCLIHelpDoesNotLoadConfiguration(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}, {"list-devices", "--help"}} {
		var out bytes.Buffer
		if err := run(context.Background(), args, &out, func(options) (inspector, error) {
			t.Error("help must not access configuration or providers")
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "--plugin") || !strings.Contains(out.String(), "device-details") {
			t.Error("help must explain plugin selection and both inspection commands")
		}
	}
}

func TestCLIEmptyListAndProviderErrors(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeInspector{}
	factory := func(options) (inspector, error) { return fake, nil }
	args := []string{"list-devices", "--plugin", "airthings"}
	if err := run(context.Background(), args, &out, factory); err != nil || !strings.Contains(out.String(), `"devices": []`) {
		t.Fatalf("empty discovery must return an empty JSON array: %v", err)
	}
	for _, command := range []string{"list-devices", "device-details"} {
		out.Reset()
		fake.err = errors.New("synthetic-provider-failure")
		args := []string{command, "--plugin", "airthings"}
		if command == "device-details" {
			args = append(args, "--device", "synthetic-device")
		}
		if err := run(context.Background(), args, &out, factory); !errors.Is(err, fake.err) || out.Len() != 0 {
			t.Fatalf("provider errors must be preserved and prevent partial success output: %v", err)
		}
	}
}

type failingOutput struct{}

func (failingOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func TestCLIOutputAndConstructionErrors(t *testing.T) {
	args := []string{"list-devices", "--plugin", "airthings"}
	sentinel := errors.New("synthetic-construction-failure")
	if err := run(context.Background(), args, io.Discard, func(options) (inspector, error) { return nil, sentinel }); !errors.Is(err, sentinel) {
		t.Error("configuration/construction failures must reach the caller")
	}
	if err := run(context.Background(), args, failingOutput{}, func(options) (inspector, error) { return &fakeInspector{}, nil }); err == nil {
		t.Error("failed output must fail the command rather than report success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, args, io.Discard, func(options) (inspector, error) { return &fakeInspector{}, nil }); !errors.Is(err, context.Canceled) {
		t.Error("cancellation must remain identifiable through CLI operations")
	}
}

func TestCLIReadAndControlCommands(t *testing.T) {
	for _, tc := range []struct{ command, plugin, measurement, wantCall, key string }{
		{"read", "airthings", "radon", "read:synthetic-device:radon", "reading"},
		{"read", "topgreener", "1", "read:synthetic-device:1", "reading"},
		{"turn-on", "topgreener", "", "write:synthetic-device:turn_on", "accepted"},
		{"turn-off", "topgreener", "", "write:synthetic-device:turn_off", "accepted"},
	} {
		t.Run(tc.command+tc.plugin, func(t *testing.T) {
			args := []string{tc.command, "--plugin", tc.plugin, "--device", "synthetic-device"}
			if tc.measurement != "" {
				args = append(args, "--measurement", tc.measurement)
			}
			fake := &fakeInspector{value: map[string]any{"value": false}}
			var out bytes.Buffer
			factory := func(options) (inspector, error) { return fake, nil }
			if err := run(context.Background(), args, &out, factory); err != nil {
				t.Fatal(err)
			}
			if len(fake.calls) != 1 || fake.calls[0] != tc.wantCall {
				t.Fatalf("CLI must invoke the selected read or absolute command exactly once; calls=%v", fake.calls)
			}
			var result map[string]json.RawMessage
			if json.Unmarshal(out.Bytes(), &result) != nil || len(result[tc.key]) == 0 {
				t.Error("read/control output must be valid JSON containing the operation result")
			}
			out.Reset()
			fake.calls = nil
			sentinel := errors.New("synthetic-provider-rejection")
			fake.err = sentinel
			if err := run(context.Background(), args, &out, factory); !errors.Is(err, sentinel) || out.Len() != 0 || len(fake.calls) != 1 {
				t.Error("failed reads or commands must preserve the error, produce no success output, and never retry")
			}
		})
	}
}
func TestCLIInvalidReadAndWriteFlags(t *testing.T) {
	for _, args := range [][]string{

		{"turn-off", "--plugin", "topgreener"},
		{"read", "--plugin", "airthings", "--device", "synthetic-device"},
		{"read", "--plugin", "airthings", "--measurement", "radon"},
		{"turn-on", "--plugin", "topgreener", "--device", "synthetic-device", "--measurement", "1"},
	} {
		if err := run(context.Background(), args, io.Discard, func(options) (inspector, error) {
			t.Error("invalid read/write flags must fail before loading credentials")
			return nil, nil
		}); err == nil {
			t.Error("invalid read/write arguments must fail")
		}
	}
	fake := &fakeInspector{}
	if _, err := execute(context.Background(), options{command: "unknown"}, fake); err == nil || len(fake.calls) != 0 {
		t.Error("an unknown dispatch command must never fall through to device control")
	}
}

func TestCLIPositionalMeasurement(t *testing.T) {
	fake := &fakeInspector{value: map[string]any{"value": 12.5}}
	factory := func(options) (inspector, error) { return fake, nil }
	if err := run(context.Background(), []string{"read", "radon", "--plugin", "airthings", "--device", "synthetic-device"}, io.Discard, factory); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || fake.calls[0] != "read:synthetic-device:radon" {
		t.Error("read MEASUREMENT must forward the positional measurement to the selected plugin")
	}
	if err := run(context.Background(), []string{"read", "radon", "--plugin", "airthings", "--device", "synthetic-device", "--measurement", "radon"}, io.Discard, factory); err == nil {
		t.Error("supplying both positional and flagged measurements must fail as ambiguous input")
	}
}

func TestUnsupportedWriteComesFromLoadedPlugin(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeInspector{err: api.ErrNotImplemented}
	err := run(context.Background(), []string{"turn-on", "--plugin", "airthings", "--device", "synthetic-device"}, &out, func(options) (inspector, error) { return fake, nil })
	if !errors.Is(err, api.ErrNotImplemented) || out.Len() != 0 || len(fake.calls) != 1 || fake.calls[0] != "write:synthetic-device:turn_on" {
		t.Error("the CLI must delegate through the common Write API and preserve unsupported-operation errors")
	}
}
