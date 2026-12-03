// loader.go parses provider settings and constructs compiled-in plugins without network calls.

// Package plugins loads compiled-in implementations of the common plugin API.
// Callers own file loading and pass only the selected instance's JSON settings.
package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/airthings"
	"github.com/srogerf/airthings-alexa-controller/src/plugins/topgreener"
)

// Load constructs one plugin without network requests. Configuration file
// parsing, instance selection and scheduling remain application responsibilities.
func Load(implementation string, settings json.RawMessage) (api.Plugin, error) {
	switch implementation {
	case "airthings":
		var config airthings.Config
		if decodeSettings(settings, &config) != nil {
			return nil, errors.New("invalid typed Airthings settings")
		}
		plugin, err := airthings.NewPlugin(config, nil)
		if err != nil {
			return nil, err
		}
		return plugin, nil
	case "topgreener":
		var config topgreener.Config
		if decodeSettings(settings, &config) != nil {
			return nil, errors.New("invalid typed TOPGREENER settings")
		}
		plugin, err := topgreener.NewPlugin(config, nil)
		if err != nil {
			return nil, err
		}
		return plugin, nil
	default:
		return nil, errors.New("unknown plugin implementation")
	}
}

func decodeSettings(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid trailing settings")
	}
	return nil
}
