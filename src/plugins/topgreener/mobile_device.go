// mobile_device.go discovers owned devices, reads data points, and sends mobile switch commands.

package topgreener

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/srogerf/airthings-alexa-controller/api"
	"sort"
)

// MobileDevice identifies an account-owned device and its home group. Discovery
// includes its display name, but excludes local keys, IP addresses and other
// account metadata. Treat names and identifiers as private account data.
type MobileDevice struct {
	ID      string `json:"devId"`
	Name    string `json:"name,omitempty"`
	GroupID string `json:"-"`
}

// Discover lists devices from the authenticated account's homes, without writes.
func (c *MobileClient) Discover(ctx context.Context) ([]MobileDevice, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.discover(ctx)
}

func (c *MobileClient) discover(ctx context.Context) ([]MobileDevice, error) {
	raw, err := c.request(ctx, "tuya.m.location.list", nil, "")
	if err != nil {
		return nil, err
	}
	var homes []struct {
		GroupID json.Number `json:"groupId"`
	}
	if json.Unmarshal(raw, &homes) != nil || homes == nil {
		return nil, errors.New("topgreener mobile home list is invalid")
	}
	devices := []MobileDevice{}
	seen := map[string]bool{}
	for _, home := range homes {
		gid := home.GroupID.String()
		if !validID(gid) || gid == "0" {
			return nil, errors.New("topgreener mobile home has no valid group ID")
		}
		raw, err = c.request(ctx, "tuya.m.my.group.device.list", nil, gid)
		if err != nil {
			return nil, err
		}
		var list []MobileDevice
		if json.Unmarshal(raw, &list) != nil || list == nil {
			return nil, errors.New("topgreener mobile device list is invalid")
		}
		for _, device := range list {
			if !validID(device.ID) {
				return nil, errors.New("topgreener mobile device identifier is invalid")
			}
			if !seen[device.ID] {
				device.GroupID = gid
				devices = append(devices, device)
				seen[device.ID] = true
			}
		}
	}
	return devices, nil
}

// deviceStatus checks account ownership before fetching the device's reported
// data points. Caller holds mu. Device values are never logged by this client.
func (c *MobileClient) deviceStatus(ctx context.Context, destination string) (string, []Status, error) {
	devices, err := c.discover(ctx)
	if err != nil {
		return "", nil, err
	}
	gid := ""
	for _, device := range devices {
		if device.ID == destination {
			gid = device.GroupID
			break
		}
	}
	if gid == "" {
		return "", nil, errors.New("topgreener mobile destination is not in the account device list")
	}
	raw, err := c.request(ctx, "thing.m.device.get", map[string]any{"devId": destination}, gid)
	if err != nil {
		return "", nil, err
	}
	var response struct {
		ID            string `json:"devId"`
		DataPointInfo struct {
			DPS map[string]json.RawMessage `json:"dps"`
		} `json:"dataPointInfo"`
	}
	if json.Unmarshal(raw, &response) != nil || response.ID != destination || response.DataPointInfo.DPS == nil {
		return "", nil, errors.New("topgreener mobile device status is invalid or unavailable")
	}
	points := response.DataPointInfo.DPS
	codes := make([]string, 0, len(points))
	for code := range points {
		if !validDP(code) {
			return "", nil, errors.New("topgreener mobile status data-point ID is invalid")
		}
		codes = append(codes, code)
	}
	sort.Strings(codes)
	status := make([]Status, 0, len(codes))
	for _, code := range codes {
		status = append(status, Status{Code: code, Value: points[code]})
	}
	return gid, status, nil
}

// Status returns reported numeric data points, which do not prove physical power.
func (c *MobileClient) Status(ctx context.Context, destination string) ([]Status, error) {
	if !validID(destination) {
		return nil, errors.New("topgreener mobile destination identifier is invalid")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, status, err := c.deviceStatus(ctx, destination)
	return status, err
}

// Execute sends one absolute Boolean command to the explicitly configured DP.
// The caller must identify the outlet DP; a Boolean status alone does not prove
// a DP is writable or controls the intended outlet. No writes are retried.
func (c *MobileClient) Execute(ctx context.Context, destination, action string) error {
	if _, err := c.DescribeCommand(api.Command{Destination: destination, Action: action}); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	gid, status, err := c.deviceStatus(ctx, destination)
	if err != nil {
		return err
	}
	supported := false
	for _, property := range status {
		if property.Code == c.cfg.SwitchDP && (string(property.Value) == "true" || string(property.Value) == "false") {
			supported = true
		}
	}
	if !supported {
		return errors.New("topgreener mobile configured switch_dp has no Boolean reported value")
	}
	// APK pqdppqd.pdqppqb encodes dps as a JSON string, not a nested object.
	dps, _ := json.Marshal(map[string]bool{c.cfg.SwitchDP: action == "turn_on"})
	raw, err := c.request(ctx, "thing.m.device.dp.publish", map[string]any{"devId": destination, "gwId": destination, "dps": string(dps)}, gid)
	if err != nil {
		return err
	}
	if string(raw) != "true" {
		return errors.New("topgreener mobile command was not accepted")
	}
	return nil
}

var _ Client = (*MobileClient)(nil)
