# airthings-alexa-controller

A planned server application to control an Alexa-compatible smart plug using
radon readings from an Airthings detector.

## Status

Repository initialized; the controller is not implemented or deployed yet.

## Intended behavior

- Read measurements from the Airthings consumer API, subject to detector support
  and its connection to the Airthings cloud.
- Control a compatible plug through its own supported interface, preferably
  locally. Alexa compatibility alone does not establish API or local support.
- Use configurable on/off thresholds with hysteresis and minimum switching
  intervals.
- Check measurement timestamps and handle stale data, connection failures, and
  restarts explicitly.
- Log readings and switching decisions without exposing credentials.
- Run on the existing home server without requiring an incoming public port.

The name does not imply that Alexa directly supports radon-triggered routines.

## Decisions needed before implementation

- Airthings detector model and connectivity.
- Smart plug manufacturer, model, and supported control interface.
- Connected appliance and intended switching behavior.
- Thresholds, stale-reading policy, and appropriate behavior after failures.
- Implementation language and deployment method.

## Credentials

Keep API secrets and device credentials outside version control. Local `.env`
files and `.private/` are ignored. Any future sample configuration must contain
placeholders only.
