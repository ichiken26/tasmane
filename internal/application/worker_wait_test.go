package application

import (
	"testing"
	"time"
)

// 次回予定までの待機（下限・上限での切り詰めと予定なし時の上限待機）
func TestUntilNextClampsWait(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		next time.Time
		ok   bool
		want time.Duration
	}{
		{"none", time.Time{}, false, time.Hour},
		{"past", now.Add(-time.Minute), true, time.Second},
		{"soon", now.Add(30 * time.Second), true, 30 * time.Second},
		{"far", now.Add(5 * time.Hour), true, time.Hour},
	} {
		if got := UntilNext(now, tc.next, tc.ok, time.Second, time.Hour); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

// 連続失敗時の指数バックオフ（上限で頭打ち）
func TestBackoffDoublesUpToMax(t *testing.T) {
	for failures, want := range map[int]time.Duration{0: 5 * time.Minute, 1: 5 * time.Minute, 2: 10 * time.Minute, 3: 20 * time.Minute, 10: 6 * time.Hour, 100: 6 * time.Hour} {
		if got := Backoff(failures, 5*time.Minute, 6*time.Hour); got != want {
			t.Fatalf("failures=%d got %v want %v", failures, got, want)
		}
	}
}
