package topgreener

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPStatusErrorsDoNotRetryCommands(t *testing.T) {
	for _, status := range []int{302, 401, 403, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var commands atomic.Int32
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/functions") {
					io.WriteString(w, functionResponse)
					return
				}
				commands.Add(1)
				w.Header().Set("Location", "https://example.invalid/do-not-follow")
				w.WriteHeader(status)
				io.WriteString(w, "synthetic-sensitive-response")
			})
			err := client.Execute(context.Background(), "sample-plug", "turn_on")
			var provider *ProviderError
			if !errors.As(err, &provider) || provider.StatusCode != status {
				t.Fatalf("HTTP failures must preserve status and reject redirects; got %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-sensitive") {
				t.Error("HTTP error must not expose provider response bodies")
			}
			if commands.Load() != 1 {
				t.Error("failed command must not be retried automatically")
			}
		})
	}
}

func TestHTTPAuthenticationFailures(t *testing.T) {
	for _, status := range []int{302, 401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1.0/token" {
					t.Error("denied authentication must prevent device access")
				}
				w.Header().Set("Location", "https://example.invalid/do-not-follow")
				w.WriteHeader(status)
				io.WriteString(w, "synthetic-sensitive-response")
			}))
			defer server.Close()
			client := clientForServer(t, server)
			_, err := client.Status(context.Background(), "sample-plug")
			var provider *ProviderError
			if !errors.As(err, &provider) || provider.Operation != "token" || provider.StatusCode != status {
				t.Fatalf("token failures must surface without data requests or redirects; got %v", err)
			}
		})
	}
}

func TestHTTPInvalidTokens(t *testing.T) {
	for _, body := range []string{
		`{"success":true,"result":{}}`,
		`{"success":true,"result":{"access_token":"synthetic-token","expire_time":0}}`,
		`{"success":true,"result":{"access_token":"bad\ntoken","expire_time":7200}}`,
		`{"success":false,"code":"1004","msg":"synthetic-private-message"}`,
	} {
		t.Run(fmt.Sprint(len(body)), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1.0/token" {
					t.Error("invalid token must prevent device requests")
				}
				io.WriteString(w, body)
			}))
			defer server.Close()
			client := clientForServer(t, server)
			_, err := client.Status(context.Background(), "sample-plug")
			if err == nil {
				t.Fatal("invalid token response must fail authentication")
			}
			if strings.Contains(err.Error(), "synthetic-private-message") {
				t.Error("token failure must redact provider messages")
			}
		})
	}
}

func TestHTTPTokenRenewal(t *testing.T) {
	client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"success":true,"result":[]}`) })
	if _, err := client.Status(context.Background(), "sample-plug"); err != nil {
		t.Fatal(err)
	}
	client.expiresAt = client.now().Add(-time.Second)
	if _, err := client.Status(context.Background(), "sample-plug"); err != nil {
		t.Fatal(err)
	}
	if tokens.Load() != 2 {
		t.Error("expired token must be renewed before the next device request")
	}
}

func TestHTTPRevokedToken(t *testing.T) {
	var calls atomic.Int32
	client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			io.WriteString(w, `{"success":false,"code":"1010"}`)
			return
		}
		io.WriteString(w, `{"success":true,"result":[]}`)
	})
	if _, err := client.Status(context.Background(), "sample-plug"); err == nil {
		t.Fatal("revoked token must fail the current operation")
	}
	if _, err := client.Status(context.Background(), "sample-plug"); err != nil {
		t.Fatalf("next operation must acquire a fresh token: %v", err)
	}
	if tokens.Load() != 2 {
		t.Error("provider token rejection must invalidate the cache")
	}
}

func TestHTTPConcurrentInspectionSharesToken(t *testing.T) {
	client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"success":true,"result":[]}`) })
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := client.Status(context.Background(), "sample-plug"); err != nil {
				t.Errorf("concurrent inspection must succeed: %v", err)
			}
		}()
	}
	group.Wait()
	if tokens.Load() != 1 {
		t.Error("concurrent inspection must acquire only one token")
	}
}

func TestHTTPContextAndTimeout(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		client, tokens := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			t.Error("canceled operation must not contact the device API")
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := client.Status(ctx, "sample-plug")
		if !errors.Is(err, context.Canceled) || tokens.Load() != 0 {
			t.Errorf("cancellation must stop before token acquisition; got %v", err)
		}
	})
	t.Run("HTTP timeout", func(t *testing.T) {
		client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		client.http.Timeout = 100 * time.Millisecond
		_, err := client.Status(context.Background(), "sample-plug")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("HTTP timeout must remain identifiable; got %v", err)
		}
	})
	t.Run("body read cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			cancel()
			<-r.Context().Done()
		})
		_, err := client.Status(ctx, "sample-plug")
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancellation during response reading must remain identifiable; got %v", err)
		}
	})
}

func TestHTTPRejectsUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("untrusted TLS must prevent request acceptance") }))
	defer server.Close()
	client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Status(context.Background(), "sample-plug")
	if err == nil {
		t.Fatal("default client must verify TLS certificates")
	}
	if strings.Contains(err.Error(), server.URL) || strings.Contains(err.Error(), "synthetic-secret") {
		t.Error("transport failures must not expose endpoint or credential details")
	}
}

func TestHTTPInvalidResponses(t *testing.T) {
	for _, body := range []string{`not JSON`, `{} {}`, `null`, `{}`, `{"success":true}`, `{"success":true,"result":{}}`, strings.Repeat("x", maxResponseBytes+1)} {
		t.Run(fmt.Sprint(len(body)), func(t *testing.T) {
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if _, err := client.Status(context.Background(), "sample-plug"); err == nil {
				t.Error("malformed or oversized status responses must fail")
			}
		})
	}
	for _, body := range []string{`{}`, `{"functions":null}`, `{"functions":[{"code":"switch_1"}]}`} {
		t.Run("functions "+body, func(t *testing.T) {
			client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"success":true,"result":`+body+`}`) })
			if _, err := client.Functions(context.Background(), "sample-plug"); err == nil {
				t.Error("missing or invalid function metadata must fail")
			}
		})
	}
}

func TestClientConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"client ID", func(c *Config) { c.ClientID = "" }},
		{"secret", func(c *Config) { c.ClientSecret = " " }},
		{"missing data center", func(c *Config) { c.BaseURL = "" }},
		{"HTTP", func(c *Config) { c.BaseURL = "http://example.invalid" }},
		{"URL credentials", func(c *Config) { c.BaseURL = "https://user:password@example.invalid" }},
		{"URL query", func(c *Config) { c.BaseURL = "https://example.invalid?secret=value" }},
		{"URL path", func(c *Config) { c.BaseURL = "https://example.invalid/path" }},
		{"URL fragment", func(c *Config) { c.BaseURL = "https://example.invalid/#fragment" }},
		{"timeout", func(c *Config) { c.RequestTimeout = "invalid" }},
		{"zero timeout", func(c *Config) { c.RequestTimeout = "0s" }},
		{"switch code", func(c *Config) { c.SwitchCode = "../escape" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: "https://example.invalid"}
			tc.change(&cfg)
			if _, err := NewClient(cfg, nil); err == nil {
				t.Error("invalid configuration must fail before networking")
			}
		})
	}
}
