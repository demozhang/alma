package app

// 流程看板纯函数守卫（2026-12-28 派单：状态枚举从实测 instance 来，未知归
// 「其他」不编；账龄变色口径钉死）。

import (
	"strings"
	"testing"
	"time"
)

func TestCosBoardColKey(t *testing.T) {
	for _, in := range []string{"in_progress", "closed", "superseded"} {
		if got := cosBoardColKey(in); got != in {
			t.Fatalf("known status %q → %q, want itself", in, got)
		}
	}
	// await_sign / ops_confirm 是进行中实例的 current_step 细分计数，不是状态
	// （服务端 STATUS_ORDER 只有三个）；当成状态就会重复计数。
	for _, notStatus := range []string{"await_sign", "ops_confirm", "weird_new_status", ""} {
		if got := cosBoardColKey(notStatus); got != cosBoardOtherCol {
			t.Fatalf("%q must not be a status column, got %q", notStatus, got)
		}
	}
}

func TestCosBoardColumns(t *testing.T) {
	// 2026-12-28 实测 counts 形状：total + 3 状态 + 步骤细分（ops_confirm/await_sign）。
	counts := map[string]int{"total": 22016, "in_progress": 10500, "closed": 4273, "superseded": 7243, "await_sign": 3212, "ops_confirm": 0}
	cols := cosBoardColumns(counts, nil)
	want := []string{"in_progress", "closed", "superseded"}
	if len(cols) != len(want) {
		t.Fatalf("cols=%v, want %v (total/await_sign/ops_confirm must not become columns)", cols, want)
	}
	for i, k := range want {
		if cols[i].Key != k {
			t.Fatalf("col[%d]=%q, want %q", i, cols[i].Key, k)
		}
	}
	// counts 里的未知状态 → 「其他」列合计（不含 total/步骤细分）。
	counts2 := map[string]int{"total": 10, "in_progress": 1, "weird": 3, "strange": 2, "await_sign": 5}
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

func TestCosBoardNextStepName(t *testing.T) {
	steps := []cosBoardStep{{Key: "a", Name: "运营确认剩余发货/拆批计划"}, {Key: "b", Name: "等待源端发齐回读"}, {Key: "c", Name: "已关单（发齐/终态回读）"}}
	if got := cosboardNextStepName(steps, "a"); got != "等待源端发齐回读" {
		t.Fatalf("next after a = %q", got)
	}
	if got := cosboardNextStepName(steps, "c"); got != "" {
		t.Fatalf("next after last must be empty, got %q", got)
	}
	if got := cosboardNextStepName(steps, "nope"); got != "" {
		t.Fatalf("unknown current must be empty, got %q", got)
	}
	if got := cosboardNextStepName(nil, "a"); got != "" {
		t.Fatalf("nil steps must be empty, got %q", got)
	}
}

func TestCosBoardAdvanceAction(t *testing.T) {
	if got := cosboardAdvanceAction(cosBoardInstance{CanConfirmOps: true}); got != "confirm_ops" {
		t.Fatalf("can_confirm_ops → confirm_ops, got %q", got)
	}
	if got := cosboardAdvanceAction(cosBoardInstance{}); got != "advance" {
		t.Fatalf("default → advance, got %q", got)
	}
}

func TestCosBoardInitColOff(t *testing.T) {
	insts := []cosBoardInstance{{Status: "in_progress"}, {Status: "closed"}, {Status: "in_progress"}, {Status: "weird"}}
	off := cosBoardInitColOff(insts)
	if off["in_progress"] != 2 || off["closed"] != 1 || off[cosBoardOtherCol] != 1 {
		t.Fatalf("init col offsets wrong: %v", off)
	}
	if len(off) != 3 {
		t.Fatalf("unexpected offset keys: %v", off)
	}
	if len(cosBoardInitColOff(nil)) != 0 {
		t.Fatal("nil instances must yield empty map")
	}
}

func TestCosBoardMentionDraft(t *testing.T) {
	in := cosBoardInstance{WorkflowName: "R10 部分发货未发齐闭环", ObjectID: "10270", CurrentStepName: "运营确认剩余发货/拆批计划"}
	got := cosBoardMentionDraft(in)
	want := "@盛包仓管 请跟进：R10 部分发货未发齐闭环 · 单号 10270（当前步骤：运营确认剩余发货/拆批计划） —— 承诺 OS 流程看板"
	if got != want {
		t.Fatalf("draft=%q\nwant %q", got, want)
	}
	// 空名回退规则号；空步骤不拼括号。
	in2 := cosBoardInstance{RuleID: "R4", ObjectID: "X1"}
	if got := cosBoardMentionDraft(in2); got != "@盛包仓管 请跟进：R4 · 单号 X1 —— 承诺 OS 流程看板" {
		t.Fatalf("fallback draft=%q", got)
	}
}

// TestCosBoardMentionTargetUsesOwnerAndSkipsSelf 催办 @ 的是任务责任岗位，而不是写死的仓管；
// 责任岗位是自己时不给自己发催办（返回空 → 不画按钮）。
func TestCosBoardMentionTargetUsesOwnerAndSkipsSelf(t *testing.T) {
	r10 := cosBoardInstance{RuleID: "R10", Owner: "运营履约", WorkflowName: "R10 部分发货未发齐闭环"}
	if got := cosBoardMentionTargetFor(r10, "盛包仓管"); got != "盛包运营履约" {
		t.Fatalf("R10 owner=运营履约 self=仓管 → %q，want 盛包运营履约", got)
	}
	if got := cosBoardMentionTargetFor(r10, "盛包运营履约"); got != "" {
		t.Fatalf("运营自己的 R10 不应再 @仓管，got %q", got)
	}
	// owner_account 优先于文字 owner
	r3 := cosBoardInstance{RuleID: "R3", Owner: "仓管/运营", OwnerAccount: &cosBoardOwnerAcct{DisplayName: "盛包仓管"}}
	if got := cosBoardMentionTargetFor(r3, "盛包仓管"); got != "" {
		t.Fatalf("仓管自己的 R3 不应催自己，got %q", got)
	}
	if got := cosBoardMentionTargetFor(r3, "盛包运营履约"); got != "盛包仓管" {
		t.Fatalf("运营看仓管的 R3 → %q，want 盛包仓管", got)
	}
	// 多岗位串：去掉自己后选另一个
	r9 := cosBoardInstance{RuleID: "R9", Owner: "仓管/运营履约"}
	if got := cosBoardMentionTargetFor(r9, "盛包运营履约"); got != "盛包仓管" {
		t.Fatalf("R9 仓管/运营履约，运营自己看 → %q，want 盛包仓管", got)
	}
	// R5 仍找数据运维补名（但数据运维自己不发）
	r5 := cosBoardInstance{RuleID: "R5", Owner: "运营履约"}
	if got := cosBoardMentionTargetFor(r5, "盛包运营履约"); got != "盛包数据运维" {
		t.Fatalf("R5 → %q，want 盛包数据运维", got)
	}
	if got := cosBoardMentionTargetFor(r5, "盛包数据运维"); got != "" {
		t.Fatalf("数据运维自己的 R5 不应催自己，got %q", got)
	}
	// 旧数据/夹具无负责人信息：保留原兜底
	if got := cosBoardMentionTargetFor(cosBoardInstance{RuleID: "R10"}, ""); got != "盛包仓管" {
		t.Fatalf("无 owner 兜底 = %q，want 盛包仓管", got)
	}
	if got := cosBoardMentionDraftTo(r10, "盛包运营履约"); !strings.HasPrefix(got, "@盛包运营履约 请跟进：R10 部分发货未发齐闭环 · 单号 ") {
		t.Fatalf("draftTo = %q", got)
	}
}

func TestCosAskRuleJumpToBoard(t *testing.T) {
	for _, r := range []string{"R1", "R2", "R3", "R4", "R5", "R7", "R8", "R9", "R10", "R11"} {
		if got := cosAskRuleJump(r); got != cosSecBoard {
			t.Fatalf("%s → %q, want board", r, got)
		}
	}
	if got := cosAskRuleJump("R6"); got != "" {
		t.Fatalf("R6 has no workflow template, want no jump, got %q", got)
	}
}

func TestCosAlertMatchesOwner(t *testing.T) {
	if !cosAlertMatchesOwner("仓管/运营履约", "仓管") || !cosAlertMatchesOwner("仓管/运营履约", "运营履约") {
		t.Fatal("shared owner must match both roles")
	}
	if cosAlertMatchesOwner("财务", "仓管") {
		t.Fatal("财务 must not match 仓管")
	}
	if !cosAlertMatchesOwner("财务", "") || !cosAlertMatchesOwner("", " ") {
		t.Fatal("empty filter must match everything")
	}
	got := cosAlertOwners("仓管 / 运营履约 ")
	if len(got) != 2 || got[0] != "仓管" || got[1] != "运营履约" {
		t.Fatalf("split owners wrong: %v", got)
	}
}
