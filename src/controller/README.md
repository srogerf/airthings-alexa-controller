# Rule controller

Package `controller` evaluates single-reading or nested any/all conditions and
executes matching enabled interactions. It validates rule structure, units,
measurement identity, and freshness, shares readings within a batch, and rejects
conflicting commands before writing.

It depends on the shared `api` contracts rather than concrete providers.
Scheduling, telemetry, and persistent state belong to `application/`.
See [condition configuration](../../docs/conditions.md).
