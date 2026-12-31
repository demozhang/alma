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

func cosUsageRender(t *testing.T, usage map[string]any) string {
	t.Helper()
	old := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	st := &cosOpsIntelState{tab: "health", hLoaded: true, usage: usage}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(920).Height(1800).Children(func() {
			(&App{}).cosOpsIntelHealthTab(c, panel, themeLightForTest(), st)
		})
	}, 940, 1820)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func cosUsageWant(t *testing.T, label, texts string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(texts, want) {
			t.Errorf("%s 缺 %q\n--- texts ---\n%s", label, want, texts)
		}
	}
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
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "全字段", texts, []string{
		"模型用量（近 7 天）：",
		"共调用 6 次 · 输入 40 Token / 输出 20 Token / 合计 60 Token",
		"估算调用 4 次 · 未知（历史）调用 1 次",
		"延迟调用 4 次 · 平均延迟 250.0 毫秒",
		"口径：估算=上游未给用量、按字符估算；未知=历史行（未记录是否估算）。",
		"今日（2026-12-31）已用 45 Token · 日预算 10000 Token",
		"当前路由：",
		"· 对话 → DeepSeek Chat（最大输出 1024 Token）",
		"· 深度分析 → Qwen Max（最大输出 2048 Token）",
		"按天：",
		"· 2026-12-30：调用 2 次 · 估算 1 次 · 未知 1 次 · 输入 10 Token / 输出 5 Token / 合计 15 Token · 延迟调用 2 次 · 平均延迟 150.0 毫秒",
		"· 2026-12-31：调用 4 次 · 估算 3 次 · 未知 0 次 · 输入 30 Token / 输出 15 Token / 合计 45 Token · 延迟调用 2 次 · 平均延迟 350.0 毫秒",
		"按用途 × 模型：",
		"· 对话 · DeepSeek Chat：调用 3 次 · 估算 2 次 · 输入 26 Token / 输出 13 Token / 合计 39 Token · 延迟调用 2 次 · 平均延迟 250.0 毫秒",
		"· 深度分析 · Qwen Max：调用 1 次 · 估算 1 次 · 输入 6 Token / 输出 3 Token / 合计 9 Token · 延迟调用 1 次 · 平均延迟 250.0 毫秒",
		"· 智能体 · Qwen Max：调用 1 次 · 估算 1 次 · 输入 4 Token / 输出 2 Token / 合计 6 Token · 延迟调用 0 次 · 平均延迟 —",
		"· 通用 · DeepSeek Chat：调用 1 次 · 估算 0 次 · 输入 4 Token / 输出 2 Token / 合计 6 Token · 延迟调用 1 次 · 平均延迟 100.0 毫秒",
		"查看技术详情",
	})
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
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "历史未知/无延迟", texts, []string{
		"共调用 3 次 · 输入 12 Token / 输出 6 Token / 合计 18 Token",
		"估算调用 0 次 · 未知（历史）调用 3 次",
		"延迟调用 0 次 · 平均延迟 —",
		"今日（2026-12-31）已用 18 Token · 日预算 不限",
		"· 2026-12-31：调用 3 次 · 估算 0 次 · 未知 3 次 · 输入 12 Token / 输出 6 Token / 合计 18 Token · 延迟调用 0 次 · 平均延迟 —",
		"· 对话 · DeepSeek Chat：调用 3 次 · 估算 0 次 · 输入 12 Token / 输出 6 Token / 合计 18 Token · 延迟调用 0 次 · 平均延迟 —",
	})
	for _, bad := range []string{"0.0 毫秒", "平均延迟 0", "当前服务未提供估算或延迟统计"} {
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
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "旧后端", texts, []string{
		"共调用 5 次 · 输入 30 Token / 输出 15 Token / 合计 45 Token",
		"估算调用 — · 未知（历史）调用 —",
		"延迟调用 — · 平均延迟 —",
		"当前服务未提供估算或延迟统计，缺失项以「—」表示。",
		"今日（2026-12-31）已用 30 Token · 日预算 5000 Token",
		"· 对话 → DeepSeek Chat（最大输出 1024 Token）",
		"· 2026-12-30：调用 2 次 · 输入 10 Token / 输出 5 Token / 合计 15 Token",
		"· 2026-12-31：调用 3 次 · 输入 20 Token / 输出 10 Token / 合计 30 Token",
		"· 对话 · DeepSeek Chat：调用 5 次",
	})
	for _, bad := range []string{
		"估算调用 0", "未知（历史）调用 0", "延迟调用 0", "平均延迟 0", "0.0 毫秒",
		"估算 0 次", "延迟调用 0 次", "合计 0 Token",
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
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "空态", texts, []string{
		"模型用量（近 7 天）：",
		"近 7 天暂无模型调用记录。",
		"今日（2026-12-31）已用 0 Token · 日预算 不限",
		"当前路由：",
		"· 对话 → DeepSeek Chat（最大输出 1024 Token）",
		"查看技术详情",
	})
	for _, bad := range []string{
		"共调用", "估算调用", "延迟调用", "平均延迟", "按天：", "按用途 × 模型：",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("空态不应展示用量统计 %q\n%s", bad, texts)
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
	texts := cosUsageRender(t, usage)
	cosUsageWant(t, "明细限条", texts, []string{
		"按用途 × 模型：",
		"其余 2 项见下方技术详情。",
		"查看技术详情",
	})
	cosUsageNoFieldLeak(t, "明细限条", texts)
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
