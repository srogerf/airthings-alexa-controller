# Reusable plugin commands

Package `tools` implements device listing, device details, measurement reads,
and explicit on/off commands through `api.Plugin`. It parses and validates CLI
arguments, selects a configured instance, applies operation timeouts, and emits
JSON results or errors.

Both executable entry points reuse this package. Provider-specific behavior
belongs in `plugins/`; configuration loading belongs in `config/`.
See [plugin tool usage](../../docs/plugin-tools.md).
