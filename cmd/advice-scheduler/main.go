package main

import (
	"context"
	// distroless でもユーザーTimezoneを解決できるようIANA tzdataを同梱
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"tasmane/db"
	"tasmane/internal/application"
	"tasmane/internal/integration/gemini"
	"tasmane/internal/repository"
	"time"
	_ "time/tzdata"
)

// 助言生成スケジューラの起動
func main() {
	// 必須環境変数の検証
	databaseURL, key, model := os.Getenv("DATABASE_URL"), os.Getenv("GEMINI_API_KEY"), os.Getenv("GEMINI_MODEL")
	if databaseURL == "" || key == "" || model == "" {
		log.Fatal("DATABASE_URL, GEMINI_API_KEY, and GEMINI_MODEL are required")
	}
	// PostgreSQL 接続の確立
	// 接続とマイグレーション
	database, err := db.OpenMigrated(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()
	store := repository.NewPostgres(database, nil)
	scheduler := application.AdviceScheduler{Users: store, Tasks: application.Tasks{Repo: store}, Catalog: application.Catalog{Repo: store}, Advices: application.Advices{Provider: gemini.Client{APIKey: key, Model: model, HTTP: &http.Client{Timeout: 45 * time.Second}}, Repo: store}}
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
