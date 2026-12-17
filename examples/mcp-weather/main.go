package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type callToolParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type geoPlace struct {
	Name      string  `json:"name"`
	Country   string  `json:"country"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type geoResponse struct {
	Results []geoPlace `json:"results"`
}

type currentWeather struct {
	Time          string  `json:"time"`
	Temperature2m float64 `json:"temperature_2m"`
	WindSpeed10m  float64 `json:"wind_speed_10m"`
}

type currentUnits struct {
	Temperature2m string `json:"temperature_2m"`
	WindSpeed10m  string `json:"wind_speed_10m"`
}

type forecastResponse struct {
	Current      currentWeather `json:"current"`
	CurrentUnits currentUnits   `json:"current_units"`
}

var cityAliases = map[string]string{
	"москва":          "Moscow",
	"мск":             "Moscow",
	"санкт-петербург": "Saint Petersburg",
	"петербург":       "Saint Petersburg",
	"питер":           "Saint Petersburg",
	"спб":             "Saint Petersburg",
	"казань":          "Kazan",
	"новосибирск":     "Novosibirsk",
	"екатеринбург":    "Yekaterinburg",
	"сочи":            "Sochi",
	"амстердам":       "Amsterdam",
	"лондон":          "London",
	"берлин":          "Berlin",
	"париж":           "Paris",
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8083"
	}
	defaultCity := strings.TrimSpace(os.Getenv("DEFAULT_CITY"))
	if defaultCity == "" {
		defaultCity = "Amsterdam"
	}

	httpClient := &http.Client{Timeout: 8 * time.Second}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeRPCError(w, nil, -32700, "failed to read body")
			return
		}

		var req rpcRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeRPCError(w, nil, -32700, "parse error")
			return
		}

		if req.JSONRPC != "" && req.JSONRPC != "2.0" {
			writeRPCError(w, req.ID, -32600, "invalid request")
			return
		}

		switch req.Method {
		case "initialize":
			writeRPCResult(w, req.ID, map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo": map[string]any{
					"name":    "mcp-open-meteo-weather",
					"version": "1.1.0",
				},
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
			})

		case "tools/list":
			writeRPCResult(w, req.ID, map[string]any{
				"tools": []map[string]any{
					{
						"name":        "get_weather",
						"description": "Get current weather for a city using Open-Meteo",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"city": map[string]any{
									"type":        "string",
									"description": "City name (e.g. Amsterdam, Moscow, Berlin)",
								},
							},
						},
					},
				},
			})

		case "tools/call":
			var params callToolParams
			if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil {
				writeRPCError(w, req.ID, -32602, "invalid params")
				return
			}

			switch params.Name {
			case "get_weather":
				city, _ := params.Arguments["city"].(string)
				city = normalizeCity(city, defaultCity)

				summary, err := fetchWeatherWithRetry(r, httpClient, city, 2)
				if err != nil {
					logger.Warn("open-meteo weather lookup failed", "city", city, "err", err)
					writeRPCResult(w, req.ID, map[string]any{
						"isError": true,
						"content": []map[string]any{
							{"type": "text", "text": "weather lookup failed: " + err.Error()},
						},
					})
					return
				}

				writeRPCResult(w, req.ID, map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": summary},
					},
				})

			default:
				writeRPCError(w, req.ID, -32601, "unknown tool")
			}

		default:
			writeRPCError(w, req.ID, -32601, "method not found")
		}
	})

	addr := ":" + port
	logger.Info("starting mcp-weather server", "addr", addr, "default_city", defaultCity)
	if err := http.ListenAndServe(addr, mux); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func normalizeCity(raw, fallback string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		cleaned = fallback
	}
	if mapped, ok := cityAliases[strings.ToLower(cleaned)]; ok {
		return mapped
	}
	return cleaned
}

func fetchWeatherWithRetry(r *http.Request, client *http.Client, city string, attempts int) (string, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		summary, err := fetchWeather(r, client, city)
		if err == nil {
			return summary, nil
		}
		lastErr = err
		if i+1 < attempts {
			time.Sleep(250 * time.Millisecond)
		}
	}
	return "", lastErr
}

func fetchWeather(r *http.Request, client *http.Client, city string) (string, error) {
	geoURL := fmt.Sprintf(
		"https://geocoding-api.open-meteo.com/v1/search?name=%s&count=1&language=en&format=json",
		url.QueryEscape(city),
	)

	geoReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, geoURL, nil)
	if err != nil {
		return "", err
	}

	geoResp, err := client.Do(geoReq)
	if err != nil {
		return "", err
	}
	defer geoResp.Body.Close()

	if geoResp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("geocoding status %d", geoResp.StatusCode)
	}

	geoBytes, err := io.ReadAll(io.LimitReader(geoResp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	var geo geoResponse
	if err := json.Unmarshal(geoBytes, &geo); err != nil {
		return "", fmt.Errorf("decode geocoding: %w", err)
	}
	if len(geo.Results) == 0 {
		return "", fmt.Errorf("city %q not found", city)
	}

	place := geo.Results[0]
	forecastURL := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%f&longitude=%f&current=temperature_2m,wind_speed_10m",
		place.Latitude,
		place.Longitude,
	)

	fcReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, forecastURL, nil)
	if err != nil {
		return "", err
	}

	fcResp, err := client.Do(fcReq)
	if err != nil {
		return "", err
	}
	defer fcResp.Body.Close()

	if fcResp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("forecast status %d", fcResp.StatusCode)
	}

	fcBytes, err := io.ReadAll(io.LimitReader(fcResp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	var fc forecastResponse
	if err := json.Unmarshal(fcBytes, &fc); err != nil {
		return "", fmt.Errorf("decode forecast: %w", err)
	}

	tempUnit := fc.CurrentUnits.Temperature2m
	if tempUnit == "" {
		tempUnit = "°C"
	}
	windUnit := fc.CurrentUnits.WindSpeed10m
	if windUnit == "" {
		windUnit = "km/h"
	}

	return fmt.Sprintf(
		"%s (%s): %.1f%s, wind %.1f%s at %s",
		place.Name,
		place.Country,
		fc.Current.Temperature2m,
		tempUnit,
		fc.Current.WindSpeed10m,
		windUnit,
		fc.Current.Time,
	), nil
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id any, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}
