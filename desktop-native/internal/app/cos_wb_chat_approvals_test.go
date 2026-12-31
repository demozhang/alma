package app

// 2026-12-31 第 2 批测试：对话流里的真实 Approval 待批卡（/chat pending_approvals）。
// 批准走既有 /approvals/{id}/approve {reviewer,reason}，成功后回写消息状态；不新造审批。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestCosWBChatApprovalCardApprove(t *testing.T) {
	var mu sync.Mutex
	var approvePath string
	var approveBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/stream"):
			done := map[string]any{
				"type": "done",
				"response": map[string]any{
					"answer": "今天有 1 条待批。", "model": "deepseek-flash", "trace_id": "TR-APV",
					"pending_approvals": []map[string]any{{
						"id": "APV-1", "action": "shengbao.rule_settings", "action_label": "规则参数提案",
						"agent_id": "shengbao-autonomy", "status": "pending",
						"requested_at": "2026-12-31T02:00:00Z", "expires_at": "2026-12-31T10:00:00Z",
						"reason": "调整阈值", "payload": map[string]any{"summary": "调整 R10 阈值 7→5"},
					}},
				},
			}
			b, _ := json.Marshal(done)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/approvals/APV-1/approve"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			approvePath = r.URL.Path
			approveBody = body
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"APV-1","status":"approved"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理",
		userID: "USR-OPS", email: "ops@example.com"}
	panel := &cosPanel{client: c, prefix: "wbap-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	a.cosWBSend(panel, "今天要我批什么？")
	cosWBChatWait(t, "对话完成并带回待批审批", func() bool {
		return !wb.busy && len(wb.chat[wi.role]) >= 2
	})
	msgs := wb.chat[wi.role]
	if len(msgs[1].Approvals) != 1 || msgs[1].Approvals[0].ID != "APV-1" {
		t.Fatalf("pending_approvals 未被记录: %+v", msgs[1].Approvals)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"今天有 1 条待批。", "待你批准", "规则参数提案", "调整 R10 阈值 7→5", "申请", "到期", "批准", "驳回",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("对话内审批卡缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("点击对话内批准失败: %v", err)
	}
	cosWBChatWait(t, "批准接口成功并回写消息状态", func() bool {
		mu.Lock()
		path := approvePath
		mu.Unlock()
		return path != "" && wb.chat[wi.role][1].Approvals[0].Status == "approved" && !wb.approvalBusy["APV-1"]
	})
	mu.Lock()
	gotPath := approvePath
	gotBody := approveBody
	mu.Unlock()
	if !strings.HasSuffix(gotPath, "/v1/tenants/TEN-WI/approvals/APV-1/approve") {
		t.Errorf("approve path = %q", gotPath)
	}
	if gotBody["reviewer"] != "ops@example.com" || strings.TrimSpace(gotBody["reason"].(string)) == "" {
		t.Errorf("approve body 必须带 reviewer 与 reason: %+v", gotBody)
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已批准", "✓"} {
		if !strings.Contains(after, want) {
			t.Errorf("批准后缺 %q\n%s", want, after)
		}
	}
	if strings.Contains(after, "待你批准") {
		t.Errorf("批准后不应仍显示待你批准\n%s", after)
	}
}

func TestCosAIApprovalsFromRespDedupe(t *testing.T) {
	if got := cosAIApprovalsFromResp(nil); len(got) != 0 {
		t.Fatalf("nil resp 应无审批: %+v", got)
	}
	resp := &cosAIChatResp{PendingApprovals: []cosAIApproval{
		{ID: "APV-1", ActionLabel: "规则提案"},
		{ID: "APV-1", ActionLabel: "重复"},
		{ID: "  ", ActionLabel: "空 id 不应出现"},
		{ID: " APV-2 ", ActionLabel: "另一个"},
	}}
	got := cosAIApprovalsFromResp(resp)
	if len(got) != 2 || got[0].ID != "APV-1" || got[0].Status != "pending" || got[1].ID != "APV-2" {
		t.Fatalf("去重/规范化失败: %+v", got)
	}
	if label, resolved, pending := cosWBApprovalState(cosAIApproval{Status: "rejected"}); label != "已驳回" || !resolved || pending {
		t.Errorf("rejected 状态: %q resolved=%v pending=%v", label, resolved, pending)
	}
}
