# Application source

- `main.go` is the unified release binary entry point.
- `application/` assembles configured plugins and schedules serialized cycles.
- `config/` owns shared bounded JSON loading, instance selection and runtime policy.
- `controller/` evaluates flat/compound rules through the shared root `api/`.
- `plugins/` loads compiled-in provider implementations of `api.Plugin`.
- `logging/` writes private rotating logs with bounded backup retention.
- `tools/` implements reusable plugin commands; `plugin-tools/` retains the old
  standalone development entry point.

See [architecture](../docs/architecture.md), [plugin tools](../docs/plugin-tools.md),
[compound conditions](../docs/conditions.md), and [release setup](../docs/release.md).
Provider packages receive typed settings rather than loading application files.

`go test -race ./...` covers the complete application and its synthetic fixtures.
