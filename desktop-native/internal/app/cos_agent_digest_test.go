package app

// 值班 Agent 长摘要通知的结构化格式守卫（2026-12-31 创始人截图：「好好修改这通知的格式吧」）。
// 同一份后端 text：拆成标题/日期 + KPI chips + 需要你处理/等源端回读/只读分拣行 + 说明/原文折叠；
// 默认不铺长文；「查订单」入口保留（行按钮 → 订单中心）；普通 @ 提及与旧格式不回归。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

const cosAgentDeltaChaseFixture = `🤖 履约值班 Agent · 待办催办 · 2026-12-31
负责人：R1：数据运维，通知账号 @盛包数据运维；R10：运营履约；R11：运营+司机；R2：财务，通知账号 @盛包财务；R5：运营经理
本轮巡检：R4 命中 3 条；新建 0 · 重开 0 · 关单 0 · 已替代 0 · 未变 5439。
当前待办：进行中 5713（R4 待核实物流 2 · R4 等待签收 0 · 其他规则人工待办 5711 · 其他规则等待回读 0） · 已关单 7999 · 已替代 8579。今日已催办 5474 单。
需要你处理（在承诺 OS「我的工作」→「待你处理·拍板」按单号找到并点按钮；按业务日最早优先）：
• 单号 2182661415153026-01（行号 227）· 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对提交」（负责人 运营履约）· 业务日 2026-10-14
  怎么做：核对客户归属并补录/修正客户名；不要在群里公开客户隐私。
• 单号 2183100522051546-02（行号 303）· 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对提交」（负责人 运营履约）· 业务日 2026-10-14
  怎么做：核对客户归属并补录/修正客户名；不要在群里公开客户隐私。
• 单号 2182910271600363-03（行号 304）· 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对提交」（负责人 运营履约）· 业务日 2026-10-14
  怎么做：核对客户归属并补录/修正客户名；不要在群里公开客户隐私。
• 单号 2182990754883015-01（行号 305）· 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对提交」（负责人 运营履约）· 业务日 2026-10-14
  怎么做：核对客户归属并补录/修正客户名；不要在群里公开客户隐私。
…其余 5700 单见承诺 OS「我的工作」/「全部任务」。
等源端回读（无需你操作，满足条件后自动关单）：
• 单号 2191133625737086-01（行号 1713）· 任务：R4 签收催办流程 · 当前：等待签收（回读订单状态）· 下一步：等源端回读，无需你操作 · 业务日 2026-10-23
• 单号 2192109043626625-02（行号 1752）· 任务：R4 签收催办流程 · 当前：等待签收（回读订单状态）· 下一步：等源端回读，无需你操作 · 业务日 2026-10-23
…其余 3 单见承诺 OS「我的工作」/「全部任务」。
回读核验：已重新读取订单与流程实例状态；只发平台提醒，不改订单/金额，不外发。
怎么处理：打开承诺 OS →「我的工作」→「待你处理·拍板」按单号找任务，点卡片上的当前按钮（人工步多为「确认并推进」）；也可在「全部任务」按单号搜索。处理后状态立即回写；等待源端回读的单无需操作；关单只认源数据回读。`

const cosAgentDeltaR4Fixture = `📌 履约值班员 · R4 签收催办日报 · 2026-12-31
R4 命中 42 条；本轮新建 0 · 已关单 0 · 已替代 0 · 未变 42。负责人：运营+司机 · 通知账号 @盛包运营履约
流程进度：进行中 42（待核实物流 42 · 等待签收 0） · 已关单 0 · 已替代 0。
R4 分拣（只读，按业务日年龄）：可救 3 · 超窗待核实 4 → 先办可救桶；回读只认 SIGNED。
最久未签收 Top5（业务日越早越靠前）：
• 单号 2182661415153026-01 · 客户 客户A · 业务日 2026-10-01 · PICKED
📦 R10 部分发货未发齐 · 分拣（只读）
R10 命中 5 条（负责人 运营履约）；按当前同步字段分拣：等仓发货 2 · 需确认拆批 3。
R10 优先核对 Top5（业务日越早越靠前）：
• 单号 2183100522051546-02（行号 303）· 需确认拆批/补发（已发一部分）· SHIPPED · 计划 10 / 已拣 10 / 已发 5 · 发货批次 2
R10 分拣只读：按 status/仓库模式/计划/已拣/已发/发货批次分组，供运营确认拆批或补发计划；不自动发起审批、不写源端。
运营核实物流后请到承诺 OS「我的工作」→「待你处理·拍板」点「已核实物流」推进到等待签收；只认订单 SIGNED 回读关单。本摘要只读，不自动外发催办；完整处置单见「我的工作」/「全部任务」。`

func cosAgentDigestTestChips(d *cosAgentDigest) map[string]string {
	out := map[string]string{}
	for _, c := range d.Chips {
		out[c.Label] = c.Value
	}
	return out
}

func TestCosParseAgentDigestChase(t *testing.T) {
	d := cosParseAgentDigest(cosAgentDeltaChaseFixture)
	if d == nil {
		t.Fatal("值班催办摘要应能解析为结构化卡片")
	}
	if d.Title != "履约值班 Agent · 待办催办" || d.Date != "2026-12-31" {
		t.Errorf("标题/日期 = %q / %q", d.Title, d.Date)
	}
	chips := cosAgentDigestTestChips(d)
	for label, want := range map[string]string{
		"R4 命中": "3 条", "进行中": "5713", "已关单": "7999", "已替代": "8579", "今日已催办": "5474 单",
	} {
		if chips[label] != want {
			t.Errorf("KPI chip %q = %q，希望 %q（实际 %+v）", label, chips[label], want, d.Chips)
		}
	}
	if len(d.Need) != 4 || len(d.Wait) != 2 {
		t.Fatalf("需要你处理/等回读条数 = %d / %d，希望 4 / 2", len(d.Need), len(d.Wait))
	}
	first := d.Need[0]
	if first.OrderNo != "2182661415153026-01" || first.RowID != "227" ||
		first.Task != "R5 缺客户名补录流程" || first.Current != "运营核对并补客户名" ||
		first.Next != "点「已核对提交」" || first.Owner != "运营履约" || first.BusinessDate != "2026-10-14" {
		t.Errorf("第一条待处理的字段解析不对: %+v", first)
	}
	if !strings.Contains(first.Hint, "核对客户归属") {
		t.Errorf("怎么做 hint 应挂在第一条待处理上: %+v", first)
	}
	if !strings.Contains(d.NeedOverflow, "5700") || !strings.Contains(d.WaitOverflow, "3 单") {
		t.Errorf("其余行解析失败: need=%q wait=%q", d.NeedOverflow, d.WaitOverflow)
	}
	w := d.Wait[0]
	if w.OrderNo != "2191133625737086-01" || w.Task != "R4 签收催办流程" ||
		w.Next != "等源端回读，无需你操作" || w.BusinessDate != "2026-10-23" {
		t.Errorf("等源端回读第一条解析不对: %+v", w)
	}
	if len(d.Notes) != 2 || !strings.Contains(d.Notes[0], "回读核验") || !strings.Contains(d.Notes[1], "怎么处理") {
		t.Errorf("说明行解析不对: %+v", d.Notes)
	}
	if strings.Contains(strings.Join(d.Notes, "\n"), "负责人：R1") {
		t.Errorf("路由负责人长行不应混进说明: %+v", d.Notes)
	}
}

func TestCosParseAgentDigestR4Daily(t *testing.T) {
	d := cosParseAgentDigest(cosAgentDeltaR4Fixture)
	if d == nil {
		t.Fatal("R4 签收催办日报也应结构化（不再整段长文）")
	}
	if d.Title != "履约值班员 · R4 签收催办日报" || d.Date != "2026-12-31" {
		t.Errorf("标题/日期 = %q / %q", d.Title, d.Date)
	}
	chips := cosAgentDigestTestChips(d)
	if chips["R4 命中"] != "42 条" || chips["进行中"] != "42" || chips["待核实物流"] != "42" || chips["R10 命中"] != "5 条" {
		t.Errorf("R4/R10 KPI chips 不全: %+v", d.Chips)
	}
	// 只读分拣区：最久未签收 Top5 + R10 优先核对 Top5；空的「R10 部分发货…」标题不应留下。
	if len(d.Extras) != 2 {
		t.Fatalf("只读分拣区 = %d，希望 2：%+v", len(d.Extras), d.Extras)
	}
	if d.Extras[0].Title != "最久未签收 Top5" || len(d.Extras[0].Items) != 1 ||
		d.Extras[0].Items[0].OrderNo != "2182661415153026-01" {
		t.Errorf("最久未签收区解析不对: %+v", d.Extras[0])
	}
	if d.Extras[1].Title != "R10 优先核对 Top5" || len(d.Extras[1].Items) != 1 ||
		!strings.Contains(d.Extras[1].Items[0].Detail, "需确认拆批/补发") {
		t.Errorf("R10 优先核对区解析不对: %+v", d.Extras[1])
	}
	if len(d.Notes) == 0 || !strings.Contains(strings.Join(d.Notes, "\n"), "R10 分拣只读") {
		t.Errorf("R10 分拣只读说明应在 Notes: %+v", d.Notes)
	}
}

func TestCosMentionCardStructuredAgentDigest(t *testing.T) {
	panel := cosRoleHomeTestPanel(cosRoleHomeTestClient("ops", "运营经理", "USR-OPS"))
	a := &App{}
	oldExp := cosapprUI().expanded
	cosapprUI().expanded = map[string]bool{}
	t.Cleanup(func() { cosapprUI().expanded = oldExp })
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(780).Height(1500).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), cosMention{
				ID: "M-CHASE", Sender: "履约值班 Agent", Channel: "orders",
				CreatedAt: "2026-12-31T00:01:00Z", Text: cosAgentDeltaChaseFixture,
				SessionID: "slack:orders:CHM-1",
			})
		})
	}, 800, 1520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	flat := strings.ReplaceAll(texts, "\n", " ")
	for _, want := range []string{
		"履约值班 Agent · 待办催办", "2026-12-31",
		"R4 命中 3 条", "进行中 5713", "已关单 7999", "已替代 8579", "今日已催办 5474 单",
		"需要你处理 · 列前 4 条", "缺客户名补录流程", "2182661415153026-01",
		"下一步：点「已核对提交」", "负责人：运营履约",
		"等源端回读 · 列前 2 条", "等源端回读，无需你操作",
		"展开其余 2 条", "展开其余 1 条", "查看说明（2）", "查看通知原文",
		"去全部任务看单", "处理", "对话",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("结构化值班通知缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 默认不铺原文/长说明；需要你处理只展示前 2 条（第 3/4 条需展开）。
	for _, gone := range []string{
		"负责人：R1：数据运维", "R4 命中 3 条；新建 0", "回读核验：已重新读取",
		"怎么处理：打开承诺 OS", "2182910271600363-03", "2182990754883015-01",
	} {
		if strings.Contains(texts, gone) {
			t.Errorf("默认结构化视图不应出现 %q\n--- texts ---\n%s", gone, texts)
		}
	}
	// 展开需要你处理其余 2 条 → 第 3/4 条出现。
	if err := tt.Click("展开其余 2 条"); err != nil {
		t.Fatalf("展开需要你处理失败: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "2182910271600363-03") || !strings.Contains(got, "2182990754883015-01") {
		t.Errorf("展开其余 2 条后应出现第 3/4 条\n%s", got)
	}
	// 查看说明 → 回读核验/怎么处理出现。
	if err := tt.Click("查看说明（2）"); err != nil {
		t.Fatalf("查看说明失败: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "回读核验：已重新读取") || !strings.Contains(got, "怎么处理：打开承诺 OS") {
		t.Errorf("查看说明后应出现两条说明\n%s", got)
	}
	// 查看通知原文 → 原文里的路由负责人长行出现（原文完整保留）。
	if err := tt.Click("查看通知原文"); err != nil {
		t.Fatalf("查看通知原文失败: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "负责人：R1：数据运维") {
		t.Errorf("查看通知原文后应出现原文\n%s", got)
	}
}
