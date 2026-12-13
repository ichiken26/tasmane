package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// プロンプトを記録して固定応答を返すプロバイダ
type promptProvider struct {
	prompts []string
	reply   string
	err     error
}

// 固定応答の返却
func (p *promptProvider) Generate(_ context.Context, prompt string) (string, error) {
	p.prompts = append(p.prompts, prompt)
	return p.reply, p.err
}

// 複数対象を1回の呼び出しへまとめ、id ごとの助言へ分解する（不明 id・空文字は捨てる）
func TestBatchAdvicesGeneratesAllItemsInOneCall(t *testing.T) {
	provider := &promptProvider{reply: "```json\n{\"advices\":[{\"id\":\"a1\",\"advice\":\"請求書を先に\"},{\"id\":\"a2\",\"advice\":\" \"},{\"id\":\"zz\",\"advice\":\"x\"}]}\n```"}
	got, err := (BatchAdvices{Provider: provider}).GenerateBatch(context.Background(), []AdviceRequest{{ID: "a1", Source: []string{"請求書"}}, {ID: "a2", Source: []string{}}})
	if err != nil || len(provider.prompts) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(provider.prompts))
	}
	if len(got) != 1 || got["a1"] != "請求書を先に" {
		t.Fatalf("got %#v", got)
	}
	if !strings.Contains(provider.prompts[0], `"id":"a1"`) || !strings.Contains(provider.prompts[0], `"id":"a2"`) {
		t.Fatalf("prompt must carry every item: %s", provider.prompts[0])
	}
}

// JSON として読めない応答はエラー
func TestBatchAdvicesRejectsNonJSON(t *testing.T) {
	_, err := (BatchAdvices{Provider: &promptProvider{reply: "sorry"}}).GenerateBatch(context.Background(), []AdviceRequest{{ID: "a1", Source: 1}})
	if err == nil {
		t.Fatal("expected parse error")
	}
}

// 再試行待ち付きのエラー
type retryErr struct{ after time.Duration }

// エラー文
func (e retryErr) Error() string { return "quota" }

// 再試行待ち
func (e retryErr) RetryAfter() time.Duration { return e.after }

// 主プロバイダ失敗時は副プロバイダへ切り替え、主の再試行待ちは引き継がない
func TestFallbackProviderUsesSecondaryOnFailure(t *testing.T) {
	primary := &promptProvider{err: retryErr{after: 12 * time.Hour}}
	secondary := &promptProvider{reply: "ok"}
	var notified error
	provider := FallbackProvider{Primary: primary, Secondary: secondary, OnFallback: func(err error) { notified = err }}
	if got, err := provider.Generate(context.Background(), "p"); err != nil || got != "ok" || notified == nil {
		t.Fatalf("got %q err=%v notified=%v", got, err, notified)
	}
	secondary.err = errors.New("down")
	_, err := provider.Generate(context.Background(), "p")
	var ra interface{ RetryAfter() time.Duration }
	if err == nil || errors.As(err, &ra) {
		t.Fatalf("both failed: want error without primary retry-after, got %v", err)
	}
	// 副プロバイダ未設定なら主のエラーをそのまま返す
	_, err = (FallbackProvider{Primary: primary}).Generate(context.Background(), "p")
	if !errors.As(err, &ra) || ra.RetryAfter() != 12*time.Hour {
		t.Fatalf("got %v", err)
	}
}
