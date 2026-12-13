package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// まとめ生成の1対象（ID は利用者を特定しない不透明な値）
type AdviceRequest struct {
	ID     string `json:"id"`
	Source any    `json:"tasks"`
}

// 複数対象の助言をまとめて生成する境界（返り値は ID → 助言。欠けた ID は未生成）
type AdviceBatchGenerator interface {
	GenerateBatch(context.Context, []AdviceRequest) (map[string]string, error)
}

// 再試行までの待ち時間を持つエラー（429 の RetryInfo など）
type RetryAfterError interface {
	error
	RetryAfter() time.Duration
}

// 全対象を1プロンプトにまとめ、JSON 応答を ID ごとに分解するまとめ生成
type BatchAdvices struct{ Provider AdviceProvider }

// まとめ生成の指示（他の対象の内容を混ぜないことを明示する）
const batchAdviceInstruction = `あなたはタスク管理アプリの助言アシスタントです。
以下の items の各要素について、その要素の tasks だけを根拠に、簡潔で実行可能な日本語の助言を1つずつ作成してください。
- 他の要素の tasks の内容を混ぜたり言及したりしないでください。
- tasks が空の場合は、タスクの登録や整理を促す短い助言にしてください。
- 出力は次の JSON のみとし、すべての id について1件ずつ返してください: {"advices":[{"id":"<id>","advice":"<助言>"}]}
items: `

// まとめ生成の実行
func (b BatchAdvices) GenerateBatch(ctx context.Context, items []AdviceRequest) (map[string]string, error) {
	if b.Provider == nil {
		return nil, errors.New("advice provider is not configured")
	}
	if len(items) == 0 {
		return map[string]string{}, nil
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	text, err := b.Provider.Generate(ctx, batchAdviceInstruction+string(payload))
	if err != nil {
		return nil, err
	}
	return parseBatchAdvices(text, items)
}

// JSON 応答の分解（コードフェンス等の前後の文字は無視し、要求した ID の非空の助言だけを採用）
func parseBatchAdvices(text string, items []AdviceRequest) (map[string]string, error) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("advice response is not JSON")
	}
	var decoded struct {
		Advices []struct {
			ID     string `json:"id"`
			Advice string `json:"advice"`
		} `json:"advices"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &decoded); err != nil {
		return nil, fmt.Errorf("advice response is not JSON: %w", err)
	}
	requested := make(map[string]bool, len(items))
	for _, item := range items {
		requested[item.ID] = true
	}
	out := map[string]string{}
	for _, entry := range decoded.Advices {
		if advice := strings.TrimSpace(entry.Advice); requested[entry.ID] && advice != "" {
			out[entry.ID] = advice
		}
	}
	return out, nil
}

// 主プロバイダ失敗時に副プロバイダへ切り替える助言プロバイダ
type FallbackProvider struct {
	Primary, Secondary AdviceProvider
	// 切り替え時の通知（主の失敗理由をログへ残す）
	OnFallback func(error)
}

// 生成（副も失敗したら両方の理由を返す。主の再試行待ちは副の失敗に持ち越さない）
func (f FallbackProvider) Generate(ctx context.Context, prompt string) (string, error) {
	text, err := f.Primary.Generate(ctx, prompt)
	if err == nil || f.Secondary == nil || ctx.Err() != nil {
		return text, err
	}
	if f.OnFallback != nil {
		f.OnFallback(err)
	}
	text, fallbackErr := f.Secondary.Generate(ctx, prompt)
	if fallbackErr != nil {
		return "", fmt.Errorf("primary: %v; fallback: %w", err, fallbackErr)
	}
	return text, nil
}
