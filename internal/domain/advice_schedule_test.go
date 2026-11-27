package domain

import (
	"testing"
	"time"
)

// 全ユーザーの次回現地4時のうち最も早い時刻（不正Timezoneは無視）
func TestNextAdviceRunPicksEarliestUserFourAM(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) // 東京 9:00 / NY 前日 19:00
	got, ok := NextAdviceRun(now, []AdviceUser{{UserID: "tokyo", Timezone: "Asia/Tokyo"}, {UserID: "ny", Timezone: "America/New_York"}, {UserID: "bad", Timezone: "Nowhere/Invalid"}})
	want := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC) // NY 4:00 (EST)
	if !ok || !got.Equal(want) {
		t.Fatalf("got %v ok=%v want %v", got, ok, want)
	}
	if _, ok := NextAdviceRun(now, nil); ok {
		t.Fatal("no users must report no next run")
	}
}
