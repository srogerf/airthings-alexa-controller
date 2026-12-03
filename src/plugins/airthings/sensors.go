// sensors.go fetches sensor pages and converts provider samples into timestamped readings.

package airthings

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
)

type sensor struct {
	Type  string   `json:"sensorType"`
	Value *float64 `json:"value"`
	Unit  string   `json:"unit"`
}

type sensorResult struct {
	SerialNumber string    `json:"serialNumber"`
	Sensors      []*sensor `json:"sensors"`
	RecordedAt   string    `json:"recordedAt"`
	Recorded     string    `json:"recorded"`
}

// FetchReading reads the latest reported numeric sensor for one source.
// "radon" is an alias for the provider's "radonShortTermAvg" sensor.
// Missing or null samples return ErrMeasurementUnavailable, never a zero reading.
func (c *HTTPClient) FetchReading(ctx context.Context, source, measurement string) (api.Reading, error) {
	if !validID(source) {
		return api.Reading{}, errors.New("airthings source identifier is invalid")
	}
	if !validID(measurement) {
		return api.Reading{}, errors.New("airthings measurement name is invalid")
	}
	sensorType := measurement
	if sensorType == "radon" {
		sensorType = "radonShortTermAvg"
	}
	account, err := c.accountID(ctx)
	if err != nil {
		return api.Reading{}, err
	}
	for page := 1; page <= 100; page++ {
		results, hasNext, err := c.sensorPage(ctx, account, source, page)
		if err != nil {
			return api.Reading{}, err
		}
		for _, result := range results {
			if result.SerialNumber != source {
				continue
			}
			for _, sample := range result.Sensors {
				if sample == nil || sample.Type != sensorType {
					continue
				}
				return sensorReading(result, sample, measurement)
			}
		}
		if !hasNext {
			return api.Reading{}, ErrMeasurementUnavailable
		}
	}
	return api.Reading{}, errors.New("airthings sensors response exceeded 100 pages")
}

func (c *HTTPClient) sensorPage(ctx context.Context, account, source string, page int) ([]sensorResult, bool, error) {
	query := url.Values{"sn": {source}, "unit": {c.config.Unit}, "pageNumber": {strconv.Itoa(page)}}
	var response struct {
		Results []sensorResult `json:"results"`
		HasNext *bool          `json:"hasNext"`
	}
	path := "/v1/accounts/" + account + "/sensors?" + query.Encode()
	if err := c.get(ctx, path, "sensors", &response); err != nil {
		return nil, false, err
	}
	if response.Results == nil || response.HasNext == nil {
		return nil, false, errors.New("airthings sensors response is missing results or pagination information")
	}
	return response.Results, *response.HasNext, nil
}

func sensorReading(result sensorResult, sample *sensor, measurement string) (api.Reading, error) {
	if sample.Value == nil {
		return api.Reading{}, ErrMeasurementUnavailable
	}
	unit := sample.Unit
	if sample.Type == "radonShortTermAvg" || sample.Type == "radonLongTermAvg" {
		if *sample.Value < 0 {
			return api.Reading{}, errors.New("airthings radon sample has an invalid negative value")
		}
		unit = map[string]string{"bq": "Bq/m³", "pci": "pCi/L"}[sample.Unit]
		if unit == "" {
			return api.Reading{}, errors.New("airthings radon sample has an unsupported unit")
		}
	}
	timestamp := result.RecordedAt
	layout := time.RFC3339Nano
	if timestamp == "" {
		timestamp = result.Recorded
		layout = "2006-01-02T15:04:05.999999999"
	}
	recorded, err := time.Parse(layout, timestamp)
	if err != nil {
		return api.Reading{}, errors.New("airthings sample has no valid measurement timestamp")
	}
	return api.Reading{
		Source: result.SerialNumber, Measurement: measurement, Value: *sample.Value,
		Unit: unit, MeasuredAt: recorded.UTC(),
	}, nil
}
