package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// acceptAPIBuilder drives the same first-script/subsequent-context HTTP contract
// used by a caller of serve. Delivery constants are recovered by the API itself.
func acceptAPIBuilder(endpoint string, input sensorRequest, cookies func() (string, string), client *http.Client) func(int, int64) (string, error) {
	return func(post int, _ int64) (string, error) {
		if post > 0 && input.Context == "" {
			return "", fmt.Errorf("accept API: missing continuation context")
		}
		input.Abck, input.Bmsz = cookies()
		body, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		started := time.Now()
		response, err := client.Post(endpoint, "application/json", bytes.NewReader(body))
		if err != nil {
			return "", fmt.Errorf("accept API post%d: %w", post, err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		if err != nil {
			return "", fmt.Errorf("accept API post%d response: %w", post, err)
		}
		if response.StatusCode != http.StatusOK {
			return "", fmt.Errorf("accept API post%d: HTTP %d after %v: %.2000s", post, response.StatusCode, time.Since(started).Round(time.Millisecond), raw)
		}
		var result struct {
			SensorData string `json:"sensorData"`
			Context    string `json:"context"`
			UserAgent  string `json:"userAgent"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return "", fmt.Errorf("accept API post%d JSON: %w", post, err)
		}
		if result.SensorData == "" || result.Context == "" {
			return "", fmt.Errorf("accept API post%d: response lacks sensorData or context", post)
		}
		if result.UserAgent != "" && result.UserAgent != input.UserAgent {
			return "", fmt.Errorf("accept API post%d: response changed the requested user agent", post)
		}
		input.Context = result.Context
		input.Script = ""
		return result.SensorData, nil
	}
}
