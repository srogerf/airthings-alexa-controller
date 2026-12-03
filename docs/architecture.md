# Architecture

The application uses Go interfaces to connect replaceable reader and writer
plugins. The controller performs one simple interaction:

```text
configured read request
         |
         v
    reader plugin --> reading --> condition
                                      |
                                   matches?
                                      |
                                      v
                               writer plugin
                                      |
                               configured destination
```

## Package responsibilities

| Directory | Responsibility |
| --- | --- |
| `src/plugin-tools/` | CLI file/instance selection and provider-independent API calls. |
| `src/plugins/` | Compiled-in plugin loader and provider implementations. |
| `bin/` | Repository-relative CLI launchers; build output goes in ignored `tmp/`. |
| `api/` | Shared Plugin API plus narrow controller reader, condition, and writer contracts. |
| `src/controller/` | Coordinate one read/evaluate/write cycle without provider-specific logic. |
| `src/plugins/airthings/` | Airthings reader implementation and its isolated contract tests. |
| `src/plugins/topgreener/` | Cloud/mobile TOPGREENER writer, inspection, and protocol tests. |
| `src/plugins/stub/` | Configurable in-memory implementations for development and testing. |
| `config/` | Public example configuration containing placeholders only. |
| `docs/` | Architecture, setup, and tool documentation. |

Both the controller and plugins depend on `api`. The API package does not depend
on either. The controller's cycle logic does not import concrete plugins. A future
application entry point will read configuration and pass it to controller setup,
which will select and assemble compiled-in plugins through a registration boundary.
No dynamic library loader or network API is needed for these Go contracts.

## Configuration ownership

Local configuration lives in `.private/config.json`. The entire `.private/`
directory is ignored by Git. `config/config.example.json` is the public template
and must contain only placeholders and synthetic examples.

The application owns file loading and validation and passes parsed configuration
to the controller. Controller setup selects registered plugin implementations
and passes each its typed settings. Plugins do not read configuration files or
environment variables themselves. Configuration contents, particularly secrets,
must not be logged.

The `config` package parses and validates declarations, instance selection, and
runtime policies. `config.File.PluginInstances` exposes validated declarations;
`application.LoadPlugins` constructs the runtime's named clients through the
provider loader. Configuration does not import provider packages. Plugin CLI
commands continue loading only their explicitly selected instance. Go callers
of the former `config.File.LoadPlugins()` helper now use
`application.LoadPlugins(cfg)`; JSON and CLI formats are unchanged.

The proposed format separates named plugin instances from interactions. Each
interaction references reader and writer instances and supplies a source,
measurement, condition, destination, action, and interval. This allows the same
configured plugin instance to serve multiple interactions. Airthings settings
are represented by `airthings.Config`; TOPGREENER settings use
`topgreener.Config`. Its optional `mobile` section
uses `topgreener.MobileConfig` and requires the explicit `NewMobileClient`
constructor. The default example contains mobile settings only; the verified
local writer has an explicit destination and numeric switch DP, with its
interaction disabled. `NewClient` keeps its Cloud-only return type and behavior.
Cloud configuration must omit `mobile` and provide project credentials instead.

The CLI loads and selects configuration, then calls `src/plugins.Load` to
construct an `api.Plugin`. The compiled-in loader selects the provider and
authentication mode without network requests. The controller accepts typed interactions with nested `any`/`all` comparisons.
The application runner now loads and schedules those rules; see
[conditions](conditions.md) and [release setup](release.md). The example
interactions are disabled and their numeric thresholds are placeholders. The template
does not establish compatibility with a particular device or cloud account.

## Contracts

`Reader.Read(ctx, request)` selects a source and measurement. A successful reading
contains the source, measurement name, numeric value, units, and measurement
timestamp. The timestamp describes when the measurement was taken, not when it
was fetched. These fields allow future conditions to check freshness and units.

`Condition.Evaluate(ctx, reading)` returns a boolean or an error. Rule definitions
and thresholds will be configuration. A condition error must not trigger a write.

`Writer.Write(ctx, command)` selects a destination and action. A nil error means
the writer reports success; it does not independently prove the physical device
changed state. Device-state verification requires a future integration contract.

`Controller.RunOnce(ctx, request, command)` must call the reader, pass its result
to the condition, and call the writer only when the condition matches. It must
forward the caller context and preserve error causes for `errors.Is`. A failure
stops the current cycle. Every matching cycle writes; transition-only behavior,
RunOnce itself owns no retry policy, polling or persistent state; the release
application owns scheduled cadence.

## Provider boundaries

The Airthings reader accepts a `Client` with a `FetchReading` method. The TOPGREENER
writer accepts a `Client` with an `Execute` method. These are internal boundaries
for supplying fake clients in tests and eventually real API clients. They are
not descriptions of vendor HTTP endpoints or official SDK methods.

Provider clients own authentication, protocol handling, and response
conversion. Device IDs, destinations, and credentials must not be embedded in
controller code. Credentials belong outside version control.

The TOPGREENER writer uses Tuya Cloud OpenAPI for compatible plugs linked to a
cloud project. Its client signs requests with HMAC-SHA256, obtains access tokens,
inspects device functions and status, and sends configured Boolean on/off
commands. Writes require a supported Boolean switch code and an explicitly
accepted response. There is no automatic retry or physical-state confirmation.
See [the plugin documentation](../src/plugins/topgreener/README.md) for configuration,
API references, limitations, and read-only live verification.

The Alexa placeholder has been replaced by TOPGREENER. The shared `api.Writer`
contract is unchanged. Repository/module names retain their original identity.
Provider clients make network calls when used with real credentials; default
tests use only local HTTPS servers and synthetic fixtures.

The OEM `MobileClient` also implements the same internal `Client.Execute`
boundary. It authenticates the existing US app account, caches the session,
discovers owned devices and home groups, and reads numeric data-point status.
The caller supplies a stable app identity in private settings. On/off commands
require an explicitly configured numeric DP with a Boolean reported value;
DP ownership and status are checked before publishing. No client writes or
retries commands during discovery or inspection. Live authentication, discovery, and status
inspection passed. Explicit one-shot on/off commands were accepted and reported
status confirmed each state; the operator also confirmed the on command worked.
An immediate read after command acceptance can still show the previous state:
bounded follow-up status reads resolved this without resending the command.
Those one-shot checks did not schedule the controller or independently confirm
physical state; the release runner now provides scheduling.

## Incremental implementation and tests

The Airthings reader now forwards requests to its injected client, preserves its
readings and errors, and stops before client invocation if the context is already
canceled. Without a client it returns `airthings.ErrClientRequired`.
`airthings.HTTPClient` implements consumer authentication, account selection,
device discovery, and latest radon retrieval. See the
[plugin documentation](../src/plugins/airthings/README.md) for settings and endpoints.

The original controller cycle and compound interaction evaluator are implemented.
The in-memory stub methods now satisfy their existing recording/result/error
contracts, allowing the entire suite to pass for release validation.

- Stub tests define configured results, recorded calls, and error propagation.
- Controller tests use independent function adapters to verify ordering,
  matching/nonmatching branches, argument forwarding, and failure handling.
- Airthings tests supply an in-memory client and verify measurement preservation,
  request forwarding, provider errors, and cancellation.
- TOPGREENER tests preserve the former writer contract cases and add Tuya
  protocol coverage, supported-command checks, authentication, and errors.

The Airthings HTTP tests cover the published consumer protocol using local HTTPS
servers, including token exchange, renewal, invalidation, account selection,
discovery, sample decoding, pagination, malformed responses, HTTP errors,
cancellation, timeouts, and TLS/redirect handling. TOPGREENER tests additionally
verify request signatures against independent synthetic vectors and command
acceptance. Both implementations preserve the provider-independent interfaces.

`TestLiveDevicesAndRadon` requires the `integration` build tag. The test owns
loading `.private/config.json` and passes typed settings to the client. Discovery
and per-device iteration live in the test, not in the controller's simple loop.
It skips unsupported devices, treats absent samples as unavailable, and fails on
API errors. It reports counts only. The shared configuration loader now also assembles scheduled controller runs.

`TestLiveConfiguredReading` uses the same private settings and reads the source
and measurement from one interaction referencing `airthings_reader`. It performs
one read without enumerating devices, evaluating conditions, or invoking writers.
It also works for disabled interactions as an explicit read-only diagnostic.
Multiple matching interactions require the `-airthings-interaction` selector.
Its output includes the requested reading, units, and timestamp.

`src/plugins/topgreener/TestLiveConfiguredDevice` is a read-only diagnostic using the
configured writer and interaction destination. It inspects functions and status,
including candidate Boolean switch codes, and never sends a command. It also
requires the `integration` build tag. Live switching is not exercised.

Run `go test ./...` for the complete suite, which now passes including the
original controller and in-memory stub contracts. Run `go vet ./...` for static
checks. Default tests use synthetic data; the opt-in live test requires private
credentials and external network access.


## Loaded-plugin API

The root `api.Plugin` interface is the single contract used by tools:

```go
type Plugin interface {
    ListDevices(context.Context) ([]Device, error)
    DeviceDetails(context.Context, string) (DeviceDetails, error)
    ReadMeasurement(context.Context, ReadRequest) (Measurement, error)
    Write(context.Context, Command) error
}
```

`Device`, `DeviceDetails`, `Property`, `Function`, and `Measurement` are shared
provider-independent types. Only explicitly selected metadata appears in these
results; local keys, tokens, account secrets, and raw vendor responses are excluded.
`Measurement.Value` preserves scalar provider types such as Boolean and number.
Units and sample timestamps are omitted when not supplied by the provider.

The original numeric `Reading` and narrow `Reader.Read`, `Writer.Write`, and
`Condition.Evaluate` contracts remain unchanged for controller compatibility.
Airthings' common API adapter reuses its existing reader; TOPGREENER's adapter
reuses its existing writer. Provider-specific inventory/status conversion lives
inside each provider package, not in tools.

`src/plugins.Load(implementation, settings)` parses typed settings and constructs
one compiled-in plugin without authenticating. The caller owns file loading and
instance selection. Plugins do not import the CLI or load application files.
No dynamic libraries, external registry, or new dependencies are introduced.

Unsupported operations return errors matching `api.ErrNotImplemented` through
`errors.Is`. For example, an Airthings plugin can be loaded and receive a Write
call that returns this error without contacting a provider. Cloud TOPGREENER
reports the same sentinel for unsupported discovery. TOPGREENER does support
measurement reads of its reported status. Errors preserve provider causes and
context cancellation without leaking credentials.

## Plugin command boundary

`src/plugin-tools/` supplies list, details, read, turn-on, and turn-off commands
through `bin/plugins`. It selects matching instances across both the readers
and writers configuration collections, loads through `src/plugins.Load`, and
calls only `api.Plugin` methods. Instance names must be unique across those
collections. Unsupported operations are decided by the loaded plugin, not
hardcoded reader/writer rules in the CLI.

The CLI can perform a manual command for an explicitly selected device even
when an interaction is disabled. It does not run the controller, alter rule
configuration, or retry switching commands. See [tool usage](plugin-tools.md).

Go import paths for the moved packages now use `.../src/controller` and
`.../src/plugins/...`; callers must update those imports. The root `api` import
path, existing controller contracts, and configuration format are preserved.
Rollback requires moving those packages back and restoring imports; no stored
data or credential migration is involved.

## Earlier common API refactor validation (2026-12-02)

This checkpoint preceded release packaging; remaining stub work was completed
for the release, and the full suite now passes. See [release validation](release.md).

- `go test -race -timeout 60s ./src/plugins ./src/plugins/airthings ./src/plugins/topgreener ./src/plugin-tools`:
  PASS. Existing inspection/read/write tests moved with their owning behavior;
  additional tests cover loader construction, unsupported-operation sentinels,
  role-independent selection, ambiguous instances, cancellation and missing clients.
- `go vet ./...`, integration-tag compilation with `-run '^$'`, launcher checks,
  local documentation links, moved imports, and private configuration construction:
  PASS. Both configured instances construct through `api.Plugin` without provider calls.
- Gitleaks v8.30.1 and direct public-file comparison against private values:
  zero findings. Gosec v2.21.4 has zero package-loading errors and only the existing
  G101 false positive on the public Airthings token URL constant, now located in
  `src/plugins/airthings/client.go:20`. No new API/loader findings.
- Govulncheck v1.1.4: 45 distinct called advisories in local Go 1.22.2's standard
  library; no application dependencies added or upgraded.
- Full `go test -timeout 60s ./...`: real providers, loader/contracts, and CLI PASS;
  the existing `TestControllerCycle` and stub `TestReaderContract`,
  `TestConditionContract`, and `TestWriterContract` remain failing at their new
  locations. None was weakened, skipped, or changed to expect placeholder errors.

No live login, switching request, or runtime configuration change was made for
this refactor. The controller remains unfinished and its interaction disabled.


## Release runtime

`src/main.go` dispatches controller commands and the reusable CLI
in `src/tools/`. `src/config/` owns bounded file loading, global instance names,
typed rule JSON and runtime policy. `src/application/` constructs each plugin
once and schedules serialized due batches through the existing controller.
Explicit age bounds reject stale/future/timestamp-free readings before automation.

The build packages one static Go binary, public examples, docs, checksums and
scripts. Installation preserves the private config outside versioned releases;
systemd setup is explicit and runs as a selected non-root account. No build or
install starts/enables automation. See [release setup](release.md).


## Offline command description and persistent operating state

The optional `api.CommandInspector.DescribeCommand` validates a command without
I/O and returns the provider's exact expected status property. Application startup
uses it for enabled rules; providers retain live ownership/capability checks at
execution. TOPGREENER uses the same owner for mobile/Cloud command validation and
confirmation mapping. Airthings reports unsupported writes before activation.
The existing `api.Plugin` remains compatible with earlier implementations.

`src/application/confirmation.go` owns command lifecycle state and decisions:
pending commands, write suppression, confirmation, and fixed deadlines. It has
no telemetry or provider-I/O dependency; offline command description stays with
the provider. `cycle.go` orchestrates provider calls, bounds optional inspection,
and applies lifecycle decisions. It supplies observations and command outcomes
to passive telemetry recorders. `health.go` consumes lifecycle deadline outcomes
for per-rule health, and persistence restores/saves the lifecycle directly.
Identical pending commands are observed without resending. `state.go` persists
health/confirmation state for explicit `--state-file` operation using a lifetime
lock and atomic replacement. Version 1 uses `health` records (rule, monitor flag,
checked_at and outage fields) and `pending` records (plugin, destination, expected
property, acceptance/deadline and warning flag). State is private operational data.
Cron and manual daemon modes reuse the unified binary and release configuration;
Python/shell installers own process/scheduling setup, not controller decisions.


## Active instance ownership and operator recovery

The application owns cross-mode exclusion. `Load` resolves the canonical config
path and derives a stable lock under its sibling `.controller-locks` directory;
all active `Run`/`Once` variants and pending mutations acquire it before provider
I/O. Changing state-file arguments or using a config symlink cannot bypass it.
`New` supports injected in-memory runtimes without a file identity and guards
concurrent active calls on that object with a mutex. Executable startup uses
`Load`. Read-only operations remain available during active control.

Saved pending inspection reads atomic snapshots. Retry/cancel require exclusive
configuration and state locks. Explicit retry validates the saved switch against
the current provider, reads state, and sends at most one absolute write. Retry
retains original deadline/outage metadata; cancellation removes suppression only.
Only a later successful control cycle resets the failure window. The state schema
remains version one. Systemd now persists runtime state and permits writes only
to its private state/lock directories within the existing sandbox.

The CLI owns private rotating log output through `src/logging`. Application
telemetry receives a normal slog logger and has no dependency on file rotation.
Daemon readiness handles a rotated log inode during startup. Logs retain complete
records, including a possible one-record excess over the size threshold.
