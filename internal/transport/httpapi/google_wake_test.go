package httpapi

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"tasmane/internal/application"
)

// 起床通知の記録
type wakeRecorder struct{ count atomic.Int32 }

// 通知回数の加算
func (w *wakeRecorder) Notify() { w.count.Add(1) }

// 更新系リクエスト後に Google ワーカーを起こし、参照系では起こさない
func TestMutatingRequestsWakeGoogleWorker(t *testing.T) {
	store := &googleHTTPStore{}
	waker := &wakeRecorder{}
	router := InternalAuth("secret", NewRouter(Handler{
		GoogleJobs:    application.GoogleJobs{Queue: store},
		GoogleQueries: application.GoogleQueries{Repo: store},
		GoogleWake:    waker,
	}))
	request := func(method, path string) {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Tasmane-Internal-Binding", "secret")
		req.Header.Set("X-Tasmane-Authenticated-User", "wake-user")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	request(http.MethodGet, "/v1/google/conflicts")
	if got := waker.count.Load(); got != 0 {
		t.Fatalf("GET woke the worker %d times", got)
	}
	request(http.MethodPost, "/v1/google/sync")
	if got := waker.count.Load(); got != 1 {
		t.Fatalf("POST should wake once, got %d", got)
	}
}
