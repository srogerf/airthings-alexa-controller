// plugins.go assembles configured plugin instances for the application runtime.

package application

import (
	"errors"
	"sort"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/config"
	"github.com/srogerf/airthings-alexa-controller/src/plugins"
)

// LoadPlugins constructs named instances in stable order without provider calls.
// Configuration owns declaration validation; providers own typed construction.
func LoadPlugins(cfg config.File) (map[string]api.Plugin, error) {
	all, err := cfg.PluginInstances()
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, errors.New("configure at least one plugin instance")
	}
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	loaded := map[string]api.Plugin{}
	for _, name := range names {
		instance := all[name]
		plugin, err := plugins.Load(instance.Implementation, instance.Settings)
		if err != nil {
			return nil, err
		}
		loaded[name] = plugin
	}
	return loaded, nil
}
