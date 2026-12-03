# Development handoff — 2026-12-03

This is the continuation point for the current local checkout. Treat repository
content as public: credentials, actual device IDs, and private operating rules
belong only in ignored `.private/config.json`. Do not copy them into this file.

## Current implementation

- The executable entry point and its tests now live at `src/main.go` and
  `src/main_test.go`. The former `src/airthings-controller/` directory was removed.
  Source and release builds target `./src`; the executable is still named
  `airthings-controller`.
- `src/application/` loads plugins/configuration, schedules cycles, and logs
  readings and reported state. `src/controller/` evaluates conditions and sends
  commands through the shared `api.Plugin` contract. Provider implementations
  live under `src/plugins/`; reusable plugin commands live under `src/tools/`.
- TOPGREENER mobile authentication, discovery, reported state, and explicit
  on/off commands were verified earlier with the operator. Airthings reads
  support any reported numeric measurement, including pressure and radon.
- Nested `any`/`all` conditions support multiple sources, strict thresholds,
  shared batch readings, unit/freshness validation, and conflicting-command
  rejection. Every matching enabled cycle can send an absolute command;
  transition-only writes and persistent minimum-switch intervals remain future work.
- The release tooling includes a native binary, installer, configuration template,
  portable launchers, and optional systemd installation/start/stop scripts.

## Current local operating configuration

The private configuration has two enabled on/off rules, each with a `5m`
interval, `runtime.cycle_timeout` of `1m`, and an operator-selected
`runtime.max_reading_age` of `1h` (60 minutes). The on rule uses OR across its
sources; the off rule uses AND with lower thresholds. Consult the private file
for actual thresholds and devices; the public example retains disabled rules
and placeholder operating settings.

The operator explicitly requested that the supplied run command actively control
the fan. Enabling these rules changed configuration only; the assistant did not
start a live controller or send live switching commands during this work.
At handoff, no `airthings-controller` process was found and the system service
unit was absent. Recheck live state before deployment or operational changes.

From the repository root:

```sh
bin/validate   # Offline validation; no provider calls or switching.
bin/run        # Active control: evaluates immediately, then at configured intervals.
```

For read-only observation instead:

```sh
bin/monitor    # Polls all rules, even disabled ones; never sends switching commands.
```

Ctrl-C stops either foreground process. Stopping does not send an off command;
the plug retains its current state. Configuration changes require a restart.

## Startup and change logging

Logs are JSON on stderr. `initial_reading` records each condition source's first
sample. `initial_state` records reported Boolean destination properties. Optional
inspection failures produce `device_state_unavailable`, never an assumed off state.

`command_accepted` includes the action, evaluated samples, previous values/numeric
deltas when available, and configured conditions for that target/action.
`device_state_changed` includes actual reported old/new Boolean values, current
samples, and the last accepted command's original sample/condition context.
Command acceptance is distinct from reported-state confirmation. Provider status
can lag, and external state changes can also occur; the last command is context,
not proof of causation. Only changes visible at a poll can be detected.

Monitor mode also logs `initial_condition` and `condition_changed` with decisions,
thresholds, and readings. It preserves enabled flags and cannot issue writes.
Operational logs contain device IDs, readings and thresholds; keep captures private.
See [release usage](release.md) for full behavior and limitations.

## Validation recorded for these changes

- Complete `go test -race ./...`: passed after permitting loopback sockets for
  synthetic HTTPS test servers. Default tests do not use live providers/devices.
- `go vet ./...`: passed.
- Five Python release installer tests: passed, including the installed monitor launcher.
- Logging regression tests cover startup, compound on/off evidence, previous/current
  readings and deltas, unchanged state, delayed confirmation, failed writes,
  unsupported status APIs, monitoring/no writes, cancellation, and evaluation errors.
- Gitleaks: zero findings on public source. Binary govulncheck: no known vulnerabilities.
  Gosec: zero package errors and only the existing G101 false positive on the
  public Airthings token URL. The older gosec tool required the packaged Go 1.22
  compiler for source analysis; production builds/tests used Go 1.27.4.
- After relocating the entry point: `go test -race ./src`, full vet, source launcher
  build/version, private config validation, release-builder Python syntax, and
  whitespace checks passed. No references to the removed directory remain in
  active source, scripts, or documentation.

## Remaining work and cautions for continuation

The subsequent deployment review fixes now bound all optional state inspection
to one shared per-batch budget (two seconds or 10% of remaining cycle time) and
log per-rule control health. Sustained failure/recovery transitions use a two-hour
failure threshold. The adjacent home-server monitoring source now supports
`monitoring_controller_checks` to reuse its change-only email delivery, including
persistent outage timing and current-invocation journal checks. These changes are
local source only: build a fresh controller release and configure/deploy monitoring
with the exact enabled rule names when deploying the service. No controller,
monitoring changes, or email notification has been deployed/sent by these fixes.

Validation for these fixes: full Go race suite and vet passed; all five release
installer tests and 57 home-server monitoring tests passed, including synthetic
two-hour boundary, retry/recovery, current-invocation, malformed-record and SMTP
deduplication checks. The slow-inspection regression failed before the fix and
passed afterward. Private configuration still validates offline. Gitleaks v8.30.1
found zero leaks in the public source snapshot; binary govulncheck v1.1.4 found no
known vulnerabilities. Gosec v2.30.0 on the public snapshot had zero package errors
and only the existing G101 finding on the public Airthings token endpoint. The
monitoring check extends the existing health collector rather than splitting its
shared report/email policy; that pre-existing module exceeds the file-size guideline.
Existing inventories remain valid because controller checks default to empty.
Rollback is the previous controller binary plus removal of its optional monitoring
declaration; no credential/schema migration or operating-rule changes are involved.

1. Live validation of the new startup/change logging has not been performed.
   Start with `bin/monitor` if observation is desired; use `bin/run` for the
   operator-authorized active control. Neither was left running by the assistant.
2. Existing `dist/` archives through `0.1.0-rc.3` predate the new telemetry,
   monitor command, and entry-point relocation. They were not overwritten.
   Build a new version before distributing the current source, for example:

   ```sh
   bin/build-release --version 0.1.0-rc.4
   ```

   Confirm that version/output is still unused before building. Credentials are
   excluded; installers preserve an existing installed config instead of replacing it.
3. No real systemd service has been installed/enabled/started. Use the documented
   installer with an explicit non-root account when deployment is requested.
4. System `go` now resolves to `/usr/local/bin/go`, version Go 1.27.4. Ignored
   `.vscode/settings.json` still points at the SDK under
   `tmp/release-toolchain/go`. Update the editor settings to the system SDK before
   removing that directory. Source launchers place the build cache under project
   `tmp/`; direct Go commands may need `GOCACHE="$PWD/tmp/go-cache"` in a restricted
   agent environment.
5. The implementation is not committed. The worktree contains modified tracked
   files and substantial untracked source/docs/scripts. No commit or push was
   requested or performed. Inspect the worktree, follow `AGENTS.md`, and verify
   the public repository remote before any future fetch/push/reconfiguration.

## Local file preservation

Keep `.private/config.json` (mode `0600`); it is the authoritative populated
runtime configuration. A private backup from immediately before enabling the
rules is under ignored `tmp/startup-logging-config-backup/`. Earlier TOPGREENER
credential-recovery artifacts are under ignored `tmp/topgreener-setup-*`.
These are optional local recovery materials, not release payloads.
See [TOPGREENER credential setup](topgreener.md) if credentials must be recovered.

Retain project `tmp/` until editor toolchain paths and any desired recovery files
have been addressed. Keep scratch material under project `tmp/`, as requested
by the operator. Never publish `.private/`, scratch artifacts, or captured
operational logs.


## December 3 deployment review continuation

Findings 3–5 now have implementation and regression coverage: unknown fields fail
closed at both configuration boundaries, enabled provider commands validate offline,
and accepted commands retain fixed confirmation deadlines. Identical pending
commands are observed without resending; overdue confirmation affects rule health
and preserves the two-hour failure-email policy. The confirmation timeout defaults
to `10m` for existing private configuration, which was not edited.

The requested cron mode runs fresh one-shot processes with private persisted state,
locks and bounded cron logs. `bin/install-cron` defaults to preview; installation
requires explicit `--install`. Manual startup remains foreground `bin/run`, with
`--daemon` and `bin/stop-daemon` for detached control. The detached process uses
private state and validates process identity before graceful stopping. The adjacent
home-server monitor supports `state_file` for cron/manual-daemon health, without
requiring a systemd invocation. Installation instructions are in `docs/install.md`.
No live devices, real crontab, production daemon or installed service were changed.

The subsequent application/telemetry boundary refactor moves provider-call
orchestration and optional inspection budgets into `src/application/cycle.go`.
`commandLifecycle` in `confirmation.go` owns pending state, suppression,
confirmation and deadlines. Telemetry records observations/outcomes only;
health and persistence consume lifecycle state directly. Plugin interfaces,
version-one state fields and notification timing are preserved. Lifecycle tests
run without telemetry, and a literal pre-refactor state fixture verifies restore
compatibility without resending or reannouncing existing outages. Build a new
release before distributing these source changes; previous archives predate them.

Plugin assembly has also moved from `config.File.LoadPlugins()` to
`application.LoadPlugins(cfg)` in `src/application/plugins.go`. Configuration
exposes validated declarations through `File.PluginInstances` and has no provider
loader dependency. CLI selection still constructs only the selected provider.
Assembly tests cover offline construction, empty/duplicate declarations, unknown
providers and malformed settings without returning partially constructed clients.
This changes the Go assembly helper's owner; configuration, CLI and persisted
state formats are unchanged. Rollback requires the prior code, without a data
migration or private configuration edits.

Process bootstrap and CLI dispatch retain their cohesive lifecycle logic where
functions exceed the normal 50-line guideline; no new application dependencies
were introduced. Python 3.9+ is an optional daemon-control prerequisite, and cron
also needs crontab/flock. Rollback is the previous release after removing cron or
stopping the daemon/service, preserving configuration and state backups.


## Operational hardening after release review

All executable active modes now acquire a shared application lock derived from
the canonical config path, independent of wrapper/state-file selection. Private
configuration lock directories are prepared during installation, and the systemd
unit has narrow writable state/lock exceptions and persistent runtime state.

The pending inspection/retry/cancel commands use saved state. Mutations require
stopped active control. Retry validates the current switch, reads reported state
and sends at most one explicit absolute write; original deadline and health
history are retained. Cancel removes only suppression, allowing a future matching
cycle to write again. State remains version one and actual private state was not
changed. Daemon JSON logs now rotate near 1 MiB with three backups through the new
`logging` package, with readiness handling rotation at startup. Each new source
file has a brief purpose comment and the new package has a README.

The new foreground exclusion regression failed against the earlier rc.4 binary,
which allowed an overlapping one-shot run. Validation uses synthetic/idle fixtures;
no real controller, crontab, plug, monitoring deployment or email was operated.
A new release build is required for these operational changes. Rollback is the
prior binary/unit after stopping control and preserving private config/state;
no destructive data operation or credential migration is involved.
