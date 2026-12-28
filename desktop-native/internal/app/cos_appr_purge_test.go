package app

// 审批详情守卫（shengbao.purge_objects）：标题/摘要/明细字段来自 payload 真值；
// 申请人 id → 成员目录姓名；缺字段如实回落不编。

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func _purgeApproval(n int, reason string) cosApproval {
	ids := make([]any, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, fmt.Sprintf("2671929290798%03d-01", i))
	}
	return cosApproval{
		ID: "APV-PURGE-1", Action: "shengbao.purge_objects", Status: "pending",
		RequestedAt: "2026-12-28T02:55:46Z", ExpiresAt: "2026-12-29T02:55:46Z",
		Payload: map[string]any{
			"kind": "shengbao_cleanup", "plugin_id": "shengbao-waylink",
			"external_ids": ids, "count": float64(n), "reason": reason,
			"idempotency_key": "k", "requested_by": "USR-F50641BBED65",
		},
	}
}

func TestCosPurgeDescribeTitleAndFacts(t *testing.T) {
	saved := cosMemberCache
	defer func() { cosMemberCache = saved }()
	cosMemberCache = cosMemberCacheState{tenant: "T-1", items: map[string]cosMemberBrief{
		"USR-F50641BBED65": {ID: "USR-F50641BBED65", Email: "shengbao@cos.local", DisplayName: "盛包", Role: "owner", RoleLabel: "所有者"},
	}}
	ap := _purgeApproval(30, "创始人 2026-12-28 指示：R1 同步状态异常（源端已无/过期）清理 · 批次 8/10")
	if got := ap.describe(); got != "清理待删除快照 · 30 条 · 批次 8/10" {
		t.Fatalf("describe=%q", got)
	}
	if got := ap.title(); got != "清理待删除快照 · 30 条 · 批次 8/10" {
		t.Fatalf("title=%q", got)
	}
	// 不是「待批审批」兜底、也不是 raw action
	if ap.title() == "待批审批" || ap.title() == ap.Action {
		t.Fatal("purge 标题不该掉兜底/原始 action")
	}
	facts := cosApprovalFacts(ap)
	for _, want := range []string{"30 条", "订单快照 order", "清理候选", "申请人 盛包（shengbao@cos.local · 所有者）", "理由 创始人"} {
		if !strings.Contains(facts, want) {
			t.Fatalf("facts 缺 %q：%s", want, facts)
		}
	}
	fl := strings.Join(ap.facts(), " | ")
	for _, want := range []string{"30 条订单快照", "理由：创始人", "申请人：盛包", "关联单号：2671929290798000-01", "等 30 条"} {
		if !strings.Contains(fl, want) {
			t.Fatalf("facts() 缺 %q：%s", want, fl)
		}
	}
}

func TestCosPurgeFallbacksAndParsing(t *testing.T) {
	ap := cosApproval{ID: "A", Action: "shengbao.purge_objects", AgentID: "USR-AGENT",
		Payload: map[string]any{"external_ids": []any{"X-1", "X-2", " "}, "plugin_id": "shengbao-waylink"}}
	if ids := cosPurgeIDs(ap); len(ids) != 2 || ids[0] != "X-1" {
		t.Fatalf("ids=%v", ids)
	}
	if n := cosPurgeCount(ap); n != 2 {
		t.Fatalf("count 缺时用清单长度：%d", n)
	}
	if b := cosPurgeBatchLabel(ap); b != "" {
		t.Fatalf("无批次应空：%q", b)
	}
	if req := cosPurgeRequester(ap); req != "USR-AGENT" {
		t.Fatalf("requested_by 缺时回 agent_id：%q", req)
	}
	// 成员缓存没有 → 如实回落原始 id
	saved := cosMemberCache
	defer func() { cosMemberCache = saved }()
	cosMemberCache = cosMemberCacheState{}
	if got := cosMemberLabel("USR-AGENT"); got != "USR-AGENT" {
		t.Fatalf("fallback=%q", got)
	}
	if got := cosPurgeTitles(ap); got != "清理待删除快照 · 2 条" {
		t.Fatalf("titles=%q", got)
	}
}

func TestCosClientListMembers(t *testing.T) {
	c, done := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tenants/TEN-TEST/members" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"USR-1","email":"a@x","display_name":"盛包","role":"owner","role_label":"所有者"}]}`))
	})
	defer done()
	list, err := c.listMembers()
	if err != nil || len(list) != 1 || list[0].DisplayName != "盛包" || list[0].RoleLabel != "所有者" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
}
