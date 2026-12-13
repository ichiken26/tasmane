// Package workersai は Cloudflare Workers AI のテキスト生成クライアント（助言生成のフォールバック先）
package workersai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Workers AI クライアント（統合 run エンドポイント）
type Client struct {
	AccountID, APIToken, Model string
	HTTP                       *http.Client
	BaseURL                    string
	// JSON 応答を要求する（response_format=json_object）
	JSON bool
}

// 推論過程の出力（<think>…</think>）
var thinking = regexp.MustCompile(`(?s)<think>.*?</think>`)

// プロンプトからのテキスト生成
func (c Client) Generate(ctx context.Context, prompt string) (string, error) {
	if c.AccountID == "" || c.APIToken == "" || c.Model == "" || strings.TrimSpace(prompt) == "" {
		return "", errors.New("workers ai account, token, model, and prompt are required")
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.cloudflare.com/client/v4"
	}
	input := map[string]any{
		"messages":   []any{map[string]string{"role": "user", "content": prompt}},
		"max_tokens": 4096,
		// 推論モードを切って応答を速くする（対応しないモデルでは無視される）
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
	}
	if c.JSON {
		input["response_format"] = map[string]string{"type": "json_object"}
	}
	body, _ := json.Marshal(map[string]any{"model": c.Model, "input": input})
	endpoint := strings.TrimRight(base, "/") + "/accounts/" + url.PathEscape(c.AccountID) + "/ai/run"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIToken)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode/100 != 2 {
		return "", fmt.Errorf("workers ai status %d", res.StatusCode)
	}
	text, err := extractText(payload)
	if err != nil {
		return "", err
	}
	return text, nil
}

// 応答本文の抽出（{result:…} 包みの有無、chat completion 形式と旧 response 形式の両方に対応）
func extractText(payload []byte) (string, error) {
	type completion struct {
		Response string `json:"response"`
		Choices  []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	var wrapped struct {
		Result *completion `json:"result"`
		completion
	}
	if err := json.Unmarshal(payload, &wrapped); err != nil {
		return "", fmt.Errorf("workers ai response is not JSON: %w", err)
	}
	body := wrapped.completion
	if wrapped.Result != nil {
		body = *wrapped.Result
	}
	text := body.Response
	if len(body.Choices) > 0 {
		text = body.Choices[0].Message.Content
	}
	text = strings.TrimSpace(thinking.ReplaceAllString(text, ""))
	if text == "" {
		return "", errors.New("workers ai response has no text")
	}
	return text, nil
}
