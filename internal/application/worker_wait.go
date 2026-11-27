package application

import "time"

// 次回予定までの待機時間（予定なしは上限、下限〜上限へ切り詰め）
// 常駐ワーカーが DB を細かく問い合わせ続けると Neon の自動停止が効かないため、待機は予定時刻から決める
func UntilNext(now, next time.Time, ok bool, minWait, maxWait time.Duration) time.Duration {
	if !ok {
		return maxWait
	}
	return min(max(next.Sub(now), minWait), maxWait)
}

// 連続失敗回数に応じた指数バックオフ（base, 2base, 4base, … を maxWait で頭打ち）
func Backoff(failures int, base, maxWait time.Duration) time.Duration {
	wait := base
	for i := 1; i < failures && wait < maxWait; i++ {
		wait *= 2
	}
	return min(wait, maxWait)
}
