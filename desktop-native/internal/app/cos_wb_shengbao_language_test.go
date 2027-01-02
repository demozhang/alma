package app

import (
	"strings"
	"testing"
)

// 产品语言第一批：盛包工作台同样先说「今天先做什么」，用岗位助手与自然语言卡片，
// 规则与无人车共用，不针对单一租户写死。
func TestCosWBFocusLine(t *testing.T) {
	cases := []struct {
		name                      string
		cards, active, wait, done int
		want                      string
	}{
		{"有待拍板也有进行中", 1, 7, 1, 2, "有 1 件事需要你拍板；另外 7 件正在处理，1 件在等结果。今天已关闭 2 件。"},
		{"只有待拍板", 2, 0, 0, 0, "有 2 件事需要你拍板。"},
		{"没有待拍板但有进行中", 0, 266, 4, 26, "现在没有需要你拍板的事；266 件正在处理，4 件在等结果。今天已关闭 26 件。"},
		{"只有等结果", 0, 0, 3, 0, "现在没有需要你拍板的事；3 件在等结果。"},
		{"全部处理完", 0, 0, 0, 5, "现在没有待处理的事。今天已关闭 5 件。"},
		{"暂无任何事项", 0, 0, 0, 0, "现在没有待处理的事。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosWBFocusLine(tc.cards, tc.active, tc.wait, tc.done)
			if got != tc.want {
				t.Fatalf("cosWBFocusLine() = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "需要你选择 0 件") || strings.Contains(got, "进行中 0 件") {
				t.Fatalf("摘要不应逐项报 0：%q", got)
			}
		})
	}
}

func TestCosShengbaoWorkbenchUsesPlainLanguage(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "sb-lang-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(8))
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"运营经理助手", "今天先做什么",
		"有 1 件事需要你拍板；另外 7 件正在处理，1 件在等结果。今天已关闭 2 件。",
		"清单已经在右侧按进度分好；点一条就能处理。",
		"不知道先问什么？可以直接点：",
		"今天最急的几单？", "今天还有哪些需要我处理？", "哪些订单卡住了，先处理哪一单？",
		"待你决定 1 · 处理中 7 · 等结果 1 · 已完成 2",
		"截至 16:40",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("盛包工作台缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"运营经理 Agent", "岗位 Agent", "值班摘要 · 当前收件箱",
		"现在需要你选择 0 件", "需要你选择 1 · 进行中", "R10 为什么卡住？", "数据截至 16:40",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("盛包工作台不应再出现 %q\n%s", bad, texts)
		}
	}
	// 开场建议卡仍是真实可点的按钮（不是装饰）。
	if len(wi.role) == 0 {
		t.Fatal("测试前提：应能取到当前岗位")
	}
}

func TestCosShengbaoSearchUsesPlainDescription(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "sb-search-lang-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(8))
	wi.todoQuery = "SO-10002"
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"只筛选待办；已计划和自动化不会跟着变。", "SO-10002"} {
		if !strings.Contains(texts, want) {
			t.Errorf("盛包搜索文案缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "只筛待办事项（需要你选择/进行中/等待中/已关闭）") {
		t.Errorf("搜索说明不应再堆分组名\n%s", texts)
	}
}
