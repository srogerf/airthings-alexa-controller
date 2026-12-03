// client.go signs Tuya Cloud requests and manages access tokens and safe HTTP errors.

package topgreener

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxResponseBytes = 1 << 20

// HTTPClient implements Tuya's cloud-authorization request protocol. Credentials
// and tokens stay in memory; this type never loads files or logs their contents.
type HTTPClient struct {
	config    Config
	http      *http.Client
	now       func() time.Time
	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

// ProviderError exposes HTTP status or a provider code without echoing vendor
// messages, response bodies, credentials, or device identifiers.
type ProviderError struct {
	Operation  string
	StatusCode int
	Code       string
}

func (e *ProviderError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("topgreener %s returned HTTP %d", e.Operation, e.StatusCode)
	}
	return fmt.Sprintf("topgreener %s failed (Tuya code %s)", e.Operation, e.Code)
}

type envelope struct {
	Success *bool           `json:"success"`
	Code    json.RawMessage `json:"code"`
	Result  json.RawMessage `json:"result"`
}

type requestSpec struct {
	method string
	path   string
	body   []byte
}

func (c *HTTPClient) signedRequest(ctx context.Context, spec requestSpec, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, spec.method, c.config.BaseURL+spec.path, bytes.NewReader(spec.body))
	if err != nil {
		return nil, errors.New("topgreener request could not be created")
	}
	timestamp := strconv.FormatInt(c.now().UnixMilli(), 10)
	digest := sha256.Sum256(spec.body)
	canonical := spec.method + "\n" + hex.EncodeToString(digest[:]) + "\n\n" + req.URL.RequestURI()
	mac := hmac.New(sha256.New, []byte(c.config.ClientSecret))
	mac.Write([]byte(c.config.ClientID + token + timestamp + canonical))
	req.Header.Set("client_id", c.config.ClientID)
	req.Header.Set("t", timestamp)
	req.Header.Set("sign_method", "HMAC-SHA256")
	req.Header.Set("sign", strings.ToUpper(hex.EncodeToString(mac.Sum(nil))))
	if token != "" {
		req.Header.Set("access_token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func safeRequestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return context.DeadlineExceeded
	}
	return errors.New("topgreener HTTP request failed")
}

func (c *HTTPClient) exchange(req *http.Request, operation string) (json.RawMessage, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, safeRequestError(req.Context(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &ProviderError{Operation: operation, StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, safeRequestError(req.Context(), err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("topgreener response exceeds size limit")
	}
	var response envelope
	if json.Unmarshal(body, &response) != nil || response.Success == nil {
		return nil, errors.New("topgreener returned an invalid response envelope")
	}
	if !*response.Success {
		// Only bounded numeric codes are public. Provider messages can contain data.
		var code json.Number
		safeCode := "unknown"
		if json.Unmarshal(response.Code, &code) == nil {
			value := strings.Trim(string(response.Code), "\"")
			if len(value) > 0 && len(value) <= 10 && strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
				safeCode = value
			}
		}
		return nil, &ProviderError{Operation: operation, Code: safeCode}
	}
	if len(response.Result) == 0 || bytes.Equal(response.Result, []byte("null")) {
		return nil, errors.New("topgreener response is missing its result")
	}
	return response.Result, nil
}

func (c *HTTPClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.token != "" && c.now().Before(c.expiresAt) {
		return c.token, nil
	}
	req, err := c.signedRequest(ctx, requestSpec{method: http.MethodGet, path: "/v1.0/token?grant_type=1"}, "")
	if err != nil {
		return "", err
	}
	started := c.now()
	result, err := c.exchange(req, "token")
	if err != nil {
		return "", err
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpireTime  int64  `json:"expire_time"`
	}
	if json.Unmarshal(result, &token) != nil || token.AccessToken == "" || strings.ContainsAny(token.AccessToken, " \r\n\t") || token.ExpireTime <= 0 || token.ExpireTime > 31536000 {
		return "", errors.New("topgreener token response contains no valid access token or expiry")
	}
	lifetime := time.Duration(token.ExpireTime) * time.Second
	margin := lifetime / 10
	if margin > 30*time.Second {
		margin = 30 * time.Second
	}
	c.token = token.AccessToken
	c.expiresAt = started.Add(lifetime - margin)
	return c.token, nil
}

func (c *HTTPClient) request(ctx context.Context, method, path string, body []byte) (json.RawMessage, error) {
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := c.signedRequest(ctx, requestSpec{method: method, path: path, body: body}, token)
	if err != nil {
		return nil, err
	}
	result, err := c.exchange(req, "device")
	var provider *ProviderError
	if errors.As(err, &provider) && (provider.StatusCode == http.StatusUnauthorized || provider.Code == "1010" || provider.Code == "1011") {
		c.mu.Lock()
		if c.token == token {
			c.token = ""
		}
		c.mu.Unlock()
	}
	// Never automatically retry a command whose acceptance is uncertain.
	return result, err
}

var _ Client = (*HTTPClient)(nil)
