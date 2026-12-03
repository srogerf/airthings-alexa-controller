# airthings-alexa-controller

A server application in development to control a Tuya-compatible TOPGREENER
smart plug using readings from an Airthings detector.

## Status

For the latest local continuation point, see the [development handoff](docs/handoff.md).

The Airthings reader supports reported numeric sensors; the TOPGREENER writer
supports the verified mobile connection and alternate Tuya Cloud client. Plugin
tools and the compound-condition controller share `api.Plugin`. Live mobile
login/discovery and explicit on/off commands have been verified.

A release runner now loads configuration, enforces the chosen reading-age policy,
and schedules enabled interactions. The release includes a native binary,
installer, config template, checksums, and optional systemd installation scripts.
See the [installation and operation guide](docs/install.md) for manual foreground,
manual daemon, cron and systemd startup, or [release build details](docs/release.md). Nothing has been deployed
or started. Local interactions are enabled for the next explicit run.

## Design

The controller supports a single read/evaluate/write cycle and configured
interactions with nested OR/AND conditions across multiple sources. Matching
interactions write their configured command; nonmatching interactions do not
write. The caller will repeat the cycle at the configured interval. Matching cycles can write unless the same command is awaiting reported-state
confirmation; transition-only actions remain future work. The release runner schedules configured intervals.

- `Reader.Read` takes a source and measurement name and returns a reading with
  value, units, and measurement timestamp.
- `Condition.Evaluate` takes the reading and returns a match or an error.
- `Writer.Write` takes a destination and action and returns an error on failure.
- `Controller.RunOnce` connects the three narrow interfaces, stopping on errors.
- `Controller.EvaluateInteractions` previews grouped conditions through loaded
  plugins; `RunInteractions` evaluates enabled rules before sending commands.

See [multiple-source conditions](docs/conditions.md) for `any`/`all`, thresholds,
shared readings, unit validation, and backward-compatible flat conditions.

See [the architecture document](docs/architecture.md) for package boundaries,
plugin contracts, and the incremental implementation plan.

Implementations are interchangeable Go types. Device identifiers and rule values
will be configuration, not constants in the controller. Airthings reader and
TOPGREENER writer implementations are under `src/plugins/airthings/` and `src/plugins/topgreener/`.
See [Airthings setup and tests](src/plugins/airthings/README.md) for its configuration
and API behavior, and [TOPGREENER setup and tests](src/plugins/topgreener/README.md)
for mobile account settings, Tuya credentials, and control. The compiled-in
plugin loader exposes `api.Plugin`; the CLI and runner share configuration loading.

The `src/plugins/stub` package defines configurable in-memory implementations whose eventual
behavior is specified by its tests. Controller tests use independent function
adapters to isolate controller behavior from the in-memory stub implementations.
Provider contract tests use fake clients; Airthings HTTP tests use local HTTPS
servers to verify authentication and provider requests and responses.

## Plugin tools

Use `bin/plugins` for device listing, details, measurement reads, and explicit
on/off commands. The Go entry point lives in `src/plugin-tools/`, loads through `src/plugins/`,
and calls the shared `api.Plugin` interface for every operation. Unsupported
operations return `api.ErrNotImplemented`.

```sh
bin/plugins list-devices --plugin topgreener
bin/plugins read radon --plugin airthings --device DEVICE_ID
bin/plugins read pressure --plugin airthings --device DEVICE_ID
bin/plugins turn-on --plugin topgreener --device DEVICE_ID
bin/plugins turn-off --plugin topgreener --device DEVICE_ID
```

See [plugin tool usage](docs/plugin-tools.md) for configuration selection,
measurement codes, output, and testing. On/off sends real commands when invoked;
provider acceptance and reported-state confirmation are separate steps.

## Development

Use Go 1.22 or newer. There are no third-party dependencies.

```sh
go test ./...
go vet ./...
```

The full Go suite now passes, including the original in-memory stub contracts,
controller rules, runtime, loader and CLI. Default tests use synthetic fixtures;
no tests switch real plugs. See the release guide for compiler requirements and
packaging tests.

Default tests use synthetic data and require no credentials, external network,
or devices. Provider HTTP tests require permission to bind local HTTPS servers.
To list real devices and read available radon samples after configuring credentials:

```sh
go test -tags=integration -run '^TestLiveDevicesAndRadon$' -v -count=1 ./src/plugins/airthings
```

The live test requires `.private/config.json`, contacts Airthings, and uses its
API quota. The default test command does not include this test.

## Intended behavior

- Read measurements from the Airthings consumer API, subject to detector support
  and its connection to the Airthings cloud.
- Control a compatible TOPGREENER plug through its OEM mobile API or Tuya Cloud.
- Use configurable on/off thresholds with hysteresis and minimum switching
  intervals.
- Check measurement timestamps and handle stale data, connection failures, and
  restarts explicitly.
- Log readings and switching decisions without exposing credentials.
- Run on the existing home server without requiring an incoming public port.

## Decisions needed before implementation

- Airthings detector model and connectivity.
- Tuya project account linking and API access, only if switching from the
  verified mobile connection to the alternate Cloud client.
- Connected appliance and intended switching behavior.
- Thresholds, stale-reading policy, and appropriate behavior after failures.
- Deployment method. The implementation language is Go.

## Credentials

Local configuration belongs in `.private/config.json`; the entire `.private/`
directory is ignored by Git under "Credentials and local configuration".
Keep API secrets and device credentials there, outside version control.

For obtaining TOPGREENER account and app signing credentials, see
[TOPGREENER credential setup](docs/topgreener.md).

The public template is [config/config.example.json](config/config.example.json).
To start a local configuration:

```sh
mkdir -p .private
cp --update=none config/config.example.json .private/config.json
chmod 700 .private
chmod 600 .private/config.json
```

The template includes working Airthings client settings and proposed interaction
settings for the shared runtime configuration loader. The example
interactions are disabled, and their thresholds of zero are placeholders, not
operating recommendations. Airthings `settings` include
credential placeholders, optional account selection, timeout, and units.
The public TOPGREENER example uses only `settings.mobile`, matching the verified
connection through the existing TOPGREENER account. Keep one stable app identity,
and explicitly select the plug's device ID and verified numeric `switch_dp` in
private configuration. The example leaves `switch_dp` empty for read-only setup;
its sources and destinations are also placeholders. The local writer settings are configured
for the verified outlet, and the compound interactions are enabled for the next explicit run. See the
[TOPGREENER setup](src/plugins/topgreener/README.md#verified-setup-sequence) for app
signing requirements, login alerts, client selection, and the alternate Cloud
settings. The example interaction references `topgreener_writer`.

The application loads and validates the file, passes typed rules to the
controller, and supplies typed settings to each loaded plugin. Plugins do not
independently read configuration files or environment variables. Only examples
with placeholders belong in the public `config/` directory.


## Release

```sh
bin/build-release --version 0.1.0-rc.1 --go /path/to/go/bin/go
```

The release archive includes no populated private configuration. Its installer
preserves existing credentials/rules, and systemd installation is separate from
starting or enabling the service. Enabled rules require an explicit positive
`runtime.max_reading_age`; the local policy is `1h` and rules are enabled for
the next explicit run. `bin/run` starts active control; `bin/monitor` observes
all rules without switching devices. Both print initial readings/reported state
and subsequent state changes with reading values. See the release guide for logs.
See [release instructions](docs/release.md).
