// config.go loads strict application JSON, selects plugin instances, and validates runtime policies.

// Package config loads application configuration without logging credentials.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type Instance struct {
	Implementation string          `json:"implementation"`
	Settings       json.RawMessage `json:"settings"`
}
type Instances struct {
	Readers map[string]Instance `json:"readers"`
	Writers map[string]Instance `json:"writers"`
}
type Runtime struct {
	CycleTimeout        string `json:"cycle_timeout,omitempty"`
	MaxReadingAge       string `json:"max_reading_age,omitempty"`
	ConfirmationTimeout string `json:"confirmation_timeout,omitempty"`
}
type File struct {
	Plugins      Instances                `json:"plugins"`
	Interactions []controller.Interaction `json:"interactions"`
	Runtime      Runtime                  `json:"runtime,omitempty"`
}

func Load(path string) (File, error) {
	file, err := os.Open(path) // #nosec G304 -- Local operator selects this config path; contents are bounded JSON, never executed.
	if err != nil {
		return File{}, errors.New("cannot read configuration file; check --config and file permissions")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return File{}, errors.New("configuration is unreadable or exceeds 1 MiB")
	}
	var result *File
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || result == nil || decoder.Decode(new(any)) != io.EOF {
		return File{}, errors.New("configuration must contain one valid application JSON object with known fields")
	}
	return *result, nil
}

func (f File) ConfirmationDuration() (time.Duration, error) {
	if f.Runtime.ConfirmationTimeout == "" {
		return 10 * time.Minute, nil
	}
	duration, err := time.ParseDuration(f.Runtime.ConfirmationTimeout)
	if err != nil || duration <= 0 {
		return 0, errors.New("runtime.confirmation_timeout must be a positive duration")
	}
	return duration, nil
}

// PluginInstances validates names and returns declarations across both collections.
// Provider settings are interpreted by the provider loader, not configuration.
func (f File) PluginInstances() (map[string]Instance, error) {
	all := map[string]Instance{}
	for _, group := range []map[string]Instance{f.Plugins.Readers, f.Plugins.Writers} {
		for name, instance := range group {
			if name == "" || instance.Implementation == "" {
				return nil, errors.New("plugin instance name and implementation must be nonempty")
			}
			if _, exists := all[name]; exists {
				return nil, errors.New("plugin instance names must be unique across readers and writers")
			}
			all[name] = instance
		}
	}
	return all, nil
}
func (f File) Select(implementation, name string) (Instance, error) {
	all, err := f.PluginInstances()
	if err != nil {
		return Instance{}, err
	}
	if name != "" {
		selected, ok := all[name]
		if !ok || selected.Implementation != implementation {
			return Instance{}, errors.New("--instance must identify a configured instance of --plugin")
		}
		return selected, nil
	}
	var selected Instance
	count := 0
	for _, candidate := range all {
		if candidate.Implementation == implementation {
			selected = candidate
			count++
		}
	}
	if count == 0 {
		return Instance{}, errors.New("no configured instance matches --plugin")
	}
	if count > 1 {
		return Instance{}, errors.New("multiple configured instances match --plugin; select --instance")
	}
	return selected, nil
}

// Durations requires an explicit freshness policy before enabling automation.
func (f File) Durations() (time.Duration, time.Duration, error) {
	timeout := time.Minute
	if f.Runtime.CycleTimeout != "" {
		value, err := time.ParseDuration(f.Runtime.CycleTimeout)
		if err != nil || value <= 0 {
			return 0, 0, errors.New("runtime.cycle_timeout must be a positive duration")
		}
		timeout = value
	}
	age := time.Duration(0)
	if f.Runtime.MaxReadingAge != "" {
		value, err := time.ParseDuration(f.Runtime.MaxReadingAge)
		if err != nil || value < 0 {
			return 0, 0, errors.New("runtime.max_reading_age must be a nonnegative duration")
		}
		age = value
	}
	for _, rule := range f.Interactions {
		if rule.Enabled && age <= 0 {
			return 0, 0, errors.New("enabled automation requires a positive runtime.max_reading_age")
		}
	}
	return timeout, age, nil
}
