# Plugin tools

`bin/plugins` uses the unified controller binary, with reusable command code in
`src/tools/`. It reads the shared
private configuration and selects an existing plugin client. Controller and provider packages now live in `src/controller/` and
`src/plugins/`; the common contracts remain in root `api/`.

The launcher works from any working directory, changes to the repository root,
and builds the unified executable under ignored `tmp/bin/`. Installed-release
launchers locate the packaged binary without building. Go’s build cache is under
`tmp/go-cache/`. It creates an ignored `tmp/go.mod` boundary so archived one-off
Go programs do not become part of root `go test ./...` or `go vet ./...` runs.
No dependencies are added to the application module.

## Commands

Run these from the repository root, replacing `DEVICE_ID` with the identifier
returned by device listing:

```sh
bin/plugins --help
bin/plugins list-devices --plugin topgreener
bin/plugins device-details --plugin topgreener --device DEVICE_ID
bin/plugins read 1 --plugin topgreener --device DEVICE_ID
bin/plugins turn-on --plugin topgreener --device DEVICE_ID
bin/plugins turn-off --plugin topgreener --device DEVICE_ID

bin/plugins list-devices --plugin airthings
bin/plugins device-details --plugin airthings --device DEVICE_ID
bin/plugins read radon --plugin airthings --device DEVICE_ID
bin/plugins read pressure --plugin airthings --device DEVICE_ID
```

`read --measurement radon` is equivalent to `read radon`; use one form at a time.
Put the subcommand first and the remaining flags after it. For example:

```sh
bin/plugins read --plugin airthings --device DEVICE_ID --measurement radon
bin/plugins list-devices --plugin topgreener --instance topgreener_writer
bin/plugins list-devices --plugin airthings --config .private/config.json --timeout 30s
```

The launcher resolves relative configuration paths from the repository root.
An absolute `--config` path works from any directory. Running the compiled binary
or `go run ./src/plugin-tools` directly resolves relative paths from its current
working directory instead.

| Flag | Meaning |
| --- | --- |
| `--plugin` | Required implementation name; the loader currently supports `airthings` and `topgreener`. |
| `--instance` | Configured instance name across readers/writers. Optional for a sole match; required if ambiguous. Names must be unique across both collections. |
| `--device` | Required for details, reads, and on/off. Uses the exact device ID, not the display name. |
| `--measurement` | Alternative to the positional measurement after `read`. |
| `--config` | Shared JSON configuration; default `.private/config.json`. |
| `--timeout` | Positive timeout for provider operations; default `1m`. Individual HTTP request timeouts still apply. |

## Plugin behavior

### TOPGREENER mobile

The tool selects any configured instance with implementation `topgreener`.
A non-null `settings.mobile` selects `NewMobileClient`; the saved app identity
and credentials are reused. See [credential setup](topgreener.md).

- `list-devices` returns device IDs and display names in stable ID order. It
  omits home-group IDs, local keys, IP addresses, and other account metadata.
- `device-details` returns the selected device’s ID, display name, and reported
  status fields. The device must appear in the account’s discovery results.
- `read` uses a numeric status data-point code, such as `1`. It preserves the
  provider’s value type (Boolean, number, etc.). No units or sample timestamp
  are invented when the provider does not supply them.
- `turn-on` and `turn-off` call the existing writer with the selected device ID.
  They use the configured `settings.mobile.switch_dp`, which must identify a
  reported Boolean outlet DP. They do not infer a DP from the CLI measurement.

Each invocation creates one client and reuses its session for that invocation.
A fresh invocation authenticates again and may generate a TOPGREENER login
alert, even though the saved app identity is stable.

### TOPGREENER Cloud

Omitting `settings.mobile` selects the existing Cloud client and project
credentials. Device details return supported functions and reported status.
`read` selects a Cloud status code such as `switch_1`. On/off uses the configured
Cloud `switch_code`. Cloud device enumeration has not been implemented: the loaded plugin returns
`api.ErrNotImplemented` before authentication rather than an empty list.

### Airthings

The tool selects any configured instance with implementation `airthings`.
Listing and details return serial-number IDs, names, and advertised sensor types.
Details do not fetch every sensor’s latest value; use `read` for a measurement.

`read MEASUREMENT` reads any numeric sensor type returned by the device, using
its exact advertised sensor name. For example, use `read pressure` for pressure
or a name from the `sensors` list in device details. The tool and plugin do not
maintain a sensor-name allowlist. Valid names with no available sample return
an unavailable error; numeric zero remains a genuine reading.

The provider's value, unit string, and sample timestamp are preserved. Negative
temperatures and unfamiliar or absent non-radon units are accepted. `radon`
remains an alias for `radonShortTermAvg`; the existing radon validation and
`bq`/`pci` unit normalization are preserved. No values are converted locally.
Airthings returns an error matching `api.ErrNotImplemented` for on/off commands
without contacting the provider.

## Command results and device state

Success is JSON on stdout. Errors are written to stderr with a nonzero exit
status; they do not contain raw provider bodies, credential settings, or tokens.
Names, device identifiers, measurements, and status values are private account
data: keep captured output out of public commits.

A successful on/off response contains `accepted: true` and action `turn_on` or
`turn_off`. This reports provider acceptance, not an independent confirmation
that the appliance changed state. Each invocation sends at most one switching
command and never automatically retries a failed command. If confirmation is
needed, use `read` or `device-details`; reported status can lag command acceptance.
An error or interrupted request may leave the physical state uncertain, so read
state before deciding whether to issue another command.

Manual commands run only when invoked and use the explicit `--device`. They
work even when controller interactions are disabled. They do not edit private
configuration, enable automation, or implement controller scheduling.

## Development and validation

```sh
go test -race ./src/plugins ./src/plugins/airthings ./src/plugins/topgreener ./src/plugin-tools
go vet ./...
sh -n bin/plugins
```

The CLI loads through `src/plugins.Load` and calls the shared `api.Plugin` API.
Provider-specific mappings belong inside provider packages; unsupported
operations are reported by plugins. Selection does not infer capabilities from
the configuration collection that holds an instance.

CLI and common plugin contract tests use synthetic configuration, API fakes, and local
HTTPS servers. They cover selection/ambiguity, malformed configuration, input
validation, JSON output, names/metadata, zero and missing readings, and exactly
one on/off execution without retries. Existing provider suites cover their
HTTP authentication and authorization failures. Offline checks do not log in
to live accounts or operate plugs.

The full repository test suite still contains intentionally unfinished
src/controller/stub tests. The runner shares configuration loading but loads all instances once; plugin
commands load only the selected instance. See [release setup](release.md).

### Earlier CLI validation checkpoint (2026-12-02)

Recorded before release packaging; the former controller/stub failures noted
below have since been resolved. See [release validation](release.md).

- `go test -race -timeout 60s ./src/plugins ./src/plugins/airthings ./src/plugins/topgreener ./src/plugin-tools`:
  PASS, including synthetic HTTPS CLI command contracts.
- `go vet ./...`, `sh -n bin/plugins`, and `git diff --check`: PASS.
- Launcher help from outside the repository root, invalid-write exit status,
  private configuration construction, documentation links, and ignored build
  outputs: PASS. No live provider calls or switching commands were made.
- Public-file private-value comparison and Gitleaks v8.30.1: zero findings.
- Gosec v2.21.4: zero package-loading errors; the sole finding is existing G101
  on the public Airthings token URL constant (`src/plugins/airthings/client.go:20`),
  which is an endpoint rather than a credential. No new CLI findings.
- Govulncheck v1.1.4: 45 distinct called advisories, all in the local Go 1.22.2
  standard library. No application dependencies were added or upgraded.
- Full suite: CLI and provider tests PASS; existing `TestControllerCycle` and
  stub `TestReaderContract`, `TestConditionContract`, `TestWriterContract` fail
  as documented. Root checks exclude archived scratch programs under `tmp/`.
