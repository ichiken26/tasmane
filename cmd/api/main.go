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
	"tasmane/internal/transport/httpapi"
	"tasmane/internal/wake"
	_ "time/tzdata"
)

// HTTP API プロセスの起動
func main() {
	// 必須環境変数と暗号鍵の検証
	secret := os.Getenv("TASMANE_INTERNAL_BINDING_SECRET")
	impactSecret := os.Getenv("TASMANE_IMPACT_TOKEN_SECRET")
	tokenKeyEncoded := os.Getenv("TASMANE_GOOGLE_TOKEN_ENCRYPTION_KEY")
	databaseURL := os.Getenv("DATABASE_URL")
	if secret == "" || impactSecret == "" || len(impactSecret) < 32 || tokenKeyEncoded == "" || databaseURL == "" {
		log.Fatal("TASMANE_INTERNAL_BINDING_SECRET, 32-byte TASMANE_IMPACT_TOKEN_SECRET, base64 TASMANE_GOOGLE_TOKEN_ENCRYPTION_KEY, and DATABASE_URL are required")
	}
	tokenKey, err := base64.StdEncoding.DecodeString(tokenKeyEncoded)
	if err != nil {
		log.Fatal("TASMANE_GOOGLE_TOKEN_ENCRYPTION_KEY must be standard base64 for the API process")
	}
	tokenCipher, err := googleintegration.NewTokenCipher(tokenKey)
	if err != nil {
		log.Fatal(err)
	}
	// PostgreSQL 接続の確立
	database, err := db.OpenMigrated(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()

	// 内部 API ルータとハンドラの組み立て
	store := repository.NewPostgres(database, nil)
	handler := httpapi.NewRouter(httpapi.Handler{
		Tasks:         application.Tasks{Repo: store},
		Catalog:       application.Catalog{Repo: store},
		Relations:     application.Relations{Repo: store},
		Confirmations: application.Confirmations{Repo: store},
		Settings:      application.Settings{Repo: store},
		ImpactTokens:  application.ImpactTokens{Secret: []byte(impactSecret)},
		GoogleJobs:    application.GoogleJobs{Queue: store},
		GoogleQueries: application.GoogleQueries{Repo: store},
		Advices:       application.Advices{Repo: store},
		// 更新後に Google 同期ワーカーを起こす（未設定ならワーカーは自身の待機上限で拾う）
		GoogleWake: wake.NewClient(os.Getenv("TASMANE_GOOGLE_WORKER_WAKE_URL")),
	})
	mux := http.NewServeMux()
	(httpapi.Health{DB: database}).Register(mux)
	mux.Handle("/internal/auth/bootstrap", httpapi.NewAuthBootstrapHandler(database, tokenCipher, secret))
	mux.Handle("/", httpapi.InternalAuth(secret, handler))

	// HTTP サーバの待受開始
	addr := os.Getenv("TASMANE_HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// SIGINT/SIGTERM によるグレースフルシャットダウン
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		shutdownContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownContext); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	log.Printf("listening on %s", addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
