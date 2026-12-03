// main.go parses plugin CLI commands and formats their results through the common API.

// Package tools implements plugin commands through the common API.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strings"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

type options struct {
	command, plugin, instance, device, config, measurement string
	timeout                                                time.Duration
}

type pluginFactory func(options) (api.Plugin, error)

const usage = `Usage:
  plugins list-devices --plugin airthings|topgreener [options]
  plugins device-details --plugin airthings|topgreener --device ID [options]
  plugins read MEASUREMENT --plugin airthings|topgreener --device ID [options]
  plugins turn-on --plugin topgreener --device ID [options]
  plugins turn-off --plugin topgreener --device ID [options]

Options:
  --measurement NAME  Alternative to the positional read measurement
  --config PATH     Configuration file (default .private/config.json)
  --instance NAME   Named reader/writer instance (required if ambiguous)
  --timeout DURATION  Provider operation timeout (default 1m)

Output is JSON. Device names, IDs and readings are private account data.
On/off sends one command, without retries; acceptance does not confirm state.
Airthings: any reported sensor name (radon is an alias). TOPGREENER: status DP/code.
Unsupported plugin operations return not implemented.
TOPGREENER mobile authentication may produce a login alert.
`

func parseOptions(args []string) (options, error) {
	var opts options
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return opts, flag.ErrHelp
	}
	opts.command = args[0]
	if opts.command != "list-devices" && opts.command != "device-details" && opts.command != "read" && opts.command != "turn-on" && opts.command != "turn-off" {
		return opts, errors.New("unknown command; use --help")
	}
	positionalMeasurement := ""
	if opts.command == "read" && len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		positionalMeasurement = args[1]
		args = append([]string{args[0]}, args[2:]...)
	}
	flags := flag.NewFlagSet("plugins", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opts.plugin, "plugin", "", "plugin implementation")
	flags.StringVar(&opts.instance, "instance", "", "configured plugin instance")
	flags.StringVar(&opts.device, "device", "", "device identifier")
	flags.StringVar(&opts.measurement, "measurement", positionalMeasurement, "measurement name or TOPGREENER status code")
	flags.StringVar(&opts.config, "config", ".private/config.json", "private configuration path")
	flags.DurationVar(&opts.timeout, "timeout", time.Minute, "operation timeout")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, flag.ErrHelp
		}
		return opts, errors.New("invalid flags; use --help")
	}
	if positionalMeasurement != "" {
		duplicate := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "measurement" {
				duplicate = true
			}
		})
		if duplicate {
			return opts, errors.New("specify the read measurement positionally or with --measurement, not both")
		}
	}
	if flags.NArg() != 0 {
		return opts, errors.New("unexpected positional arguments; flags must follow the command")
	}
	if err := validateOptions(opts); err != nil {
		return opts, err
	}
	return opts, nil
}

func validateOptions(opts options) error {

	if opts.plugin == "" {
		return errors.New("--plugin is required")
	}
	if opts.config == "" || opts.timeout <= 0 {
		return errors.New("--config must be nonempty and --timeout must be positive")
	}
	if opts.command != "list-devices" && opts.device == "" {
		return errors.New("this command requires --device")
	}
	if opts.command == "list-devices" && opts.device != "" {
		return errors.New("--device is not valid for list-devices")
	}
	if opts.command == "read" && opts.measurement == "" {
		return errors.New("read requires --measurement")
	}
	if opts.command != "read" && opts.measurement != "" {
		return errors.New("--measurement is only valid for read")
	}
	return nil
}

func run(ctx context.Context, args []string, out io.Writer, build pluginFactory) error {
	opts, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, usage)
		return err
	}
	if err != nil {
		return err
	}
	client, err := build(opts)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	result, err := execute(ctx, opts, client)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if encoder.Encode(result) != nil {
		return errors.New("could not write inspection output")
	}
	return nil
}

func execute(ctx context.Context, opts options, client api.Plugin) (any, error) {
	switch opts.command {
	case "list-devices":
		devices, err := client.ListDevices(ctx)
		if err != nil {
			return nil, err
		}
		if devices == nil {
			devices = []api.Device{}
		}
		return struct {
			Plugin  string       `json:"plugin"`
			Devices []api.Device `json:"devices"`
		}{opts.plugin, devices}, nil
	case "device-details":
		details, err := client.DeviceDetails(ctx, opts.device)
		if err != nil {
			return nil, err
		}
		return struct {
			Plugin string            `json:"plugin"`
			Device api.DeviceDetails `json:"device"`
		}{opts.plugin, details}, nil
	case "read":
		reading, err := client.ReadMeasurement(ctx, api.ReadRequest{Source: opts.device, Measurement: opts.measurement})
		if err != nil {
			return nil, err
		}
		return struct {
			Plugin  string          `json:"plugin"`
			Reading api.Measurement `json:"reading"`
		}{opts.plugin, reading}, nil
	case "turn-on", "turn-off":
		action := "turn_on"
		if opts.command == "turn-off" {
			action = "turn_off"
		}
		if err := client.Write(ctx, api.Command{Destination: opts.device, Action: action}); err != nil {
			return nil, err
		}
		return struct {
			Plugin   string `json:"plugin"`
			DeviceID string `json:"device_id"`
			Action   string `json:"action"`
			Accepted bool   `json:"accepted"`
		}{opts.plugin, opts.device, action, true}, nil
	default:
		return nil, errors.New("unsupported command")
	}
}

// Run executes a plugin command without embedding a process lifecycle.
func Run(ctx context.Context, args []string, out io.Writer) error {
	return run(ctx, args, out, configuredPlugin)
}

// Usage describes the plugin commands included in the unified release binary.
const Usage = usage
