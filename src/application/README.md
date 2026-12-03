# Application runtime

Package `application` assembles configuration and plugins, schedules rule batches,
and runs active control or read-only monitoring. It owns telemetry, command
confirmation deadlines, and per-rule outage/recovery tracking.

- `application.go` assembles the runtime and schedules control/monitoring work.
- `locking.go` enforces a shared active-instance lock keyed by configuration path.
- `pending.go` inspects saved pending commands and performs explicit retry/cancel
  recovery without resetting the outage clock.
- `plugins.go` constructs named plugin instances from validated configuration
  declarations in stable order, using the provider loader without network calls.
- `cycle.go` orchestrates provider calls and bounds optional state inspection.
- `confirmation.go` owns command lifecycle policy: pending commands, write
  suppression, reported-state confirmation, and fixed deadlines.
- `telemetry.go` records supplied observations and outcomes. It performs no
  provider calls and owns no command lifecycle state.
- `health.go` turns cycle errors and overdue confirmation into per-rule health.
- `state.go` locks, restores, and saves private health and lifecycle state.
- `schedule.go` calculates the next due batches.

Explicit persistent operation locks and atomically saves private health and
confirmation state across processes. Provider protocols remain in `plugins/`;
rule evaluation remains in `controller/`. See [installation](../../docs/install.md)
for foreground, daemon, cron, and systemd operation.
