package app

import (
	"strings"
	"testing"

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
