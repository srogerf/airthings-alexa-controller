# Application configuration

Package `config` loads bounded, strict application JSON and represents named
plugin instances, interactions, and runtime policies. It validates instance
declarations, selects instances, and validates duration settings.

`File.PluginInstances` returns the validated declarations across readers and
writers. Application assembly consumes these declarations and constructs clients;
configuration has no dependency on the provider loader or concrete providers.

Callers choose the configuration file; providers receive typed settings and do
not read files themselves. Populated credentials and device settings belong in
ignored private configuration. See the [example](../../config/config.example.json).
