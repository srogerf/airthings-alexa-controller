package topgreener

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

const tokenResponse = `{"success":true,"result":{"access_token":"synthetic-token","expire_time":7200}}`
const functionResponse = `{"success":true,"result":{"functions":[{"code":"switch_1","type":"Boolean"}]}}`

// Fixed signatures were independently calculated with Python's hashlib/hmac
// using synthetic credentials and timestamp 1700000000000. These verify Tuya's
// published wire contract, including body hashing and token-vs-device signing.
var signatures = map[string]string{
	"token":     "56376E2688085E6DB7F4A74ED0927E210E6DFB66B11F3F0DCE54B2BA90B977A5",
	"functions": "C73197E1D0F13493E3662D436FD12CD8F84604E0D221F9AB7A2AFDD2440A6F0B",
	"status":    "E0B58AAE7958A0D08380BCE800812729242835E0D99BD4DF35062816EA7CCCE5",
	"on":        "BCE538B6F0A6BBE55C1AD473033E04DA868C1BB6D6EB067A7D8B7A31E8773950",
	"off":       "2AC7FEE46BD6FABB434AB532C01E9F42E714697FDDB21C94220B4912A054F63D",
}

func clientForServer(t *testing.T, server *httptest.Server) *HTTPClient {
	t.Helper()
	client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL, SwitchCode: "switch_1"}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	client.now = func() time.Time { return time.UnixMilli(1700000000000) }
	return client
}

func testClient(t *testing.T, handler http.HandlerFunc) (*HTTPClient, *atomic.Int32) {
	t.Helper()
	var tokens atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verifyRequest(t, r)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1.0/token" {
			tokens.Add(1)
			io.WriteString(w, tokenResponse)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return clientForServer(t, server), &tokens
}

func verifyRequest(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Header.Get("client_id") != "synthetic-client" || r.Header.Get("sign_method") != "HMAC-SHA256" || r.Header.Get("t") != "1700000000000" {
		t.Error("Tuya requests must carry the configured client ID, signature algorithm, and millisecond timestamp")
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error("test server must be able to read the signed request body")
		return
	}
	key := ""
	switch r.URL.Path {
	case "/v1.0/token":
		key = "token"
		if r.Method != http.MethodGet || r.URL.RawQuery != "grant_type=1" || r.Header.Get("access_token") != "" {
			t.Error("token acquisition must use simple mode without an existing access token")
		}
	case "/v1.0/iot-03/devices/sample-plug/functions":
		key = "functions"
	case "/v1.0/iot-03/devices/sample-plug/status":
		key = "status"
	case "/v1.0/iot-03/devices/sample-plug/commands":
		switch string(body) {
		case `{"commands":[{"code":"switch_1","value":true}]}`:
			key = "on"
		case `{"commands":[{"code":"switch_1","value":false}]}`:
			key = "off"
		default:
			t.Error("command body must specify exactly the configured Boolean switch and requested absolute state")
		}
		if r.Method != http.MethodPost {
			t.Error("device commands must use POST")
		}
	default:
		t.Error("request must target the documented Tuya token, functions, status or commands endpoint")
	}
	if key != "token" && r.Header.Get("access_token") != "synthetic-token" {
		t.Error("device calls must include the acquired access token")
	}
	if key != "on" && key != "off" && r.Method != http.MethodGet {
		t.Error("inspection requests must be read-only GETs")
	}
	if r.Header.Get("sign") != signatures[key] {
		t.Error("request signature must match the independent Tuya protocol test vector")
	}
}

func TestHTTPWritesOnAndOff(t *testing.T) {
	for _, action := range []string{"turn_on", "turn_off"} {
		t.Run(action, func(t *testing.T) {
			var commands atomic.Int32
			client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/functions") {
					io.WriteString(w, functionResponse)
					return
				}
				commands.Add(1)
				io.WriteString(w, `{"success":true,"result":true}`)
			})
			writer := &Writer{Client: client}
			if err := writer.Write(context.Background(), api.Command{Destination: "sample-plug", Action: action}); err != nil {
				t.Fatalf("writer must authenticate, verify the configured switch, and send its absolute state: %v", err)
			}
			if commands.Load() != 1 || tokens.Load() != 1 {
				t.Error("each write must send exactly one command and acquire one token")
			}
		})
	}
}

func TestHTTPInspectionDoesNotWrite(t *testing.T) {
	client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/functions"):
			io.WriteString(w, functionResponse)
		case strings.HasSuffix(r.URL.Path, "/status"):
			io.WriteString(w, `{"success":true,"result":[{"code":"switch_1","value":false}]}`)
		default:
			t.Error("read-only inspection must never send commands")
			http.Error(w, "unexpected request", 500)
		}
	})
	client.config.SwitchCode = ""
	functions, err := client.Functions(context.Background(), "sample-plug")
	if err != nil || len(functions) != 1 || functions[0].Code != "switch_1" {
		t.Fatalf("inspection must expose available function codes without requiring switch configuration: %v", err)
	}
	status, err := client.Status(context.Background(), "sample-plug")
	if err != nil || len(status) != 1 || string(status[0].Value) != "false" {
		t.Fatalf("inspection must preserve the reported status value: %v", err)
	}
	if tokens.Load() != 1 {
		t.Error("inspection must reuse a valid token")
	}
}

func TestHTTPRejectsUnsupportedSwitch(t *testing.T) {
	for _, functions := range []string{
		`[]`, `[{"code":"other_switch","type":"Boolean"}]`, `[{"code":"switch_1","type":"Integer"}]`,
	} {
		t.Run(functions, func(t *testing.T) {
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("unsupported switch must prevent command submission")
				}
				io.WriteString(w, `{"success":true,"result":{"functions":`+functions+`}}`)
			})
			if err := client.Execute(context.Background(), "sample-plug", "turn_on"); err == nil {
				t.Error("writer must reject an absent or non-Boolean configured switch")
			}
		})
	}
}

func TestHTTPValidatesCommandsBeforeNetworking(t *testing.T) {
	for _, tc := range []struct{ name, destination, action, code string }{
		{"missing destination", "", "turn_on", "switch_1"},
		{"unsafe destination", "../escape", "turn_on", "switch_1"},
		{"unsupported action", "sample-plug", "toggle", "switch_1"},
		{"missing switch code", "sample-plug", "turn_on", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				t.Error("invalid command must prevent provider requests")
			})
			client.config.SwitchCode = tc.code
			if err := client.Execute(context.Background(), tc.destination, tc.action); err == nil {
				t.Error("invalid commands must fail validation")
			}
			if tokens.Load() != 0 {
				t.Error("invalid command must fail before acquiring a token")
			}
		})
	}
}

func TestHTTPCommandAcceptance(t *testing.T) {
	for _, body := range []string{`{"success":true,"result":false}`, `{"success":true,"result":"true"}`, `{"success":true,"result":null}`} {
		t.Run(body, func(t *testing.T) {
			var calls atomic.Int32
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/functions") {
					io.WriteString(w, functionResponse)
					return
				}
				calls.Add(1)
				io.WriteString(w, body)
			})
			if err := client.Execute(context.Background(), "sample-plug", "turn_on"); err == nil {
				t.Error("only an explicit Boolean true result may count as accepted")
			}
			if calls.Load() != 1 {
				t.Error("unaccepted commands must never be retried automatically")
			}
		})
	}
}

func TestHTTPProviderFailures(t *testing.T) {
	for _, code := range []json.RawMessage{json.RawMessage(`"1106"`), json.RawMessage(`1106`), json.RawMessage(`"synthetic-private-message"`)} {
		t.Run(string(code), func(t *testing.T) {
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"success":false,"code":`+string(code)+`,"msg":"synthetic-private-message"}`)
			})
			_, err := client.Status(context.Background(), "sample-plug")
			var provider *ProviderError
			if !errors.As(err, &provider) {
				t.Fatalf("Tuya success=false must produce a typed provider error; got %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-private-message") {
				t.Error("provider errors must not echo private response messages")
			}
		})
	}
}
