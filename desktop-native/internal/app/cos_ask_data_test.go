package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosAskOpenDataSetsDataMode(t *testing.T) {
	old := cosAskSt
	t.Cleanup(func() { cosAskSt = old })
	cosAskSt = &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}}
	a := &App{}
	a.cosAskOpenData(&cosPanel{}, cosSecWorkbench, "")
	st := cosAskGet()
	if !st.open || st.mode != "data" || st.section != cosSecWorkbench {
		t.Fatalf("open=%v mode=%q section=%q，want data/workbench", st.open, st.mode, st.section)
	}
	if st.busy {
		t.Fatal("空问题打开抽屉不应进入 busy")
	}
}

func TestCosDataAskHistoryKeepsRecentSix(t *testing.T) {
	msgs := []cosDataAskMsg{
		{Role: "user", Text: "q1"}, {Role: "assistant", Text: "a1"},
		{Role: "user", Text: "q2"}, {Role: "assistant", Text: ""},
		{Role: "user", Text: "q3"}, {Role: "assistant", Text: "a3"},
		{Role: "user", Text: "q4"}, {Role: "assistant", Text: "a4"},
	}
	got := cosDataAskHistory(msgs)
	if len(got) != 6 {
		t.Fatalf("history len = %d，want 6：%+v", len(got), got)
	}
	if got[0]["content"] != "a1" || got[len(got)-1]["content"] != "a4" || got[len(got)-1]["role"] != "assistant" {
		t.Fatalf("history 顺序/内容不对：%+v", got)
	}
}

// 数据版底部抽屉：展示 /chat 的真数据回答、模型与溯源；不再显示 Alma 线程专属按钮。
func TestCosAskDataDrawerRender(t *testing.T) {
	old := cosAskSt
	t.Cleanup(func() { cosAskSt = old })
	cosAskSt = &cosAskState{
		open: true, section: cosSecWorkbench, mode: "data",
		dataMsgs: map[string][]cosDataAskMsg{
			cosSecWorkbench: {
				{Role: "user", Text: "查一下订单 2223726526325834-02"},
				{Role: "assistant", Text: "这单在台账里是已发货，客户是盛包。", Model: "deepseek-flash", TraceID: "TRACE-ABC"},
			},
		},
	}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X"}, prefix: "t-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(900).Children(func() {
			a.cosAskDrawerView(c, panel, themeLightForTest())
		})
	}, 1220, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"COS 助手 · 我的工作", "只读查 COS 台账",
		"查一下订单 2223726526325834-02", "这单在台账里是已发货，客户是盛包。",
		"只读查询", "deepseek-flash", "TRACE-ABC",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("数据抽屉缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"在小诺打开", "默认模型", "教练模式"} {
		if strings.Contains(texts, bad) {
			t.Errorf("数据抽屉不应显示 Alma 线程专属控件 %q：\n%s", bad, texts)
		}
	}
}

// 完整链路（前端 → /v1/tenants/{tid}/chat → 抽屉追加助手正文）：
// 用 httptest 模拟 COS 数据助手，验证请求体、上下文、答案落 state（不依赖真模型速度）。
func TestCosDataAskSendReceivesAnswer(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tenants/TEN-X/chat" {
			t.Errorf("请求路径 = %q，want /v1/tenants/TEN-X/chat", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"answer":"这单在台账里状态是已发货，客户是测试客户。","model":"deepseek-flash","trace_id":"TRACE-1","tool_trace":[]}`)
	}))
	defer srv.Close()
	old := cosAskSt
	t.Cleanup(func() { cosAskSt = old })
	cosAskSt = &cosAskState{open: true, section: cosSecWorkbench, mode: "data", dataMsgs: map[string][]cosDataAskMsg{}}
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}}
	a := &App{}
	a.cosDataAskSend(panel, cosSecWorkbench, "查一下订单 2223726526325834-02", 0)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !cosAskGet().busy && len(cosAskGet().dataMsgs[cosSecWorkbench]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := cosAskGet().dataMsgs[cosSecWorkbench]
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Role != "assistant" {
		t.Fatalf("messages = %+v，want user + assistant", msgs)
	}
	if msgs[1].Text != "这单在台账里状态是已发货，客户是测试客户。" || msgs[1].Model != "deepseek-flash" || msgs[1].TraceID != "TRACE-1" {
		t.Fatalf("assistant msg = %+v", msgs[1])
	}
	if cosAskGet().busy || cosAskGet().err != "" {
		t.Fatalf("busy=%v err=%q，答案落库后应回到空闲无错", cosAskGet().busy, cosAskGet().err)
	}
	if gotBody["question"] != "查一下订单 2223726526325834-02" {
		t.Errorf("question = %v", gotBody["question"])
	}
	if gotBody["mode"] != "ledger" {
		t.Errorf("mode = %v，want ledger（只读台账）", gotBody["mode"])
	}
	ctx, _ := gotBody["context"].(map[string]any)
	if ctx["screen"] != cosSecWorkbench || ctx["screen_name"] != "我的工作" {
		t.Errorf("context = %+v，want screen=workbench/我的工作", ctx)
	}
}
