package app

// 工作台「常见咨询」命令守卫（2026-12-31 创始人：「对话框中增加 Excel 表格里面的常见咨询问题的命令」）：
// ① 4 类场景 × 4 条客户典型问法逐字取自运营梳理 Excel「客户咨询场景」表（不编造、不改口径）；
// ② 普通问法点选走既有发送链路；含占位符 XX 的问法只填入并聚焦输入框，不把 XX 当真实产品发出去；
// ③ 对话框底栏有「常见咨询」入口，菜单按场景分组，正在回答时不可重复发送。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func cosWBConsultExcelWant() []struct {
	Scenario  string
	Questions []string
	NeedInput int
} {
	return []struct {
		Scenario  string
		Questions []string
		NeedInput int
	}{
		{"货在哪 / 到货时间", []string{"我的货到哪了？", "这单什么时候能到？", "昨天下的单发出了吗？", "说好今天到的怎么还没来？"}, 0},
		{"开票", []string{"我要开票", "这个月发票什么时候能开？", "上个月的发票还没收到", "发票抬头/税号写错了，要重开"}, 0},
		{"找产品 / 规格是否可做", []string{"你们有没有 XX？", "这个尺寸/克重/材质能做吗？", "上次买的那个还有吗？", "能不能按我们的版面定制？"}, 1},
		{"账单有疑问 / 要凭证", []string{"这笔费用怎么算的？", "这个数量不对，我要看签收单", "上个月退的货扣了没有？", "账单跟我们对不上"}, 0},
	}
}

func TestCosWBConsultQuestionsMatchExcel(t *testing.T) {
	got := cosWBConsultGroups()
	want := cosWBConsultExcelWant()
	if len(got) != len(want) {
		t.Fatalf("场景数 = %d，Excel 为 %d", len(got), len(want))
	}
	total, needInput := 0, 0
	for i, g := range got {
		w := want[i]
		if g.Scenario != w.Scenario {
			t.Errorf("场景[%d] = %q，Excel 为 %q", i, g.Scenario, w.Scenario)
		}
		if len(g.Questions) != len(w.Questions) {
			t.Errorf("场景 %q 问法数 = %d，Excel 为 %d", g.Scenario, len(g.Questions), len(w.Questions))
			continue
		}
		for j, q := range g.Questions {
			total++
			if q.Text != w.Questions[j] {
				t.Errorf("场景 %q 第 %d 条 = %q，Excel 为 %q", g.Scenario, j+1, q.Text, w.Questions[j])
			}
			if q.NeedsInput {
				needInput++
				if !strings.Contains(q.Text, "XX") {
					t.Errorf("只有含占位符的问法才需要先填入，实际 %q", q.Text)
				}
				if !strings.Contains(q.MenuLabel(), "先填入再改") {
					t.Errorf("占位符问法菜单项应提示先填入再改：%q", q.MenuLabel())
				}
			} else if q.MenuLabel() != q.Text {
				t.Errorf("普通问法菜单项不应改写：%q -> %q", q.Text, q.MenuLabel())
			}
		}
	}
	if total != 16 || needInput != 1 {
		t.Errorf("应为 16 条问法、1 条含占位符，实际 total=%d needInput=%d", total, needInput)
	}
}

func TestCosWBConsultPlaceholderFillsComposer(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理"}, prefix: "wbc-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	q := cosWBConsultGroups()[2].Questions[0] // 你们有没有 XX？
	(&App{}).cosWBPickConsult(panel, q)
	if wb.input != q.Text {
		t.Errorf("占位符问法应填入输入框，实际 input=%q", wb.input)
	}
	if !wb.focusComposer {
		t.Error("填入后应把焦点交给输入框，便于直接改 XX")
	}
	if len(wb.chat[wi.role]) != 0 {
		t.Errorf("占位符问法不应直接发送，实际多发 %d 条", len(wb.chat[wi.role]))
	}
	// 正在回答时什么都不动。
	wb.input, wb.focusComposer, wb.busy = "", false, true
	(&App{}).cosWBPickConsult(panel, q)
	if wb.input != "" || wb.focusComposer {
		t.Error("正在回答时不应填入或改焦点")
	}
}

func TestCosWBConsultPickSendsQuestion(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tenants/TEN-WI/chat/stream" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"请提供单号或客户名+下单日期。\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"请提供单号或客户名+下单日期。\",\"model\":\"deepseek-flash\",\"trace_id\":\"TRACE-WBC\"}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbc-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	q := cosWBConsultGroups()[0].Questions[0] // 我的货到哪了？
	(&App{}).cosWBPickConsult(panel, q)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) < 2 || msgs[len(msgs)-2].Role != "user" || msgs[len(msgs)-2].Text != q.Text {
		t.Fatalf("点选常见咨询应发送原问法，messages=%+v", msgs)
	}
	// 请求体里是选中的问法原文（不带菜单提示/前缀）。
	b, _ := json.Marshal(gotBody)
	if !strings.Contains(string(b), q.Text) {
		t.Errorf("chat/stream 请求应带选中问法原文 %q，实际 %s", q.Text, string(b))
	}
	if strings.Contains(string(b), "先填入再改") || strings.Contains(string(b), "常见咨询") {
		t.Errorf("发送内容不应混入菜单文案：%s", string(b))
	}
}

func TestCosWBConsultMenuInComposer(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbc-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "常见咨询") {
		t.Fatalf("对话框底栏应有「常见咨询」入口\n%s", texts)
	}
	if err := tt.Click("常见咨询"); err != nil {
		t.Fatalf("点开常见咨询失败: %v", err)
	}
	tt.Frame()
	open := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"货在哪 / 到货时间", "开票", "找产品 / 规格是否可做", "账单有疑问 / 要凭证"} {
		if !strings.Contains(open, want) {
			t.Errorf("常见咨询菜单缺场景 %q\n%s", want, open)
		}
	}
	if strings.Contains(open, "我的货到哪了？") {
		t.Errorf("未进子菜单前不应直接铺全部问法\n%s", open)
	}
	if err := tt.Click("找产品 / 规格是否可做"); err != nil {
		t.Fatalf("点开场景失败: %v", err)
	}
	tt.Frame()
	sub := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"你们有没有 XX？（先填入再改）", "这个尺寸/克重/材质能做吗？",
		"上次买的那个还有吗？", "能不能按我们的版面定制？",
	} {
		if !strings.Contains(sub, want) {
			t.Errorf("找产品子菜单缺问法 %q\n%s", want, sub)
		}
	}
	if err := tt.Click("你们有没有 XX？（先填入再改）"); err != nil {
		t.Fatalf("点选占位符问法失败: %v", err)
	}
	tt.Frame()
	if wb.input != "你们有没有 XX？" {
		t.Errorf("占位符问法应填入输入框，实际 %q", wb.input)
	}
	if len(wb.chat[wi.role]) != 0 {
		t.Errorf("占位符问法不应直接发送，chat=%d 条", len(wb.chat[wi.role]))
	}
}
