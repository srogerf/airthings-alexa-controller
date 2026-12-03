// client.go handles Airthings authentication, account selection, discovery, and HTTP requests.

package airthings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	DefaultBaseURL   = "https://consumer-api.airthings.com"
	DefaultTokenURL  = "https://accounts-api.airthings.com/v1/token"
	maxResponseBytes = 1 << 20
)

var ErrMeasurementUnavailable = errors.New("airthings measurement unavailable")

// Config is supplied by the caller; the plugin never loads files or environment.
// AccountID may be omitted when the credentials have access to exactly one account.
// BaseURL and TokenURL default to Airthings' production endpoints.
type Config struct {
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret"`
	AccountID      string `json:"account_id,omitempty"`
	BaseURL        string `json:"base_url,omitempty"`
	TokenURL       string `json:"token_url,omitempty"`
	RequestTimeout string `json:"request_timeout,omitempty"`
	Unit           string `json:"unit,omitempty"`
}

// Device describes a discovered source and its available measurement types.
type Device struct {
	SerialNumber string   `json:"serialNumber"`
	Name         string   `json:"name"`
	Sensors      []string `json:"sensors"`
}

// HTTPClient implements Client using the consumer API. Token acquisition and
// renewal are serialized so one instance can be shared by multiple readers.
type HTTPClient struct {
	config    Config
	http      *http.Client
	mu        sync.Mutex
	token     string
	expiresAt time.Time
	accountMu sync.Mutex
	account   string
}

// NewClient creates a client without making network calls. An optional HTTP
// client supplies the transport; timeout and redirect policy are enforced here.
func NewClient(config Config, transport *http.Client) (*HTTPClient, error) {
	if strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.ClientSecret) == "" {
		return nil, errors.New("airthings client_id and client_secret are required")
	}
	if config.BaseURL == "" {
		config.BaseURL = DefaultBaseURL
	}
	if config.TokenURL == "" {
		config.TokenURL = DefaultTokenURL
	}
	for _, endpoint := range []string{config.BaseURL, config.TokenURL} {
		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("airthings endpoints must be HTTPS URLs without credentials, query, or fragment")
		}
	}
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	if config.AccountID != "" && !validID(config.AccountID) {
		return nil, errors.New("airthings account_id is invalid")
	}
	if config.Unit == "" {
		config.Unit = "metric"
	}
	if config.Unit != "metric" && config.Unit != "imperial" {
		return nil, errors.New("airthings unit must be metric or imperial")
	}
	timeout := 15 * time.Second
	if config.RequestTimeout != "" {
		parsed, err := time.ParseDuration(config.RequestTimeout)
		if err != nil || parsed <= 0 {
			return nil, errors.New("airthings request_timeout must be a positive duration")
		}
		timeout = parsed
	}
	hc := http.Client{}
	if transport != nil {
		hc = *transport
	}
	hc.Timeout = timeout
	// Never forward credentials or bearer tokens to redirect destinations.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &HTTPClient{config: config, http: &hc}, nil
}

// StatusError exposes only an operation and HTTP status, never response bodies.
// Callers may use errors.As to distinguish authentication and rate-limit errors.
type StatusError struct {
	Operation  string
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("airthings %s returned HTTP %d", e.Operation, e.StatusCode)
}

// exchange bounds JSON responses and deliberately excludes URL and body content
// from errors, since both may contain credentials or private account data.
func (c *HTTPClient) exchange(req *http.Request, operation string, result any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return context.DeadlineExceeded
		}
		return fmt.Errorf("airthings %s request failed", operation)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &StatusError{Operation: operation, StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if req.Context().Err() != nil {
		return req.Context().Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if err != nil || len(body) > maxResponseBytes {
		return fmt.Errorf("airthings %s response could not be read within size limit", operation)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(result); err != nil {
		return fmt.Errorf("airthings %s returned invalid JSON", operation)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("airthings %s returned trailing data", operation)
	}
	return nil
}

func (c *HTTPClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.token != "" && time.Now().Before(c.expiresAt) {
		return c.token, nil
	}
	body, _ := json.Marshal(map[string]any{
		"grant_type": "client_credentials", "client_id": c.config.ClientID,
		"client_secret": c.config.ClientSecret, "scope": []string{"read:device:current_values"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.TokenURL, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("airthings token request could not be created")
	}
	req.Header.Set("Content-Type", "application/json")
	var token struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	started := time.Now()
	if err := c.exchange(req, "token", &token); err != nil {
		return "", err
	}
	if token.AccessToken == "" || strings.ContainsAny(token.AccessToken, " \t\r\n") ||
		!strings.EqualFold(token.TokenType, "Bearer") || token.ExpiresIn <= 0 || token.ExpiresIn > 31536000 {
		return "", errors.New("airthings token response is missing a valid bearer token or expiry")
	}
	c.token = token.AccessToken
	// Renew slightly early, proportional to the token lifetime (at most 30s).
	lifetime := time.Duration(token.ExpiresIn) * time.Second
	margin := lifetime / 10
	if margin > 30*time.Second {
		margin = 30 * time.Second
	}
	c.expiresAt = started.Add(lifetime - margin)
	return c.token, nil
}

func (c *HTTPClient) get(ctx context.Context, path, operation string, result any) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.config.BaseURL+path, nil)
	if err != nil {
		return errors.New("airthings data request could not be created")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	err = c.exchange(req, operation, result)
	var status *StatusError
	if errors.As(err, &status) && status.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		if c.token == token {
			c.token = ""
		}
		c.mu.Unlock()
	}
	return err
}

func validID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (c *HTTPClient) accountID(ctx context.Context) (string, error) {
	if c.config.AccountID != "" {
		return c.config.AccountID, nil
	}
	c.accountMu.Lock()
	defer c.accountMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.account != "" {
		return c.account, nil
	}
	var response struct {
		Accounts []struct {
			ID string `json:"id"`
		} `json:"accounts"`
	}
	if err := c.get(ctx, "/v1/accounts", "accounts", &response); err != nil {
		return "", err
	}
	if len(response.Accounts) != 1 || !validID(response.Accounts[0].ID) {
		return "", errors.New("airthings requires exactly one account or an explicit account_id in configuration")
	}
	c.account = response.Accounts[0].ID
	return c.account, nil
}

// ListDevices discovers the devices in the configured (or sole) account.
func (c *HTTPClient) ListDevices(ctx context.Context) ([]Device, error) {
	account, err := c.accountID(ctx)
	if err != nil {
		return nil, err
	}
	var response struct {
		Devices []Device `json:"devices"`
	}
	if err := c.get(ctx, "/v1/accounts/"+account+"/devices", "devices", &response); err != nil {
		return nil, err
	}
	if response.Devices == nil {
		return nil, errors.New("airthings devices response is missing its device list")
	}
	for _, device := range response.Devices {
		if !validID(device.SerialNumber) {
			return nil, errors.New("airthings devices response contains an invalid source identifier")
		}
	}
	return response.Devices, nil
}

var _ Client = (*HTTPClient)(nil)
