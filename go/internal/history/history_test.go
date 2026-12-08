package history

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAvgWindowWithTimeoutPenalty(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "hist.json"), 100)
	now := time.Unix(1_700_000_000, 0)

	ms := func(v int) *int { return &v }
	// 2 小时前的点不应计入近 1h 均值
	h.Add("N-1", ms(50), now.Add(-2*time.Hour).Unix())
	// 近 1h 内：100ms、200ms、超时(10000ms) -> (100+200+10000)/3 = 3433
	h.Add("N-1", ms(100), now.Add(-30*time.Minute).Unix())
	h.Add("N-1", ms(200), now.Add(-15*time.Minute).Unix())
	h.Add("N-1", nil, now.Add(-5*time.Minute).Unix())

	avg, cnt, to := h.AvgWindow("N-1", time.Hour, now)
	if avg == nil || *avg != 3433 || cnt != 3 || to != 1 {
		t.Fatalf("got avg=%v cnt=%d to=%d, want 3433 / 3 / 1", avg, cnt, to)
	}

	// 全超时 -> 10000
	h.Add("N-dead", nil, now.Add(-10*time.Minute).Unix())
	h.Add("N-dead", nil, now.Add(-2*time.Minute).Unix())
	avg2, cnt2, to2 := h.AvgWindow("N-dead", time.Hour, now)
	if avg2 == nil || *avg2 != 10000 || cnt2 != 2 || to2 != 2 {
		t.Fatalf("got avg=%v cnt=%d to=%d, want 10000 / 2 / 2", avg2, cnt2, to2)
	}

	// 只有超期数据 -> nil
	h.Add("N-old", ms(80), now.Add(-90*time.Minute).Unix())
	avg3, cnt3, _ := h.AvgWindow("N-old", time.Hour, now)
	if avg3 != nil || cnt3 != 0 {
		t.Fatalf("expected nil avg for expired samples, got avg=%v cnt=%d", avg3, cnt3)
	}
}
