package app

// 流程看板纯函数守卫（2026-12-28 派单：状态枚举从实测 instance 来，未知归
// 「其他」不编；账龄变色口径钉死）。

import (
	"testing"
	"time"
)

func TestCosBoardColKey(t *testing.T) {
	for _, in := range []string{"in_progress", "await_sign", "ops_confirm", "closed", "superseded"} {
		if got := cosBoardColKey(in); got != in {
			t.Fatalf("known status %q → %q, want itself", in, got)
		}
	}
	if got := cosBoardColKey("weird_new_status"); got != cosBoardOtherCol {
		t.Fatalf("unknown status must fall into %q, got %q", cosBoardOtherCol, got)
	}
	if got := cosBoardColKey(""); got != cosBoardOtherCol {
		t.Fatalf("empty status must fall into %q, got %q", cosBoardOtherCol, got)
	}
}

func TestCosBoardColumns(t *testing.T) {
	counts := map[string]int{"in_progress": 10505, "closed": 4273, "superseded": 7243, "await_sign": 3212, "ops_confirm": 0}
	cols := cosBoardColumns(counts, nil)
	// 固定顺序：进行中→待签收→（待运营确认 0 不列）→已关闭→已取代。
	want := []string{"in_progress", "await_sign", "closed", "superseded"}
	if len(cols) != len(want) {
		t.Fatalf("cols=%v, want %v", cols, want)
	}
	for i, k := range want {
		if cols[i].Key != k {
			t.Fatalf("col[%d]=%q, want %q", i, cols[i].Key, k)
		}
	}
	// counts 里的未知状态 → 「其他」列合计。
	counts2 := map[string]int{"in_progress": 1, "weird": 3, "strange": 2}
	cols2 := cosBoardColumns(counts2, nil)
	if len(cols2) != 2 || cols2[1].Key != cosBoardOtherCol || cols2[1].Total != 5 {
		t.Fatalf("other column wrong: %v", cols2)
	}
	// counts 没提但已加载实例里有未知状态 → 也开「其他」列（总数如实 0）。
	insts := []cosBoardInstance{{Status: "mystery"}}
	cols3 := cosBoardColumns(map[string]int{"in_progress": 1}, insts)
	if len(cols3) != 2 || cols3[1].Key != cosBoardOtherCol || cols3[1].Total != 0 {
		t.Fatalf("loaded-only other column wrong: %v", cols3)
	}
}

func TestCosBoardAgeDays(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	open := cosBoardInstance{CreatedAt: "2026-12-25T12:00:00+00:00"}
	if got := cosBoardAgeDays(open, now); got != 3 {
		t.Fatalf("open age=%d, want 3", got)
	}
	// 已关单封在 closed_at（不随 now 涨）。
	closed := cosBoardInstance{CreatedAt: "2026-12-20T12:00:00+00:00", ClosedAt: "2026-12-22T12:00:00+00:00"}
	if got := cosBoardAgeDays(closed, now); got != 2 {
		t.Fatalf("closed age=%d, want 2 (frozen at closed_at)", got)
	}
	// 坏时间如实 -1，不编 0。
	if got := cosBoardAgeDays(cosBoardInstance{CreatedAt: "not-a-time"}, now); got != -1 {
		t.Fatalf("bad created_at age=%d, want -1", got)
	}
}

func TestCosBoardAgeTone(t *testing.T) {
	thr := func(n int) *int { return &n }
	if got := cosBoardAgeTone(99, nil); got != "" {
		t.Fatalf("no threshold must not color, got %q", got)
	}
	if got := cosBoardAgeTone(-1, thr(15)); got != "" {
		t.Fatalf("unknown age must not color, got %q", got)
	}
	if got := cosBoardAgeTone(16, thr(15)); got != "red" {
		t.Fatalf("age>threshold want red, got %q", got)
	}
	if got := cosBoardAgeTone(14, thr(15)); got != "amber" {
		t.Fatalf("age within 1 day of threshold want amber, got %q", got)
	}
	if got := cosBoardAgeTone(10, thr(15)); got != "" {
		t.Fatalf("age well under threshold must not color, got %q", got)
	}
	if got := cosBoardAgeTone(15, thr(15)); got != "amber" {
		t.Fatalf("age==threshold want amber (not yet over), got %q", got)
	}
}

func TestCosBoardAgeText(t *testing.T) {
	if got := cosBoardAgeText(3); got != "账龄 3 天" {
		t.Fatalf("age text=%q", got)
	}
	if got := cosBoardAgeText(-1); got != "账龄 —" {
		t.Fatalf("unknown age must show —, got %q", got)
	}
}
