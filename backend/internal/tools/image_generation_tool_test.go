package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type imageTransportFunc func(*http.Request) (*http.Response, error)

func (f imageTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestGenerateImageProviderRequest(t *testing.T) {
	const image = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+lmX8AAAAASUVORK5CYII="
	const success = `{"data":[{"b64_json":"` + image + `"}],"output_format":"png"}`
	tests := []struct {
		name, model, baseURL, outputFormat string
		timeout                            time.Duration
		status                             int
		body, wantError                    string
	}{
		{"global", "MiniMax-H3-Image", "https://api.minimax.io", "png", 10 * time.Minute, 200, success, ""},
		{"china highspeed", "MiniMax-H3-Image-Highspeed", "https://api.minimax.cn/v1/", "png", 10 * time.Minute, 200, success, ""},
		{"other model", "test-model", "https://example.test", "", 3 * time.Minute, 200, success, ""},
		{"item error", "MiniMax-H3-Image", "https://api.minimax.io", "png", 10 * time.Minute, 200, `{"data":[{"error":{"code":"1027","message":"image withheld"}}]}`, "1027): image withheld"},
		{"mixed response", "MiniMax-H3-Image", "https://api.minimax.cn", "png", 10 * time.Minute, 200, `{"data":[{"error":{"code":"1027","message":"image withheld"}},{"b64_json":"` + image + `"}]}`, ""},
		{"all images failed", "MiniMax-H3-Image", "https://api.minimax.cn", "png", 10 * time.Minute, 422, `{"type":"error","error":{"message":"all images failed","http_code":"422"},"data":[{"error":{"code":"1027","message":"image withheld"}}]}`, "image withheld"},
		{"HTTP error", "MiniMax-H3-Image", "https://api.minimax.io", "png", 10 * time.Minute, 429, `{"type":"error","error":{"message":"rate limit exceeded","http_code":"429"}}`, "rate limit exceeded"},
		{"redirect", "MiniMax-H3-Image", "https://api.minimax.io", "png", 10 * time.Minute, 307, "", "status 307"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Observe the HTTP deadline without waiting for an image to time out.
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			var calls int
			http.DefaultTransport = imageTransportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodPost || req.URL.Path != "/v1/images/generations" ||
					!strings.HasPrefix(tt.baseURL+"/", req.URL.Scheme+"://"+req.URL.Host+"/") {
					t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
				}
				if got := req.Header.Get("Authorization"); got != "Bearer test" {
					t.Errorf("authorization = %q", got)
				}
				deadline, ok := req.Context().Deadline()
				if remaining := time.Until(deadline); !ok || remaining > tt.timeout || remaining < tt.timeout-time.Second {
					t.Errorf("deadline is %v away, want %v", remaining, tt.timeout)
				}
				var data map[string]any
				if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
					t.Fatal(err)
				}
				if data["model"] != tt.model || data["prompt"] != "a cherry tree" || data["size"] != "1024x1024" ||
					data["n"] != 1.0 || data["response_format"] != "b64_json" {
					t.Errorf("unexpected generation request: %v", data)
				}
				format, present := data["output_format"]
				if (tt.outputFormat == "" && present) || (tt.outputFormat != "" && format != tt.outputFormat) {
					t.Errorf("output_format = %v, want %q", format, tt.outputFormat)
				}
				header := http.Header{}
				if tt.status == http.StatusTemporaryRedirect {
					header.Set("Location", "/replay")
				}
				return &http.Response{StatusCode: tt.status, Header: header, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})
			got, err := GetRegistry().Execute("generate_image", map[string]any{
				"prompt":               "a cherry tree",
				ImageProviderConfigKey: &ImageProviderConfig{BaseURL: tt.baseURL, APIKey: "test", DefaultModel: tt.model},
			})
			if calls != 1 {
				t.Fatalf("sent %d generation requests, want 1", calls)
			}
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Plots []struct{ Format, Data string }
			}
			if err := json.Unmarshal([]byte(got), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Plots) != 1 || result.Plots[0].Format != "png" || result.Plots[0].Data != image {
				t.Errorf("unexpected plots: %+v", result.Plots)
			}
		})
	}
}
