// device.go inspects Tuya Cloud functions and status and sends supported switch commands.

package topgreener

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/srogerf/airthings-alexa-controller/api"
	"net/http"
	"strings"
)

// Function describes a device command returned by Tuya's instruction-set API.
type Function = api.Function

// Status is a provider-reported property, not proof of physical appliance state.
type Status = api.Property

type deviceCommand struct {
	Code  string `json:"code"`
	Value bool   `json:"value"`
}

func devicePath(destination, resource string) (string, error) {
	if !validID(destination) {
		return "", errors.New("topgreener destination identifier is invalid")
	}
	return "/v1.0/iot-03/devices/" + destination + "/" + resource, nil
}

// Functions inspects supported commands without changing the plug's state.
func (c *HTTPClient) Functions(ctx context.Context, destination string) ([]Function, error) {
	path, err := devicePath(destination, "functions")
	if err != nil {
		return nil, err
	}
	result, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var response struct {
		Functions []Function `json:"functions"`
	}
	if json.Unmarshal(result, &response) != nil || response.Functions == nil {
		return nil, errors.New("topgreener returned an invalid function list")
	}
	for _, function := range response.Functions {
		if !validID(function.Code) || function.Type == "" {
			return nil, errors.New("topgreener returned invalid function metadata")
		}
	}
	return response.Functions, nil
}

// Status reads the cloud's reported properties without writing to the device.
func (c *HTTPClient) Status(ctx context.Context, destination string) ([]Status, error) {
	path, err := devicePath(destination, "status")
	if err != nil {
		return nil, err
	}
	result, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var response []Status
	if json.Unmarshal(result, &response) != nil || response == nil {
		return nil, errors.New("topgreener returned an invalid status list")
	}
	for _, status := range response {
		if !validID(status.Code) || len(status.Value) == 0 {
			return nil, errors.New("topgreener returned invalid status metadata")
		}
	}
	return response, nil
}

// Execute sends an absolute on/off command only after checking that the
// configured function is Boolean and supported by the destination device.
// Success means Tuya accepted the command; it does not confirm physical power.
func (c *HTTPClient) Execute(ctx context.Context, destination, action string) error {
	path, err := devicePath(destination, "commands")
	if err != nil {
		return err
	}
	if _, err := c.DescribeCommand(api.Command{Destination: destination, Action: action}); err != nil {
		return err
	}
	functions, err := c.Functions(ctx, destination)
	if err != nil {
		return err
	}
	supported := false
	for _, function := range functions {
		if function.Code == c.config.SwitchCode && strings.EqualFold(function.Type, "Boolean") {
			supported = true
			break
		}
	}
	if !supported {
		return errors.New("topgreener configured switch_code is not a supported Boolean command")
	}
	body, err := json.Marshal(struct {
		Commands []deviceCommand `json:"commands"`
	}{Commands: []deviceCommand{
		{Code: c.config.SwitchCode, Value: action == "turn_on"},
	}})
	if err != nil {
		return errors.New("topgreener command could not be encoded")
	}
	result, err := c.request(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	var accepted bool
	if json.Unmarshal(result, &accepted) != nil || !accepted {
		return errors.New("topgreener command was not accepted")
	}
	return nil
}
