package airthings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

func TestHTTPReadsAnyReportedMeasurementThroughPlugin(t *testing.T) {
	for _, tc := range []struct {
		measurement, unit string
		value             float64
	}{
		{"pressure", "hpa", 1013.25}, {"temp", "c", -8.5}, {"humidity", "pct", 0},
		{"co2", "ppm", 450}, {"voc", "ppb", 12}, {"futureSensor_v2", "future-unit", -1.25},
		{"dimensionless", "", 0}, {"radonFutureIndex", "index", 0.7},
	} {
		t.Run(tc.measurement, func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("sn") != "synthetic-source" || r.URL.Query().Get("unit") != "imperial" {
					t.Error("general sensor reads must retain configured source and unit-system selection")
				}
				fmt.Fprintf(w, `{"results":[{"serialNumber":"other-source","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":%q,"value":999,"unit":%q}]},{"serialNumber":"synthetic-source","recordedAt":"2026-12-01T12:00:00Z","sensors":[null,{"sensorType":"radonShortTermAvg","value":2.5,"unit":"pci"},{"sensorType":%q,"value":%v,"unit":%q}]}],"hasNext":false}`, tc.measurement, tc.unit, tc.measurement, tc.value, tc.unit)
			})
			var plugin api.Plugin = &Plugin{Client: client}
			reading, err := plugin.ReadMeasurement(context.Background(), api.ReadRequest{Source: "synthetic-source", Measurement: tc.measurement})
			if err != nil {
				t.Fatalf("the loaded-plugin API must read any reported sensor, including pressure, without a radon-only filter: %v", err)
			}
			if reading.DeviceID != "synthetic-source" || reading.Measurement != tc.measurement || reading.Value != tc.value || reading.Unit != tc.unit || reading.MeasuredAt == nil || !reading.MeasuredAt.Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
				t.Error("general reads must select the requested source/sensor and preserve its value, original units and timestamp")
			}
		})
	}
}

func TestHTTPGeneralSensorMissingAndInvalidSamples(t *testing.T) {
	for _, tc := range []struct {
		name, samples, timestamp string
		unavailable              bool
	}{
		{"absent", `[{"sensorType":"temp","value":20,"unit":"c"}]`, "2026-12-01T12:00:00Z", true},
		{"null", `[{"sensorType":"pressure","value":null,"unit":"hpa"}]`, "2026-12-01T12:00:00Z", true},
		{"missing value", `[{"sensorType":"pressure","unit":"hpa"}]`, "2026-12-01T12:00:00Z", true},
		{"missing timestamp", `[{"sensorType":"pressure","value":1013,"unit":"hpa"}]`, "", false},
		{"invalid timestamp", `[{"sensorType":"pressure","value":1013,"unit":"hpa"}]`, "invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"results":[{"serialNumber":"synthetic-source","recordedAt":%q,"sensors":%s}],"hasNext":false}`, tc.timestamp, tc.samples)
			})
			reading, err := client.FetchReading(context.Background(), "synthetic-source", "pressure")
			if err == nil || errors.Is(err, ErrMeasurementUnavailable) != tc.unavailable || reading != (api.Reading{}) {
				t.Fatalf("absent general samples must be unavailable; malformed metadata must fail without a usable reading: %v", err)
			}
		})
	}
}

func TestHTTPGeneralSensorPaginationAndMissingType(t *testing.T) {
	pages := 0
	client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		pages++
		if r.URL.Query().Get("pageNumber") == "1" {
			io.WriteString(w, `{"results":[{"serialNumber":"synthetic-source","sensors":[{"sensorType":"temp","value":20}]}],"hasNext":true}`)
			return
		}
		io.WriteString(w, `{"results":[{"serialNumber":"synthetic-source","recorded":"2026-12-01T12:00:00","sensors":[{"sensorType":"pressure","value":1013,"unit":"hpa"}]}],"hasNext":false}`)
	})
	if reading, err := client.FetchReading(context.Background(), "synthetic-source", "pressure"); err != nil || reading.Value != 1013 || pages != 2 {
		t.Fatalf("general measurements must follow pagination and accept the legacy UTC timestamp: %v pages=%d", err, pages)
	}
	if _, err := client.FetchReading(context.Background(), "synthetic-source", "unreportedSensor"); !errors.Is(err, ErrMeasurementUnavailable) {
		t.Fatalf("a valid but unreported sensor name must return ErrMeasurementUnavailable: %v", err)
	}
}

func TestHTTPMeasurementNamesValidatedBeforeAuthentication(t *testing.T) {
	client, tokens := testClient(t, "", func(http.ResponseWriter, *http.Request) {
		t.Error("invalid measurement names must not reach the provider")
	})
	for _, name := range []string{"", "../pressure", "pressure?secret=value", "pressure\nprivate"} {
		if _, err := client.FetchReading(context.Background(), "synthetic-source", name); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("invalid measurement names must fail without echoing their contents")
		}
	}
	if tokens.Load() != 0 {
		t.Error("invalid measurement input must fail before acquiring a token")
	}
}

func TestHTTPAdditionalRadonTypesRetainValidation(t *testing.T) {
	for _, tc := range []struct {
		value   float64
		invalid bool
	}{{4, false}, {-1, true}} {
		client, _ := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"results":[{"serialNumber":"synthetic-source","recordedAt":"2026-12-01T12:00:00Z","sensors":[{"sensorType":"radonLongTermAvg","value":%v,"unit":"bq"}]}],"hasNext":false}`, tc.value)
		})
		reading, err := client.FetchReading(context.Background(), "synthetic-source", "radonLongTermAvg")
		if tc.invalid {
			if err == nil {
				t.Error("long-term radon values must remain nonnegative")
			}
			continue
		}
		if err != nil || reading.Unit != "Bq/m³" || reading.Value != tc.value {
			t.Fatalf("long-term radon must be selectable while preserving radon unit normalization: %v", err)
		}
	}
}
