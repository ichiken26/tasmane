package repository

import (
	"context"
	"testing"
	"time"
)

// 次にクレーム可能になる時刻（未クレームは available_at、クレーム済みはリース切れ時刻）の統合検証
func TestPostgresNextGoogleJobAtAgainstFreshSchema(t *testing.T) {
	database := freshSchemaDatabase(t, "google_next_job_test_")
	ctx := context.Background()
	repo := NewPostgres(database, nil)
	const userID = "01890f3e-4c00-7000-8000-000000000501"
	lease := 2 * time.Minute
	now := time.Now().UTC().Truncate(time.Second)

	// ジョブなし
	if _, ok, err := repo.NextGoogleJobAt(ctx, lease); err != nil || ok {
		t.Fatalf("empty queue: ok=%v err=%v", ok, err)
	}
	if _, err := database.Exec(`INSERT INTO users (id,google_subject,email) VALUES ($1,'g-next','next@example.com')`, userID); err != nil {
		t.Fatal(err)
	}
	// 遅延再試行ジョブ（10分後）とリース中ジョブ（1分前クレーム → 1分後にリース切れ）
	if _, err := database.Exec(`INSERT INTO google_sync_jobs (id,user_id,action,available_at) VALUES ('01890f3e-4c00-7000-8000-000000000502',$1,'PULL_USER',$2)`, userID, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO google_sync_jobs (id,user_id,action,available_at,claimed_at,claimed_by) VALUES ('01890f3e-4c00-7000-8000-000000000503',$1,'PULL_USER',$2,$3,'w')`, userID, now.Add(-time.Hour), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	next, ok, err := repo.NextGoogleJobAt(ctx, lease)
	if err != nil || !ok || !next.Equal(now.Add(time.Minute)) {
		t.Fatalf("next=%v ok=%v err=%v want %v", next, ok, err, now.Add(time.Minute))
	}
}
