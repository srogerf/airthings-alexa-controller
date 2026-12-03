# Getting TOPGREENER credentials

This project’s verified connection uses the existing **US TOPGREENER app
account** and the app’s OEM mobile API. It does not require a Tuya developer
project. The writer needs both the account email/password and signing material
from the matching TOPGREENER Android app.

The local `.private/config.json` is already populated. Recovering APK signing
material again is only necessary if those values are lost or a different app
version requires new material. Keep setup artifacts in the project’s ignored
`tmp/` directory; keep runtime configuration in `.private/config.json`.

## What to obtain

All fields below belong in
`plugins.writers.topgreener_writer.settings.mobile`:

| Setting | Where it comes from |
| --- | --- |
| `email`, `password` | The existing TOPGREENER app account. Use the same account that owns the intended plug. |
| `package_name` | The Android APK manifest/package metadata. |
| `app_version` | The APK’s version name. |
| `app_ttid` | The OEM TTID passed by the app when it initializes the Thing/Tuya SDK. |
| `client_id` | The app’s SDK client ID, recovered from its initialization/configuration. This is not a Tuya Cloud project Access ID. |
| `app_secret` | The matching app SDK secret, recovered from app initialization/native configuration. |
| `app_certhash` | The APK signer certificate’s SHA-256 fingerprint, formatted as uppercase hexadecimal byte pairs separated by colons, matching the SDK. Do not use the APK file’s SHA-256 hash. |
| `super_secret` | The additional signing material recovered through the native library and bitmap resource; see below. |
| `device_id` | A locally generated, persistent 32-character lowercase hexadecimal identifier for this app client. It is not a plug ID. |
| `switch_dp` | The explicitly verified numeric Boolean outlet data point. Leave blank during credential/discovery setup. |
| `request_timeout` | A positive Go duration, for example `15s`. |

Do not post the recovered values, account credentials, APK, native dumps, or
private device inventory in issues, commits, or this guide.

## Recover the app signing material

### 1. Preserve a matching APK and its identity

Obtain the APK for the TOPGREENER Android app used with the account, preferably
from the installed app or its trusted distribution source. With Android
platform tools and a connected, authorized Android device, `adb shell pm path
PACKAGE_NAME` lists the installed APK paths; `adb pull REMOTE_APK LOCAL_APK`
copies a selected APK. Replace these labels with the actual package and paths.
If the installation has split APKs, preserve the relevant splits too.

Store the original privately before decoding it. Do not re-sign it or mix a
certificate from one build with resources/native libraries from another.
Example preparation, run from the repository root:

```sh
mkdir -p tmp/topgreener-credentials .private
chmod 700 tmp/topgreener-credentials .private
# Place the original APK at tmp/topgreener-credentials/topgreener.apk.
```

With Android build tools and Apktool available, capture metadata and decode it:

```sh
aapt dump badging tmp/topgreener-credentials/topgreener.apk \
  > tmp/topgreener-credentials/package.txt
apksigner verify --print-certs tmp/topgreener-credentials/topgreener.apk \
  > tmp/topgreener-credentials/certificate.txt
apktool d tmp/topgreener-credentials/topgreener.apk \
  -o tmp/topgreener-credentials/decoded \
  > tmp/topgreener-credentials/apktool.log 2>&1
```

These are tool prerequisites, not repository dependencies or installation
commands. Use a new output directory when preserving an earlier decode.
Convert the signer certificate’s SHA-256 digest to the fingerprint format in
the table; record package name and version name from the APK metadata.

### 2. Trace SDK initialization and request signing

Inspect the decoded manifest, resources, and DEX/smali code. A Java decompiler
such as JADX can complement Apktool’s resource and smali output. Useful entry
points in the APK examined for this setup were:

- `SmartApplication`: app/SDK initialization and the associated metadata.
- `ThingApiParams` and `ThingApiSignManager`: request fields and signing rules.
- `pqdbppq.smali`: native-security integration.
- Resource names `thingDuckEye`, `thingDuckFood`, and `thingDuckSize`.
- `libthing_security.so` and the bitmap asset `t_s.bmp`.

Search for matching filenames without printing recovered values to shared logs:

```sh
rg --files --hidden --no-ignore tmp/topgreener-credentials/decoded \
  | rg 'SmartApplication|ThingApiParams|ThingApiSignManager|pqdbppq|libthing_security|t_s\.bmp'
rg -l --hidden --no-ignore 'thingDuckEye|thingDuckFood|thingDuckSize' \
  tmp/topgreener-credentials/decoded
```

Trace how initialization supplies `client_id`, `app_secret`, and `app_ttid`,
and how the native code combines the package, signer certificate, resources,
and bitmap into its signing material. Preserve recovered values in private
JSON, not in public source code.

### 3. Recover the bitmap/native signing component

The account password and a visible app client ID were insufficient. This setup
also required reverse engineering the ARM64 native security library and its
bitmap-based key material. The resulting extra signing component maps to
`super_secret` in this project’s `MobileConfig`.

In the examined build, native `getChKey` was at `0x75ec` and `init` at `0x53a8`.
Those offsets and obfuscated class names are build-specific clues, not a
portable extraction algorithm. The native `getChKey` behavior was independently
checked with synthetic ARM64 execution using Unicorn and JNI/libc stubs.

The confirmed relationships were:

```text
chKey = lowercase_hex(HMAC_SHA256(
    key = client_id,
    message = package_name + "_" + certificate_fingerprint
))[8:16]

request_hmac_key = package_name + "_" + certificate_fingerprint
                   + "_" + extracted_bitmap_key + "_" + app_secret
```

Here `extracted_bitmap_key` is the configured `super_secret`. `chKey` is derived
by the client and is not a separate configuration field. The native extraction
step was manual analysis; this repository does not ship a general-purpose
credential extractor. Merely decoding the APK or hashing the bitmap does not
reproduce that step.

For this checkout, earlier APKs, extraction state, and a recovered mobile-settings
JSON were retained under an ignored `tmp/topgreener-setup-*` directory. Find
those local recovery files without printing their contents:

```sh
rg --files --hidden --no-ignore tmp \
  | rg '/(topgreener-mobile\.json|topgreener-extraction-state\.json|topgreener\.apk)$'
```

The archived mobile JSON predates the final runtime setup; preserve the current
stable `device_id`, selected destination, and `switch_dp` in
`.private/config.json`. The archive is optional local recovery material, not
something a fresh clone will contain.

## Save credentials in the writer configuration

Start from [config/config.example.json](../config/config.example.json) on a new
checkout, or edit the existing private configuration without replacing it:

```sh
mkdir -p .private
chmod 700 .private
cp --update=none config/config.example.json .private/config.json
chmod 600 .private/config.json
vi .private/config.json
```

Fill the `settings.mobile` fields from the table. For a new setup, generate an
app identity **once**, save it as `device_id`, and keep reusing it:

```sh
python3 -c 'import secrets; print(secrets.token_hex(16))'
```

Do not regenerate an identity that is already configured. Keep `switch_dp`
blank and the interaction disabled during initial inspection. The mobile
writer instance does not need sibling Cloud `client_secret`, `base_url`, or
`switch_code` fields. Application wiring supplies `settings.mobile` to
`NewMobileClient`, then injects that client into `Writer.Client`.
`NewClient` is the separate Cloud constructor and rejects mobile settings.
The CLI loads individual plugin settings; the controller loader and foreground runner are also implemented. See [plugin tools](plugin-tools.md)
for device listing, details, reads, and explicit on/off commands.

## Validate without switching a plug

From the repository root:

```sh
go test -tags=integration -run '^TestLiveMobileDevices$' -v -count=1 ./src/plugins/topgreener
```

This uses the saved credentials, authenticates, discovers the account’s plugs,
and reads reported status. It never calls `Execute` or sends a switching
command. Its output contains counts and numeric Boolean DP candidates, not
names, device IDs, credentials, or tokens.

A successful fresh login may produce an **“unknown device logged in”** alert in
the TOPGREENER app, even with a stable app identity. Reuse a `MobileClient`
instance to reuse its in-memory session. Restarting the process requires login.

If login fails with apparently valid credentials, check protocol compatibility
before changing the account password. Our working sequence required:

- `thing.m.user.username.token.get` version `2.0`, US `countryCode=1`, and the
  modern `pbKey` RSA challenge rather than an older token/key combination.
- `thing.m.user.email.password.login` version `3.0`, RSA encryption of the MD5
  password digest, and the APK’s OEM/SDK metadata and signed form parameters.
- The correct package/certificate/native signing values as one matching set.

See the [plugin’s protocol notes](../src/plugins/topgreener/README.md#protocol-details-that-made-login-work)
for the complete request requirements and error-handling behavior.

After discovery, identify the intended plug explicitly and set the interaction’s
`write.destination` to its device ID. Set `switch_dp` only after identifying its
Boolean outlet DP; `1` worked on the tested outlet but is not assumed for every
model. Explicit live on/off checks succeeded; reported status sometimes lagged
command acceptance, so follow-up reads were needed without retrying the command.
Keep automation disabled until the controller and operating rules are ready.

## Alternate Tuya Cloud credentials

The separate Cloud client uses a Tuya developer project’s Access ID, Access
Secret, data-center URL, authorized APIs, and linked app account. Those are
not interchangeable with the OEM app credentials described above. Follow the
[alternate Cloud setup](../src/plugins/topgreener/README.md#tuya-cloud-api-and-authentication)
if choosing that route; it was not required for the verified mobile setup.
