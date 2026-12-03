# Shared API

Package `api` defines provider-independent reader, condition, writer, and loaded
plugin contracts. It also owns request, reading, device, and status data types.
The optional `CommandInspector` describes valid commands and expected state
without network access. This package has no provider or application dependencies.
