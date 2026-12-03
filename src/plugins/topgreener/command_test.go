package topgreener

import (
	"github.com/srogerf/airthings-alexa-controller/api"
	"testing"
)

func TestOfflineCommandDescriptionUsesConfiguredSwitch(t *testing.T) {
	for _, client := range []DeviceClient{&MobileClient{cfg: MobileConfig{SwitchDP: "2"}}, &HTTPClient{config: Config{SwitchCode: "switch_2"}}} {
		plugin := &Plugin{Client: client}
		for _, action := range []string{"turn_on", "turn_off"} {
			property, err := plugin.DescribeCommand(api.Command{Destination: "synthetic-plug", Action: action})
			if err != nil || (property.Code != "2" && property.Code != "switch_2") || (string(property.Value) == "true") != (action == "turn_on") {
				t.Fatalf("offline command inspection must return the exact configured outlet and expected Boolean value: %v", err)
			}
		}
		for _, command := range []api.Command{{Destination: "../unsafe", Action: "turn_on"}, {Destination: "synthetic-plug", Action: "typo"}} {
			if _, err := plugin.DescribeCommand(command); err == nil {
				t.Fatal("invalid commands must fail offline before any provider access")
			}
		}
	}
	for _, client := range []DeviceClient{&MobileClient{}, &HTTPClient{}} {
		if _, err := (&Plugin{Client: client}).DescribeCommand(api.Command{Destination: "synthetic-plug", Action: "turn_on"}); err == nil {
			t.Fatal("missing switch configuration must prevent writes during offline validation")
		}
	}
}
