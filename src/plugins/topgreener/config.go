// config.go validates Tuya Cloud settings and constructs its HTTP client.

package topgreener

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config is supplied by the caller. The endpoint must match the Tuya project's
// data center. SwitchCode selects a Boolean function, such as switch or switch_1.
// It may be empty for read-only inspection; writes require it explicitly.
type Config struct {
	// Mobile selects the OEM client in application wiring; NewClient remains Cloud-only.
	Mobile         *MobileConfig `json:"mobile,omitempty"`
	ClientID       string        `json:"client_id"`
	ClientSecret   string        `json:"client_secret"`
	BaseURL        string        `json:"base_url"`
	SwitchCode     string        `json:"switch_code"`
	RequestTimeout string        `json:"request_timeout,omitempty"`
}

// NewClient builds a Tuya Cloud client without making network calls. Passing an
// HTTP client permits transport injection; redirects and timeout are owned here.
func NewClient(config Config, transport *http.Client) (*HTTPClient, error) {
	if config.Mobile != nil {
		return nil, errors.New("topgreener mobile settings require NewMobileClient")
	}
	if strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.ClientSecret) == "" {
		return nil, errors.New("topgreener Tuya client_id and client_secret are required")
	}
	endpoint, err := url.Parse(config.BaseURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil ||
		(endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, errors.New("topgreener base_url must be an HTTPS origin without credentials, query or fragment")
	}
	if config.SwitchCode != "" && !validID(config.SwitchCode) {
		return nil, errors.New("topgreener switch_code is invalid")
	}
	timeout := 15 * time.Second
	if config.RequestTimeout != "" {
		timeout, err = time.ParseDuration(config.RequestTimeout)
		if err != nil || timeout <= 0 {
			return nil, errors.New("topgreener request_timeout must be a positive duration")
		}
	}
	hc := http.Client{}
	if transport != nil {
		hc = *transport
	}
	hc.Timeout = timeout
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	return &HTTPClient{config: config, http: &hc, now: time.Now}, nil
}

func validID(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
