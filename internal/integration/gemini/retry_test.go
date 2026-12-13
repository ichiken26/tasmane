package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 429 応答の RetryInfo を再試行待ちとして返す（無料枠の日次上限で無駄な再試行をしない）
func TestGenerateReturnsRetryAfterOnQuotaExceeded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"43941s"}]}}`))
	}))
	defer server.Close()
	_, err := (Client{APIKey: "k", Model: "m", BaseURL: server.URL, HTTP: server.Client()}).Generate(context.Background(), "p")
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusTooManyRequests || statusErr.RetryAfter() != 43941*time.Second {
		t.Fatalf("got %#v", err)
	}
}

// JSON 指定時は responseMimeType=application/json を送る
func TestGenerateRequestsJSONWhenConfigured(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			GenerationConfig struct {
				ResponseMimeType string `json:"responseMimeType"`
			} `json:"generationConfig"`
		}
		_ = json.Unmarshal(raw, &body)
		if body.GenerationConfig.ResponseMimeType != "application/json" {
			t.Errorf("body=%s", raw)
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{}"}]}}]}`))
	}))
	defer server.Close()
	if _, err := (Client{APIKey: "k", Model: "m", BaseURL: server.URL, HTTP: server.Client(), JSON: true}).Generate(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
}
