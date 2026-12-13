package main

import (
	"context"
	"errors"
	// distroless でもユーザーTimezoneを解決できるようIANA tzdataを同梱
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"tasmane/db"
	"tasmane/internal/application"
	"tasmane/internal/integration/gemini"
	"tasmane/internal/integration/workersai"
	"tasmane/internal/repository"
	"time"
	_ "time/tzdata"
)

// 助言生成スケジューラの起動
func main() {
	// 必須環境変数の検証（Gemini と Workers AI の少なくとも一方）
	databaseURL := os.Getenv("DATABASE_URL")
	provider, err := adviceProvider()
	if databaseURL == "" || err != nil {
		log.Fatalf("DATABASE_URL and an advice provider are required: %v", err)
	}
	// 接続とマイグレーション
	database, err := db.OpenMigrated(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()
	store := repository.NewPostgres(database, nil)
	// 全対象を1回の呼び出しへまとめる（無料枠の日次・分あたり上限を節約）
	scheduler := application.AdviceScheduler{
		Targets: store,
		Tasks:   application.Tasks{Repo: store},
		Advices: application.Advices{Repo: store},
		Batch:   application.BatchAdvices{Provider: provider},
		Pause:   15 * time.Second,
	}
	// SIGINT/SIGTERM 待ちの実行ループ
	// 毎分の問い合わせは Neon の自動停止を妨げるため、次の現地4時（失敗時はバックオフ）まで DB に触れずに待つ
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	failures := 0
	for {
		wait := maxWait
		if err := scheduler.RunOnce(ctx); err != nil {
			failures++
			wait = application.Backoff(failures, retryBase, maxWait)
			// 429 の再試行待ちが示されていればそれまで待つ（上限は maxWait）
			var retry application.RetryAfterError
			if errors.As(err, &retry) && retry.RetryAfter() > wait {
				wait = min(retry.RetryAfter(), maxWait)
			}
			log.Printf("advice scheduler: %v (retry in %s)", err, wait)
		} else if next, ok, err := scheduler.NextRun(ctx); err != nil {
			failures++
			wait = application.Backoff(failures, retryBase, maxWait)
			log.Printf("advice scheduler next run: %v (retry in %s)", err, wait)
		} else {
			failures = 0
			wait = application.UntilNext(time.Now().UTC(), next, ok, minWait, maxWait)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// 待機の下限・上限（上限は新規ユーザーやTimezone変更を拾う再確認間隔）と失敗時の再試行基準
const (
	minWait   = time.Minute
	maxWait   = 6 * time.Hour
	retryBase = 5 * time.Minute
)

// Workers AI の既定モデル（日本語と JSON 出力が安定し、無料プランでも使える）
const defaultWorkersAIModel = "@cf/qwen/qwen3.8-27b"

// 助言プロバイダの組み立て（Gemini 優先。失敗時は Workers AI へフォールバック）
func adviceProvider() (application.AdviceProvider, error) {
	httpClient := &http.Client{Timeout: 120 * time.Second}
	var primary, secondary application.AdviceProvider
	if key := os.Getenv("GEMINI_API_KEY"); key != "" {
		model := os.Getenv("GEMINI_MODEL")
		if model == "" {
			return nil, errors.New("GEMINI_MODEL is required with GEMINI_API_KEY")
		}
		primary = gemini.Client{APIKey: key, Model: model, HTTP: httpClient, JSON: true}
	}
	if account, token := os.Getenv("CLOUDFLARE_ACCOUNT_ID"), os.Getenv("CLOUDFLARE_AI_API_TOKEN"); account != "" && token != "" {
		model := os.Getenv("CLOUDFLARE_AI_MODEL")
		if model == "" {
			model = defaultWorkersAIModel
		}
		secondary = workersai.Client{AccountID: account, APIToken: token, Model: model, HTTP: httpClient, JSON: true}
	}
	switch {
	case primary != nil && secondary != nil:
		log.Printf("advice provider: gemini with workers ai fallback")
		return application.FallbackProvider{Primary: primary, Secondary: secondary, OnFallback: func(err error) {
			log.Printf("advice provider: gemini failed, falling back to workers ai: %v", err)
		}}, nil
	case primary != nil:
		log.Printf("advice provider: gemini only")
		return primary, nil
	case secondary != nil:
		log.Printf("advice provider: workers ai only")
		return secondary, nil
	}
	return nil, errors.New("set GEMINI_API_KEY/GEMINI_MODEL and/or CLOUDFLARE_ACCOUNT_ID/CLOUDFLARE_AI_API_TOKEN")
}
