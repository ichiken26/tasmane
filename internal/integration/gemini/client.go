package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Gemini GenerateContent APIクライアント
type Client struct {
	APIKey, Model string
	HTTP          *http.Client
	BaseURL       string
	// JSON 応答を要求する（responseMimeType=application/json）
	JSON bool
}

// 2xx 以外の応答（429 では RetryInfo の再試行待ちを持つ）
type StatusError struct {
	Status     int
	retryAfter time.Duration
}

// エラー文
func (e *StatusError) Error() string { return fmt.Sprintf("gemini status %d", e.Status) }

// 再試行までの待ち時間（不明なら 0）
func (e *StatusError) RetryAfter() time.Duration { return e.retryAfter }

// エラー応答の RetryInfo.retryDelay（例: "43941s"）の読み取り
func retryDelay(payload []byte) time.Duration {
	var decoded struct {
		Error struct {
			Details []struct {
				Type       string `json:"@type"`
				RetryDelay string `json:"retryDelay"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(payload, &decoded) != nil {
		return 0
	}
	for _, detail := range decoded.Error.Details {
		if strings.HasSuffix(detail.Type, "google.rpc.RetryInfo") {
			if delay, err := time.ParseDuration(detail.RetryDelay); err == nil && delay > 0 {
				return delay
			}
		}
	}
	return 0
}

// プロンプトからのテキスト生成
func (c Client) Generate(ctx context.Context, prompt string) (string, error) {
	// 必須パラメータの検証
	if c.APIKey == "" || c.Model == "" || strings.TrimSpace(prompt) == "" {
		return "", errors.New("gemini api key, model, and prompt are required")
	}
	base := c.BaseURL
	if base == "" {
		base = "https://generativelanguage.googleapis.com/v1beta/models"
	}
	// リクエストJSONの組み立て
	request := map[string]any{"contents": []any{map[string]any{"parts": []any{map[string]string{"text": prompt}}}}}
	if c.JSON {
		request["generationConfig"] = map[string]any{"responseMimeType": "application/json"}
	}
	body, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/"+url.PathEscape(c.Model)+":generateContent", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	// Gemini APIの呼び出し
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
		return "", &StatusError{Status: res.StatusCode, retryAfter: retryDelay(payload)}
	}
	// 応答テキストの抽出
	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if json.Unmarshal(payload, &decoded) != nil || len(decoded.Candidates) == 0 {
		return "", errors.New("gemini response has no candidate")
	}
	parts := []string{}
	for _, part := range decoded.Candidates[0].Content.Parts {
		if part.Text != "" {
			parts = append(parts, part.Text)
		}
	}
	if len(parts) == 0 {
		return "", errors.New("gemini response has no text")
	}
	return strings.Join(parts, "\n"), nil
}
