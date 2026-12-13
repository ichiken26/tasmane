package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"tasmane/internal/domain"
)

// 次回実行は対象ユーザーの最も早い現地4時（毎分の問い合わせを不要にする）
func TestAdviceSchedulerNextRunUsesEarliestUserFourAM(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	scheduler := AdviceScheduler{Targets: adviceTargetsStub{[]domain.AdviceTarget{{UserID: "u", Timezone: "Asia/Tokyo"}}}, Now: func() time.Time { return now }}
	next, ok, err := scheduler.NextRun(context.Background())
	if err != nil || !ok || !next.Equal(time.Date(2026, 11, 27, 19, 0, 0, 0, time.UTC)) {
		t.Fatalf("next=%v ok=%v err=%v", next, ok, err)
	}
}

// 助言対象の固定返却
type adviceTargetsStub struct{ targets []domain.AdviceTarget }

// 対象一覧の返却
func (s adviceTargetsStub) ListAdviceTargets(context.Context) ([]domain.AdviceTarget, error) {
	return s.targets, nil
}

// タスク検索の固定返却（ジャンル指定の有無で返す内容を変える）
type adviceTasksStub struct{}

// タスク検索
func (adviceTasksStub) Search(_ context.Context, userID string, search domain.TaskSearch) ([]domain.Task, error) {
	title := userID + ":all"
	if len(search.GenreIDs) == 1 {
		title = userID + ":" + search.GenreIDs[0]
	}
	return []domain.Task{{Title: title}}, nil
}

// 助言保存のメモリ実装
type adviceRepoMem struct{ saved []domain.Advice }

// 同一ソース助言の検索（未保存は禁止エラー）
func (r *adviceRepoMem) FindAdvice(_ context.Context, userID string, genreID *string, hash string) (domain.Advice, error) {
	for _, a := range r.saved {
		if a.UserID == userID && a.SourceHash == hash && ((a.GenreID == nil) == (genreID == nil)) && (genreID == nil || *a.GenreID == *genreID) {
			return a, nil
		}
	}
	return domain.Advice{}, domain.ErrForbidden
}

// 最新助言（未使用）
func (r *adviceRepoMem) LatestAdvice(context.Context, string, *string) (domain.Advice, error) {
	return domain.Advice{}, domain.ErrForbidden
}

// 助言の保存
func (r *adviceRepoMem) SaveAdvice(_ context.Context, a domain.Advice) (domain.Advice, error) {
	r.saved = append(r.saved, a)
	return a, nil
}

// 期限切れ削除（何もしない）
func (r *adviceRepoMem) DeleteExpiredAdvice(context.Context, time.Time) (int64, error) { return 0, nil }

// id ごとに固定の助言を返すバッチ（呼出ごとの件数を記録、指定 id は返さない）
type batchStub struct {
	calls [][]AdviceRequest
	omit  map[string]bool
	err   error
}

// まとめ生成
func (b *batchStub) GenerateBatch(_ context.Context, items []AdviceRequest) (map[string]string, error) {
	b.calls = append(b.calls, items)
	if b.err != nil {
		return nil, b.err
	}
	out := map[string]string{}
	for _, item := range items {
		if !b.omit[item.ID] {
			out[item.ID] = "advice-" + item.ID
		}
	}
	return out, nil
}

// 期限内の全対象を1回にまとめて生成し、生成済み・未到来の対象は送らない
func TestAdviceSchedulerBatchesAllDueTargetsInOneCall(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC) // 東京 5:00
	today := time.Date(2026, 12, 13, 19, 30, 0, 0, time.UTC)
	genreA, genreB := "ga", "gb"
	targets := []domain.AdviceTarget{
		{UserID: "u1", Timezone: "Asia/Tokyo"},
		{UserID: "u1", Timezone: "Asia/Tokyo", GenreID: &genreA},
		{UserID: "u1", Timezone: "Asia/Tokyo", GenreID: &genreB, LastGeneratedAt: &today}, // 今日分は生成済み
		{UserID: "u2", Timezone: "Asia/Tokyo"},
	}
	repo := &adviceRepoMem{}
	batch := &batchStub{}
	scheduler := AdviceScheduler{Targets: adviceTargetsStub{targets}, Tasks: adviceTasksStub{}, Advices: Advices{Repo: repo}, Batch: batch, Now: func() time.Time { return now }}
	if err := scheduler.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(batch.calls) != 1 || len(batch.calls[0]) != 3 {
		t.Fatalf("want one call with 3 items, got %#v", batch.calls)
	}
	if len(repo.saved) != 3 {
		t.Fatalf("saved=%#v", repo.saved)
	}
	for _, a := range repo.saved {
		if a.Content == "" || a.SourceHash == "" || !a.GeneratedAt.Equal(now) {
			t.Fatalf("bad advice %#v", a)
		}
	}
	// 送る id は利用者IDを含まない不透明な値
	for _, item := range batch.calls[0] {
		if strings.Contains(item.ID, "u1") || strings.Contains(item.ID, "u2") {
			t.Fatalf("item id leaks user id: %q", item.ID)
		}
	}
}

// 応答に欠けた対象だけが未生成として残り、エラーで再試行を促す（成功分は保存済み）
func TestAdviceSchedulerKeepsPartialResultsAndReportsMissing(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	genreA := "ga"
	repo := &adviceRepoMem{}
	batch := &batchStub{omit: map[string]bool{}}
	scheduler := AdviceScheduler{Targets: adviceTargetsStub{[]domain.AdviceTarget{{UserID: "u1", Timezone: "Asia/Tokyo"}, {UserID: "u1", Timezone: "Asia/Tokyo", GenreID: &genreA}}}, Tasks: adviceTasksStub{}, Advices: Advices{Repo: repo}, Batch: batch, Now: func() time.Time { return now }}
	batch.omit["t2"] = true
	if err := scheduler.RunOnce(context.Background()); err == nil {
		t.Fatal("missing advice must be reported")
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved=%#v", repo.saved)
	}
}

// 同じソースの助言が既にあれば外部呼び出しをしない（無料枠の節約）
func TestAdviceSchedulerSkipsUnchangedSources(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	repo := &adviceRepoMem{}
	batch := &batchStub{}
	scheduler := AdviceScheduler{Targets: adviceTargetsStub{[]domain.AdviceTarget{{UserID: "u1", Timezone: "Asia/Tokyo"}}}, Tasks: adviceTasksStub{}, Advices: Advices{Repo: repo}, Batch: batch, Now: func() time.Time { return now }}
	if err := scheduler.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(batch.calls) != 1 {
		t.Fatalf("unchanged source must not call provider again, calls=%d", len(batch.calls))
	}
}

// 1回あたりの文字数上限で分割し、呼び出しの間に間隔をあける
func TestAdviceSchedulerSplitsLargeBatchesWithPause(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	targets := []domain.AdviceTarget{{UserID: "u1", Timezone: "Asia/Tokyo"}, {UserID: "u2", Timezone: "Asia/Tokyo"}, {UserID: "u3", Timezone: "Asia/Tokyo"}}
	batch := &batchStub{}
	var paused []time.Duration
	scheduler := AdviceScheduler{Targets: adviceTargetsStub{targets}, Tasks: adviceTasksStub{}, Advices: Advices{Repo: &adviceRepoMem{}}, Batch: batch, Now: func() time.Time { return now },
		MaxBatchChars: 1, Pause: 15 * time.Second, Sleep: func(_ context.Context, d time.Duration) error { paused = append(paused, d); return nil }}
	if err := scheduler.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(batch.calls) != 3 || len(paused) != 2 || paused[0] != 15*time.Second {
		t.Fatalf("calls=%d paused=%v", len(batch.calls), paused)
	}
}
