package main

import (
	"encoding/json"
	"fmt"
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

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

type geoResponse struct {
	Results []struct {
		Name      string  `json:"name"`
		Country   string  `json:"country"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	} `json:"results"`
}

type forecaseResponse struct {
	Current struct {
		Time          string  `json:"time"`
		Temperature2m float64 `json:"temperature_2m"`
		WindSpeed10m  float64 `json:"wind_speed_10m"`
	} `json:"current"`
	CurrentUnits struct {
		Temperature2m string `json:"temperature_2m"`
		WindSpeed10m  string `json:"wind_speed_10m"`
	} `json:"current_units"`
}

func main() {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8083"
	}
	defaultCity := strings.TrimSpace(os.Getenv("DEFAULT_CITY"))
	if defaultCity == "" {
		defaultCity = "Moscow"
	}

	httpClient := &http.Client{Timeout: 6 * time.Second}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, nil, -32700, "parse error")
			return
		}

		w.Header().Set("Content-Type", "application/json")

		switch req.Method {
		case "initialize":
			writeRPCResult(w, req.ID, map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo": map[string]any{
					"name":    "mcp-weather",
					"version": "0.1.0",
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
						"description": "Get current weather (temperature and wind speed) for a city via Open-Meteo",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"city": map[string]any{
									"type":        "string",
									"description": "City name, e.g. Amsterdam or Berlin",
								},
							},
						},
					},
				},
			})
		case "tools/call":
			var params toolCallParams
			if len(req.Params) > 0 {
				if err := json.Unmarshal(req.Params, &params); err != nil {
					writeRPCError(w, req.ID, -32602, "invalid params")
					return
				}
			}
			if params.Name != "get_weather" {
				writeRPCError(w, req.ID, -32601, "unknown tool")
				return
			}

			city := defaultCity
			if rawCity, ok := params.Arguments["city"].(string); ok && strings.TrimSpace(rawCity) != "" {
				city = strings.TrimSpace(rawCity)
			}

			summary, err := fetchWeather(r, httpClient, city)
			if err != nil {
				writeRPCResult(w, req.ID, map[string]any{
					"isError": true,
					"content": []map[string]any{
						{"type": "text", "text": fmt.Sprintf("weather lookup failed: %v", err)},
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
			writeRPCError(w, req.ID, -32601, "method not found")
		}
	})

	addr := ":" + port
	logger.Info("starting mcp-weather server", addr, "default_city", defaultCity)
	if err := http.ListenAndServe(addr, mux); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func fetchWeather(r *http.Request, client *http.Client, city string) (string, error) {
	geoUrl := fmt.Sprintf(
		"https://geocoding-api.open-meteo.com/v1/search?name=%s&count=1&language=en&format=json",
		url.QueryEscape(city),
	)

	geoReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, geoUrl, nil)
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

	var geo geoResponse
	if err := json.NewDecoder(geoResp.Body).Decode(&geo); err != nil {
		return "", err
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

	var fc forecaseResponse
	if err := json.NewDecoder(r.Body).Decode(&fc); err != nil {
		return "", err
	}

	tempUnit := fc.CurrentUnits.Temperature2m
	if tempUnit == "" {
		tempUnit = "C"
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
		fc.CurrentUnits.WindSpeed10m,
		windUnit,
		fc.Current.Time,
	), nil
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func writeRPCError(w http.ResponseWriter, id any, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: message,
		},
	})
}
