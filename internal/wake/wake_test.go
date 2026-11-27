package wake

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 起床通知の合流（受信前の複数通知は1回にまとまり、送信側を塞がない）
func TestSignalCoalescesWithoutBlocking(t *testing.T) {
	signal := NewSignal()
	signal.Notify()
	signal.Notify()
	select {
	case <-signal.C():
	default:
		t.Fatal("expected a pending wake")
	}
	select {
	case <-signal.C():
		t.Fatal("wakes must coalesce into one")
	default:
	}
}

// 起床エンドポイントは POST のみ受け付けて通知する
func TestHandlerAcceptsPostOnly(t *testing.T) {
	signal := NewSignal()
	handler := Handler(signal)
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/wake", nil))
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d", get.Code)
	}
	select {
	case <-signal.C():
		t.Fatal("GET must not wake")
	default:
	}
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/wake", nil))
	if post.Code != http.StatusNoContent {
		t.Fatalf("POST status=%d", post.Code)
	}
	select {
	case <-signal.C():
	default:
		t.Fatal("POST must wake")
	}
}

// クライアントは非同期に起床エンドポイントへ POST する（URL 未設定や nil では何もしない）
func TestClientPostsWakeAsynchronously(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			calls.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := NewClient(server.URL)
	client.Notify()
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() == 0 {
		t.Fatal("wake request was not sent")
	}
	var nilClient *Client
	nilClient.Notify()
	NewClient("").Notify()
}
