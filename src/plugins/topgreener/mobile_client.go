// mobile_client.go handles OEM request signing, authentication, and mobile sessions.

// Package topgreener supports the TOPGREENER OEM mobile protocol as well as Tuya Cloud.
package topgreener

import (
	"context"
	"crypto/hmac"
	"crypto/md5" // #nosec G501 -- Required by the OEM signing and password wire protocol, inside HTTPS.
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MobileClient uses the US TOPGREENER app account. All credentials and session
// state stay in memory; the caller owns configuration and any persistence.
// The mutex serializes login and requests, preventing duplicate login and races.
type MobileClient struct {
	cfg                     MobileConfig
	endpoint, deviceID, sid string
	http                    *http.Client
	mu                      sync.Mutex
}

func mobileErrorCode(code string) string {
	switch code {
	case "USER_SESSION_INVALID", "USER_SESSION_EXPIRED", "USER_PASSWD_WRONG", "PERMISSION_DENIED", "USER_SESSION_KICKOUT":
		return code
	default:
		return "unknown"
	}
}

// request requires the caller to hold mu throughout the operation.
func (c *MobileClient) request(ctx context.Context, action string, data map[string]any, gid string) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.sid == "" {
		if err := c.login(ctx); err != nil {
			return nil, err
		}
	}
	return c.send(ctx, action, data, gid)
}

// appChKey matches libthing_security.so getChKey, verified with synthetic native emulation.
func appChKey(cfg MobileConfig) string {
	mac := hmac.New(sha256.New, []byte(cfg.ClientID))
	mac.Write([]byte(cfg.PackageName + "_" + cfg.AppCertHash))
	return hex.EncodeToString(mac.Sum(nil))[8:16]
}

func mobileSignature(cfg MobileConfig, p url.Values) string {
	keys := []string{}
	for key := range p {
		switch key {
		case "a", "v", "lat", "lon", "lang", "deviceId", "appVersion", "ttid", "isH5", "h5Token", "os", "clientId", "postData", "time", "requestId", "et", "n4h5", "sid", "chKey", "sp":
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	pairs := []string{}
	for _, key := range keys {
		value := p.Get(key)
		if key == "postData" {
			sum := md5.Sum([]byte(value)) // #nosec G401 -- OEM postData digest is authenticated by HMAC-SHA256.
			s := hex.EncodeToString(sum[:])
			value = s[8:16] + s[0:8] + s[24:32] + s[16:24]
		}
		if value != "" {
			pairs = append(pairs, key+"="+value)
		}
	}
	signingKey := cfg.PackageName + "_" + cfg.AppCertHash + "_" + cfg.SuperSecret + "_" + cfg.AppSecret
	mac := hmac.New(sha256.New, []byte(signingKey))
	mac.Write([]byte(strings.Join(pairs, "||")))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *MobileClient) parameters(action string, data map[string]any, gid string) (url.Values, error) {
	// Only protocol operations owned by this client are accepted.
	switch action {
	case "tuya.m.user.username.token.get", "tuya.m.user.email.password.login", "tuya.m.location.list", "tuya.m.my.group.device.list", "thing.m.device.get", "thing.m.device.dp.publish":
	default:
		return nil, errors.New("topgreener unsupported mobile operation")
	}
	requestID := make([]byte, 16)
	if _, err := rand.Read(requestID); err != nil {
		return nil, errors.New("request ID generation failed")
	}
	requestID[6] = (requestID[6] & 0x0f) | 0x40
	requestID[8] = (requestID[8] & 0x3f) | 0x80
	requestIDText := fmt.Sprintf("%x-%x-%x-%x-%x", requestID[0:4], requestID[4:6], requestID[6:8], requestID[8:10], requestID[10:16])
	p := url.Values{"a": {action}, "deviceId": {c.deviceID}, "os": {"Android"}, "lang": {"en"}, "v": {"1.0"}, "clientId": {c.cfg.ClientID}, "requestId": {requestIDText}, "time": {strconv.FormatInt(time.Now().Unix(), 10)}, "et": {"0.0.1"}, "ttid": {c.cfg.AppTTID}, "appVersion": {c.cfg.AppVersion}}
	if strings.HasPrefix(action, "tuya.m.user.") {
		p.Set("a", strings.Replace(action, "tuya.", "thing.", 1))
	}
	if action == "tuya.m.user.username.token.get" {
		p.Set("v", "2.0")
	}
	if action == "tuya.m.user.email.password.login" {
		p.Set("v", "3.0")
	}
	if action == "tuya.m.my.group.device.list" {
		p.Set("v", "2.1")
	}
	if action == "thing.m.device.get" {
		p.Set("v", "4.1")
	}
	p.Set("channel", "oem")
	p.Set("sdkVersion", "5.5.0")
	p.Set("deviceCoreVersion", "5.5.0")
	p.Set("nd", "1")
	p.Set("bizData", `{"customDomainSupport":"1","nd":"1"}`)
	p.Set("lang", "en_US")
	p.Set("timeZoneId", "America/Los_Angeles")
	p.Set("chKey", appChKey(c.cfg))
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return nil, errors.New("request encoding failed")
		}
		p.Set("postData", string(raw))
	}
	if gid != "" {
		p.Set("gid", gid)
	}
	if c.sid != "" {
		p.Set("sid", c.sid)
	}
	p.Set("sign", mobileSignature(c.cfg, p))

	return p, nil
}

func (c *MobileClient) send(ctx context.Context, action string, data map[string]any, gid string) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := c.parameters(action, data, gid)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(p.Encode()))
	if err != nil {
		return nil, errors.New("request creation failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Thing-UA=APP/Android/"+c.cfg.AppVersion+"/SDK/5.5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, safeRequestError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			c.sid = ""
		}
		return nil, &ProviderError{Operation: "mobile request", StatusCode: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, safeRequestError(ctx, err)
	}
	if len(raw) > maxResponseBytes {
		return nil, errors.New("topgreener mobile response exceeds size limit")
	}
	return c.decodeResponse(raw)
}

func (c *MobileClient) decodeResponse(raw []byte) (json.RawMessage, error) {
	var envelope struct {
		Success   *bool           `json:"success"`
		Result    json.RawMessage `json:"result"`
		ErrorCode string          `json:"errorCode"`
		ErrorMsg  string          `json:"errorMsg"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Success == nil {
		return nil, errors.New("TOPGREENER returned invalid JSON")
	}
	if !*envelope.Success {
		c.sid = "" // A later operation can reauthenticate; never retry this one.
		return nil, &ProviderError{Operation: "mobile request", Code: mobileErrorCode(envelope.ErrorCode)}
	}
	if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return nil, errors.New("topgreener mobile response has no result")
	}
	return envelope.Result, nil
}

func (c *MobileClient) loginChallenge(ctx context.Context) (json.RawMessage, error) {
	return c.send(ctx, "tuya.m.user.username.token.get", map[string]any{"countryCode": "1", "username": c.cfg.Email, "isUid": false}, "")
}

func parseLoginKey(raw json.RawMessage) (*rsa.PublicKey, string, error) {
	var challenge struct {
		Exponent  string `json:"exponent"`
		PublicKey string `json:"publicKey"`
		PBKey     string `json:"pbKey"`
		Token     string `json:"token"`
	}
	if json.Unmarshal(raw, &challenge) != nil || challenge.Token == "" {
		return nil, "", errors.New("invalid login challenge")
	}
	var key *rsa.PublicKey
	if challenge.PBKey != "" {
		if len(challenge.PBKey) > 8192 {
			return nil, "", errors.New("invalid modern login key")
		}
		der, err := base64.StdEncoding.DecodeString(challenge.PBKey)
		if err != nil {
			return nil, "", errors.New("invalid modern login key")
		}
		parsed, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return nil, "", errors.New("invalid modern login key")
		}
		var ok bool
		key, ok = parsed.(*rsa.PublicKey)
		if !ok {
			return nil, "", errors.New("unsupported login key type")
		}
	} else {
		exponent, ok := new(big.Int).SetString(challenge.Exponent, 10)
		if !ok || !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 2147483647 {
			return nil, "", errors.New("invalid login exponent")
		}
		modulus, ok := new(big.Int).SetString(challenge.PublicKey, 10)
		if !ok || modulus.Sign() <= 0 {
			return nil, "", errors.New("invalid login key")
		}
		key = &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}
	}
	if key.N.BitLen() < 1024 || key.N.BitLen() > 4096 || key.E < 3 || key.E%2 == 0 {
		return nil, "", errors.New("unsupported login RSA key")
	}
	return key, challenge.Token, nil
}

func (c *MobileClient) login(ctx context.Context) error {
	raw, err := c.loginChallenge(ctx)
	if err != nil {
		return fmt.Errorf("login challenge: %w", err)
	}
	key, token, err := parseLoginKey(raw)
	if err != nil {
		return err
	}

	sum := md5.Sum([]byte(c.cfg.Password)) // #nosec G401 -- OEM login requires RSA encryption of the MD5 password digest.
	encoded, err := rsa.EncryptPKCS1v15(rand.Reader, key, []byte(hex.EncodeToString(sum[:])))
	if err != nil {
		return errors.New("login password encryption failed")
	}

	raw, err = c.send(ctx, "tuya.m.user.email.password.login", map[string]any{"countryCode": "1", "email": c.cfg.Email, "passwd": hex.EncodeToString(encoded), "ifencrypt": 1, "options": `{"group": 1, "mfaCode": ""}`, "token": token}, "")
	if err != nil {
		return fmt.Errorf("account login: %w", err)
	}
	var result struct {
		SID    string `json:"sid"`
		Domain struct {
			MobileAPIURL string `json:"mobileApiUrl"`
		} `json:"domain"`
	}
	if json.Unmarshal(raw, &result) != nil || result.SID == "" {
		return errors.New("account login did not return a session")
	}
	if result.Domain.MobileAPIURL != "" {
		u, err := url.Parse(result.Domain.MobileAPIURL)
		allowed := err == nil && u.Scheme == "https" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Port() == "" && (u.Path == "" || u.Path == "/") && (u.Host == "a1-us.iotbing.com" || u.Host == "a1.tuyaus.com")
		if !allowed {
			return errors.New("account login returned an unrecognized API host; session was not sent to it")
		}
		c.endpoint = strings.TrimRight(result.Domain.MobileAPIURL, "/") + "/api.json"
	}
	c.sid = result.SID
	return nil
}
