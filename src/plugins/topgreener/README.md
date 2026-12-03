# TOPGREENER writer

This plugin implements `api.Writer` for Tuya-compatible TOPGREENER plugs using
Tuya Cloud OpenAPI or the US TOPGREENER OEM mobile API. It supports `turn_on`
and `turn_off`, as well as read-only inspection. It does not use Alexa or
provide LAN control.

TOPGREENER's [TGWF115PQM manual](https://topgreener.com/technical%20support/Manuals/TGWF115PQM%200207180121-03.pdf)
identifies Tuya hardware and Smart Life compatibility. That is evidence for this
integration path, not proof that every TOPGREENER model and app account can use
it. The Cloud client requires project linking and authorized APIs. The verified
mobile connection instead authenticates the existing TOPGREENER app account.

## TOPGREENER app account (mobile client)

`MobileClient` implements the existing writer boundary using the TOPGREENER app
account, without a Tuya developer project. Supply typed `MobileConfig` to
`NewMobileClient`, then inject it into `Writer.Client`. Authentication, device
discovery, reported status, and explicit one-shot on/off commands have passed
live verification. The operator confirmed the on command worked; reported
status confirmed both on and off. The OEM protocol is reverse engineered and
may change independently of this repository.

Application wiring must pass `settings.mobile` from the configuration example
to this constructor. `NewClient` remains the Cloud constructor and rejects
non-nil mobile settings to prevent silently selecting the wrong authentication
path. For Cloud
mode, omit `mobile`. The CLI can load selected settings; the controller loader and runner are included in the release.

## Verified setup sequence

See [Getting TOPGREENER credentials](../../../docs/topgreener.md) for APK inspection,
native signing-material recovery, and private configuration steps.

1. Pair the intended plugs with the existing TOPGREENER app account. The verified
   route uses the US account and OEM mobile endpoint, without creating a Tuya
   developer project or changing the account password.
2. Obtain the matching TOPGREENER Android APK and inspect it privately. Recover
   its package name, app version, TTID, app client ID, app secret, certificate
   fingerprint, and native signing material. The signing material requires
   inspection of `libthing_security.so` and its bitmap resource, not just the
   app account credentials. Keep the APK, extracted resources, derived values,
   and tooling output under ignored/private storage. APK versions can differ;
   use one matching set of metadata and signing material.
3. Populate `plugins.writers.topgreener_writer.settings.mobile` in
   `.private/config.json` using the fields below. The public template now shows
   only mobile settings. Values recovered for the mobile app are distinct from
   Tuya Cloud project credentials; no Cloud placeholders are needed in this
   writer instance.
4. Generate and save `device_id` once. This identifies the controller as an app
   client; it is separate from the destination plug's ID. Reuse it across runs.
5. Run the read-only `TestLiveMobileDevices` diagnostic below. It authenticates
   and checks the account's devices without issuing a switching command.
   Identify the intended plug explicitly from private account inventory; the
   public diagnostic prints counts and numeric DP candidates, not device names
   or identifiers. Never choose a destination from list order alone.
6. Set the interaction's `write.destination` to the verified device ID and
   `settings.mobile.switch_dp` to its verified Boolean outlet DP. A blank DP
   intentionally prevents writes. DP `1` was verified on the tested outlet;
   other devices still require inspection. Use `write.plugin` =
   `topgreener_writer` and the explicit action `turn_on` or `turn_off`.
7. Validate any physical switching as an explicitly requested one-shot action.
   Send a single command, then read status until the change appears within a
   bounded interval. The successful on command initially returned stale OFF
   status; a later read showed ON without resending it. The off command was
   also accepted and reported OFF. Operator observation and reported status
   are separate evidence.
8. Keep the interaction disabled until thresholds/freshness policy are chosen
   and the release runner is deliberately deployed. Saving credentials and a
   destination sends no commands and does not start the service.

Back up private configuration before changing it. Roll back by restoring that
private copy; preserve the existing stable app identity. Never commit an APK,
account password, signing value, device identifier, or local inventory.

### Mobile settings

Mobile settings are all private:

| Setting | Meaning |
| --- | --- |
| `device_id` | Required stable 32-character lowercase hexadecimal app identity. Generate once and persist; this is separate from the plug ID. |
| `email`, `password` | Existing US TOPGREENER account credentials. |
| `package_name`, `app_ttid`, `app_version` | Metadata from the matching TOPGREENER app. |
| `client_id`, `app_secret`, `super_secret`, `app_certhash` | Matching private OEM app signing material; these are not Cloud project credentials. |
| `switch_dp` | Explicit numeric outlet data-point ID. Leave blank for inspection; writes fail while unset. |
| `request_timeout` | Positive Go duration, default `15s`, per HTTP request. |

Generate an app identity once with `python3 -c 'import secrets; print(secrets.token_hex(16))'`
and save it in private settings. Reusing it avoids presenting a new app identity
on every client construction. Logins can still trigger TOPGREENER security
notifications; session tokens are kept only in memory. A restart requires login.
The client never persists account credentials, tokens, or device-local keys.

`Discover` returns device and home-group IDs and optional display names; other
account metadata and local keys are discarded. The CLI lists IDs/names and omits
home-group IDs from output. `Status` verifies the destination is in the account
and reads the device's reported `dataPointInfo.dps`. Status codes are numeric DP
IDs, unlike Cloud function names. `Execute` requires an explicitly configured
`switch_dp` and a Boolean reported value, then sends exactly one absolute on/off
command. A Boolean candidate does not establish that a DP is writable or controls
the intended outlet: select the DP from device-specific evidence. Neither the
client nor the live test chooses a plug or a switch automatically.

The mobile client uses a serialized cached session, signed form requests, the
current RSA login challenge, and OEM SDK metadata. A provider rejection clears
the cached session for the next operation; it never retries the failed operation.
Only recognized error codes and HTTP statuses escape in errors. HTTP requests
have bounded responses, timeout, certificate validation, and redirect rejection.
Login routing accepts only the explicit supported US API hosts.

The protocol requires legacy MD5 password/body digests and RSA PKCS1 v1.5 password
encryption inside validated HTTPS. Those algorithms are protocol compatibility
requirements, not choices for new credential storage or general encryption.

The APK's `pqdppqd.pdqppqb` encodes `dps` as a JSON string for
`thing.m.device.dp.publish` version 1.0. Status uses `thing.m.device.get` version
4.1. Synthetic tests cover both wire contracts and the live nested status format.
Authentication and signing were also cross-checked against the upstream
[mobile client implementation](https://github.com/thekoma/aventproxy/blob/main/custom_components/philips_avent/api.py).
No extracted signing material is included in source or fixtures.

### Protocol details that made login work

The US endpoint is `https://a1-us.iotbing.com/api.json`. Successful login required
matching the APK's request protocol, rather than changing valid user credentials:

- Obtain the challenge with `thing.m.user.username.token.get` version `2.0`,
  `countryCode=1`, `username=email`, and `isUid=false`. Then submit
  `thing.m.user.email.password.login` version `3.0`.
- Prefer the challenge's base64 SPKI `pbKey`; use validated decimal RSA fields
  only when that field is absent. Selecting the older token/key combination
  previously produced misleading password errors.
- Send the lowercase MD5 password digest encrypted with RSA PKCS1 v1.5, encoded
  as hexadecimal. Include the challenge token and JSON-encoded login `options`
  with `group=1` and an initially empty `mfaCode`.
- Use form-encoded requests, UUID v4 request IDs, the matching SDK User-Agent,
  `channel=oem`, SDK/device-core version `5.5.0`, `nd=1`, and custom-domain
  support metadata. Missing OEM/SDK metadata previously produced server errors.
- Include native `chKey` in the signed parameter allowlist. It is derived from
  HMAC-SHA256 of the package/certificate combination with the app client ID,
  selecting lowercase hexadecimal characters `[8:16]`. Request signing also
  needs the privately extracted bitmap key and app secret. Sign the SDK's
  permuted MD5 digest of `postData` while transmitting the original JSON.
- Use the home's `groupId` as `gid`, rather than its separate location `id`.
  The verified group-device listing uses version `2.1`. Device status version
  `4.1` returns values under `dataPointInfo.dps`.
- Publish the explicitly selected Boolean DP through version `1.0` with `dps`
  encoded as a JSON string. Require both `success: true` and Boolean
  `result: true`; treat reported-state confirmation as a separate step.

The initial native signing derivation was checked with synthetic ARM64 execution;
signature vectors were independently calculated with Python's standard library.
Only synthetic values belong in protocol tests.

### Login alerts and session lifetime

TOPGREENER sent "unknown device logged in" alerts during successful diagnostics.
Repeated diagnostic processes each authenticated separately. A stable app identity
is now configured and has also been used successfully for live discovery and
switching; alerts still occurred with that identity. Reusing the ID does not
suppress new-login notifications. Reuse a `MobileClient` instance for its cached
session instead of constructing a new client for each polling cycle. Sessions
are not persisted to disk; a process restart logs in again.

### Read-only verification

Read-only live verification using application settings:

```sh
go test -tags=integration -run '^TestLiveMobileDevices$' -v -count=1 ./src/plugins/topgreener
```

This authenticates, enumerates the account's devices, and logs only counts and
numeric Boolean DP candidates. It never calls `Execute` or changes plug state.
The interaction may remain disabled, its destination may remain a placeholder,
and `switch_dp` may remain blank. Keep live login checks deliberate because they
can produce account security notifications.

## Tuya Cloud API and authentication

Create a Smart Home cloud project in the [Tuya Developer Platform](https://platform.tuya.com/).
Obtain its Access ID and Access Secret, authorize the required API services, and
link the app account containing the plug. Use the data center that serves the
account. OEM app linking availability depends on the app; see
[Tuya account linking](https://support.tuya.com/en/help/_detail/Kahgo5wqj4f2y).
Check the API service subscription/trial terms in the project before relying on
continued cloud access; this implementation does not establish free entitlement.

The client uses these documented operations:

| Operation | Endpoint |
| --- | --- |
| Obtain access token | `GET /v1.0/token?grant_type=1` |
| Inspect supported commands | `GET /v1.0/iot-03/devices/{device_id}/functions` |
| Inspect reported status | `GET /v1.0/iot-03/devices/{device_id}/status` |
| Send an absolute on/off command | `POST /v1.0/iot-03/devices/{device_id}/commands` |

Requests follow Tuya's HMAC-SHA256 cloud-authorization signing scheme. Device
calls include an access token; the client caches it and renews it before expiry.
Token rejection invalidates the cache for the next operation. Requests, especially
writes, are never automatically retried. No local credential or token files are
read or written by the plugin.

References: [signing](https://developer.tuya.com/en/docs/iot/new-singnature?id=Kbw0q34cs2e5g),
[token API](https://developer.tuya.com/en/docs/cloud/6c1636a9bd?id=Ka7kjumkoa53v),
[functions](https://developer.tuya.com/en/docs/cloud/3ac29198c9?id=Kag2ybepz3arq),
[status](https://developer.tuya.com/en/docs/cloud/1ef1a3044b?id=Kconf2usgnfwo),
[commands](https://developer.tuya.com/en/docs/cloud/e2512fb901?id=Kag2yag3tiqn5).

## Tuya Cloud configuration (alternate)

Use `plugins.writers.topgreener_writer` in `.private/config.json`, following the
public example in `config/config.example.json`. Use implementation `topgreener`.
For Cloud mode, replace the mobile settings object with the following settings
and supply project credentials privately; do not retain a `mobile` key:

```json
{
  "client_id": "REPLACE_WITH_TUYA_ACCESS_ID",
  "client_secret": "REPLACE_WITH_TUYA_ACCESS_SECRET",
  "base_url": "https://openapi.tuyaus.com",
  "switch_code": "",
  "request_timeout": "15s"
}
```

| Setting | Meaning |
| --- | --- |
| `client_id` | Tuya project Access ID, required. |
| `client_secret` | Tuya project Access Secret, required. |
| `base_url` | Required HTTPS origin for the project's data center. The example uses `https://openapi.tuyaus.com`; change it if your project uses another data center. |
| `switch_code` | Supported Boolean function controlling the intended outlet, such as `switch` or `switch_1`. Leave empty for initial read-only inspection; writes require it. |
| `request_timeout` | Positive Go duration; defaults to `15s`. |

The interaction's `write.plugin` references `topgreener_writer` and
`write.destination` contains the Tuya device ID. Its `write.action` is `turn_on`
or `turn_off`. Device IDs and switch codes are configuration, not constants in
controller code. A device ID from Alexa is not necessarily the Tuya device ID.

The caller supplies typed `Config` to `NewClient` and injects the resulting
`HTTPClient` into `Writer`. The plugin does not independently read config files
or environment variables. The compiled-in loader in `src/plugins/` constructs `api.Plugin` for the CLI;
controller configuration loading is shared with the release runner. The integration test owns loading the private application config.

## Cloud behavior and error handling

Before writing, the client checks the destination's supported functions and
requires the configured code to be Boolean. Unsupported actions, absent switch
configuration, malformed responses, authentication failures, rejected commands,
and provider errors return errors. Only `success: true` with Boolean
`result: true` counts as command acceptance. Acceptance does not prove physical
power changed; cloud status is also a reported value, not an independent check.

HTTP responses are limited to 1 MiB. HTTPS certificate validation, a bounded
request timeout, and redirect rejection are enabled. Errors expose HTTP status
or bounded numeric Tuya error codes, not raw vendor messages, URLs, identifiers,
response bodies, tokens, or credentials. `context.Canceled` and
`context.DeadlineExceeded` remain identifiable with `errors.Is`.

## CLI tools

Use `bin/plugins` for listing, details, status reads, and explicit on/off commands.
See [plugin tool usage](../../../docs/plugin-tools.md). Each command creates a new
session and can generate an app login alert.

## Tests

Run offline writer and HTTP protocol tests:

```sh
go test -v ./src/plugins/topgreener
go test -race ./src/plugins/topgreener
```

Tests use synthetic data and local HTTPS servers. Fixed signature vectors were
calculated independently with Python's standard-library HMAC implementation.
Tests cover on/off commands, supported-function validation, authentication and
renewal, token rejection, provider failures, malformed responses, response limits,
TLS, redirects, cancellation, timeouts, and concurrent token reuse.

For the alternate Cloud client, configure project credentials and the
interaction's Tuya device ID, then run its read-only live diagnostic:

```sh
go test -tags=integration -run '^TestLiveConfiguredDevice$' -v -count=1 ./src/plugins/topgreener
```

It inspects supported Boolean command codes and counts reported status fields.
It never invokes `Writer.Write` or `HTTPClient.Execute`, regardless of the
interaction's action or enabled flag. It fails if configuration or API access is
missing. It does not print credentials, device IDs, names, or status values.
Select another interaction with `-args -topgreener-interaction INTERACTION_NAME`.
Other selectors are `-topgreener-config` and `-topgreener-writer`.

Default and integration tests do not switch real devices. Explicit private
one-shot diagnostics have verified live on/off commands; running them again
would send another command and is not a read-only validation step. The mobile
client additionally has synthetic coverage for allow/deny authentication, stable app identity,
session reuse and invalidation, concurrent login, home ownership checks,
on/off commands, malformed nested status, and untrusted login routing. The full
repository suite now passes, including the original in-memory stub contracts.

## Earlier plugin validation checkpoint (2026-12-02)

This checkpoint preceded release packaging; the previously unfinished stub
contracts are now implemented and the full suite passes. See
[release validation](../../../docs/release.md#release-validation-2026-12-02).

Implementation checks below were recorded during plugin integration. The later
documentation/configuration update additionally passed JSON validation, offline
typed client/writer construction, target and DP mapping, disabled-interaction
checks, preservation of reader/rule settings, private-file permission checks,
and a fresh Gitleaks scan with zero findings. That update made no live requests.

- `go test -race -timeout 60s ./src/plugins/topgreener`: PASS, including synthetic
  authentication, stable app identity, discovery, status, and writer contracts.
- `go vet ./...` and `git diff --check`: PASS.
- Read-only live diagnostics: PASS for initial discovery/status and later
  discovery of an additional plug using the stable app identity. The selected
  outlet reported 11 fields and Boolean DP candidate `1`.
- Explicit live switching: one ON command accepted, followed by reported ON
  after an initially stale OFF read; the operator confirmed it worked. One OFF
  command accepted and subsequently reported OFF. These are completed manual
  integration checks, not automatic coverage of physical appliance state.
- `go test -timeout 60s ./...`: Airthings and TOPGREENER PASS; existing
  `TestControllerCycle`, `TestReaderContract`, `TestConditionContract`, and
  `TestWriterContract` still fail in src/controller/stub packages as documented.
- Gitleaks v8.30.1: zero findings in the current public working tree, including
  untracked source. Private account and device credential values were also
  compared against public files with zero matches. Private files were excluded.
- Gosec v2.21.4: zero package-loading errors, one existing G101 finding on the
  public Airthings token endpoint constant (`src/plugins/airthings/client.go:20`),
  which is an endpoint rather than a credential. Three narrowly scoped MD5
  annotations document mandatory OEM protocol compatibility (G401/G501).
- Govulncheck v1.1.4: 45 distinct called vulnerability advisories, all in the
  local Go 1.22.2 standard library. The module has no third-party dependencies.
  Toolchain remediation and independent specialist security review remain
  outstanding before deployment; this change does not upgrade dependencies.

The signed parameter builder keeps version-specific metadata and signing order
in one routine for protocol review, exceeding the usual 50-line guideline.
The existing Tuya Cloud client and writer interface remain compatible. Reverting
mobile integration or selecting Cloud configuration rolls back the code path;
private settings were backed up before mobile settings were added. The controller
is not deployed and the interaction remains disabled.


## Common loaded-plugin contract

`NewPlugin(Config, transport)` wraps the selected mobile or Cloud client as an
`api.Plugin`; `src/plugins.Load` handles construction from selected JSON settings.
Tools use `ListDevices`, `DeviceDetails`, `ReadMeasurement`, and `Write` on that
interface. Inventory/status conversion lives here rather than in the CLI.
TOPGREENER supports reads of reported status as well as writes; unsupported
Cloud discovery returns an error matching `api.ErrNotImplemented`.
The existing `NewClient`, `NewMobileClient`, and `Writer` remain available.
