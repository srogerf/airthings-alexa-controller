# Private rotating file logs

Package `logging` provides a bounded file writer for controller JSON logs. It
rotates before a write exceeds the configured size and retains a fixed number
of numbered backups. Each file can exceed the size threshold by one oversized
record so JSON records stay intact.

Files and their directory must be private and owned by the current account.
The CLI creates the writer; application telemetry continues using `slog` without
knowing how its output is stored. Rotation does not affect controller decisions.
