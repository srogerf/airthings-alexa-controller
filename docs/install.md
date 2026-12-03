# Installation and operation

This guide covers a compiled Linux release and three ways to operate it:
manual foreground control, a systemd service, or a fresh one-shot process on
each cron tick. Choose one active method for a configuration/device. Commands
below are operator instructions; no installation or startup has been performed.

## 1. Build and transfer a current release

On the development machine, choose an unused version and build:

```sh
bin/build-release --version 0.1.0-rc.4
```

The builder runs the Go race suite, vet and installer tests. Copy the resulting
archive and its `.sha256` file from `dist/` to the Linux target. Match the target
architecture; the builder also supports `--arch arm64`. Older rc.1–rc.3 archives
do not contain the deployment-review fixes or cron scripts.

The target requires Linux, system CA certificates and a non-root login account.
The compiled application needs no Go installation. Manual daemon startup requires
Linux pidfd support and Python 3.9 or newer. Cron additionally requires
Python 3 for its installer, `crontab`, a running cron daemon, and `flock` from
util-linux. For Ubuntu, install missing prerequisites through the package manager:

```sh
sudo apt-get install ca-certificates cron python3 util-linux
```

## 2. Verify and install without starting control

On the target, as the intended non-root account:

```sh
sha256sum -c airthings-alexa-controller-0.1.0-rc.4-linux-amd64.tar.gz.sha256
tar -xzf airthings-alexa-controller-0.1.0-rc.4-linux-amd64.tar.gz
cd airthings-alexa-controller-0.1.0-rc.4-linux-amd64
PREFIX="$HOME/.local/opt/airthings-controller"
./install.sh --prefix "$PREFIX" --config /absolute/path/to/private/config.json
"$PREFIX/bin/controller" version
"$PREFIX/bin/validate"
```

Transfer populated configuration separately using a protected method such as
SCP. Keep it mode `0600`, outside the unpacked public release. If `--config` is
omitted on first installation, the installer creates a template; edit
`$PREFIX/config/config.json` with `vi` before validation. Existing configuration
is preserved on reinstall/upgrade, even when another `--config` is supplied.
Installation copies files only; it does not start control or install schedules.

Select the exact destination and Boolean switch data point in private settings.
Choose thresholds/units, a positive `runtime.max_reading_age`, and enabled rules.
Unknown application/provider setting names are rejected. Enabled commands are
validated offline for supported actions, valid destinations and required switch
configuration; live account ownership and device capabilities are checked on use.
Disabled rules can retain read-only setup settings with no switch selected.

`runtime.confirmation_timeout` defaults to `10m` and must be positive. Pending
commands retain their original deadline while being observed, without resending.
Confirmation checks occur on subsequent configured cycles or cron ticks, so
choose a cadence shorter than the deadline. Overdue confirmation counts as a
control failure; failure email still waits two continuous hours. A reported state
confirms only the configured switch property, not physical appliance operation.

## 3. Preview without switching

These commands authenticate/read provider data but send no switching commands:

```sh
"$PREFIX/bin/evaluate"
"$PREFIX/bin/monitor"
```

Ctrl-C stops monitor mode. Check readings, units, timestamps and reported outlet
state. Logs contain private operating values; capture them only in private files.

## 4A. Manual startup

For active foreground control, with no cron job or systemd instance running:

```sh
"$PREFIX/bin/validate"
"$PREFIX/bin/run"
```

The process evaluates immediately, then repeats at configured rule intervals.
Leave the terminal open; Ctrl-C stops it. To detach from the terminal instead:

```sh
"$PREFIX/bin/run" --daemon
"$PREFIX/bin/daemon-control" status
tail -F "$PREFIX/state/daemon.log"
"$PREFIX/bin/stop-daemon"
```

From a source checkout use `bin/run --daemon` and `bin/stop-daemon`. Add
`--config /absolute/path/to/config.json` when selecting another configuration.
Background startup validates offline before launching and refuses a second daemon,
an enabled/active controller systemd service, or a managed controller cron entry.
The PID record, lifetime lock and log are private under `state/`. The stop script
checks PID start time and the exact executable and sends SIGTERM through a pidfd;
a stale/mismatched PID is never signalled. It waits up to 15 seconds and never
sends SIGKILL. Background JSON logs rotate near 1 MiB, retaining three numbered
backups (`daemon.log.1` through `.3`). Each file can exceed the threshold by one
oversized record so records remain intact. Optional startup flags
`--log-max-bytes N --log-backups N` change the policy (one to twenty backups).
Stop/restart the daemon after configuration changes.

Every active executable mode acquires the same application lock for the canonical
configuration path, even when different `--state-file` values are supplied.
Symlink aliases resolve to the same identity. The private lock directory is
`config-directory/.controller-locks/`; the release installer prepares it, and
manual startup creates it when permitted. An unsafe/unwritable directory prevents
control. Read-only validation, evaluation, monitoring and pending inspection do
not take the active lock. Different configuration files remain separate identities;
operators must avoid assigning the same plug to competing configurations.

The daemon saves `state/controller.json` after each cycle and restores pending
confirmations/outage timing on restart. Use this state file in the existing email
monitor below. `bin/stop` remains the systemd stop wrapper; `stop-daemon` operates
only the manually backgrounded process. A manually launched foreground process
can also persist state with `bin/run --state-file /absolute/private/state.json`.

Stopping never sends an OFF command.
Restart after editing configuration. From a source checkout the equivalent is
`bin/validate` followed by `bin/run`; source launchers build with Go and default
to `.private/config.json`.

For one manual cycle that preserves failure/confirmation tracking between runs:

```sh
mkdir -p "$PREFIX/state"
chmod 700 "$PREFIX/state"
"$PREFIX/bin/run-once" --state-file "$PREFIX/state/controller.json"
```

`run-once` evaluates all enabled rules once; their configured intervals do not
schedule this invocation. Without `--state-file`, one-shot health and pending
confirmation exist only for that process. Read-only `evaluate`/`monitor` never
load or modify the active-control state file.

## 4B. Cron installation

Use this option for a fresh process every five minutes. It logs in again on each
tick and can generate TOPGREENER security notifications. The cron cadence governs
all enabled rules; their individual intervals are used only by `bin/run`.

Stop/disable any controller systemd service first. As the intended non-root
account, without sudo:

```sh
"$PREFIX/bin/install-cron" --print --every-minutes 5
"$PREFIX/bin/install-cron" --install --every-minutes 5
crontab -l
```

Preview is the default. `--install` activates future ticks, which can immediately
switch matched devices at the next scheduled time. Repeating installation replaces
only this application's managed block and preserves other jobs. Cron prefixes
must not contain spaces or shell/cron special characters.

Each tick uses `flock` to skip overlap, invokes one cycle with the private state
file, and exits. State persists at `$PREFIX/state/controller.json` with mode
`0600`, including consecutive failures and pending confirmation deadlines.
An unavailable/corrupt/unsafe state file prevents control rather than silently
resetting outage timing. Preserve it for diagnosis before resetting it.

Inspect operation:

```sh
tail -F "$PREFIX/state/cron.log"
```

Logs rotate at approximately 1 MiB, retaining the current file and one previous
file, plus at most one cycle's output. Cron output is redirected so it does not
bypass the two-hour email policy through cron's own immediate mail delivery.
Use the monitoring integration below to detect failed/stale jobs.

Remove scheduling before manual foreground control or switching to systemd:

```sh
"$PREFIX/bin/install-cron" --remove
```

An in-flight cycle may still finish after removal. Wait for it before changing
configuration or starting another control method. Do not delete the persistent
state merely to stop scheduling.

## 4C. Systemd installation

Use this option for a persistent process that reuses provider sessions and respects
each rule's configured interval. Remove any managed cron entry first.

```sh
"$PREFIX/bin/install-service" --user "$(id -un)" --print
sudo "$PREFIX/bin/install-service" --user "$(id -un)"
sudo "$PREFIX/bin/start"
"$PREFIX/bin/status"
journalctl -u airthings-alexa-controller.service -f
```

Unit installation does not start or enable it. Enable boot startup separately:

```sh
sudo systemctl enable airthings-alexa-controller.service
```

To stop and prevent boot startup:

```sh
sudo "$PREFIX/bin/stop"
sudo systemctl disable airthings-alexa-controller.service
```

The installed systemd service uses `$PREFIX/state/controller.json`, preserving
health and confirmation state across restarts just like daemon/cron mode. Default
foreground operation keeps state in memory unless `--state-file` is supplied.
The external monitor retains its own outage history across restarts. The unit
runs as the explicitly selected non-root user. Only the private runtime
state and configuration lock directories are writable exceptions to its existing
filesystem restrictions; configuration and release code remain read-only.

## 5. Enable existing home-server email monitoring

The adjacent home-server repository owns SMTP credentials and change-only email.
Deploy its updated monitoring role alongside this application. In its existing
private group variables, declare exact enabled rule names:

```yaml
monitoring_controller_checks:
  - service: airthings-alexa-controller.service
    rules: [YOUR_ON_RULE_NAME, YOUR_OFF_RULE_NAME]
    max_age_seconds: 900
    # Add only for cron mode, using the actual absolute installed prefix:
    # state_file: /home/SERVICE_USER/.local/opt/airthings-controller/state/controller.json
```

Keep this unit out of `monitoring_services` to avoid immediate stopped-service
email. For systemd, omit `state_file`: fresh active-control events from the current
service invocation establish health. For cron or manual daemon mode, supply `state_file`: the monitor
reads atomic per-rule health records and does not require a running service.
Choose a maximum age longer than the cron cadence or slowest rule interval plus
its cycle timeout. For manual foreground use without `--state-file`, observe the terminal logs;
the systemd journal check does not monitor a process launched by hand.

From the home-server repository, apply the normal monitoring workflow:

```sh
bash bin/run.sh install-monitoring .private/hosts.yml --ask-become-pass
bash bin/run.sh report-monitoring .private/hosts.yml --ask-become-pass
```

Email begins only after two continuous hours of failed control cycles, followed
by one recovery notification after success. Missing/stale evidence starts a
two-hour observation grace period. Healthy checks, short outages and unchanged
faults send no controller email. The existing monitor retries failed SMTP
submissions; no additional SMTP setup belongs in this application.

## Inspect, retry or cancel an unconfirmed command

Persistent pending commands keep their original deadline and suppress identical
automatic writes until confirmation or explicit recovery. Inspect saved state at
any time without provider calls (output contains private device identifiers):

```sh
"$PREFIX/bin/controller" pending --state-file "$PREFIX/state/controller.json"
```

Stop the daemon/systemd service or remove cron scheduling and wait for any active
cycle to finish before changing pending state. The shared application lock rejects
recovery during active control. Back up the state file first:

```sh
cp -p "$PREFIX/state/controller.json" "$PREFIX/state/controller.before-recovery.json"
```

Use the exact `instance` and `device` from inspection. Explicit retry first checks
that the configured switch still matches the saved command and reads reported
state. If already confirmed, it removes pending without a write. Otherwise it
sends exactly one absolute command; status/configuration errors prevent writes.

```sh
"$PREFIX/bin/controller" retry-pending --state-file "$PREFIX/state/controller.json" \
  --instance INSTANCE_NAME --device DEVICE_ID
```

Retry preserves the original confirmation deadline and health history: it does
not restart the two-hour failure-email clock or claim physical confirmation.
Resume the chosen operating mode to observe confirmation and restore healthy
cycles. A failed explicit retry is never automatically resent by this command.

To remove suppression without any provider calls:

```sh
"$PREFIX/bin/controller" cancel-pending --state-file "$PREFIX/state/controller.json" \
  --instance INSTANCE_NAME --device DEVICE_ID
```

Cancellation removes only the selected saved command and preserves health history.
When control resumes, a matching rule can issue a fresh command. It does not turn
the plug off, disable the rule, or itself mark an outage recovered. Cancel also
works for a saved target whose provider was removed from configuration. Keep
backups private; do not edit or delete state merely to silence a failure alert.

## Upgrade and rollback

Remove cron scheduling or stop systemd before upgrading. Back up the private
configuration and, for cron, its state file. Install a newly versioned release
at the same prefix, validate, then restore the chosen operating method. Old
releases remain under `$PREFIX/releases/`; configuration and state are preserved.

To roll back, stop scheduling/control, select the previous verified release through
`$PREFIX/current`, validate compatibility, then restart. If reverting to a version
before strict validation/confirmation support, remove only newly added settings
that it cannot understand and preserve a backup. An older binary must not overwrite
an incompatible state version; keep the saved state for recovery. Neither upgrade
nor rollback implicitly sends an OFF command.
