# Airthings reader

`HTTPClient` calls the Airthings consumer API. `Reader` exposes it through the
shared `api.Reader` contract. Neither type loads files or environment variables.

The client implements:

- Client-credentials authentication with the read-only
  `read:device:current_values` scope.
- Token reuse, renewal before expiry, and invalidation after an HTTP 401. A
  failed request is returned to the caller; it is not automatically retried.
- Account discovery when exactly one account is available, or explicit selection
  with `account_id`. The discovered account ID is cached for the client lifetime.
- Device discovery, including each device's advertised sensor types.
- Latest readings for any reported numeric sensor type, including pressure,
  temperature, humidity, CO2, VOC, and radon; sensor names come from discovery.
  `radon` remains an alias for `radonShortTermAvg`.
- Bounded sensor pagination, HTTP timeouts, response-size limits, TLS certificate
  validation, and redirect rejection. Errors exclude response bodies and URLs.

Read the exact sensor name advertised by the device, for example
`bin/plugins read pressure --plugin airthings --device DEVICE_ID`. There is no
hardcoded allowlist of readable sensor names. A valid name that is not present
in the selected device's returned samples produces `ErrMeasurementUnavailable`.
Use `device-details` to inspect the device's advertised `sensors` list.

Values and sample timestamps are preserved. Non-radon units are returned exactly
as supplied by the provider, including unfamiliar units; absent units are not
invented. Negative values are allowed where meaningful, such as temperatures.
The configured `metric`/`imperial` selection is still sent to the API, with no
local value conversion. For example, a pressure response may still use `pa`.

For `radonShortTermAvg` and `radonLongTermAvg`, negative values and unknown units
remain invalid; `bq` and `pci` are normalized to `Bq/m³` and `pCi/L`. The `radon`
alias reads the provider's short-term average, not an instantaneous value.
Missing/null samples return `ErrMeasurementUnavailable`, while zero remains a
valid reading. All reads require a valid measurement timestamp. Freshness policy
still belongs to future controller/condition logic.

## Configuration

Copy the root example to `.private/config.json` and replace the Airthings
`client_id` and `client_secret` placeholders in
`plugins.readers.airthings_reader.settings`. Do not use the Airthings login password.
Register a client-credentials application through the Airthings developer portal.

| Setting | Default | Meaning |
| --- | --- | --- |
| `client_id` | Required | Registered API client ID. |
| `client_secret` | Required | Registered API client secret. |
| `account_id` | Discover sole account | Select an account explicitly if multiple accounts are accessible. |
| `unit` | `metric` | `metric` or `imperial`. |
| `request_timeout` | `15s` | Positive Go duration for each HTTP request. |
| `base_url` | `https://consumer-api.airthings.com` | Consumer API URL; HTTPS required. |
| `token_url` | `https://accounts-api.airthings.com/v1/token` | Authentication URL; HTTPS required. |

The example selects imperial units. Leave endpoint overrides absent for normal
use. Secrets remain in the ignored `.private/` directory. The controller and CLI share configuration loading. The CLI and live tests load the
shared configuration and pass typed settings to the plugin. See
[plugin tools](../../../docs/plugin-tools.md) for device listing, details, and
`read MEASUREMENT` commands.

## Tests

From the repository root, run offline tests against local HTTPS test servers:

```sh
go test -v ./src/plugins/airthings
```

Run the explicit live integration test after supplying private credentials:

```sh
go test -tags=integration -run '^TestLiveDevicesAndRadon$' -v -count=1 ./src/plugins/airthings
```

The test lists devices, skips devices without a radon sensor, and reads radon
from each remaining device through the plugin. Missing current samples are
counted as unavailable; API failures fail the test. It reports counts without
printing credentials, device identifiers, names, or household measurements.
An account with no devices or no available radon readings reports zero counts;
this verifies discovery but does not establish successful radon measurement.

For a different file or reader name, pass explicit flags:

```sh
go test -tags=integration -run '^TestLiveDevicesAndRadon$' -v -count=1 ./src/plugins/airthings \
  -args -airthings-config /absolute/path/to/.private/config.json -airthings-reader airthings_reader
```

To read one measurement from the device configured in an interaction:

```sh
go test -tags=integration -run '^TestLiveConfiguredReading$' -v -count=1 ./src/plugins/airthings
```

For a legacy flat interaction, this selects the interaction referencing
`airthings_reader` and uses its
`read.source` and `read.measurement`. It fetches one reading without listing
devices, evaluating conditions, or invoking a writer. It works even when the
interaction is disabled, so the reader can be checked before enabling actions.
Missing samples fail this test. Output prints the configured measurement's value,
units, and measurement timestamp; treat this output as private. If multiple
interactions reference the reader, select one with
`-args -airthings-interaction INTERACTION_NAME`.

For grouped multi-source conditions, use `bin/plugins read radon --plugin
airthings --device DEVICE_ID` for each source; the configured-reading test
selects only legacy interaction-level reads.

The live test is excluded unless the `integration` build tag is supplied. It is
not skipped when requested: absent credentials or connection failures fail it.
It uses the account's API quota and performs no device writes.

## API references

- [Consumer OpenAPI specification](https://consumer-api.airthings.com/openapi.yaml)
  defines `/v1/accounts`, `/v1/accounts/{accountId}/devices`, and
  `/v1/accounts/{accountId}/sensors`.
- [Authorization](https://consumer-api-doc.airthings.com/docs/api/authorization)
  defines the client-credentials token exchange and scope.
- [Getting started](https://consumer-api-doc.airthings.com/docs/api/getting-started)
  describes application registration and consumer usage.

The implementation targets this account-scoped consumer API, rather than the
older business `/v1/devices` endpoints. Authentication and wire-format tests use
synthetic fixtures based on the published consumer contract. A successful live
test is still needed to verify an individual account and device setup.


## Common loaded-plugin contract

`NewPlugin(Config, transport)` provides `api.Plugin`; the compiled-in loader in
`src/plugins/` constructs it from selected JSON settings. Device listing/details
and `ReadMeasurement` are implemented by this plugin, reusing the existing reader.
`Write` returns an error matching `api.ErrNotImplemented` without provider access.
The existing `NewClient`, numeric `Reader.Read`, and configuration shape remain
unchanged. The tool does not infer operations from a reader/writer role.
