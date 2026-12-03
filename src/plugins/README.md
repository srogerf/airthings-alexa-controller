# Plugin loading and providers

Package `plugins` strictly decodes selected provider settings and constructs the
compiled-in Airthings or TOPGREENER implementation of `api.Plugin`. Construction
performs no network requests. Callers own configuration files and instance
selection; providers own authentication, protocol handling, and device mapping.

- [airthings](airthings/README.md) reads measurements and discovers detectors.
- [topgreener](topgreener/README.md) inspects and controls compatible plugs.
- [stub](stub/README.md) supplies in-memory contract implementations for development.
