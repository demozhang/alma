package app

// 2026-12-31 第 3 批：工作台当前选中事项 → ChatIn.context（entity_type/entity_id/title）。
// 只带真实收件箱项；没选中/对不上就不带，不猜。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestCosWBSelectedContextProjection(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbctx-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	if got := cosWBSelectedContext(wi, wb); got != nil {
		t.Fatalf("未选中不应带上下文: %+v", got)
	}
	wb.selectedID = "flow:SWF-2"
	got := cosWBSelectedContext(wi, wb)
	if got == nil || got["entity_type"] != "workflow" || got["entity_id"] != "10720" ||
		!strings.Contains(got["title"].(string), "第2件待确认") {
		t.Fatalf("选中流程项投影不对: %+v", got)
	}
	wb.selectedID = "card:CC-1"
	got = cosWBSelectedContext(wi, wb)
	if got == nil || got["entity_type"] != "confirmation_card" || got["entity_id"] != "10720" ||
		!strings.Contains(got["title"].(string), "10720 申请改期") {
		t.Fatalf("选中确认卡投影不对: %+v", got)
	}
	wb.selectedID = "不存在的事项"
	if got = cosWBSelectedContext(wi, wb); got != nil {
		t.Fatalf("对不上真实事项不应带上下文: %+v", got)
	}
	// 有 object_type/order_no 时优先用它们。
	wi.data.Items = append(wi.data.Items, cosWorkInboxItem{
		ID: "flow:REAL", Kind: "flow", ObjectType: "order", OrderNo: "SO-777",
		ObjectID: "777", Title: "SO-777 的待办",
	})
	wb.selectedID = "flow:REAL"
	got = cosWBSelectedContext(wi, wb)
	if got == nil || got["entity_type"] != "order" || got["entity_id"] != "SO-777" || got["title"] != "SO-777 的待办" {
		t.Fatalf("object_type/order_no 优先失败: %+v", got)
	}
}

func TestCosWBSendCarriesSelectedContext(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"收到\",\"model\":\"test-model\"}}\n\n")
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbctx-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.selectedID = "flow:SWF-2"
	a := &App{}
	a.cosWBSend(panel, "这单为什么卡住？")
	cosWBChatWait(t, "第一轮完成", func() bool { return !wb.busy && len(wb.chat[wi.role]) >= 2 })
	wb.selectedID = "" // 第二轮没有选中对象
	a.cosWBSend(panel, "今天还有哪些待办？")
	cosWBChatWait(t, "第二轮完成", func() bool { return !wb.busy && len(wb.chat[wi.role]) >= 4 })
	mu.Lock()
	first, second := bodies[0], bodies[1]
	mu.Unlock()
	ctx, _ := first["context"].(map[string]any)
	if ctx["entity_type"] != "workflow" || ctx["entity_id"] != "10720" || ctx["title"] == nil ||
		ctx["screen"] != cosSecInbox || ctx["role_label"] != "运营经理" {
		t.Fatalf("选中事项应进入 context 白名单字段: %+v", ctx)
	}
	ctx2, _ := second["context"].(map[string]any)
	if _, ok := ctx2["entity_type"]; ok {
		t.Fatalf("未选中事项不应带 entity_type: %+v", ctx2)
	}
	if ctx2["screen"] != cosSecInbox || ctx2["role_label"] != "运营经理" {
		t.Fatalf("基础上下文不应丢失: %+v", ctx2)
	}
}
