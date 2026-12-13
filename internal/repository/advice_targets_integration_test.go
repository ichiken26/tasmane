package repository

import (
	"context"
	"testing"
	"time"
)

// 助言対象（ユーザー全体＋未削除ジャンル）ごとの最終生成時刻の統合検証
func TestPostgresListAdviceTargetsAgainstFreshSchema(t *testing.T) {
	database := freshSchemaDatabase(t, "advice_targets_test_")
	ctx := context.Background()
	const (
		userID  = "01890f3e-4c00-7000-8000-000000000601"
		genre   = "01890f3e-4c00-7000-8000-000000000602"
		deleted = "01890f3e-4c00-7000-8000-000000000603"
	)
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	generated := time.Date(2026, 12, 13, 19, 38, 0, 0, time.UTC)
	mustExec(`INSERT INTO users (id,google_subject,email,timezone) VALUES ($1,'g-adv','adv@example.com','Asia/Tokyo')`, userID)
	mustExec(`INSERT INTO genres (id,user_id,name) VALUES ($1,$3,'Work'),($2,$3,'Old')`, genre, deleted, userID)
	mustExec(`UPDATE genres SET deleted_at=now() WHERE id=$1`, deleted)
	mustExec(`INSERT INTO ai_advices (id,user_id,genre_id,content,source_hash,generated_at,expires_at) VALUES ('01890f3e-4c00-7000-8000-000000000604',$1,NULL,'x','h1',$2,$2::timestamptz+interval '30 days')`, userID, generated)

	targets, err := NewPostgres(database, nil).ListAdviceTargets(ctx)
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets=%#v err=%v", targets, err)
	}
	overall, genreTarget := targets[0], targets[1]
	if overall.GenreID != nil || overall.Timezone != "Asia/Tokyo" || overall.LastGeneratedAt == nil || !overall.LastGeneratedAt.Equal(generated) {
		t.Fatalf("overall=%#v", overall)
	}
	if genreTarget.GenreID == nil || *genreTarget.GenreID != genre || genreTarget.LastGeneratedAt != nil {
		t.Fatalf("genre=%#v", genreTarget)
	}
}
