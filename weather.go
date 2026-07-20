package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A single shared HTTP client is reused for every call to the weather
// service. This is a small but meaningful cost saving — reusing one
// client avoids paying the ~100ms handshake tax on every tool call.
var weatherClient = &http.Client{Timeout: 10 * time.Second}

// GetWeatherInput describes what the agent has to pass in to call this
// tool. Whatever text goes in the `jsonschema` tag is exactly what the
// AI model reads when it's deciding what to send — so write it like a
// short product hint, not like a code comment.
type GetWeatherInput struct {
	City string `json:"city" jsonschema:"City name (e.g. 'Seattle', 'London', 'Tokyo')."`
}

// GetWeatherOutput is what the tool sends back. The MCP SDK will show
// this to the agent both as structured JSON (great for downstream
// automation) and as a plain-text summary (so simpler chat clients that
// don't render structured data still get something useful).
type GetWeatherOutput struct {
	City          string  `json:"city"`
	Country       string  `json:"country,omitempty"`
	Latitude      float64 `json:"latitude"`
	Longitude     float64 `json:"longitude"`
	TemperatureC  float64 `json:"temperature_c"`
	WindSpeedKmph float64 `json:"wind_speed_kmph"`
	ObservedAt    string  `json:"observed_at"`
}

// getWeather is the actual behaviour behind the `get_weather` tool.
//
// It makes two calls to Open-Meteo, a free public weather API:
//  1. Turn the city name the user typed into a latitude/longitude.
//  2. Look up the current temperature and wind at those coordinates.
//
// Open-Meteo requires no signup and no API key, which keeps this quickstart
// friction-free — you can run it seconds after cloning the repo.
func getWeather(ctx context.Context, _ *mcp.CallToolRequest, in GetWeatherInput) (
	*mcp.CallToolResult, GetWeatherOutput, error,
) {
	city := strings.TrimSpace(in.City)
	if city == "" {
		return nil, GetWeatherOutput{}, fmt.Errorf("'city' is required")
	}

	geo, err := geocode(ctx, city)
	if err != nil {
		return nil, GetWeatherOutput{}, fmt.Errorf("geocoding %q: %w", city, err)
	}

	fc, err := forecast(ctx, geo.Latitude, geo.Longitude)
	if err != nil {
		return nil, GetWeatherOutput{}, fmt.Errorf("forecast for %q: %w", city, err)
	}

	out := GetWeatherOutput{
		City:          geo.Name,
		Country:       geo.Country,
		Latitude:      geo.Latitude,
		Longitude:     geo.Longitude,
		TemperatureC:  fc.Temperature,
		WindSpeedKmph: fc.WindSpeed,
		ObservedAt:    fc.Time,
	}

	slog.InfoContext(ctx, "get_weather ok",
		"city", out.City,
		"country", out.Country,
		"temperature_c", out.TemperatureC,
	)
	return nil, out, nil
}

type geoResult struct {
	Name      string  `json:"name"`
	Country   string  `json:"country"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func geocode(ctx context.Context, city string) (*geoResult, error) {
	q := url.Values{}
	q.Set("name", city)
	q.Set("count", "1")
	q.Set("format", "json")

	endpoint := "https://geocoding-api.open-meteo.com/v1/search?" + q.Encode()
	body, err := getJSON(ctx, endpoint)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Results []geoResult `json:"results"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing geocoding response: %w", err)
	}
	if len(resp.Results) == 0 {
		return nil, fmt.Errorf("no location found for %q", city)
	}
	return &resp.Results[0], nil
}

type currentWeather struct {
	Temperature float64 `json:"temperature"`
	WindSpeed   float64 `json:"windspeed"`
	Time        string  `json:"time"`
}

func forecast(ctx context.Context, lat, lon float64) (*currentWeather, error) {
	q := url.Values{}
	q.Set("latitude", fmt.Sprintf("%f", lat))
	q.Set("longitude", fmt.Sprintf("%f", lon))
	q.Set("current_weather", "true")

	endpoint := "https://api.open-meteo.com/v1/forecast?" + q.Encode()
	body, err := getJSON(ctx, endpoint)
	if err != nil {
		return nil, err
	}

	var resp struct {
		CurrentWeather currentWeather `json:"current_weather"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing forecast response: %w", err)
	}
	return &resp.CurrentWeather, nil
}

func getJSON(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := weatherClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("upstream returned %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}
