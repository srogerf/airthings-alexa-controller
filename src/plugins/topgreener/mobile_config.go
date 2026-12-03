// mobile_config.go validates OEM account settings and constructs the mobile client.

package topgreener

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

// MobileConfig contains private app signing material and existing US account
// credentials. These are distinct from Tuya Cloud project credentials.
// SwitchDP is a numeric data-point ID, not a Cloud switch_code.
type MobileConfig struct {
	// DeviceID is a stable, caller-persisted 32-character lowercase hex app identity.
	DeviceID       string `json:"device_id"`
	PackageName    string `json:"package_name"`
	AppTTID        string `json:"app_ttid"`
	AppVersion     string `json:"app_version"`
	ClientID       string `json:"client_id"`
	AppSecret      string `json:"app_secret"`
	SuperSecret    string `json:"super_secret"`
	AppCertHash    string `json:"app_certhash"`
	Email          string `json:"email"`
	Password       string `json:"password"`
	SwitchDP       string `json:"switch_dp"`
	RequestTimeout string `json:"request_timeout,omitempty"`
}

// NewMobileClient constructs a US OEM client without network access. A blank
// SwitchDP permits discovery and status only. Injected transports retain TLS
// policy; this constructor always supplies a timeout and rejects redirects.
func NewMobileClient(cfg MobileConfig, transport *http.Client) (*MobileClient, error) {
	for _, value := range []string{cfg.PackageName, cfg.AppTTID, cfg.AppVersion, cfg.ClientID, cfg.AppSecret, cfg.SuperSecret, cfg.AppCertHash, cfg.Email, cfg.Password} {
		if strings.TrimSpace(value) == "" {
			return nil, errors.New("topgreener mobile signing settings and account credentials are required")
		}
	}
	if len(cfg.DeviceID) != 32 || strings.Trim(cfg.DeviceID, "0123456789abcdef") != "" {
		return nil, errors.New("topgreener mobile device_id must be a stable 32-character lowercase hex app identity")
	}
	if cfg.SwitchDP != "" && !validDP(cfg.SwitchDP) {
		return nil, errors.New("topgreener mobile switch_dp must be a positive numeric data-point ID")
	}
	timeout := 15 * time.Second
	if cfg.RequestTimeout != "" {
		var err error
		timeout, err = time.ParseDuration(cfg.RequestTimeout)
		if err != nil || timeout <= 0 {
			return nil, errors.New("topgreener mobile request_timeout must be a positive duration")
		}
	}
	httpClient := http.Client{}
	if transport != nil {
		httpClient = *transport
	}
	httpClient.Timeout = timeout
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &MobileClient{cfg: cfg, endpoint: "https://a1-us.iotbing.com/api.json", deviceID: cfg.DeviceID, http: &httpClient}, nil
}

func validDP(value string) bool {
	if len(value) == 0 || len(value) > 3 || value[0] == '0' {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}
