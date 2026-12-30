package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosMentionOrderNumbers(t *testing.T) {
	text := strings.Join([]string{
		"🤖 履约值班 Agent · 待办催办 · 2026-12-30",
		"• 单号 2614982635727426-01（行号 227） · 任务：R4 签收催办流程",
		"• 单号 2608056473470387-01_A（行号 228） · 任务：R5 缺客户名补录流程",
		"• 单号 2614982635727426-01（行号 227） 重复引用",
		"• 单号 缺",
		"• 单号 227",
		"已关单 2614982635727426-01A 这类没有「单号」前缀的不算",
	}, "\n")
	got := cosMentionOrderNumbers(text)
	want := []string{"2614982635727426-01", "2608056473470387-01_A"}
	if len(got) != len(want) {
		t.Fatalf("order numbers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order numbers[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if got := cosMentionOrderNumbers("张三：这单我看一下"); len(got) != 0 {
		t.Fatalf("plain mention should have no order numbers: %v", got)
	}
}

func TestCosMentionApplyOrderLink(t *testing.T) {
	st := &cosOrderCenterState{
		tab:        cosOCTabStage,
		selectedID: "OLD",
		list: &cosOrderListState{
			limit: 20, q: "旧客户", status: "SIGNED",
			dateFrom: "2026-12-01", dateTo: "2026-12-31", rule: "R4",
		},
	}
	cosMentionApplyOrderLink(st, " 2614982635727426-01 ")
	if st.tab != cosOCTabCenter {
		t.Fatalf("tab = %q, want center", st.tab)
	}
	if st.list.q != "2614982635727426-01" || st.list.status != "" ||
		st.list.dateFrom != "" || st.list.dateTo != "" || st.list.rule != "" {
		t.Fatalf("filters not reset: %+v", st.list)
	}
	if st.list.limit != 20 {
		t.Fatalf("limit = %d, want kept 20", st.list.limit)
	}
	// 空列表状态：建默认列表实例。
	st2 := &cosOrderCenterState{tab: cosOCTabStage}
	cosMentionApplyOrderLink(st2, "2608056473470387-01_A")
	if st2.list == nil || st2.list.q != "2608056473470387-01_A" || st2.list.limit != 20 {
		t.Fatalf("nil list not initialized: %+v", st2.list)
	}
	// 空单号不改状态。
	st3 := &cosOrderCenterState{tab: cosOCTabStage}
	cosMentionApplyOrderLink(st3, "  ")
	if st3.list != nil || st3.tab != cosOCTabStage {
		t.Fatalf("blank order no should not mutate state: %+v", st3)
	}
}

func TestCosMentionCardOrderDeepLinks(t *testing.T) {
	panel := cosRoleHomeTestPanel(cosRoleHomeTestClient("ops", "运营经理", "USR-OPS"))
	a := &App{}
	digest := "🤖 履约值班 Agent · 待办催办 · 2026-12-30\n" +
		"• 单号 2614982635727426-01（行号 227） · 任务：R4 签收催办流程\n" +
		"• 单号 2608056473470387-01_A（行号 228） · 任务：R5 缺客户名补录流程"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), cosMention{
				ID: "M10", Sender: "履约值班 Agent", Channel: "orders",
				CreatedAt: "2026-12-30T03:40:00Z", Text: digest,
			})
		})
	}, 1220, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"查订单 2614982635727426-01",
		"查订单 2608056473470387-01_A",
		"去全部任务看单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("机器人催办卡缺 %q\n%s", want, texts)
		}
	}
	if _, ok := tt.Find("处理"); !ok {
		t.Errorf("机器人催办卡缺「处理」窗口入口\n%s", texts)
	}
	// 普通提及不出现单号按钮。
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), cosMention{
				ID: "M11", Sender: "张三", Channel: "orders",
				CreatedAt: "2026-12-30T03:40:00Z", Text: "张三：这单我看一下",
			})
		})
	}, 1220, 820)
	tt2.Frame()
	if txt := strings.Join(tt2.Texts(), "\n"); strings.Contains(txt, "查订单") {
		t.Fatalf("普通提及不应出现查订单按钮\n%s", txt)
	}
	// 非机器人摘要但正文含「单号 X」：同样可点查订单（通用深链），但不显示机器人处理按钮。
	tt3 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), cosMention{
				ID: "M12", Sender: "张三", Channel: "orders",
				CreatedAt: "2026-12-30T03:40:00Z", Text: "单号 2614982635727426-01 这单我看一下",
			})
		})
	}, 1220, 820)
	tt3.Frame()
	txt3 := strings.Join(tt3.Texts(), "\n")
	if !strings.Contains(txt3, "查订单 2614982635727426-01") {
		t.Fatalf("普通提及含单号也应可点查订单\n%s", txt3)
	}
	if strings.Contains(txt3, "去我的工作处理") {
		t.Fatalf("普通提及不应出现机器人处理按钮\n%s", txt3)
	}
	if _, ok := tt3.Find("处理"); ok {
		t.Fatalf("普通提及不应出现「处理」按钮（不把聊天消息伪装成可执行待办）\n%s", txt3)
	}
}
