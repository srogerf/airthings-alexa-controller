# In-memory contract implementations

Package `stub` supplies configurable readers, conditions, and writers that return
preset results/errors and record calls. It supports development and contract
tests without credentials, network access, or real devices.

Instances are intended for sequential use. This package is not registered as a
production provider by the plugin loader.
