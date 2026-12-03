// config.go selects a configured plugin instance and loads it for CLI commands.

package tools

import (
	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/config"
	"github.com/srogerf/airthings-alexa-controller/src/plugins"
)

type pluginConfig = config.Instance
type fileConfig = config.File

func loadSelection(opts options) (pluginConfig, error) {
	cfg, err := config.Load(opts.config)
	if err != nil {
		return pluginConfig{}, err
	}
	return cfg.Select(opts.plugin, opts.instance)
}
func selectInstance(cfg fileConfig, opts options) (pluginConfig, error) {
	return cfg.Select(opts.plugin, opts.instance)
}
func configuredPlugin(opts options) (api.Plugin, error) {
	selected, err := loadSelection(opts)
	if err != nil {
		return nil, err
	}
	return plugins.Load(selected.Implementation, selected.Settings)
}
