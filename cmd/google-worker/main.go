package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// distroless でもユーザーTimezoneを解決できるようIANA tzdataを同梱
	"tasmane/db"
	"tasmane/internal/application"
	googleintegration "tasmane/internal/integration/google"
	"tasmane/internal/repository"
	"tasmane/internal/wake"
	_ "time/tzdata"
)

// Google Tasks 同期ワーカの起動
func main() {
	// 必須環境変数と暗号鍵の検証
	databaseURL := os.Getenv("DATABASE_URL")
	clientID := os.Getenv("GOOGLE_OAUTH_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET")
	key, err := encryptionKey(os.Getenv("TASMANE_GOOGLE_TOKEN_ENCRYPTION_KEY"))
	if databaseURL == "" || clientID == "" || clientSecret == "" || err != nil {
		log.Fatal("DATABASE_URL, GOOGLE_OAUTH_CLIENT_ID, GOOGLE_OAUTH_CLIENT_SECRET, and a 32-byte TASMANE_GOOGLE_TOKEN_ENCRYPTION_KEY are required")
	}
	// PostgreSQL 接続の確立
	database, err := db.OpenMigrated(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()
	cipher, err := googleintegration.NewTokenCipher(key)
	if err != nil {
		log.Fatal(err)
	}
	store := repository.NewPostgres(database, nil)
	client := &googleintegration.Client{Store: store, Tasks: application.Tasks{Repo: store}, Cipher: cipher, ClientID: clientID, ClientSecret: clientSecret}
	consumer := application.GoogleConsumer{Client: client, Store: store, Queue: store, MaxAttempts: 5}
	workerID, err := os.Hostname()
	if err != nil || workerID == "" {
		workerID = "google-worker"
	}
	// SIGINT/SIGTERM 待ちのジョブ消費ループ
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// API からの起床通知の受付（ジョブ投入に即追従し、空のキューを DB へ問い合わせ続けない）
	wakeSignal := wake.NewSignal()
	if addr := os.Getenv("TASMANE_GOOGLE_WORKER_WAKE_ADDR"); addr != "" {
		serveWake(ctx, addr, wakeSignal)
	}
	maxIdle := durationEnv("TASMANE_GOOGLE_WORKER_MAX_IDLE", defaultMaxIdle)
	failures := 0
	for ctx.Err() == nil {
		// 同期ジョブのクレームと消費
		job, ok, err := store.Claim(ctx, workerID, time.Now().UTC(), jobLease)
		if err != nil {
			failures++
			log.Printf("claim google sync job: %v", err)
			wait(ctx, wakeSignal, application.Backoff(failures, 5*time.Second, 5*time.Minute))
			continue
		}
		failures = 0
		if !ok {
			// 次にクレーム可能になる時刻（遅延再試行・リース切れ）まで待機。起床通知で前倒し
			next, scheduled, err := store.NextGoogleJobAt(ctx, jobLease)
			if err != nil {
				log.Printf("next google sync job: %v", err)
				scheduled = false
			}
			wait(ctx, wakeSignal, application.UntilNext(time.Now().UTC(), next, scheduled, time.Second, maxIdle))
			continue
		}
		if err := consumer.Consume(ctx, job); err != nil {
			log.Printf("consume google sync job %s: %v", job.ID, err)
			continue
		}
		if err := store.Ack(ctx, job.ID, workerID); err != nil {
			log.Printf("ack google sync job %s: %v", job.ID, err)
		}
	}
}

// ジョブのリース期間
const jobLease = 2 * time.Minute

// 起床通知が無い場合の最大待機（Neon の自動停止を妨げないよう長めにとる）
const defaultMaxIdle = time.Hour

// 起床エンドポイントの待受（内部ネットワーク専用）
func serveWake(ctx context.Context, addr string, wakeSignal *wake.Signal) {
	mux := http.NewServeMux()
	mux.Handle("/wake", wake.Handler(wakeSignal))
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("wake listener: %v", err)
		}
	}()
}

// 期間指定の環境変数（未設定・不正値は既定値）
func durationEnv(name string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(os.Getenv(name))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

// Google トークン暗号化鍵の正規化
func encryptionKey(value string) ([]byte, error) {
	if len(value) == 32 {
		return []byte(value), nil
	}
	decoded, err := base64.RawStdEncoding.DecodeString(value)
	if err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	decoded, err = base64.StdEncoding.DecodeString(value)
	if err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	return nil, errors.New("invalid encryption key")
}

// キャンセル・起床通知で打ち切れる待機
func wait(ctx context.Context, wakeSignal *wake.Signal, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-wakeSignal.C():
	case <-timer.C:
	}
}
