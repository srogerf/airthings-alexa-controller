package topgreener

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/srogerf/airthings-alexa-controller/api"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func syntheticConfig() MobileConfig {
	return MobileConfig{PackageName: "example.synthetic.app", ClientID: "synthetic-app-id", AppCertHash: "SYNTHETIC-CERTIFICATE-HASH", SuperSecret: "synthetic-super-secret", AppSecret: "synthetic-app-secret"}
}

func TestNativeChKeyVector(t *testing.T) {
	// Expected value independently verified by emulating the APK's native function.
	if got := appChKey(syntheticConfig()); got != "a0b0173a" {
		t.Fatalf("native application verification requires chKey a0b0173a; got %s", got)
	}
}

func TestSignatureVector(t *testing.T) {
	cfg := syntheticConfig()
	p := url.Values{"a": {"synthetic.action"}, "chKey": {"a0b0173a"}, "clientId": {cfg.ClientID}, "postData": {`{"example":true}`}, "time": {"1700000000"}, "v": {"1.0"}, "gid": {"synthetic-home"}, "sdkVersion": {"ignored"}}
	// Independently calculated with Python stdlib from the native signing layout.
	const want = "76af62f896cdaee1c68bfd12068c932850f4a7e1b53ee6355a9c54724ba434d8"
	if got := mobileSignature(cfg, p); got != want {
		t.Fatalf("SDK signing contract mismatch: got %s", got)
	}
	if p.Get("postData") != `{"example":true}` {
		t.Fatal("signing must preserve original request JSON")
	}
	p.Set("chKey", "different")
	if mobileSignature(cfg, p) == want {
		t.Fatal("chKey must participate in request signature")
	}
}

func TestChallengeWireFormat(t *testing.T) {
	cfg := syntheticConfig()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(r.Form.Get("requestId")) {
			t.Error("requestId must match the APK UUID v4 format")
		}
		if r.Form.Get("channel") != "oem" || r.Form.Get("sdkVersion") != "5.5.0" || r.Form.Get("nd") != "1" {
			t.Error("request must declare the TOPGREENER OEM channel, APK SDK version, and neutral-domain support")
		}
		if r.Form.Get("chKey") != appChKey(cfg) {
			t.Error("challenge must include native chKey in form parameters")
		}
		if r.URL.RawQuery != "" || r.PostForm.Get("postData") == "" {
			t.Error("current mobile protocol must transmit its signed parameters in the POST form body")
		}
		if r.Form.Get("sign") != mobileSignature(cfg, r.Form) {
			t.Error("wire signature must match APK signing fields")
		}
		if strings.Contains(r.PostForm.Get("postData"), "password") {
			t.Error("challenge must not send a password")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"token":"synthetic-token"}}`))
	}))
	defer server.Close()
	c := MobileClient{cfg: cfg, endpoint: server.URL, http: server.Client()}
	if _, err := c.send(context.Background(), "tuya.m.user.username.token.get", map[string]any{"email": "synthetic@example.invalid"}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestMobileRejectsUnknownOperations(t *testing.T) {
	c := MobileClient{}
	if _, err := c.send(context.Background(), "unapproved.device.action", nil, ""); err == nil {
		t.Fatal("mobile client must reject unknown operations before making any network call")
	}
}

func TestAPKLoginPayload(t *testing.T) {
	cfg := syntheticConfig()
	cfg.DeviceID = "0123456789abcdef0123456789abcdef"
	cfg.Email = "synthetic@example.invalid"
	cfg.Password = "synthetic-password"
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	legacyKey, keyErr := rsa.GenerateKey(rand.Reader, 1024)
	if keyErr != nil {
		t.Fatal(keyErr)
	}
	modernDER, keyErr := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if keyErr != nil {
		t.Fatal(keyErr)
	}
	modernPBKey := base64.StdEncoding.EncodeToString(modernDER)
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		switch calls {
		case 1:
			if r.Form.Get("a") != "thing.m.user.username.token.get" || r.Form.Get("v") != "2.0" {
				t.Error("password login must obtain its RSA token from APK username.token.get v2.0; the older email token can cause misleading USER_PASSWD_WRONG errors")
			}
			var challengeData map[string]any
			if err := json.Unmarshal([]byte(r.PostForm.Get("postData")), &challengeData); err != nil {
				t.Fatal(err)
			}
			if challengeData["username"] != cfg.Email || challengeData["isUid"] != false || challengeData["countryCode"] != "1" {
				t.Error("US email login challenge requires username, isUid=false and countryCode=1")
			}
			modulus := legacyKey.N.String()
			fmt.Fprintf(w, `{"success":true,"result":{"exponent":"65537","publicKey":"%s","pbKey":"%s","token":"synthetic-token"}}`, modulus, modernPBKey)
		case 2:
			if r.Form.Get("a") != "thing.m.user.email.password.login" || r.Form.Get("v") != "3.0" {
				t.Error("password login must use APK action and version 3.0")
			}
			var data map[string]any
			if err := json.Unmarshal([]byte(r.PostForm.Get("postData")), &data); err != nil {
				t.Fatal(err)
			}
			passwordText, ok := data["passwd"].(string)
			encrypted, decodeErr := hex.DecodeString(passwordText)
			if !ok || decodeErr != nil {
				t.Fatal("password must be hexadecimal RSA ciphertext")
			}
			plain, decryptErr := rsa.DecryptPKCS1v15(rand.Reader, key, encrypted)
			sum := md5.Sum([]byte(cfg.Password))
			if decryptErr != nil || string(plain) != hex.EncodeToString(sum[:]) {
				t.Error("APK login must select pbKey rather than the legacy publicKey and use PKCS1-padded RSA encryption of password digest")
			}
			options, ok := data["options"].(string)
			var decodedOptions map[string]any
			if json.Unmarshal([]byte(options), &decodedOptions) != nil || decodedOptions["mfaCode"] != "" {
				t.Error("modern password login must explicitly provide an empty MFA code for the initial attempt")
			}
			if !ok || !json.Valid([]byte(options)) {
				t.Error("APK login requires options as a JSON-encoded string")
			}
			if data["token"] != "synthetic-token" || data["ifencrypt"] != float64(1) {
				t.Error("password login must use the challenge and encrypted-password flag")
			}
			fmt.Fprint(w, `{"success":true,"result":{"sid":"synthetic-session"}}`)
		default:
			t.Error("login made an unexpected additional call")
		}
	}))
	defer server.Close()
	c := MobileClient{cfg: cfg, endpoint: server.URL, http: server.Client()}
	if err := c.login(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || c.sid != "synthetic-session" {
		t.Fatal("login must complete challenge and password exchange and retain session in memory")
	}
}

func TestDiscoveryUsesHomeGroupID(t *testing.T) {
	cfg := syntheticConfig()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		switch r.Form.Get("a") {
		case "tuya.m.location.list":
			fmt.Fprint(w, `{"success":true,"result":[{"id":101,"groupId":202}]}`)
		case "tuya.m.my.group.device.list":
			if r.Form.Get("gid") != "202" {
				t.Error("device listing must use home groupId, not the separate location id, to avoid permission errors")
			}
			if r.Form.Get("v") != "2.1" {
				t.Error("device listing must use the API version declared by the APK")
			}
			fmt.Fprint(w, `{"success":true,"result":[{"devId":"synthetic-device","name":"Synthetic plug","dps":{"1":false}}]}`)
		default:
			t.Error("discovery called an unexpected action")
		}
	}))
	defer server.Close()
	c := MobileClient{cfg: cfg, sid: "synthetic-session", endpoint: server.URL, http: server.Client()}
	devices, err := c.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != "synthetic-device" || devices[0].Name != "Synthetic plug" {
		t.Fatal("discovery must return the device from the configured account's home group")
	}
}

func completeMobileConfig() MobileConfig {
	cfg := syntheticConfig()
	cfg.DeviceID = "0123456789abcdef0123456789abcdef"
	cfg.Email = "synthetic@example.invalid"
	cfg.Password = "synthetic-password"
	cfg.AppTTID = "synthetic-ttid"
	cfg.AppVersion = "1.0"
	cfg.SwitchDP = "1"
	return cfg
}

func mobileTestClient(t *testing.T, handler http.HandlerFunc) *MobileClient {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	c, err := NewMobileClient(completeMobileConfig(), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	c.endpoint = server.URL
	c.sid = "synthetic-session"
	return c
}

func mobileDeviceHandler(t *testing.T, command func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		if r.Form.Get("sid") != "synthetic-session" || r.Form.Get("sign") != mobileSignature(completeMobileConfig(), r.Form) {
			t.Error("device operations must carry the cached session and a matching signature")
		}
		switch r.Form.Get("a") {
		case "tuya.m.location.list":
			fmt.Fprint(w, `{"success":true,"result":[{"id":101,"groupId":202}]}`)
		case "tuya.m.my.group.device.list":
			if r.Form.Get("gid") != "202" || r.Form.Get("v") != "2.1" {
				t.Error("discovery must use the account group and verified API version")
			}
			fmt.Fprint(w, `{"success":true,"result":[{"devId":"sample-plug","localKey":"must-not-expose"}]}`)
		case "thing.m.device.get":
			if r.Form.Get("v") != "4.1" || r.Form.Get("gid") != "202" || r.Form.Get("postData") != `{"devId":"sample-plug"}` {
				t.Error("device status must use the APK endpoint with the owned device and home")
			}
			fmt.Fprint(w, `{"success":true,"result":{"devId":"sample-plug","dataPointInfo":{"dps":{"1":false,"2":24}}}}`)
		case "thing.m.device.dp.publish":
			command(w, r)
		default:
			t.Error("mobile operation must use a known endpoint")
			w.WriteHeader(400)
		}
	}
}

func TestMobileWriterOnAndOff(t *testing.T) {
	for _, action := range []string{"turn_on", "turn_off"} {
		t.Run(action, func(t *testing.T) {
			var commands atomic.Int32
			c := mobileTestClient(t, mobileDeviceHandler(t, func(w http.ResponseWriter, r *http.Request) {
				commands.Add(1)
				var payload struct {
					Device  string `json:"devId"`
					Gateway string `json:"gwId"`
					DPS     string `json:"dps"`
				}
				if json.Unmarshal([]byte(r.Form.Get("postData")), &payload) != nil {
					t.Error("APK publish must encode dps as a JSON string")
				}
				want := fmt.Sprintf(`{"1":%t}`, action == "turn_on")
				if payload.Device != "sample-plug" || payload.Gateway != "sample-plug" || payload.DPS != want || r.Form.Get("gid") != "202" || r.Form.Get("v") != "1.0" {
					t.Error("writer must publish exactly the selected Boolean DP and absolute state to its owned device")
				}
				fmt.Fprint(w, `{"success":true,"result":true}`)
			}))
			writer := Writer{Client: c}
			if err := writer.Write(context.Background(), api.Command{Destination: "sample-plug", Action: action}); err != nil {
				t.Fatal(err)
			}
			if commands.Load() != 1 {
				t.Fatal("each writer call must submit exactly one command")
			}
		})
	}
}

func TestMobileReadOnlyAndDeniedWrites(t *testing.T) {
	c := mobileTestClient(t, mobileDeviceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("inspection and denied writes must never publish a DP")
	}))
	c.cfg.SwitchDP = ""
	if devices, err := c.Discover(context.Background()); err != nil || len(devices) != 1 || devices[0].GroupID != "202" {
		t.Fatalf("discovery must list owned devices: %v", err)
	}
	if status, err := c.Status(context.Background(), "sample-plug"); err != nil || len(status) != 2 {
		t.Fatalf("read-only status must expose reported data points: %v", err)
	}
	for _, tc := range []struct{ destination, action, dp string }{
		{"sample-plug", "turn_on", ""}, {"sample-plug", "toggle", "1"}, {"../unsafe", "turn_on", "1"},
		{"sample-plug", "turn_on", "2"}, {"sample-plug", "turn_on", "3"}, {"other-plug", "turn_on", "1"},
	} {
		c.cfg.SwitchDP = tc.dp
		if err := c.Execute(context.Background(), tc.destination, tc.action); err == nil {
			t.Error("missing configuration, unsupported actions, non-Boolean DPs and unowned devices must deny writes")
		}
	}
}

func TestMobileCommandFailureNeverRetries(t *testing.T) {
	for _, body := range []string{`{"success":true,"result":false}`, `{"success":true,"result":"true"}`, `{"success":true,"result":null}`, `{"success":false,"errorCode":"USER_SESSION_INVALID","errorMsg":"private-data"}`} {
		t.Run(body, func(t *testing.T) {
			var commands atomic.Int32
			c := mobileTestClient(t, mobileDeviceHandler(t, func(w http.ResponseWriter, r *http.Request) { commands.Add(1); fmt.Fprint(w, body) }))
			if err := c.Execute(context.Background(), "sample-plug", "turn_on"); err == nil || strings.Contains(err.Error(), "private-data") {
				t.Fatalf("unaccepted commands must fail without leaking response data: %v", err)
			}
			if commands.Load() != 1 {
				t.Error("failed mobile commands must never be retried")
			}
		})
	}
}

func TestMobileTransportAndResponseErrors(t *testing.T) {
	for _, body := range []string{`not JSON`, `{}`, `null`, `{} {}`, `{"success":true}`, `{"success":true,"result":null}`, strings.Repeat("x", maxResponseBytes+1), `{"success":false,"errorCode":"private-data","errorMsg":"private-data"}`} {
		c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		if _, err := c.Discover(context.Background()); err == nil || strings.Contains(err.Error(), "private-data") {
			t.Errorf("malformed or rejected responses must fail safely: %v", err)
		}
	}
	for _, status := range []int{302, 401, 403, 429, 500} {
		c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://example.invalid")
			w.WriteHeader(status)
		})
		_, err := c.Discover(context.Background())
		var provider *ProviderError
		if !errors.As(err, &provider) || provider.StatusCode != status {
			t.Errorf("HTTP failures and redirects must preserve safe status: %v", err)
		}
	}
}

func TestMobileCanceledAndTimeout(t *testing.T) {
	c := mobileTestClient(t, func(w http.ResponseWriter, r *http.Request) { _ = r.ParseForm(); <-r.Context().Done() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Discover(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discovery must preserve context cancellation: %v", err)
	}
	c.http.Timeout = 30 * time.Millisecond
	if _, err := c.Discover(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("mobile timeouts must remain identifiable: %v", err)
	}
}

func TestMobileConfigValidation(t *testing.T) {
	for _, change := range []func(*MobileConfig){
		func(c *MobileConfig) { c.DeviceID = "" },
		func(c *MobileConfig) { c.DeviceID = strings.Repeat("z", 32) },
		func(c *MobileConfig) { c.Password = "" }, func(c *MobileConfig) { c.AppSecret = " " }, func(c *MobileConfig) { c.SuperSecret = "" },
		func(c *MobileConfig) { c.Email = "" }, func(c *MobileConfig) { c.SwitchDP = "switch_1" }, func(c *MobileConfig) { c.SwitchDP = "0" },
		func(c *MobileConfig) { c.SwitchDP = "01" }, func(c *MobileConfig) { c.RequestTimeout = "0s" }, func(c *MobileConfig) { c.RequestTimeout = "bad" },
	} {
		cfg := completeMobileConfig()
		change(&cfg)
		if _, err := NewMobileClient(cfg, nil); err == nil {
			t.Error("invalid mobile settings must fail before contacting the provider")
		}
	}
	cfg := completeMobileConfig()
	cfg.SwitchDP = ""
	if _, err := NewMobileClient(cfg, nil); err != nil {
		t.Fatalf("inspection must permit an unset switch DP: %v", err)
	}
	if _, err := NewClient(Config{Mobile: &cfg}, nil); err == nil {
		t.Error("Cloud constructor must reject mobile settings instead of silently selecting Cloud")
	}
}

func TestMobileConcurrentDiscovery(t *testing.T) {
	c := mobileTestClient(t, mobileDeviceHandler(t, func(http.ResponseWriter, *http.Request) { t.Error("discovery must not write") }))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Discover(context.Background()); err != nil {
				t.Errorf("concurrent discovery must share its session safely: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestMobileUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("untrusted TLS must block mobile authentication") }))
	defer server.Close()
	c, err := NewMobileClient(completeMobileConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.endpoint = server.URL
	if _, err := c.Discover(context.Background()); err == nil || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("mobile TLS validation must fail without exposing endpoints: %v", err)
	}
}
