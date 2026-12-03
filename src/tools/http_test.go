package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

func TestCLICloudHTTPContract(t *testing.T) {
	for _, command := range []string{"read", "turn-on", "turn-off"} {
		t.Run(command, func(t *testing.T) {
			commands := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/v1.0/token":
					fmt.Fprint(w, `{"success":true,"result":{"access_token":"synthetic-token","expire_time":7200}}`)
				case strings.HasSuffix(r.URL.Path, "/functions"):
					fmt.Fprint(w, `{"success":true,"result":{"functions":[{"code":"switch_1","type":"Boolean"}]}}`)
				case strings.HasSuffix(r.URL.Path, "/status"):
					fmt.Fprint(w, `{"success":true,"result":[{"code":"switch_1","value":false}]}`)
				case strings.HasSuffix(r.URL.Path, "/commands"):
					commands++
					body, _ := io.ReadAll(r.Body)
					want := fmt.Sprintf(`{"commands":[{"code":"switch_1","value":%t}]}`, command == "turn-on")
					if r.Method != http.MethodPost || string(body) != want {
						t.Error("CLI on/off must reach the provider as one absolute configured Boolean command")
					}
					fmt.Fprint(w, `{"success":true,"result":true}`)
				default:
					t.Error("CLI provider calls must use the expected read/control endpoints")
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			settings, _ := json.Marshal(topgreener.Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL, SwitchCode: "switch_1"})
			path := configWith(t, "writers", map[string]pluginConfig{"synthetic-writer": {Implementation: "topgreener", Settings: settings}})
			// Production construction uses the default trust store. Only this fixture
			// injects trust in the synthetic TLS server; real HTTP protocol code is used.
			factory := func(opts options) (inspector, error) {
				selected, err := loadSelection(opts)
				if err != nil {
					return nil, err
				}
				var cfg topgreener.Config
				if err := json.Unmarshal(selected.Settings, &cfg); err != nil {
					return nil, err
				}
				client, err := topgreener.NewClient(cfg, server.Client())
				if err != nil {
					return nil, err
				}
				return &topgreener.Plugin{Client: client}, nil
			}
			args := []string{command, "--plugin", "topgreener", "--device", "synthetic-device", "--config", path}
			if command == "read" {
				args = append(args, "--measurement", "switch_1")
			}
			var out bytes.Buffer
			if err := run(context.Background(), args, &out, factory); err != nil {
				t.Fatalf("CLI must load configuration, authenticate, and complete the requested operation: %v", err)
			}
			wantCommands := 1
			if command == "read" {
				wantCommands = 0
			}
			if commands != wantCommands {
				t.Error("reads must not switch devices, and each on/off invocation must send exactly one provider command")
			}
			if strings.Contains(out.String(), "synthetic-secret") || strings.Contains(out.String(), "synthetic-token") {
				t.Error("CLI JSON must never expose provider credentials or session tokens")
			}
		})
	}
}
