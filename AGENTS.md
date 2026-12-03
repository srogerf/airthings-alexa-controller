## Repository Identity

This is the public `airthings-alexa-controller` repository.

- The local checkout directory should match the GitHub repository name.
- `origin` must be `git@github.com:srogerf/airthings-alexa-controller.git`.
- Before any push, fetch, or remote reconfiguration, run `git remote -v` and
  confirm the target is this repository.
- Do not infer a remote target from a branch's upstream alone; verify the
  remote URL before every remote write.
- Treat all committed content as public. Keep local credentials and private
  operational configuration outside version control.

## Repository Session Start

Launching Codex with this checkout as the current working directory starts a
repository work session. Immediately complete this required orientation; do
not wait for a separate implementation request, a request to inspect code, or
another indication that repository work is about to begin. Complete it before
answering repository questions or taking any other repository action, so the
workspace is ready for development and operational guidance.

1. Read the root `README.md` and every current file under `docs/`, when that
   directory exists. This is a required full-project review, not a search only
   for terms that appear in the immediate request.
2. Before working in a specific area, read its relevant README, local
   documentation, and existing tests.
3. Inspect the current implementation and search for existing patterns before
   adding code or abstractions.
4. State the affected files, intended behavior, assumptions, and validation
   plan before making a non-trivial change.
5. Do not include unrelated cleanup, broad refactors, dependency upgrades, or
   formatting-only changes unless explicitly requested.

## Local Documentation

- Read nearby `README.md` and `RULES.md` files for the area being changed.
- Treat those files as project guidance unless the user explicitly overrides
  them.
- When documentation conflicts, prefer the more local guidance and ask for
  direction if the conflict is material.

## Commit Conventions

- Before creating a commit, inspect recent history and follow the established
  repository convention.
- When the user requests a milestone commit, find the latest `milestone N:`
  commit and use the next integer.
- Use the format `milestone N: short description`; never create an unnumbered
  `milestone:` commit.
- When a patch to an existing milestone is requested, use
  `milestone N patch P: short description`, incrementing the patch number for
  that milestone. A patch does not advance the milestone number.

## Database Change Rules

- Use forward-only, backward-compatible migrations.
- Do not rename or drop a database field in the same release that stops using
  it.
- Require explicit approval and a recovery plan for destructive schema or data
  operations.
- Keep application code compatible with old and new schema versions during a
  rollout where practical.

## High-Risk Change Procedure

For migrations, public APIs, authentication, permissions, infrastructure, CI,
or dependencies:

1. Confirm explicit authorization before implementation.
2. State the affected systems, compatibility impact, and rollback approach.
3. Add relevant integration or contract coverage.
4. Run the applicable security and validation checks, and report exact results.

## Engineering Standards

### Design and Architecture

- Prefer extending an existing well-factored module over creating a parallel
  implementation.
- Before adding a utility, service, hook, helper, or abstraction, search for
  an existing equivalent and reuse or improve it where appropriate.
- Do not duplicate business rules, validation, authorization, serialization,
  or error handling across modules.
- Keep dependencies flowing inward: UI/controllers may call application
  services; application services may call domain/data adapters; lower layers
  must not import UI or transport-layer code.
- Do not introduce a new framework, architectural pattern, or dependency
  without explicit approval.
- New behavior belongs near the existing owner/module, not in a generic
  `utils`, `helpers`, or `common` dumping ground.
- Prefer explicit names and simple composition over clever abstractions.

### Size and Complexity

These are review thresholds, not goals to game:

- A function should normally be under 50 lines.
- A file should normally be under 500 lines.
- A module should have one clear responsibility.
- Avoid functions with more than 4 parameters; use a named options object
  when more context is required.
- Avoid nested conditionals deeper than 3 levels; extract a named decision
  or use guard clauses.
- Do not split cohesive logic solely to meet a line-count threshold.
- If a threshold is exceeded, explain why in the PR or refactor the design.

### Tests

- No production-code change is complete without relevant automated tests.
- A bug fix must include a regression test that fails before the fix.
- New business logic requires unit tests for normal, boundary, and error cases.
- API changes require contract/integration tests.
- Changes to authorization require allow and deny tests.
- Database changes require migration and rollback/recovery tests where practical.
- For asynchronous, cross-module, or user-visible assertions, provide an
  explicit failure message that names the expected behavior and likely missing
  feature. Do not add boilerplate messages to self-evident local checks.
- Do not weaken, delete, skip, or mark tests flaky to make CI pass without
  explicit approval.
- Do not claim test coverage based only on compilation, linting, or manual use.

### API Design

- Preserve backward compatibility unless the task explicitly authorizes a
  breaking change.
- Validate all external input at the API boundary.
- Return stable, documented error shapes and error codes.
- Do not expose internal stack traces, database details, identifiers, or
  implementation types in API responses.
- Paginate list endpoints and set explicit limits.
- Make write operations idempotent where retries are plausible.
- Document authorization requirements, request/response schemas, and
  compatibility impact for changed endpoints.
- Generate or update API schema/contract artifacts when the repository uses them.

### Security

- Never add secrets, access tokens, private keys, credentials, or production
  data to source, tests, fixtures, logs, prompts, or documentation.
- Use parameterized queries; never construct database queries from untrusted input.
- Validate and authorize every state-changing request on the server.
- Do not rely on client-side authorization for access control.
- Escape or sanitize untrusted content in the output context where it is used.
- Pin new dependencies to approved versions and justify new dependencies.
- Run the repository's secret scan, dependency vulnerability scan, and static
  security scan for relevant changes.
- Treat changes to auth, permissions, cryptography, CI, infrastructure, and
  dependency manifests as high-risk changes requiring specialist review.

### Error Handling and Observability

- Return actionable errors to callers without leaking sensitive internals.
- Log failures with useful context, but never log secrets or personal data.
- Preserve correlation/request IDs where the system supports them.
- Add metrics, audit events, or structured logs for important new workflows.
- Do not silently swallow errors or replace them with misleading success values.
