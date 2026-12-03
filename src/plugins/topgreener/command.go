// command.go validates switch commands offline and describes their expected reported state.

package topgreener

import (
	"errors"
	"github.com/srogerf/airthings-alexa-controller/api"
)

func describeSwitch(command api.Command, code string) (api.Property, error) {
	if !validID(command.Destination) {
		return api.Property{}, errors.New("topgreener destination identifier is invalid")
	}
	if command.Action != "turn_on" && command.Action != "turn_off" {
		return api.Property{}, errors.New("topgreener action must be turn_on or turn_off")
	}
	if code == "" {
		return api.Property{}, errors.New("topgreener switch data point must be configured before writing")
	}
	value := []byte("false")
	if command.Action == "turn_on" {
		value = []byte("true")
	}
	return api.Property{Code: code, Value: value}, nil
}

func (c *MobileClient) DescribeCommand(command api.Command) (api.Property, error) {
	if !validDP(c.cfg.SwitchDP) {
		return api.Property{}, errors.New("topgreener switch_dp must be configured as a positive numeric data point")
	}
	return describeSwitch(command, c.cfg.SwitchDP)
}
func (c *HTTPClient) DescribeCommand(command api.Command) (api.Property, error) {
	if !validID(c.config.SwitchCode) {
		return api.Property{}, errors.New("topgreener switch_code must be configured as a valid status code")
	}
	return describeSwitch(command, c.config.SwitchCode)
}
func (p *Plugin) DescribeCommand(command api.Command) (api.Property, error) {
	if p.Client == nil {
		return api.Property{}, ErrClientRequired
	}
	inspector, ok := p.Client.(api.CommandInspector)
	if !ok {
		return api.Property{}, api.ErrNotImplemented
	}
	return inspector.DescribeCommand(command)
}
