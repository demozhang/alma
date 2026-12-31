package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosWBChatModelSelectorRealAllowlist(t *testing.T) {
	bodies := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/model") && r.Method == http.MethodGet {
			fmt.Fprint(w, `{"configured":true,"model":"default-m","available_models":["default-m","deepseek-reasoner"],"scope":"tenant"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/chat/stream") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			select {
			case bodies <- body:
			default:
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"好的\",\"model\":\"deepseek-reasoner\"}}\n\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbm2-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	a.cosWBEnsureModels(panel, wb)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (wb.modelLoading || len(wb.modelOptions) == 0) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(wb.modelOptions) != 2 || wb.modelOptions[0] != "default-m" || wb.modelOptions[1] != "deepseek-reasoner" {
		t.Fatalf("可用模型 = %v，want default-m + deepseek-reasoner（不拿假列表）", wb.modelOptions)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "运营经理 Agent") {
		t.Fatalf("模型按钮应显示当前真实入口文案：\n%s", texts)
	}
	// 页面上摘要头也有「运营经理 Agent」；模型按钮在输入区底部，取最靠下那一个。
	rects := tt.FindAll("运营经理 Agent")
	if len(rects) == 0 {
		t.Fatal("找不到模型按钮")
	}
	last := rects[len(rects)-1]
	for _, r := range rects {
		if r.Y > last.Y {
			last = r
		}
	}
	tt.ClickAt(last.X+last.W/2, last.Y+last.H/2)
	tt.Frame()
	menu := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"default-m（默认）", "deepseek-reasoner", "本轮实际模型：运营经理 Agent"} {
		if !strings.Contains(menu, want) {
			t.Errorf("模型菜单缺 %q\n%s", want, menu)
		}
	}
	if err := tt.Click("deepseek-reasoner"); err != nil {
		t.Fatalf("选模型失败：%v", err)
	}
	tt.Frame()
	if wb.modelChoice != "deepseek-reasoner" {
		t.Fatalf("modelChoice = %q，want deepseek-reasoner", wb.modelChoice)
	}
	wb.input = "用选中的模型回答"
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("click send: %v", err)
	}
	cosWBChatWait(t, "带模型 SSE 完成", func() bool {
		return !wb.busy && len(wb.chat[roleKeyForChat(wi.role)]) >= 2
	})
	var body map[string]any
	select {
	case body = <-bodies:
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 /chat/stream 请求")
	}
	if body["model"] != "deepseek-reasoner" {
		t.Fatalf("ChatIn.model = %v，want deepseek-reasoner", body["model"])
	}
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "deepseek-reasoner") {
		t.Fatalf("发送后应展示响应真实模型：\n%s", got)
	}
}
