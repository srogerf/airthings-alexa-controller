package airthings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

const sampleToken = `{"access_token":"synthetic-token","token_type":"Bearer","expires_in":3600}`

// All provider responses and credentials in these tests are synthetic.
func testClient(t *testing.T, tokenBody string, handler http.HandlerFunc) (*HTTPClient, *atomic.Int32) {
	t.Helper()
	var tokens atomic.Int32
	if tokenBody == "" {
		tokenBody = sampleToken
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			tokens.Add(1)
			var body struct {
				Grant        string   `json:"grant_type"`
				ClientID     string   `json:"client_id"`
				ClientSecret string   `json:"client_secret"`
				Scope        []string `json:"scope"`
			}
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				t.Error("token exchange must use POST with a JSON body")
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Grant != "client_credentials" ||
				body.ClientID != "synthetic-client" || body.ClientSecret != "synthetic-secret" ||
				len(body.Scope) != 1 || body.Scope[0] != "read:device:current_values" {
				t.Error("token exchange must send configured credentials and the read-only consumer scope")
			}
			io.WriteString(w, tokenBody)
			return
		}
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("consumer data requests must use GET and the acquired bearer token")
		}
		if r.URL.Path == "/v1/accounts" {
			io.WriteString(w, `{"accounts":[{"id":"sample-account"}]}`)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{
		ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL,
		TokenURL: server.URL + "/token", Unit: "imperial",
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client, &tokens
}

func TestHTTPListDevicesAndReadRadon(t *testing.T) {
	var requests atomic.Int32
	client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/accounts/sample-account/devices":
			io.WriteString(w, `{"devices":[{"serialNumber":"sample-radon","name":"Example","sensors":["radonShortTermAvg"]},{"serialNumber":"sample-temp","sensors":["temp"]}]}`)
		case "/v1/accounts/sample-account/sensors":
			requests.Add(1)
			if r.URL.Query().Get("sn") != "sample-radon" || r.URL.Query().Get("unit") != "imperial" || r.URL.Query().Get("pageNumber") != "1" {
				t.Error("sensor request must select the configured source, units and page")
			}
			io.WriteString(w, `{"results":[{"serialNumber":"sample-radon","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonShortTermAvg","value":2.5,"unit":"pci"}]}],"hasNext":false}`)
		default:
			t.Error("client requested an unexpected consumer API endpoint")
			http.NotFound(w, r)
		}
	})
	devices, err := client.ListDevices(context.Background())
	if err != nil || len(devices) != 2 {
		t.Fatalf("client must discover both radon and non-radon devices; count=%d error=%v", len(devices), err)
	}
	reader := &Reader{Client: client}
	var readings int
	for _, device := range devices {
		if !hasRadon(device) {
			continue
		}
		got, err := reader.Read(context.Background(), readRequest(device.SerialNumber))
		if err != nil {
			t.Fatalf("discovered radon-capable device must be readable through Reader: %v", err)
		}
		if got.Value != 2.5 || got.Unit != "pCi/L" || got.Source != device.SerialNumber || got.Measurement != "radon" ||
			!got.MeasuredAt.Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
			t.Error("radon read must preserve the provider value, source, requested name, units and measurement time")
		}
		readings++
	}
	if readings != 1 || requests.Load() != 1 || tokens.Load() != 1 {
		t.Errorf("discovery must read only the radon device and reuse one token; readings=%d requests=%d tokens=%d", readings, requests.Load(), tokens.Load())
	}
}

func TestHTTPRadonResponseCases(t *testing.T) {
	for _, tc := range []struct {
		name, body, unit     string
		unavailable, invalid bool
	}{
		{name: "zero is a reading", body: `{"serialNumber":"sample-radon","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonShortTermAvg","value":0,"unit":"pci"}]}`, unit: "pCi/L"},
		{name: "metric and deprecated UTC timestamp", body: `{"serialNumber":"sample-radon","recorded":"2026-12-01T12:00:00","sensors":[{"sensorType":"radonShortTermAvg","value":0,"unit":"bq"}]}`, unit: "Bq/m³"},
		{name: "no radon sensor", body: `{"serialNumber":"sample-radon","sensors":[null,{"sensorType":"temp","value":20}]}`, unavailable: true},
		{name: "null sample", body: `{"serialNumber":"sample-radon","sensors":[{"sensorType":"radonShortTermAvg","value":null}]}`, unavailable: true},
		{name: "missing sample", body: `{"serialNumber":"sample-radon","sensors":[{"sensorType":"radonShortTermAvg"}]}`, unavailable: true},
		{name: "different source", body: `{"serialNumber":"another-source","sensors":[]}`, unavailable: true},
		{name: "missing timestamp", body: `{"serialNumber":"sample-radon","sensors":[{"sensorType":"radonShortTermAvg","value":0,"unit":"pci"}]}`, invalid: true},
		{name: "invalid timestamp", body: `{"serialNumber":"sample-radon","recordedAt":"bad","sensors":[{"sensorType":"radonShortTermAvg","value":0,"unit":"pci"}]}`, invalid: true},
		{name: "negative value", body: `{"serialNumber":"sample-radon","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonShortTermAvg","value":-1,"unit":"pci"}]}`, invalid: true},
		{name: "unknown units", body: `{"serialNumber":"sample-radon","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonShortTermAvg","value":0,"unit":"unknown"}]}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"results":[%s],"hasNext":false}`, tc.body)
			})
			reading, err := client.FetchReading(context.Background(), "sample-radon", "radon")
			if tc.unavailable {
				if !errors.Is(err, ErrMeasurementUnavailable) {
					t.Fatalf("absent radon must be unavailable, not a zero measurement; got %v", err)
				}
			} else if tc.invalid {
				if err == nil || errors.Is(err, ErrMeasurementUnavailable) {
					t.Fatalf("invalid measurement metadata must produce a validation error; got %v", err)
				}
			} else if err != nil || reading.Value != 0 || reading.Unit != tc.unit {
				t.Fatalf("valid zero radon must retain the correct units; error=%v", err)
			}
			if err != nil && reading.Source != "" {
				t.Error("failed reads must not return a usable reading")
			}
		})
	}
}

func TestHTTPSensorPagination(t *testing.T) {
	var pages atomic.Int32
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		if r.URL.Query().Get("pageNumber") == "1" {
			io.WriteString(w, `{"results":[],"hasNext":true}`)
		} else {
			io.WriteString(w, `{"results":[{"serialNumber":"sample-radon","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonShortTermAvg","value":1,"unit":"bq"}]}],"hasNext":false}`)
		}
	})
	reading, err := client.FetchReading(context.Background(), "sample-radon", "radonShortTermAvg")
	if err != nil || reading.Value != 1 || pages.Load() != 2 {
		t.Fatalf("sensor lookup must follow hasNext to the requested measurement; error=%v pages=%d", err, pages.Load())
	}
}

func TestHTTPFailuresAreSanitized(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusFound} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "https://example.invalid/should-not-follow")
				w.WriteHeader(status)
				io.WriteString(w, "synthetic-private-response")
			})
			_, err := client.ListDevices(context.Background())
			var statusErr *StatusError
			if !errors.As(err, &statusErr) || statusErr.StatusCode != status {
				t.Fatalf("HTTP failure must preserve status without following redirects; got %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-private-response") {
				t.Error("HTTP errors must not expose response bodies")
			}
		})
	}
}

func TestHTTPRejectsInvalidResponses(t *testing.T) {
	for _, body := range []string{`not-json`, `{} {}`, `{"devices":null}`, `{"devices":[{"serialNumber":"../escape"}]}`, strings.Repeat("x", maxResponseBytes+1)} {
		t.Run(fmt.Sprintf("case-%d", len(body)), func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if _, err := client.ListDevices(context.Background()); err == nil {
				t.Error("malformed, oversized or invalid device response must fail")
			}
		})
	}
}

func TestHTTPRejectsInvalidTokens(t *testing.T) {
	for _, body := range []string{`{}`, `null`, `{"access_token":"synthetic-token","token_type":"Bearer","expires_in":0}`, `{"access_token":"synthetic-token","token_type":"Other","expires_in":3600}`, `{"access_token":"bad\ntoken","token_type":"Bearer","expires_in":3600}`} {
		t.Run(fmt.Sprintf("case-%d", len(body)), func(t *testing.T) {
			client, _ := testClient(t, body, func(w http.ResponseWriter, r *http.Request) {
				t.Error("invalid token must prevent consumer data requests")
			})
			if _, err := client.ListDevices(context.Background()); err == nil {
				t.Error("missing or invalid bearer token must fail authentication")
			}
		})
	}
}

func TestHTTPRenewsExpiredToken(t *testing.T) {
	client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"devices":[]}`) })
	if _, err := client.ListDevices(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.expiresAt = time.Now().Add(-time.Second)
	if _, err := client.ListDevices(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tokens.Load() != 2 {
		t.Errorf("expired access token must be renewed; token exchanges=%d", tokens.Load())
	}
}

func TestHTTPAlreadyCanceledMakesNoRequest(t *testing.T) {
	client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { t.Error("canceled context must prevent all API calls") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.ListDevices(ctx)
	if !errors.Is(err, context.Canceled) || tokens.Load() != 0 {
		t.Errorf("canceled context must propagate without fetching a token; error=%v tokens=%d", err, tokens.Load())
	}
}

func TestClientConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"missing client ID", func(c *Config) { c.ClientID = "" }},
		{"missing client secret", func(c *Config) { c.ClientSecret = " " }},
		{"insecure data URL", func(c *Config) { c.BaseURL = "http://example.invalid" }},
		{"insecure token URL", func(c *Config) { c.TokenURL = "http://example.invalid/token" }},
		{"URL credentials", func(c *Config) { c.BaseURL = "https://user:pass@example.invalid" }},
		{"URL query", func(c *Config) { c.TokenURL = "https://example.invalid/token?secret=value" }},
		{"invalid account", func(c *Config) { c.AccountID = "../escape" }},
		{"invalid units", func(c *Config) { c.Unit = "unknown" }},
		{"invalid timeout", func(c *Config) { c.RequestTimeout = "not-a-duration" }},
		{"zero timeout", func(c *Config) { c.RequestTimeout = "0s" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret"}
			tc.change(&cfg)
			if _, err := NewClient(cfg, nil); err == nil {
				t.Error("invalid client configuration must fail before making any request")
			}
		})
	}
	client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret"}, nil)
	if err != nil || client.config.BaseURL != DefaultBaseURL || client.http.Timeout <= 0 {
		t.Fatal("valid configuration must default to the consumer API and a bounded timeout")
	}
}

func TestHTTPAccountSelection(t *testing.T) {
	for _, body := range []string{`{"accounts":[]}`, `{"accounts":[{"id":"one"},{"id":"two"}]}`, `{"accounts":[{"id":"../escape"}]}`} {
		t.Run(fmt.Sprintf("case-%d", len(body)), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					io.WriteString(w, sampleToken)
					return
				}
				if r.URL.Path != "/v1/accounts" {
					t.Error("ambiguous or invalid accounts must prevent device requests")
				}
				io.WriteString(w, body)
			}))
			defer server.Close()
			client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL, TokenURL: server.URL + "/token"}, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.ListDevices(context.Background()); err == nil {
				t.Error("zero, multiple, or invalid discovered accounts must require explicit account configuration")
			}
		})
	}
}

func TestHTTPExplicitAccountSkipsDiscovery(t *testing.T) {
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts/selected-account/devices" {
			t.Error("explicit account must be used in the devices endpoint")
		}
		io.WriteString(w, `{"devices":[]}`)
	})
	client.config.AccountID = "selected-account"
	if _, err := client.ListDevices(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPInvalidSensorEnvelope(t *testing.T) {
	for _, body := range []string{`{}`, `{"results":[],"hasNext":null}`, `{"results":null,"hasNext":false}`} {
		t.Run(fmt.Sprintf("case-%d", len(body)), func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			_, err := client.FetchReading(context.Background(), "sample-radon", "radon")
			if err == nil || errors.Is(err, ErrMeasurementUnavailable) {
				t.Error("malformed sensor envelope must fail, rather than report radon unavailable")
			}
		})
	}
}

func hasRadon(device Device) bool {
	for _, sensor := range device.Sensors {
		if sensor == "radonShortTermAvg" {
			return true
		}
	}
	return false
}

func readRequest(source string) api.ReadRequest {
	return api.ReadRequest{Source: source, Measurement: "radon"}
}
