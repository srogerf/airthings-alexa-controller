# Release build and installation

For the end-to-end procedure and manual foreground/daemon, cron and systemd
startup choices, see [installation and operation](install.md).

A release contains one native Linux binary with the controller and plugin tools,
launch scripts, a private-config template, systemd integration, documentation,
build metadata, and SHA-256 checksums. Source Go packages are not needed on the
runtime host. Private credentials and the populated local configuration are never
included in the archive.

## Build

Build-host requirements: Python 3, Git, a C compiler for race tests, and Go 1.27.4
or newer. The runtime binary uses `CGO_ENABLED=0`; a compiler is not required on
the runtime host. The target needs Linux amd64/arm64 and its system CA certificates.
Use an explicit compiler path if the system Go is older:

```sh
bin/build-release --version 0.1.0-rc.1 --go /path/to/go/bin/go
# Optional cross-build after host tests:
bin/build-release --version 0.1.0-rc.1 --arch arm64 --go /path/to/go/bin/go
```

Use a different version or output directory for another build; existing artifacts
are not overwritten. Output directories must be ignored by Git, such as `dist/`
or project `tmp/`. The builder runs the complete Go race suite, vet, and release
installer tests before producing an archive.

The pinned compiler used for the initial candidate was obtained from the
[official Go downloads](https://go.dev/dl/) and its published SHA-256 checked.
It was placed under ignored project `tmp/release-toolchain/`; system Go and the
application's dependency manifest were not changed.

The result is named:

```text
dist/airthings-alexa-controller-VERSION-linux-amd64.tar.gz
dist/airthings-alexa-controller-VERSION-linux-amd64.tar.gz.sha256
```

The archive contains `bin/airthings-controller`, wrappers under `bin/`,
`config/config.example.json`, `systemd/`, `docs/`, `install.sh`, `VERSION`,
`BUILD.json`, and `SHA256SUMS`. Build metadata identifies the exact compiler,
Git commit, dirty status and SHA-256 of the public working-tree sources. A dirty
build is labeled in metadata rather than presented as committed source.

## Verify and install

Verify the archive checksum, extract it, and install as the account that will
run the service. Use a dedicated prefix outside the unpacked release directory:

```sh
sha256sum -c airthings-alexa-controller-VERSION-linux-amd64.tar.gz.sha256
tar -xzf airthings-alexa-controller-VERSION-linux-amd64.tar.gz
cd airthings-alexa-controller-VERSION-linux-amd64
./install.sh --prefix "$HOME/.local/opt/airthings-controller" \
  --config /absolute/path/to/private/config.json
```

If `--config` is omitted on the first install, a template is created instead.
Replace its credential/device placeholders before validation. Installer actions:

- Verify every listed payload checksum before installation.
- Copy immutable release files under `PREFIX/releases/VERSION/` and update
  `PREFIX/current` to that release.
- Keep the persistent configuration at `PREFIX/config/config.json`, mode `0600`.
  An existing file is always preserved, including during upgrades with `--config`.
- Install wrappers under `PREFIX/bin/`. Preserve old release directories for rollback.
- Never install a system unit, enable/start a service, or switch a device.

The prefix directories use private permissions. Installing as the intended
service account keeps the binary and config readable by that account. Root is
only needed later for the system unit, not for a home-directory application
install. The systemd installer requires a prefix without spaces or special
characters; the portable foreground installation supports spaces.

## Validate and preview

```sh
PREFIX="$HOME/.local/opt/airthings-controller"
"$PREFIX/bin/controller" version
"$PREFIX/bin/validate"
"$PREFIX/bin/evaluate"
"$PREFIX/bin/plugins" list-devices --plugin airthings
```

`validate` parses the config, constructs clients, and checks rule references and
runtime policy without provider calls. `evaluate` reads all configured conditions,
including disabled ones, without writing. Plugin commands retain their existing
syntax, including positional `read pressure` and explicit `turn-on`/`turn-off`.
Relative paths passed to `--config` are resolved from the caller's working
directory in a compiled release; the wrapper's default config path is absolute.

The source-checkout launchers use `.private/config.json` by default and build
under ignored `tmp/`. Installed/extracted-release launchers use the compiled
binary and `config/config.json` without invoking Go.

## Runtime configuration and activation

Configuration includes the existing plugin settings and interaction trees, plus:

```json
{
  "runtime": {
    "cycle_timeout": "1m",
    "max_reading_age": "0s",
    "confirmation_timeout": "10m"
  }
}
```

`cycle_timeout` must be positive and bounds each provider batch. The zero maximum
age is an intentionally unset operating policy, permitted only while every rule
is disabled. Before enabling any rule, set `max_reading_age` to a positive duration
chosen for the detector's reporting cadence and acceptable data age. Enabled
startup fails if that policy is missing or zero. Missing, future, or over-age
measurement timestamps prevent the batch from switching devices.

The operator selected `1h` (60 minutes) for the local setup and enabled its two
rules for the next explicit run. No process was started by that configuration
change. The public template keeps `0s` and disabled rules until an operator chooses a policy.
Freshness checks can also be used by library callers via
`Controller.MaxReadingAge`. Provider timestamp validation is unchanged.

After deliberately enabling the desired interactions and choosing freshness policy:

```sh
"$PREFIX/bin/validate"
"$PREFIX/bin/run-once"  # Can send matched enabled-rule commands once.
"$PREFIX/bin/run"       # Foreground scheduler; Ctrl-C stops it.
```

The runner loads configuration/plugins once, immediately evaluates due enabled
rules, then repeats at each interaction's interval. It reuses plugin sessions,
serializes batches, and schedules from completion rather than replaying missed
cycles. Same-batch conditions share readings. Failures are logged and the next
attempt waits for the configured cadence; switching commands are never retried
within a cycle. All-disabled configurations idle without provider calls.

Logs are structured JSON on stderr with lifecycle/cycle events and sanitized
errors. Startup prints `initial_reading` for each condition source and
`initial_state` with the destination's reported Boolean properties (for a switch,
`true` is on and `false` is off). Unsupported or failed state inspection prints
`device_state_unavailable`; it never assumes the plug is off. Only Boolean
properties are tracked so changing power/energy counters do not become switch events.

Each successful switching request prints `command_accepted` with the action,
the exact evaluated readings, their previous values/numeric deltas when available,
and configured conditions/thresholds for that target/action. Acceptance does not
claim a physical state change. Reported Boolean changes print
`device_state_changed` with old/new values, current readings, and the last accepted
command's original readings/conditions, if any. Status is read before/after a write
and once on other scheduled batches. Status may lag; later observations can detect
the change without resending a command for confirmation. The last command is
context, not proof of causation: external changes are also observable. Changes
between polls may be missed. An unchanged reported state does not repeat a change event.

For observation without switching, use `bin/monitor` (or `"$PREFIX/bin/monitor"`
after installation). It immediately evaluates all rules, including disabled rules,
then polls each configured interval. It prints `initial_condition` and
`condition_changed` with matched state, action if matched, thresholds and readings.
It never sends writes or changes enabled flags. Ctrl-C stops either foreground mode.

These operational logs intentionally include device IDs, sensor values and rule
thresholds; keep captured output private. Credentials and raw provider responses
are never dumped. Optional state-inspection failures are logged without stopping
condition evaluation or weakening freshness validation. All-disabled active runs
remain idle without provider calls.

Optional state inspections share one budget per batch: at most two seconds or
10% of the remaining cycle time when the first inspection begins, whichever is
smaller. They use child contexts, leaving the main cycle deadline available for
switching. Exhaustion logs `device_state_unavailable`; it does not imply OFF or
cancel an otherwise valid write. Provider operations must honor context cancellation.

Every attempted rule logs `cycle_health` with `last_successful_cycle` (null until
the first success), `first_failure_at`, `consecutive_failures`, and `monitor_only`.
Health is tracked per rule and mode. A failed batch marks all its scheduled rules
unsuccessful; another rule's success cannot clear that outage. Disabled control
rules and operator shutdown do not create successful cycles or failures.
After two continuous hours of failed attempts, `controller_unhealthy` is logged
once; the next successful cycle logs `controller_recovered` once. Shorter outages
produce neither transition event. Ordinary failure logs still record each attempt.
A success means evaluation and any required commands succeeded, not physical-state
confirmation or successful optional state inspection. Counters reset on process restart.

For email, use the home-server repository's existing `install-monitoring`
workflow with `monitoring_controller_checks`, the exact enabled interaction names,
and this service's unit name. The monitor reads fresh `cycle_health` records from
the current systemd invocation and persists outage timing across its own runs.
It sends the first failure email only after two hours, then a recovery email;
unchanged faults send no reminders. Missing/stale records, journal inspection
failure and a stopped service also receive a two-hour observation grace period.
Set the maximum record age longer than the slowest rule interval plus its timeout.
Keep this unit out of `monitoring_services` to avoid an immediate stopped-service
alert. Install the controller and monitoring integration together; the controller
does not contain SMTP credentials or send email itself. A running systemd service
alone does not establish healthy control, and a powered-off host cannot send mail.

Configuration changes require restarting the process. Stopping never sends an
implicit off command; the plug retains its current state. Transition-only writes
and persistent minimum-switch-interval enforcement are not implemented.

## Systemd service

Review the rendered unit, then install it for an existing non-root account:

```sh
"$PREFIX/bin/install-service" --user "$(id -un)" --print
sudo "$PREFIX/bin/install-service" --user "$(id -un)"
```

The installer validates config as that account using `runuser`, writes
`/etc/systemd/system/airthings-alexa-controller.service`, and runs only
`systemctl daemon-reload`. It refuses a root service account and does not create
accounts, enable boot startup, or start/restart the unit. An unmanaged existing
unit or symlink is not overwritten.

The unit uses the stable prefix's `bin/run`, not a version-specific path. It has
read-only filesystem/home protection, private temporary storage, no new privileges,
and restricted address families. It writes logs to the journal and needs no
inbound listener or writable data directory.

Start/stop explicitly when ready:

```sh
sudo "$PREFIX/bin/start"
"$PREFIX/bin/status"
journalctl -u airthings-alexa-controller.service -f
sudo "$PREFIX/bin/stop"
# Optional boot startup, separate from installation:
sudo systemctl enable airthings-alexa-controller.service
```

Starting with disabled rules is idle. Starting after enabling rules may immediately
switch matched destinations. SIGTERM cancels active requests; systemd allows 30
seconds for graceful shutdown. On a process failure systemd waits 15 seconds before
restart. A normal cycle error stays in the runner and waits for the rule cadence.

## Upgrade and rollback

Install a new version with the same prefix; credentials/rules are preserved.
A running process keeps its existing binary/config until explicitly restarted.
Stop it before replacing operating settings, then validate and start the desired
release. Old releases remain under `PREFIX/releases/`.

To roll back, stop the service, point `PREFIX/current` at a verified earlier
release, validate its compatibility with the preserved config, then start it.
Keep a private config backup before changing rules or runtime fields. No installer
migrates or deletes stored data, and no upgrade automatically restarts automation.


## Editor toolchain discovery

If a downloaded Go SDK is kept inside project `tmp/`, exclude generated folders
from Go indexing/file watching and select the actual SDK compiler in the editor.
The old Go 1.22 tool can try to auto-download the unavailable name `go1.27` while
scanning SDK modules, causing repeated `go env -json GOMOD` notifications. The
verified Go 1.27.4 compiler handles those directories without that download.

Local `.vscode/settings.json` is ignored by Git. It can hold workspace-only
`go.goroot`/`go.alternateTools` choices and generated-directory exclusions without
changing system Go. Clear/update those paths before deleting the local SDK.
Go test discovery can remain enabled. Compiled releases do not invoke Go at all.

## Release validation (2026-12-02)

The Linux amd64 candidate was built with the checksum-verified Go 1.27.4 compiler.
The complete Go race suite and vet pass, including the completed pre-existing
stub contracts; no tests are excluded. Five release installer tests pass,
covering checksums, repeated installs/upgrades, preserved private configuration,
path collisions and systemd rendering/non-root restrictions.

Local installation smoke tests used only synthetic credentials and disabled
rules. Version, validation, read-only preview, run-once, idle foreground startup,
and graceful SIGTERM shutdown passed. `systemd-analyze verify` passed for the
rendered unit; no system unit was installed/enabled/started for validation.

Govulncheck binary scanning reported zero known vulnerabilities in the Go 1.27.4
candidate. Gosec source scanning retains only the existing false positive on the
public Airthings token endpoint. The local config reader has a narrow G304
annotation because an operator-selected file path is an intentional CLI feature;
contents remain bounded JSON and are never executed. Existing mandatory OEM MD5
annotations remain protocol-specific. Application dependencies were not upgraded.


## Deployment review: configuration and confirmation

Application JSON and typed provider settings reject unknown fields without echoing
input values. Enabled commands are described/validated by their owning provider
without network access, including action, destination and required switch mapping.
Disabled templates retain read-only setup support. The additive optional
`api.CommandInspector` contract preserves the existing `api.Plugin` interface.
Direct provider Execute calls reuse the same command validation.

The controller tracks the exact configured switch property after acceptance.
`runtime.confirmation_timeout` is positive and defaults to ten minutes. An
unconfirmed command is not resent and its deadline is not refreshed. On later
scheduled cycles/ticks, matching reported state clears it; an overdue command
logs `command_confirmation_overdue` once and keeps that rule unhealthy until
confirmation or a superseding opposite command. Detection occurs at a scheduled
observation, so allow for the configured cadence. Two hours of continuous
unhealthy control are still required before failure email. Unavailable status
never confirms a command. Physical power remains independently unverified.

Cron installation and manual daemon control are included in releases. Persistent
`--state-file` for `run`/`run-once` saves health and pending confirmations atomically
under an exclusive lock, with private regular-file and version checks. Corrupt or
unsafe state prevents execution; preserve it before deliberate recovery/reset.
Cron starts a fresh process each tick and ignores per-rule interval scheduling;
foreground/systemd/daemon `run` uses those configured intervals. Manual daemon and
cron mode share an exclusion lock. See the installation guide for log locations,
monitoring, schedule removal and rollback. These scripts require review on the
target before deployment; no cron entry or daemon was installed by development tests.


The operational-hardening changes add an application instance lock shared by all
active startup modes, explicit `pending`/`retry-pending`/`cancel-pending` recovery,
and daemon log rotation. The compiled installer creates private state and lock
directories, and the systemd unit persists runtime state with narrow writable
exceptions. Existing state files remain version one. See the installation guide
for stop-before-recovery instructions, rotation settings and monitoring.
