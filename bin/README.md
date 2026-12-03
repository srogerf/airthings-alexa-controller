# Command scripts

`controller` builds the unified binary for a source checkout or locates the
compiled installed/extracted release. `plugins` forwards plugin commands;
`validate`, `evaluate`, `run-once`, `run`, and `monitor` select controller modes.
`run` actively controls enabled rules. `monitor` polls all configured rules,
including disabled rules, without sending switching commands or editing config.
The compiled release needs no Go installation.

`build-release` tests, vets, builds, and packages a credential-free Linux archive.
`install-service` renders/installs the systemd unit for an explicit non-root
account without enabling or starting it. `start`, `stop`, and `status` are explicit
systemctl wrappers. See [release instructions](../docs/release.md).

Source builds/caches live in ignored `tmp/`, outside recursive package checks.
The source default config is `.private/config.json`; compiled-release launchers
use persistent `config/config.json` at their prefix. On/off and enabled runner
commands can operate real devices when explicitly invoked.


`run --daemon` starts a detached manual controller with a private log/PID record;
`stop-daemon` safely stops only that process. Python 3.9+ and Linux pidfd support
are required for daemon control. Foreground `run` remains the default.
`install-cron --print` previews a user crontab entry; `--install` activates it and
`--remove` removes only that managed block. Each `cron-run` starts a fresh one-shot
process, using private persistent health/confirmation state and overlap locks.
See [installation and operation](../docs/install.md).

The daemon's JSON logs rotate near 1 MiB with three backups; use `tail -F` when
following them. `controller pending`, `retry-pending`, and `cancel-pending` expose
explicit saved-command recovery (require `--state-file`; mutations also require
`--instance` and `--device`). Every active controller mode uses the application's
canonical-configuration lock, independent of wrapper and runtime-state arguments.
