package application

import (
	"context"
	"testing"
	"time"

	"tasmane/internal/domain"
)

// 助言対象ユーザーの固定返却
type adviceUsersStub struct{ users []domain.AdviceUser }

// 対象ユーザー一覧の返却
func (s adviceUsersStub) ListAdviceUsers(context.Context) ([]domain.AdviceUser, error) {
	return s.users, nil
}

// 次回実行は対象ユーザーの最も早い現地4時（毎分の問い合わせを不要にする）
func TestAdviceSchedulerNextRunUsesEarliestUserFourAM(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	scheduler := AdviceScheduler{Users: adviceUsersStub{users: []domain.AdviceUser{{UserID: "u", Timezone: "Asia/Tokyo"}}}, Now: func() time.Time { return now }}
	next, ok, err := scheduler.NextRun(context.Background())
	if err != nil || !ok || !next.Equal(time.Date(2026, 11, 27, 19, 0, 0, 0, time.UTC)) {
		t.Fatalf("next=%v ok=%v err=%v", next, ok, err)
	}
}
