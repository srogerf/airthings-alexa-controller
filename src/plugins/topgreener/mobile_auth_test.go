package topgreener

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// mobileLoginHandler supplies a real synthetic RSA challenge and delegates only
// authenticated calls. It verifies production login before device contracts.
func mobileLoginHandler(t *testing.T, handler http.HandlerFunc, domain string, logins *atomic.Int32) http.HandlerFunc {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		if r.Form.Get("deviceId") != completeMobileConfig().DeviceID {
			t.Error("all login and device calls must reuse the configured stable app identity")
		}
		switch r.Form.Get("a") {
		case "thing.m.user.username.token.get":
			if r.Form.Get("sid") != "" {
				t.Error("login challenge must not carry a stale session")
			}
			fmt.Fprintf(w, `{"success":true,"result":{"pbKey":%q,"token":"synthetic-token"}}`, base64.StdEncoding.EncodeToString(der))
		case "thing.m.user.email.password.login":
			logins.Add(1)
			fmt.Fprintf(w, `{"success":true,"result":{"sid":"synthetic-session","domain":{"mobileApiUrl":%q}}}`, domain)
		default:
			handler(w, r)
		}
	}
}

func TestMobileFullWriterAuthenticatesAndReusesSession(t *testing.T) {
	var logins, commands atomic.Int32
	c := mobileTestClient(t, mobileLoginHandler(t, mobileDeviceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		commands.Add(1)
		fmt.Fprint(w, `{"success":true,"result":true}`)
	}), "", &logins))
	c.sid = ""
	if err := c.Execute(context.Background(), "sample-plug", "turn_off"); err != nil {
		t.Fatalf("writer must complete mobile authentication before publishing: %v", err)
	}
	if _, err := c.Status(context.Background(), "sample-plug"); err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 1 || commands.Load() != 1 {
		t.Fatal("subsequent inspections must reuse the session and never add writes")
	}
}

func TestMobileConcurrentLoginAndReauthentication(t *testing.T) {
	var logins atomic.Int32
	var reject atomic.Bool
	reject.Store(true)
	handler := mobileDeviceHandler(t, func(http.ResponseWriter, *http.Request) { t.Error("read-only tests must not publish") })
	c := mobileTestClient(t, mobileLoginHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if reject.Swap(false) {
			fmt.Fprint(w, `{"success":false,"errorCode":"USER_SESSION_INVALID"}`)
			return
		}
		handler(w, r)
	}, "", &logins))
	c.sid = ""
	if _, err := c.Discover(context.Background()); err == nil || logins.Load() != 1 {
		t.Fatal("session rejection must fail the current operation without retrying login")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Discover(context.Background()); err != nil {
				t.Errorf("next operations must safely share one fresh login: %v", err)
			}
		}()
	}
	wg.Wait()
	if logins.Load() != 2 {
		t.Fatal("concurrent callers must acquire exactly one replacement session")
	}
}

func TestMobileDeniedLoginPreventsDeviceAccess(t *testing.T) {
	c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("a") != "thing.m.user.username.token.get" {
			t.Error("denied authentication must prevent device access")
		}
		fmt.Fprint(w, `{"success":false,"errorCode":"USER_PASSWD_WRONG","errorMsg":"private-message"}`)
	})
	c.sid = ""
	_, err := c.Discover(context.Background())
	if err == nil || strings.Contains(err.Error(), "private-message") {
		t.Fatalf("login denial must propagate safely: %v", err)
	}
}

func TestMobileRejectsUnexpectedLoginHosts(t *testing.T) {
	for _, domain := range []string{"http://a1-us.iotbing.com", "https://a1-us.iotbing.com.evil.invalid", "https://user:secret@a1-us.iotbing.com", "https://a1-us.iotbing.com:444", "https://a1-us.iotbing.com/path", "https://a1-us.iotbing.com?", "https://a1-us.iotbing.com/#secret"} {
		var logins atomic.Int32
		c := mobileTestClient(t, mobileLoginHandler(t, func(http.ResponseWriter, *http.Request) {
			t.Error("unrecognized login host must prevent authenticated device requests")
		}, domain, &logins))
		c.sid = ""
		if _, err := c.Discover(context.Background()); err == nil {
			t.Error("login must reject untrusted or malformed routing URLs")
		}
	}
}

func TestMobileMalformedStatusNeverWrites(t *testing.T) {
	for _, result := range []string{`{}`, `{"devId":"other-plug","dataPointInfo":{"dps":{"1":true}}}`, `{"devId":"sample-plug","dps":{"1":true}}`, `{"devId":"sample-plug","dataPointInfo":{"dps":null}}`, `{"devId":"sample-plug","dataPointInfo":{"dps":{"bad-code":true}}}`} {
		handler := mobileDeviceHandler(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid status must prevent device writes") })
		c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.Form.Get("a") == "thing.m.device.get" {
				fmt.Fprintf(w, `{"success":true,"result":%s}`, result)
				return
			}
			handler(w, r)
		})
		if err := c.Execute(context.Background(), "sample-plug", "turn_on"); err == nil {
			t.Error("malformed, mismatched, or obsolete status formats must fail closed")
		}
	}
}

func TestMobileInvalidLoginKeys(t *testing.T) {
	for _, body := range []string{
		`{}`, `null`, `{"token":"synthetic-token","pbKey":"invalid-base64"}`,
		`{"token":"synthetic-token","pbKey":"` + strings.Repeat("A", 8193) + `"}`,
		`{"token":"synthetic-token","exponent":"2","publicKey":"123"}`,
		`{"token":"synthetic-token","exponent":"65537","publicKey":"-1"}`,
		`{"token":"synthetic-token","exponent":"65537","publicKey":"123"}`,
	} {
		if _, _, err := parseLoginKey([]byte(body)); err == nil {
			t.Error("malformed, missing or unsafe login challenges must fail before password submission")
		}
	}
}

func TestMobileHTTPAuthenticationRejectionInvalidatesSession(t *testing.T) {
	c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	if _, err := c.Discover(context.Background()); err == nil || c.sid != "" {
		t.Fatal("HTTP authentication rejection must fail without retry and discard the cached session")
	}
}
