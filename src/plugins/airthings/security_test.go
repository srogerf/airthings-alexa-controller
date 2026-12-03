package airthings

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPAuthenticationFailure(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/token" {
					t.Error("authentication failure must prevent data requests")
				}
				w.Header().Set("Location", "https://example.invalid/do-not-follow")
				w.WriteHeader(status)
				io.WriteString(w, "synthetic-sensitive-token-response")
			}))
			defer server.Close()
			client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", BaseURL: server.URL, TokenURL: server.URL + "/token"}, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.ListDevices(context.Background())
			var statusErr *StatusError
			if !errors.As(err, &statusErr) || statusErr.Operation != "token" || statusErr.StatusCode != status {
				t.Fatalf("token failure must return a typed status without following redirects; got %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-sensitive") {
				t.Error("token failure must not expose the response body")
			}
		})
	}
}

func TestHTTPRevokedTokenRenewsOnNextCall(t *testing.T) {
	var calls atomic.Int32
	client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"devices":[]}`)
	})
	client.config.AccountID = "sample-account"
	if _, err := client.ListDevices(context.Background()); err == nil {
		t.Fatal("revoked token must fail the current cycle")
	}
	if _, err := client.ListDevices(context.Background()); err != nil {
		t.Fatalf("next cycle must obtain a fresh token: %v", err)
	}
	if tokens.Load() != 2 {
		t.Error("401 must invalidate the cached token without retrying the failed cycle")
	}
}

func TestHTTPBoundsSensorPagination(t *testing.T) {
	var pages atomic.Int32
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		io.WriteString(w, `{"results":[],"hasNext":true}`)
	})
	_, err := client.FetchReading(context.Background(), "sample-radon", "radon")
	if err == nil || errors.Is(err, ErrMeasurementUnavailable) || pages.Load() != 100 {
		t.Errorf("endless sensor pagination must fail after 100 pages; error=%v pages=%d", err, pages.Load())
	}
}

func TestHTTPClientTimeout(t *testing.T) {
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	client.config.AccountID = "sample-account"
	client.http.Timeout = 100 * time.Millisecond
	_, err := client.ListDevices(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HTTP request timeout must remain identifiable without leaking the URL; got %v", err)
	}
}

func TestHTTPCancellationDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	})
	_, err := client.ListDevices(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation while reading a response must preserve context.Canceled; got %v", err)
	}
}

func TestHTTPConcurrentReadersShareToken(t *testing.T) {
	client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"devices":[]}`) })
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := client.ListDevices(context.Background()); err != nil {
				t.Errorf("concurrent device discovery must succeed: %v", err)
			}
		}()
	}
	group.Wait()
	if tokens.Load() != 1 {
		t.Errorf("concurrent readers must share one token exchange; got %d", tokens.Load())
	}
}

func TestHTTPReadValidatesSelectionBeforeNetworking(t *testing.T) {
	for _, tc := range []struct{ source, measurement string }{
		{"", "radon"}, {"../escape", "radon"}, {"sample-source", ""}, {"sample-source", "unsupported/measurement"},
	} {
		t.Run(tc.source+"/"+tc.measurement, func(t *testing.T) {
			client, tokens := testClient(t, "", func(w http.ResponseWriter, r *http.Request) { t.Error("invalid selection must prevent data requests") })
			if _, err := client.FetchReading(context.Background(), tc.source, tc.measurement); err == nil {
				t.Error("invalid source or malformed measurement name must fail before networking")
			}
			if tokens.Load() != 0 {
				t.Error("invalid selection must not request an access token")
			}
		})
	}
}

func TestHTTPRejectsUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("TLS verification failure must prevent credential submission")
	}))
	defer server.Close()
	client, err := NewClient(Config{ClientID: "synthetic-client", ClientSecret: "synthetic-secret", TokenURL: server.URL + "/token"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ListDevices(context.Background())
	if err == nil {
		t.Fatal("default client must verify TLS certificates")
	}
	if strings.Contains(err.Error(), server.URL) || strings.Contains(err.Error(), "synthetic-secret") {
		t.Error("transport errors must not expose endpoint or credential details")
	}
}
