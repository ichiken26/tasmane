package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"tasmane/internal/domain"
	"time"
)

// 助言対象（ユーザー全体・ジャンル別）の永続化境界
type AdviceTargetRepository interface {
	ListAdviceTargets(context.Context) ([]domain.AdviceTarget, error)
}

// 助言ソースとなるタスク検索の境界
type AdviceTaskReader interface {
	Search(context.Context, string, domain.TaskSearch) ([]domain.Task, error)
}

// 応答に欠けた対象がある（成功分は保存済みで、欠けた対象だけが次回の再試行対象に残る）
var ErrAdviceIncomplete = errors.New("advice response is missing some targets")

// まとめ生成1回あたりのソース文字数の既定上限
const defaultMaxBatchChars = 60000

// 定期助言生成のスケジューラ
type AdviceScheduler struct {
	Targets AdviceTargetRepository
	Tasks   AdviceTaskReader
	Advices Advices
	Batch   AdviceBatchGenerator
	// まとめ生成1回あたりのソース文字数上限（0 は既定値）
	MaxBatchChars int
	// 分割した呼び出しの間隔（外部 API の分あたり制限対策）
	Pause time.Duration
	Sleep func(context.Context, time.Duration) error
	Now   func() time.Time
}

// 生成待ちの1対象
type pendingAdvice struct {
	target    domain.AdviceTarget
	canonical []byte
	hash      string
	id        string
}

// 期限到来した全対象の助言を少数の呼び出しへまとめて生成する一巡
func (s AdviceScheduler) RunOnce(ctx context.Context) error {
	now := s.now()
	// 期限切れ助言の掃除（同一ソースの一意制約に古い行が残らないよう先に行う）
	if _, err := s.Advices.Cleanup(ctx, now); err != nil {
		return err
	}
	pending, err := s.collect(ctx, now)
	if err != nil || len(pending) == 0 {
		return err
	}
	missing := 0
	for index, chunk := range chunkAdvices(pending, s.maxBatchChars()) {
		if index > 0 && s.Pause > 0 {
			if err := s.sleep(ctx, s.Pause); err != nil {
				return err
			}
		}
		requests := make([]AdviceRequest, len(chunk))
		for i, item := range chunk {
			requests[i] = AdviceRequest{ID: item.id, Source: json.RawMessage(item.canonical)}
		}
		results, err := s.Batch.GenerateBatch(ctx, requests)
		if err != nil {
			return err
		}
		// 返ってきた対象だけ保存（欠けた対象は未生成のまま次回へ）
		for _, item := range chunk {
			text, ok := results[item.id]
			if !ok {
				missing++
				continue
			}
			advice := domain.Advice{UserID: item.target.UserID, GenreID: item.target.GenreID, Content: text, SourceHash: item.hash, GeneratedAt: now, ExpiresAt: now.AddDate(0, 0, 30)}
			if _, err := s.Advices.Repo.SaveAdvice(ctx, advice); err != nil {
				return err
			}
		}
	}
	if missing > 0 {
		return fmt.Errorf("%w: %d", ErrAdviceIncomplete, missing)
	}
	return nil
}

// 期限到来かつソースが変わった対象の収集（同一ソースの助言があれば外部呼び出しを省く）
func (s AdviceScheduler) collect(ctx context.Context, now time.Time) ([]pendingAdvice, error) {
	targets, err := s.Targets.ListAdviceTargets(ctx)
	if err != nil {
		return nil, err
	}
	pending := []pendingAdvice{}
	for _, target := range targets {
		if !domain.ShouldGenerateAdvice(now, target.AdviceUser()) {
			continue
		}
		search := domain.TaskSearch{}
		if target.GenreID != nil {
			search.GenreIDs = []string{*target.GenreID}
		}
		tasks, err := s.Tasks.Search(ctx, target.UserID, search)
		if err != nil {
			return nil, err
		}
		canonical, hash, err := adviceSource(tasks)
		if err != nil {
			return nil, err
		}
		if _, err := s.Advices.Repo.FindAdvice(ctx, target.UserID, target.GenreID, hash); err == nil {
			continue
		}
		pending = append(pending, pendingAdvice{target: target, canonical: canonical, hash: hash, id: fmt.Sprintf("t%d", len(pending)+1)})
	}
	return pending, nil
}

// ソース文字数上限での分割（1対象が上限を超えても単独で1回にする）
func chunkAdvices(items []pendingAdvice, maxChars int) [][]pendingAdvice {
	chunks := [][]pendingAdvice{}
	current, size := []pendingAdvice{}, 0
	for _, item := range items {
		if len(current) > 0 && size+len(item.canonical) > maxChars {
			chunks = append(chunks, current)
			current, size = []pendingAdvice{}, 0
		}
		current = append(current, item)
		size += len(item.canonical)
	}
	if len(current) > 0 {
		chunks = append(chunks, current)
	}
	return chunks
}

// 次回の生成予定時刻（対象の最も早い現地4時。対象なしは ok=false）
func (s AdviceScheduler) NextRun(ctx context.Context) (time.Time, bool, error) {
	targets, err := s.Targets.ListAdviceTargets(ctx)
	if err != nil {
		return time.Time{}, false, err
	}
	users := make([]domain.AdviceUser, len(targets))
	for i, target := range targets {
		users[i] = target.AdviceUser()
	}
	next, ok := domain.NextAdviceRun(s.now(), users)
	return next, ok, nil
}

// 現在時刻
func (s AdviceScheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

// 文字数上限
func (s AdviceScheduler) maxBatchChars() int {
	if s.MaxBatchChars > 0 {
		return s.MaxBatchChars
	}
	return defaultMaxBatchChars
}

// キャンセル可能な待機
func (s AdviceScheduler) sleep(ctx context.Context, d time.Duration) error {
	if s.Sleep != nil {
		return s.Sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
