package workersai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 統合 run エンドポイントへ model と input を送り、chat completion 形式の本文を取り出す
func TestGenerateSendsModelInputAndExtractsContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/acct/ai/run" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("path=%s auth=%s", r.URL.Path, r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model string `json:"model"`
			Input struct {
				Messages []struct{ Role, Content string } `json:"messages"`
				Format   struct{ Type string }            `json:"response_format"`
			} `json:"input"`
		}
		_ = json.Unmarshal(raw, &body)
		if body.Model != "@cf/x/y" || len(body.Input.Messages) != 1 || body.Input.Messages[0].Content != "prompt" || body.Input.Format.Type != "json_object" {
			t.Errorf("body=%s", raw)
		}
		_, _ = w.Write([]byte(`{"result":{"choices":[{"message":{"content":"<think>x</think>{\"ok\":true}"}}]},"success":true,"errors":[]}`))
	}))
	defer server.Close()
	got, err := (Client{AccountID: "acct", APIToken: "tok", Model: "@cf/x/y", BaseURL: server.URL, HTTP: server.Client(), JSON: true}).Generate(context.Background(), "prompt")
	if err != nil || got != `{"ok":true}` {
		t.Fatalf("got %q err=%v", got, err)
	}
}

// 旧形式（result.response）と HTTP エラーの扱い
func TestGenerateHandlesLegacyResponseAndErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "bad") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"auth"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":{"response":"hello"},"success":true}`))
	}))
	defer server.Close()
	client := Client{AccountID: "a", APIToken: "tok", Model: "m", BaseURL: server.URL, HTTP: server.Client()}
	if got, err := client.Generate(context.Background(), "p"); err != nil || got != "hello" {
		t.Fatalf("got %q err=%v", got, err)
	}
	client.APIToken = "bad"
	if _, err := client.Generate(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	if _, err := (Client{}).Generate(context.Background(), "p"); err == nil {
		t.Fatal("unconfigured client must fail")
	}
}
