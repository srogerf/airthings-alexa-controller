# Standalone plugin CLI

This `main` package retains the standalone development entry point for plugin
commands. It sets up cancellation, delegates to `src/tools`, and reports errors
with a nonzero exit status.

The unified executable in `src/main.go` also exposes these commands. Prefer
`bin/plugins` for normal source or installed-release use; see
[plugin tool usage](../../docs/plugin-tools.md).
