// Package wake は常駐ワーカーを即時に起こすための通知（DB をポーリングせずにジョブ投入へ追従する）
package wake

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"
)

// 受信前の通知を1回へ合流させる起床シグナル
type Signal struct{ ch chan struct{} }

// 起床シグナルの生成
func NewSignal() *Signal { return &Signal{ch: make(chan struct{}, 1)} }

// 起床の通知（受信待ちが無くても送信側を塞がない）
func (s *Signal) Notify() {
	select {
	case s.ch <- struct{}{}:
	default:
	}
}

// 起床の受信チャネル
func (s *Signal) C() <-chan struct{} { return s.ch }

// 起床エンドポイント（POST のみ。内部ネットワーク専用で、起こすだけなので副作用は無い）
func Handler(signal *Signal) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		signal.Notify()
		w.WriteHeader(http.StatusNoContent)
	})
}

// 起床エンドポイントへの非同期通知クライアント（送信中の重複通知は1回へ合流）
type Client struct {
	url      string
	http     *http.Client
	inFlight atomic.Bool
	again    atomic.Bool
}

// 通知クライアントの生成（URL 空なら通知しない）
func NewClient(url string) *Client {
	return &Client{url: url, http: &http.Client{Timeout: 3 * time.Second}}
}

// ベストエフォートの起床通知（失敗してもワーカーは上限待機後に自力で拾う）
func (c *Client) Notify() {
	if c == nil || c.url == "" {
		return
	}
	c.again.Store(true)
	if !c.inFlight.CompareAndSwap(false, true) {
		return
	}
	go c.drain()
}

// 溜まった通知の送信（解放直後に届いた通知も取りこぼさない）
func (c *Client) drain() {
	for {
		for c.again.Swap(false) {
			c.post()
		}
		c.inFlight.Store(false)
		if !c.again.Load() || !c.inFlight.CompareAndSwap(false, true) {
			return
		}
	}
}

// 起床リクエストの送信
func (c *Client) post() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, nil)
	if err != nil {
		return
	}
	response, err := c.http.Do(request)
	if err == nil {
		response.Body.Close()
	}
}
