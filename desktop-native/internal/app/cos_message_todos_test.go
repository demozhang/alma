package app

// 通知页「我的消息待办」：GET /slack/todos?mine=1、完成/忽略调用既有接口；
// 两步确认忽略；错误如实回填；不编造任务或跳过后端确认。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosMessageTodosClientAndActions(t *testing.T) {
	type todo = map[string]any
	item := todo{
		"id": "TODO-1", "channel": "工作台", "title": "核对今天的订单", "status": "open",
		"status_label": "待办", "assignee_name": "张磊", "due_label": "今天 18:00", "quantity": "20 件",
	}
	var mu sync.Mutex
	var got []string
	var lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			lastBody = string(b)
		}
		mu.Unlock()
		if strings.Contains(r.URL.Path, "/slack/todos/TODO-2/complete") {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"code":"TODO_NEEDS_CONFIRM","title":"Todo needs confirmation","detail":"这条待办还没补齐负责人/截止时间/数量，先由所有者或运营确认建办。"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{item}, "count": 1, "counts": map[string]int{"open": 1}})
			return
		}
		updated := map[string]any{}
		for k, v := range item {
			updated[k] = v
		}
		if strings.HasSuffix(r.URL.Path, "/complete") {
			updated["status"], updated["status_label"], updated["completed_by"] = "done", "已完成", "张磊"
		} else {
			updated["status"], updated["status_label"], updated["dismissed_by"] = "dismissed", "已忽略", "张磊"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "todo": updated})
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosMessageTodos()
	if err != nil || d.Count != 1 || len(d.Items) != 1 || d.Items[0].Status != "open" || d.Items[0].AssigneeName != "张磊" {
		t.Fatalf("list = %+v err=%v", d, err)
	}
	td, err := c.cosMessageTodoAct("TODO-1", "complete", "")
	if err != nil || td.Status != "done" || td.CompletedBy != "张磊" {
		t.Fatalf("complete = %+v err=%v", td, err)
	}
	td2, err := c.cosMessageTodoAct("TODO-1", "dismiss", "重复事项")
	if err != nil || td2.Status != "dismissed" {
		t.Fatalf("dismiss = %+v err=%v", td2, err)
	}
	if !strings.Contains(lastBody, "重复事项") {
		t.Fatalf("dismiss body = %q", lastBody)
	}
	if _, err := c.cosMessageTodoAct("TODO-2", "complete", ""); err == nil || !strings.Contains(err.Error(), "还没补齐负责人") {
		t.Fatalf("409 error should preserve backend detail: %v", err)
	}
	mu.Lock()
	all := append([]string(nil), got...)
	mu.Unlock()
	joined := strings.Join(all, "\n")
	for _, want := range []string{
		"GET /v1/tenants/TEN-X/slack/todos?mine=1&limit=50",
		"POST /v1/tenants/TEN-X/slack/todos/TODO-1/complete",
		"POST /v1/tenants/TEN-X/slack/todos/TODO-1/dismiss",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("requests missing %q\n%s", want, joined)
		}
	}
}

func TestCosMentionsTodoBlockRendersCompleteAndDismissConfirm(t *testing.T) {
	oldM, oldT := cosmentionsSt, cosMessageTodosSt
	t.Cleanup(func() { cosmentionsSt, cosMessageTodosSt = oldM, oldT })
	var mu sync.Mutex
	var paths []string
	item := func(status string) map[string]any {
		return map[string]any{
			"id": "TODO-1", "channel": "工作台", "title": "核对今天的订单", "status": status,
			"status_label": map[string]string{"open": "待办", "done": "已完成"}[status], "assignee_name": "张磊",
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		status := "done"
		if strings.HasSuffix(r.URL.Path, "/dismiss") {
			status = "dismissed"
		}
		updated := item(status)
		if status == "dismissed" {
			updated["status_label"] = "已忽略"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "todo": updated})
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	panel := &cosPanel{client: c, prefix: "mt-", section: cosSecMentions}
	cosmentionsSt = &cosmentionsState{tenant: "TEN-X", data: &cosMentionsResp{Items: nil, Count: 0}}
	cosMessageTodosSt = &cosMessageTodosState{
		tenant: "TEN-X",
		data: &cosMessageTodosResp{Items: []cosMessageTodo{{
			ID: "TODO-1", Channel: "工作台", Title: "核对今天的订单", Status: "open", StatusLabel: "待办",
			AssigneeName: "张磊", DueLabel: "今天 18:00", Quantity: "20 件",
		}}, Count: 1},
	}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(700).Children(func() { a.cosmentionsContent(ctx, panel, themeLightForTest()) })
	}, 920, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"我的消息待办", "1 条", "核对今天的订单", "负责人 张磊", "截止 今天 18:00", "完成", "忽略"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("todo block missing %q\n%s", want, texts)
		}
	}
	// 忽略需两步确认，避免误点；确认后走既有 dismiss 接口。
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "确认忽略这条待办？") || !strings.Contains(texts, "确认忽略") {
		t.Fatalf("忽略应显示二次确认\n%s", texts)
	}
	if err := tt.Click("确认忽略"); err != nil {
		t.Fatalf("click 确认忽略: %v", err)
	}
	cosWaitFor(t, "消息待办忽略写回", func() bool {
		st := cosMessageTodosGetState()
		return len(st.data.Items) == 1 && st.data.Items[0].Status == "dismissed" && !st.busy["TODO-1"]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已忽略") || !strings.Contains(texts, "已忽略该条待办") {
		t.Fatalf("dismissed todo not rendered\n%s", texts)
	}
	// 再种一条 open 待办，验证完成接口。
	cosMessageTodosSt = &cosMessageTodosState{
		tenant: "TEN-X",
		data: &cosMessageTodosResp{Items: []cosMessageTodo{{
			ID: "TODO-1", Channel: "工作台", Title: "核对今天的订单", Status: "open", StatusLabel: "待办",
			AssigneeName: "张磊", DueLabel: "今天 18:00", Quantity: "20 件",
		}}, Count: 1},
	}
	tt = ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(700).Children(func() { a.cosmentionsContent(ctx, panel, themeLightForTest()) })
	}, 920, 720)
	tt.Frame()
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("click 完成: %v", err)
	}
	cosWaitFor(t, "消息待办完成写回", func() bool {
		st := cosMessageTodosGetState()
		return len(st.data.Items) == 1 && st.data.Items[0].Status == "done" && !st.busy["TODO-1"]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已完成") || !strings.Contains(texts, "已确认完成") {
		t.Fatalf("completed todo not rendered\n%s", texts)
	}
	mu.Lock()
	got := strings.Join(paths, "\n")
	mu.Unlock()
	for _, want := range []string{
		"POST /v1/tenants/TEN-X/slack/todos/TODO-1/dismiss",
		"POST /v1/tenants/TEN-X/slack/todos/TODO-1/complete",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("API not called %q: %s", want, got)
		}
	}
}
