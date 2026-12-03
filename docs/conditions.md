# Conditions across multiple measurements

An interaction can compare one reading or combine comparisons with nested
`any` (OR) and `all` (AND) groups. Each comparison can select a different device
or loaded plugin. [config/config.example.json](../config/config.example.json)
shows two disabled grouped interactions with placeholder thresholds.

An OR-on rule and an AND-off rule for the same outlet provide a dead band:
turn on when either source exceeds its upper threshold, turn off only when
both sources are below their lower thresholds, and otherwise send no command.
The lower threshold for each source must be below its upper threshold. This
holds the plug's current state in the intermediate band; it does not require
saving an extra software on/off state.

## Configuration format

A comparison contains its own read selection and numeric test:

```json
{
  "read": {
    "plugin": "airthings_reader",
    "source": "REPLACE_WITH_SOURCE_ID",
    "measurement": "radon"
  },
  "operator": "greater_than",
  "value": 0,
  "unit": "pCi/L"
}
```

The threshold above is a placeholder, not an operating recommendation. The
supported operators are `greater_than` and `less_than`, both strict: equality
does not match. Zero is a valid configured threshold, distinguished from an
omitted/null value, which fails validation.

Combine comparisons using exactly one group key:

```json
{
  "condition": {
    "any": [
      {
        "read": {"plugin": "airthings_reader", "source": "REPLACE_WITH_FIRST_SOURCE_ID", "measurement": "radon"},
        "operator": "greater_than",
        "value": 0,
        "unit": "pCi/L"
      },
      {
        "read": {"plugin": "airthings_reader", "source": "REPLACE_WITH_SECOND_SOURCE_ID", "measurement": "radon"},
        "operator": "greater_than",
        "value": 0,
        "unit": "pCi/L"
      }
    ]
  }
}
```

The off interaction uses `all` and `less_than`, with a separately chosen lower
threshold for each source. Set its `write.action` to `turn_off`; the on
interaction uses `turn_on`. Both interactions reference the same writer
instance and destination. Both stay `enabled: false` until automation is ready.

Groups may contain further groups, but each group must be nonempty and contain
only one of `any` or `all`, without comparison/read fields on that group node.
A comparison must reference a loaded plugin, source, and measurement. Its
threshold must be finite; the reported value must be numeric. Strings, Booleans,
nulls and nonfinite numbers are not coerced into usable numeric readings.

The condition unit must exactly match the reading unit. The controller performs
no conversions. For example, the Airthings imperial radon result is normalized
to `pCi/L`; a `Bq/m³` condition against that result fails instead of comparing
incompatible values. Dimensionless comparisons can use an empty unit only when
the reading's unit is also empty.

## Existing single-read configuration

The previous interaction-level `read` and flat `condition` remain valid. A
comparison without its own `read` inherits the interaction-level read:

```json
{
  "name": "legacy-example",
  "enabled": false,
  "interval": "5m",
  "read": {"plugin": "airthings_reader", "source": "REPLACE_WITH_SOURCE_ID", "measurement": "radon"},
  "condition": {"operator": "greater_than", "value": 0, "unit": "pCi/L"},
  "write": {"plugin": "topgreener_writer", "destination": "REPLACE_WITH_DESTINATION_ID", "action": "turn_on"}
}
```

A leaf's explicit read overrides that fallback. This permits mixed-source
comparisons while keeping old single-source configurations compatible. The
older `TestLiveConfiguredReading` diagnostic selects interaction-level reads;
use `bin/plugins read` to inspect individual sources in grouped configurations.

## Evaluation and command behavior

`controller.Controller{Plugins: loaded}` accepts a map of named `api.Plugin`
instances loaded once through `plugins.Load`. Decode the configuration's
`interactions` array into `[]controller.Interaction`.

- `ValidateInteractions(interactions)` checks structure, bounds, and references
  without any plugin I/O.
- `EvaluateInteractions(ctx, interactions)` is a read-only preview. It evaluates
  even disabled interactions, returns named match decisions, and never calls Write.
- `RunInteractions(ctx, interactions)` validates configuration, filters disabled
  interactions, evaluates the enabled batch, then sends matching commands.
  Disabled interactions perform no plugin I/O.
- `RunOnce` still supports the original narrow reader/condition/writer cycle.

Each batch reads every required plugin/source/measurement at most once, reusing
that snapshot across on/off rules. All operands are evaluated, so a failed read
cannot be hidden by an already-true OR or already-false AND branch. Read errors,
unit mismatches, invalid values, or inconsistent returned identifiers abort the
batch before any write.

All decisions are computed before switching. Conflicting matched actions for
the same writer instance and destination reject the batch without writes.
Identical matched commands for that target are coalesced within a batch. Write
errors preserve their cause and are never automatically retried; earlier writes
to other destinations cannot be transactionally undone.

Malformed configuration is rejected before plugin I/O. Limits are 100
interactions per batch, 128 condition nodes per interaction, and tree depth 16.
Names must be nonempty/unique and intervals positive Go durations. Plugin
instances and write destination/action must be configured. Interval validation
records the intended cadence; this library does not schedule jobs.

## Current operating boundary

The evaluator, original cycle, configuration loader, and foreground scheduler
are implemented and tested. See [release setup](release.md) for compiled binaries
and systemd scripts. No service has been installed or started in this setup.

The runner requires a positive `runtime.max_reading_age` before any rule is enabled.
It rejects missing, stale and future sample timestamps before writes. The local
age policy is `1h` (60 minutes) and rules are enabled for the next explicit run.
No process was started when enabling them. There is no persistent
controller state or minimum-switching-interval enforcement beyond the configured
rule cadence. Library callers can set `Controller.MaxReadingAge` explicitly;
zero preserves the original library behavior without an age cutoff.

Every matching enabled cycle sends an absolute command; transition-only writes
are not implemented. A nonmatching cycle sends no command. Provider acceptance
is not physical confirmation, as described in [plugin tools](plugin-tools.md).

The private setup was backed up before replacing its original interaction. No
live switching was performed to configure these rules. Restore that private
backup to return to the earlier flat configuration without changing credentials.

## Earlier condition validation checkpoint (2026-12-02)

This was recorded before release packaging completed the remaining stub
contracts. The full suite now passes; see [release validation](release.md).

- Controller, shared plugin, Airthings, TOPGREENER and CLI regression suites:
  PASS with the race detector. Tests cover OR/AND, strict boundaries, dead-band
  behavior, nested groups, legacy configuration, shared reads, unit/value errors,
  hidden-operand failures, cancellation, command conflicts/coalescing and no retries.
- `go vet ./...`, `git diff --check`, configuration checks, documentation links
  and private-file permissions: PASS. Plugin settings and target destination
  were preserved; both new private interactions remain disabled.
- A read-only live `EvaluateInteractions` preview succeeded using actual readings
  and units. The preview did not call RunInteractions or Write.
- Full repository suite: controller, providers, loader and CLI PASS. Only existing
  stub `TestReaderContract`, `TestConditionContract`, and `TestWriterContract`
  still fail. Those tests were not weakened or skipped.
- Gitleaks v8.30.1 and direct comparison of public files with private values:
  zero findings. Gosec v2.21.4: zero package-loading errors, no new findings;
  existing G101 on the public Airthings token URL constant remains a false positive.
- Govulncheck v1.1.4: 45 distinct called advisories, all in the local Go 1.22.2
  standard library. No application dependencies were added or upgraded.
