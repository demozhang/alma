package app

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosUsageTestMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("usage fixture JSON 不合法: %v", err)
	}
	return m
}

func cosUsageTester(t *testing.T, usage map[string]any, width, height int) (*ui.Tester, string) {
	t.Helper()
	old := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	st := &cosOpsIntelState{tab: "health", hLoaded: true, usage: usage}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(width - 20)).Height(float32(height)).Children(func() {
			(&App{}).cosOpsIntelHealthTab(c, panel, themeLightForTest(), st)
		})
	}, width, height)
	tt.Frame()
	return tt, strings.Join(tt.Texts(), "\n")
}

func cosUsageRender(t *testing.T, usage map[string]any) string {
	t.Helper()
	_, texts := cosUsageTester(t, usage, 1060, 1600)
	return texts
}

func cosUsageWant(t *testing.T, label, texts string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(texts, want) {
			t.Errorf("%s 缺 %q\n--- texts ---\n%s", label, want, texts)
		}
	}
}

// cosUsageHasSeq 按渲染顺序断言相邻文本（卡片标签→数值→单位→副注；表格行各列）。
func cosUsageHasSeq(t *testing.T, label string, texts []string, seq ...string) {
	t.Helper()
	if len(seq) == 0 {
		return
	}
	for i := 0; i+len(seq) <= len(texts); i++ {
		ok := true
		for j, s := range seq {
			if texts[i+j] != s {
				ok = false
				break
			}
		}
		if ok {
			return
		}
	}
	t.Errorf("%s 未按顺序渲染 %q\n--- texts ---\n%s", label, strings.Join(seq, " | "), strings.Join(texts, "\n"))
}

var cosUsageSnakeRe = regexp.MustCompile(`[a-z]+_[a-z]+`)

// cosUsageNoFieldLeak 证明主文案不露任何英文字段名 / raw JSON / snake_case 键。
func cosUsageNoFieldLeak(t *testing.T, label, texts string) {
	t.Helper()
	for _, bad := range []string{
		"days", "calls", "prompt", "completion", "total", "estimated", "unknown",
		"latency", "purpose", "model", "routing", "used_today", "daily_token_budget",
		"max_output_tokens", "today", "by", "estimated_calls", "unknown_estimated_calls",
		"latency_calls", "latency_ms_sum", "latency_ms_avg", "chat_deep", "general", "agent",
		"{", "}",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("%s 主文案泄露字段名 %q\n--- texts ---\n%s", label, bad, texts)
		}
	}
	if cosUsageSnakeRe.MatchString(texts) {
		t.Errorf("%s 主文案出现 snake_case 键\n--- texts ---\n%s", label, texts)
	}
}

func TestCosModelUsagePanelFullFieldsRender(t *testing.T) {
	usage := cosUsageTestMap(t, `{
		"days": [
			{
				"day": "2026-12-30",
				"calls": 2, "prompt": 10, "completion": 5, "total": 15,
				"estimated_calls": 1, "unknown_estimated_calls": 1,
				"latency_calls": 2, "latency_ms_sum": 300, "latency_ms_avg": 150.0,
				"by": [
					{"purpose": "general", "model": "deepseek-chat", "calls": 1, "prompt": 4, "completion": 2, "total": 6, "estimated_calls": 0, "latency_calls": 1, "latency_ms_sum": 100, "latency_ms_avg": 100.0},
					{"purpose": "chat", "model": "deepseek-chat", "calls": 1, "prompt": 6, "completion": 3, "total": 9, "estimated_calls": 1, "latency_calls": 1, "latency_ms_sum": 200, "latency_ms_avg": 200.0}
				]
			},
			{
				"day": "2026-12-31",
				"calls": 4, "prompt": 30, "completion": 15, "total": 45,
				"estimated_calls": 3, "unknown_estimated_calls": 0,
				"latency_calls": 2, "latency_ms_sum": 700, "latency_ms_avg": 350.0,
				"by": [
					{"purpose": "chat", "model": "deepseek-chat", "calls": 2, "prompt": 20, "completion": 10, "total": 30, "estimated_calls": 1, "latency_calls": 1, "latency_ms_sum": 300, "latency_ms_avg": 300.0},
					{"purpose": "chat_deep", "model": "qwen-max", "calls": 1, "prompt": 6, "completion": 3, "total": 9, "estimated_calls": 1, "latency_calls": 1, "latency_ms_sum": 250, "latency_ms_avg": 250.0},
					{"purpose": "agent", "model": "qwen-max", "calls": 1, "prompt": 4, "completion": 2, "total": 6, "estimated_calls": 1, "latency_calls": 0, "latency_ms_sum": 0, "latency_ms_avg": null}
				]
			}
		],
		"used_today": 45,
		"daily_token_budget": 10000,
		"today": "2026-12-31",
		"routing": {
			"chat": {"model": "deepseek-chat", "max_output_tokens": 1024},
			"chat_deep": {"model": "qwen-max", "max_output_tokens": 2048},
			"general": {"model": "deepseek-chat", "max_output_tokens": 512},
			"agent": {"model": "qwen-max", "max_output_tokens": 1024}
		}
	}`)
	tt, texts := cosUsageTester(t, usage, 1060, 1600)
	all := tt.Texts()
	cosUsageWant(t, "全字段", texts, []string{
		"模型用量（近 7 天）",
		// 口径说明
		"口径：估算=上游没给用量按字符估算；未知=历史行（未记录是否估算）；平均延迟仅统计有效调用。",
		// 路由
		"当前路由",
		"对话 → DeepSeek Chat（最大输出 1024 Token）",
		"深度分析 → Qwen Max（最大输出 2048 Token）",
		// 两张表头
		"按天", "2 天",
		"日期", "调用", "估算", "未知（历史）", "Token 用量", "延迟（调用 / 平均）",
		"按用途 × 模型", "4 项", "用途", "模型",
	})
	// 5 张指标卡：标签 → 加粗数值 → 小单位 → 副注。
	cosUsageHasSeq(t, "全字段-总调用", all, "总调用次数", "6", "次", "近 7 天合计")
	cosUsageHasSeq(t, "全字段-估算未知", all, "估算 / 未知（历史）调用", "4 / 1", "次", "估算 4 次 · 未知 1 次")
	cosUsageHasSeq(t, "全字段-延迟", all, "平均延迟", "250.0", "毫秒", "延迟调用 4 次")
	cosUsageHasSeq(t, "全字段-Token", all, "Token 用量", "60", "Token", "输入 40 · 输出 20")
	cosUsageHasSeq(t, "全字段-今日", all, "今日已用", "45", "Token", "2026-12-31 · 日预算 10000 Token")
	// 按天表两行。
	cosUsageHasSeq(t, "全字段-按天-30", all,
		"2026-12-30", "2", "1", "1", "合计 15", "输入 10 · 输出 5", "150.0 毫秒", "调用 2 次")
	cosUsageHasSeq(t, "全字段-按天-31", all,
		"2026-12-31", "4", "3", "0", "合计 45", "输入 30 · 输出 15", "350.0 毫秒", "调用 2 次")
	// 按用途×模型表：合并两天、用途胶囊中文、模型友好名。
	cosUsageHasSeq(t, "全字段-明细-对话", all,
		"对话", "DeepSeek Chat", "3", "2", "合计 39", "输入 26 · 输出 13", "250.0 毫秒", "调用 2 次")
	cosUsageHasSeq(t, "全字段-明细-深度", all,
		"深度分析", "Qwen Max", "1", "1", "合计 9", "输入 6 · 输出 3", "250.0 毫秒", "调用 1 次")
	cosUsageHasSeq(t, "全字段-明细-智能体", all,
		"智能体", "Qwen Max", "1", "1", "合计 6", "输入 4 · 输出 2", "—", "调用 0 次")
	cosUsageHasSeq(t, "全字段-明细-通用", all,
		"通用", "DeepSeek Chat", "1", "0", "合计 6", "输入 4 · 输出 2", "100.0 毫秒", "调用 1 次")
	if strings.Contains(texts, "当前服务未提供估算或延迟统计") {
		t.Errorf("全字段响应不应出现旧服务提示\n%s", texts)
	}
	cosUsageNoFieldLeak(t, "全字段", texts)
}

func TestCosModelUsagePanelHistoricalUnknownNoLatency(t *testing.T) {
	usage := cosUsageTestMap(t, `{
		"days": [{
			"day": "2026-12-31",
			"calls": 3, "prompt": 12, "completion": 6, "total": 18,
			"estimated_calls": 0, "unknown_estimated_calls": 3,
			"latency_calls": 0, "latency_ms_sum": 0, "latency_ms_avg": null,
			"by": [
				{"purpose": "chat", "model": "deepseek-chat", "calls": 3, "prompt": 12, "completion": 6, "total": 18, "estimated_calls": 0, "latency_calls": 0, "latency_ms_sum": 0, "latency_ms_avg": null}
			]
		}],
		"used_today": 18,
		"daily_token_budget": 0,
		"today": "2026-12-31",
		"routing": {}
	}`)
	tt, texts := cosUsageTester(t, usage, 1060, 1400)
	all := tt.Texts()
	cosUsageWant(t, "历史未知/无延迟", texts, []string{
		"口径：估算=上游没给用量按字符估算；未知=历史行（未记录是否估算）；平均延迟仅统计有效调用。",
	})
	cosUsageHasSeq(t, "历史未知-估算", all, "估算 / 未知（历史）调用", "0 / 3", "次", "估算 0 次 · 未知 3 次")
	cosUsageHasSeq(t, "历史未知-延迟", all, "平均延迟", "—", "延迟调用 0 次")
	cosUsageHasSeq(t, "历史未知-今日", all, "今日已用", "18", "Token", "2026-12-31 · 日预算 不限")
	cosUsageHasSeq(t, "历史未知-按天", all,
		"2026-12-31", "3", "0", "3", "合计 18", "输入 12 · 输出 6", "—", "调用 0 次")
	cosUsageHasSeq(t, "历史未知-明细", all,
		"对话", "DeepSeek Chat", "3", "0", "合计 18", "输入 12 · 输出 6", "—", "调用 0 次")
	for _, bad := range []string{"0.0 毫秒", "平均延迟 0", "当前服务未提供估算或延迟统计", "毫秒"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无延迟场景不应出现 %q\n%s", bad, texts)
		}
	}
	cosUsageNoFieldLeak(t, "历史未知/无延迟", texts)
}

func TestCosModelUsagePanelOldBackendMissingFields(t *testing.T) {
	// 旧后端：days 有 calls/prompt/completion/total 与 by（by 只有 purpose/model/calls），
	// 没有 estimated_calls / unknown_estimated_calls / latency_* / by 的 token 字段。
	usage := cosUsageTestMap(t, `{
		"days": [
			{
				"day": "2026-12-30",
				"calls": 2, "prompt": 10, "completion": 5, "total": 15,
				"by": [{"purpose": "chat", "model": "deepseek-chat", "calls": 2}]
			},
			{
				"day": "2026-12-31",
				"calls": 3, "prompt": 20, "completion": 10, "total": 30,
				"by": [{"purpose": "chat", "model": "deepseek-chat", "calls": 3}]
			}
		],
		"used_today": 30,
		"daily_token_budget": 5000,
		"today": "2026-12-31",
		"routing": {"chat": {"model": "deepseek-chat", "max_output_tokens": 1024}}
	}`)
	tt, texts := cosUsageTester(t, usage, 1060, 1500)
	all := tt.Texts()
	cosUsageWant(t, "旧后端", texts, []string{
		"当前服务未提供估算或延迟统计，缺失项以「—」表示。",
		"对话 → DeepSeek Chat（最大输出 1024 Token）",
	})
	cosUsageHasSeq(t, "旧后端-总调用", all, "总调用次数", "5", "次", "近 7 天合计")
	cosUsageHasSeq(t, "旧后端-估算", all, "估算 / 未知（历史）调用", "—", "当前服务未提供该项统计")
	cosUsageHasSeq(t, "旧后端-延迟", all, "平均延迟", "—", "延迟调用 —")
	cosUsageHasSeq(t, "旧后端-Token", all, "Token 用量", "45", "Token", "输入 30 · 输出 15")
	cosUsageHasSeq(t, "旧后端-今日", all, "今日已用", "30", "Token", "2026-12-31 · 日预算 5000 Token")
	cosUsageHasSeq(t, "旧后端-按天-30", all,
		"2026-12-30", "2", "—", "—", "合计 15", "输入 10 · 输出 5", "—", "调用 —")
	cosUsageHasSeq(t, "旧后端-按天-31", all,
		"2026-12-31", "3", "—", "—", "合计 30", "输入 20 · 输出 10", "—", "调用 —")
	cosUsageHasSeq(t, "旧后端-明细", all,
		"对话", "DeepSeek Chat", "5", "—", "合计 —", "输入 — · 输出 —", "—", "调用 —")
	for _, bad := range []string{
		"估算调用 0", "未知（历史）调用 0", "延迟调用 0", "平均延迟 0", "0.0 毫秒",
		"估算 0 次", "延迟调用 0 次", "合计 0",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("旧后端缺字段不应编出 %q\n%s", bad, texts)
		}
	}
	cosUsageNoFieldLeak(t, "旧后端", texts)
}

func TestCosModelUsagePanelEmptyState(t *testing.T) {
	usage := cosUsageTestMap(t, `{
		"days": [],
		"used_today": 0,
		"daily_token_budget": 0,
		"today": "2026-12-31",
		"routing": {"chat": {"model": "deepseek-chat", "max_output_tokens": 1024}}
	}`)
	tt, texts := cosUsageTester(t, usage, 1060, 1000)
	all := tt.Texts()
	cosUsageWant(t, "空态", texts, []string{
		"模型用量（近 7 天）",
		"近 7 天暂无模型调用记录。",
		"有调用后这里会显示指标卡、按天和按用途×模型明细。",
		"当前路由",
		"对话 → DeepSeek Chat（最大输出 1024 Token）",
		"查看技术详情",
	})
	cosUsageHasSeq(t, "空态-今日", all, "今日已用", "0", "Token", "2026-12-31 · 日预算 不限")
	for _, bad := range []string{
		"总调用次数", "估算 / 未知（历史）调用", "按用途 × 模型", "合计", "延迟（调用 / 平均）", "日期",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("空态不应展示统计 %q\n%s", bad, texts)
		}
	}
	cosUsageNoFieldLeak(t, "空态", texts)
}

func TestCosModelUsagePanelByRowsCapped(t *testing.T) {
	var rows []string
	for i := 0; i < 14; i++ {
		rows = append(rows, `{"purpose":"chat","model":"m`+string(rune('a'+i))+`","calls":1}`)
	}
	usage := cosUsageTestMap(t, `{
		"days": [{"day": "2026-12-31", "calls": 14, "prompt": 0, "completion": 0, "total": 0,
			"estimated_calls": 0, "unknown_estimated_calls": 0,
			"latency_calls": 0, "latency_ms_sum": 0, "latency_ms_avg": null,
			"by": [`+strings.Join(rows, ",")+`]}],
		"used_today": 0, "daily_token_budget": 0, "today": "2026-12-31", "routing": {}
	}`)
	tt, texts := cosUsageTester(t, usage, 1060, 2200)
	all := tt.Texts()
	cosUsageWant(t, "明细限条", texts, []string{
		"按用途 × 模型", "14 项",
		"其余 2 项见下方技术详情。",
		"查看技术详情",
	})
	if !strings.Contains(strings.Join(all, "\n"), "Ml") {
		t.Errorf("前 12 条明细应包含 Ml\n%s", texts)
	}
	for _, gone := range []string{"Mm", "Mn"} {
		if strings.Contains(texts, gone) {
			t.Errorf("超限明细不应展示 %q\n%s", gone, texts)
		}
	}
	cosUsageNoFieldLeak(t, "明细限条", texts)
}

func TestCosModelUsagePanelNarrowWidthNoOverflow(t *testing.T) {
	usage := cosUsageTestMap(t, `{
		"days": [{
			"day": "2026-12-31",
			"calls": 6, "prompt": 40, "completion": 20, "total": 60,
			"estimated_calls": 4, "unknown_estimated_calls": 1,
			"latency_calls": 4, "latency_ms_sum": 1000, "latency_ms_avg": 250.0,
			"by": [{"purpose": "chat_deep", "model": "deepseek-reasoner", "calls": 6, "prompt": 40, "completion": 20, "total": 60, "estimated_calls": 4, "latency_calls": 4, "latency_ms_sum": 1000, "latency_ms_avg": 250.0}]
		}],
		"used_today": 60,
		"daily_token_budget": 10000,
		"today": "2026-12-31",
		"routing": {"chat_deep": {"model": "deepseek-reasoner", "max_output_tokens": 2048}}
	}`)
	for _, width := range []int{720, 560} {
		tt, texts := cosUsageTester(t, usage, width, 1600)
		cosUsageWant(t, "窄窗", texts, []string{
			"模型用量（近 7 天）",
			"按天", "按用途 × 模型",
			"延迟（调用 / 平均）",
		})
		for _, want := range []string{"250.0 毫秒", "今日已用", "估算 / 未知（历史）调用", "合计 60"} {
			if !strings.Contains(texts, want) {
				t.Errorf("窄窗 %d 缺 %q\n%s", width, want, texts)
			}
		}
		for _, target := range []string{"延迟（调用 / 平均）", "合计 60", "250.0 毫秒", "今日已用"} {
			rects := tt.FindAll(target)
			if len(rects) == 0 {
				t.Errorf("窄窗 %d 找不到 %q", width, target)
				continue
			}
			for _, r := range rects {
				if r.X < -0.5 || r.X+r.W > float32(width)+0.5 {
					t.Errorf("窄窗 %d 文本 %q 越界: x=%.1f w=%.1f right=%.1f", width, target, r.X, r.W, r.X+r.W)
				}
			}
		}
		cosUsageNoFieldLeak(t, "窄窗", texts)
	}
}

func TestCosModelUsagePanelLegacyShapeFallback(t *testing.T) {
	// 更早的旧响应（days 不是数组、today 是对象）：保持原有通用中文摘要，不报错不编数。
	usage := cosUsageTestMap(t, `{"days":7,"today":{"cost_cents":10},"total_tokens":100}`)
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "更早旧响应", texts, []string{
		"模型用量（近 7 天）：",
		"· 统计天数：7",
		"· 今日：费用 ¥0.10",
		"· 总 Token 数：100",
		"查看技术详情",
	})
	cosUsageNoFieldLeak(t, "更早旧响应", texts)
}
