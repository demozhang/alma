package app

// 2026-12-31 盛包「全部任务 › 跟单」本地搜索：
//   - 后端 orders/followups 无 q 参数，每视图最多 200 条；
//   - 只过滤当前视图已加载的跟单，明确标注聚合/摘要计数仍为全量口径；
//   - 切视图/切租户/切账号清空搜索；0 命中与本来没有跟单区分。

import (
	"strings"
	"testing"
)

func TestCosFollowSearchItemsMatchesLoadedFields(t *testing.T) {
	a, b := cosFollowTestItemA(), cosFollowTestItemB()
	items := []cosFollowupItem{a, b}
	if got := cosFollowSearchItems(items, "   "); len(got) != 2 {
		t.Fatalf("空查询应原样返回全部 %d 条", len(got))
	}
	for _, q := range []string{"10730", "石器时代", "热敏打印纸", "王运营", "电话催签收", "回单号", "今日跟进"} {
		got := cosFollowSearchItems(items, q)
		if len(got) != 1 || got[0].ExternalID != "10730" {
			t.Errorf("查询 %q 应只命中 10730，got %+v", q, got)
		}
	}
	for _, q := range []string{"小焦烧烤", "李运营", "核对少拣", "逾期", "10731"} {
		got := cosFollowSearchItems(items, q)
		if len(got) != 1 || got[0].ExternalID != "10731" {
			t.Errorf("查询 %q 应只命中 10731，got %+v", q, got)
		}
	}
	// 多词 AND（可跨不同字段/消息）。
	if got := cosFollowSearchItems(items, "石器时代 回单"); len(got) != 1 || got[0].ExternalID != "10730" {
		t.Errorf("多词跨字段应命中 10730，got %+v", got)
	}
	if got := cosFollowSearchItems(items, "小焦 逾期"); len(got) != 1 || got[0].ExternalID != "10731" {
		t.Errorf("多词跨字段应命中 10731，got %+v", got)
	}
	if got := cosFollowSearchItems(items, "石器时代 小焦"); len(got) != 0 {
		t.Errorf("两个词分属不同跟单不应命中，got %+v", got)
	}
	if got := cosFollowSearchItems(items, "不存在的词"); len(got) != 0 {
		t.Errorf("不存在的词应 0 命中，got %d", len(got))
	}
	if got := cosFollowSearchItems(items, "未设下次跟进"); len(got) != 0 {
		t.Errorf("两条都有紧急度，不应命中「未设下次跟进」，got %d", len(got))
	}
}

func TestCosFollowContentSearchFiltersLoadedView(t *testing.T) {
	env := cosFollowTestSetup(t)
	cosListTextPrev = map[*string]string{}
	cosFollowSt.q = "小焦"
	tt := cosFollowTestRender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"小焦烧烤", "SO-10731",
		"仅搜当前视图已加载的跟单（最多 200 条）；客户/父单聚合与摘要计数仍为全量口径，不随搜索变化。匹配 1 / 已加载 2 条。",
		"清空搜索", "聚合提示：按客户 Top 5",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("跟单搜索渲染缺少 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "SO-10730") {
		t.Errorf("搜索后不应显示未命中的 SO-10730\n%s", texts)
	}
	// 清空恢复全部。
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatalf("click 清空搜索: %v", err)
	}
	tt.Frame()
	if cosFollowSt.q != "" {
		t.Fatalf("清空后 q = %q，want 空", cosFollowSt.q)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"SO-10730", "SO-10731"} {
		if !strings.Contains(texts, want) {
			t.Errorf("清空搜索后应恢复 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "仅搜当前视图已加载的跟单") {
		t.Errorf("清空后不应保留搜索范围说明\n%s", texts)
	}
	// 搜索无匹配：明确空态，且聚合提示仍是全量口径。
	cosFollowSt.q = "不存在的词"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"当前视图已加载的跟单里没有匹配；清空搜索或切换视图看更多。",
		"聚合提示：按客户 Top 5",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("无匹配态缺少 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"SO-10730", "SO-10731"} {
		if strings.Contains(texts, gone) {
			t.Errorf("无匹配态不应显示 %q\n%s", gone, texts)
		}
	}
	// 切视图清空搜索。
	cosFollowSt.q = "小焦"
	env.app.cosFollowSwitchView(env.s, "all")
	if cosFollowSt.q != "" {
		t.Fatalf("切视图后 q 应清空，got %q", cosFollowSt.q)
	}
}

func TestCosFollowEnsureClearsSearchOnTenantChange(t *testing.T) {
	env := cosFollowTestSetup(t)
	cosFollowSt.q = "上一条租户的搜索词"
	cosFollowSt.tenant = "TEN-OLD"
	env.app.cosFollowEnsure(env.s)
	if cosFollowSt.q != "" {
		t.Fatalf("换租户后搜索词应清空，got %q", cosFollowSt.q)
	}
}
