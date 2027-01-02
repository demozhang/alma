package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

const lifecycleR10JSON = `{
  "external_id": "10720",
  "parent_order_no": "2627401976961283",
  "customer": "石器时代",
  "goods": "【石器时代】餐盒专属链接2【WLZT】",
  "path": "自仓 / 组货到自仓",
  "current_node": "已拣货",
  "current_status": "PICKED",
  "recommended_action": "运营履约：核对已发/剩余数量与拆批计划；跟仓管或供应确认剩余货何时发出；全部发齐回读关单",
  "business_date": "2026-12-29",
  "age_days": 1,
  "breakpoint": {
    "rule": "R10",
    "node_label": "已拣货",
    "severity": "warn",
    "reason": "部分发货未发齐：计划 1 件，已拣 1 件，已发 0 件（1 个发货批次），尚差 1 件；需运营履约确认拆批/剩余发货",
    "owner": "运营履约",
    "next_action": "核对已发/剩余数量与拆批计划；跟仓管或供应确认剩余货何时发出；全部发齐回读关单",
    "current_step": "ops_confirm_remaining",
    "current_step_name": "运营确认剩余发货/拆批计划",
    "workflow_status": "in_progress"
  },
  "alerts": [{
    "rule": "R10",
    "verdict": "warn",
    "owner": "运营履约",
    "note": "部分发货未发齐：计划 1 件，已拣 1 件，已发 0 件（1 个发货批次），尚差 1 件；需运营履约确认拆批/剩余发货"
  }],
  "nodes": [
    {"node": "place", "label": "下单", "state": "done", "entered_at": "2026-12-28 17:14:07"},
    {"node": "pick", "label": "拣配", "state": "done", "entered_at": "2026-12-29"},
    {"node": "picked", "label": "已拣货", "state": "current", "rule": "R10", "entered_at": "2026-12-29"},
    {"node": "ship", "label": "已发货", "state": "pending"},
    {"node": "accept", "label": "签收完结", "state": "pending"}
  ]
}`

func lifecycleR10ForTest(t *testing.T) *cosOrderLifecycle {
	t.Helper()
	var lc cosOrderLifecycle
	if err := json.Unmarshal([]byte(lifecycleR10JSON), &lc); err != nil {
		t.Fatalf("unmarshal lifecycle: %v", err)
	}
	return &lc
}

func lifecycleReorderObjForTest() map[string]any {
	return map[string]any{
		"customer_name":   "石器时代",
		"goods_name":      "【石器时代】餐盒专属链接2【WLZT】",
		"quantity":        float64(1),
		"delivery_date":   "2026-12-29",
		"receiver_name":   "尚瑞华",
		"receiver_phone":  "17778055153",
		"dropoff_address": "北京市北京市大兴区荣华街道上海沙龙商业街石器时代串吧（亦庄店）",
	}
}

func TestCosLifecycleSimplifyHelpers(t *testing.T) {
	next := "核对已发/剩余数量与拆批计划；跟仓管或供应确认剩余货何时发出；全部发齐回读关单"
	if !cosLifecycleActionRedundant("运营履约："+next, next) {
		t.Fatalf("recommended action with owner prefix must be redundant")
	}
	if !cosLifecycleActionRedundant(" "+next+" ", next) {
		t.Fatalf("whitespace-normalized recommended action must be redundant")
	}
	if cosLifecycleActionRedundant("另：先确认拆批计划", next) {
		t.Fatalf("different recommended action must not be redundant")
	}
	if cosLifecycleActionRedundant("", next) || cosLifecycleActionRedundant(next, "") {
		t.Fatalf("empty side must not be redundant")
	}
	if !cosLifecycleSelfOwned("运营履约", "盛包运营履约") {
		t.Fatalf("canonical ops account must own 运营履约")
	}
	if !cosLifecycleSelfOwned("运营履约", "盛包运营履约（测试）") {
		t.Fatalf("test ops account must own 运营履约")
	}
	if cosLifecycleSelfOwned("运营履约", "盛包财务") {
		t.Fatalf("finance must not own 运营履约")
	}
	if cosLifecycleSelfOwned("仓管/运营履约", "盛包运营履约") {
		t.Fatalf("shared owner must not be marked self-owned")
	}
	if cosLifecycleSelfOwned("", "盛包运营履约") || cosLifecycleSelfOwned("运营履约", "") {
		t.Fatalf("unknown owner/self must not be marked self-owned")
	}
	if got := cosLifecycleBreakpointTitle("R10", "运营履约", "盛包运营履约"); got != "归你处理 · R10" {
		t.Fatalf("self title = %q", got)
	}
	if got := cosLifecycleBreakpointTitle("R10", "运营履约", "盛包财务"); got != "卡点 R10 · 责任 运营履约" {
		t.Fatalf("other title = %q", got)
	}
	if got := cosLifecycleBreakpointTitle("R10", "", "盛包财务"); got != "卡点 R10" {
		t.Fatalf("ownerless title = %q", got)
	}
}

type lifecycleRenderResult struct {
	tt      *ui.Tester
	texts   string
	cleanup func()
}

func renderLifecycleForTest(t *testing.T, lc *cosOrderLifecycle, obj map[string]any, userName string) lifecycleRenderResult {
	t.Helper()
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	oldFold := cosOMFoldOpen
	cosOMFoldOpen = map[string]bool{}
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	cleanup := func() {
		cosapprUISt = oldUI
		cosOMFoldOpen = oldFold
		cosTechOpenSt = oldTech
	}
	panel := &cosPanel{
		client: &cosClient{role: "ops", tenant: "TEN-X", userID: "USR-OPS", userName: userName},
		prefix: "cosm-life-",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Padding(12).Children(func() {
			(&App{}).cosOrderLifecycleView(c, panel, themeLightForTest(), lc, obj, "t")
		})
	}, 1040, 940)
	tt.Frame()
	return lifecycleRenderResult{tt: tt, texts: strings.Join(tt.Texts(), "\n"), cleanup: cleanup}
}

func TestCosOrderLifecycleViewSimplified(t *testing.T) {
	lc := lifecycleR10ForTest(t)
	res := renderLifecycleForTest(t, lc, lifecycleReorderObjForTest(), "盛包运营履约")
	defer res.cleanup()
	texts := res.texts
	want := []string{
		"单号 10720", "父单号 2627401976961283", "当前：已拣货", "自仓 / 组货到自仓",
		"警告", "归你处理 · R10 · 部分发货未发齐",
		"计划 1 件", "已拣 1 件", "已发 0 件", "尚差 1 件", "发货批次 1 个",
		"业务日 2026-12-29", "账龄 1 天",
		"下一步：运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"当前步骤：运营确认剩余发货/拆批计划", "去流程看板处理 ›",
		"查看过程与规则明细（节点 5 个 · 规则命中 1 条）",
		"照这单再下一单 ›",
	}
	for _, w := range want {
		if !strings.Contains(texts, w) {
			t.Fatalf("lifecycle view missing %q\n%s", w, texts)
		}
	}
	// 首屏只留问题短名 + 关键参数 + 下一步短动作；完整原因/处理步骤/命中/节点默认收起。
	for _, bad := range []string{
		"断点 R10 · 责任", "怎么处理：", "建议动作：", "补充建议：", "命中 R10", "节点：",
		"部分发货未发齐：计划 1 件", "完整处理步骤：",
		"核对已发/剩余数量与拆批计划；跟仓管或供应确认剩余货何时发出；全部发齐回读关单",
		"照这单再下一单（发到 #上线·下单）", "确认发送", "下单：客户「石器时代」",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("default view should not show %q\n%s", bad, texts)
		}
	}

	// 展开过程与规则明细：节点时间线、命中规则作为次要证据出现。
	if err := res.tt.Click("查看过程与规则明细（节点 5 个 · 规则命中 1 条）"); err != nil {
		t.Fatalf("open details fold: %v", err)
	}
	res.tt.Frame()
	opened := strings.Join(res.tt.Texts(), "\n")
	for _, w := range []string{
		"收起过程与规则明细",
		"原因：部分发货未发齐：计划 1 件，已拣 1 件，已发 0 件（1 个发货批次），尚差 1 件；需运营履约确认拆批/剩余发货",
		"完整处理步骤：核对已发/剩余数量与拆批计划；跟仓管或供应确认剩余货何时发出；全部发齐回读关单",
		"规则命中", "R10 · 警告", "节点", "✓ 下单", "17:14", "已拣货 · 当前 · 规则 R10",
	} {
		if !strings.Contains(opened, w) {
			t.Fatalf("opened details missing %q\n%s", w, opened)
		}
	}

	// 再下一单默认只是一行次要入口；点了才展开下单语句和确认发送。
	if err := res.tt.Click("照这单再下一单 ›"); err != nil {
		t.Fatalf("open reorder: %v", err)
	}
	res.tt.Frame()
	reorder := strings.Join(res.tt.Texts(), "\n")
	for _, w := range []string{"确认发送", "复制", "取消", "发送后仍要人在 waylink 录单", "下单：客户「石器时代」，商品「【石器时代】餐盒专属链接2【WLZT】」，数量 1，交货 2026-12-29"} {
		if !strings.Contains(reorder, w) {
			t.Fatalf("opened reorder missing %q\n%s", w, reorder)
		}
	}
	if err := res.tt.Click("取消"); err != nil {
		t.Fatalf("cancel reorder: %v", err)
	}
	res.tt.Frame()
	closed := strings.Join(res.tt.Texts(), "\n")
	if strings.Contains(closed, "确认发送") || !strings.Contains(closed, "照这单再下一单 ›") {
		t.Fatalf("reorder should collapse after cancel\n%s", closed)
	}
}

func TestCosOrderLifecycleViewNonOwnerAndNoBreakpoint(t *testing.T) {
	lc := lifecycleR10ForTest(t)
	res := renderLifecycleForTest(t, lc, nil, "盛包财务")
	texts := res.texts
	if !strings.Contains(texts, "卡点 R10 · 责任 运营履约") {
		t.Fatalf("non-owner title missing\n%s", texts)
	}
	if strings.Contains(texts, "归你处理") {
		t.Fatalf("non-owner must not be told 归你处理\n%s", texts)
	}
	if strings.Contains(texts, "照这单再下一单") {
		t.Fatalf("no object fields => no reorder entry\n%s", texts)
	}
	res.cleanup()

	// 没有断点：只显示一次建议动作；规则命中/节点仍可折叠查看。
	lc2 := lifecycleR10ForTest(t)
	lc2.Breakpoint = nil
	res2 := renderLifecycleForTest(t, lc2, nil, "盛包财务")
	defer res2.cleanup()
	texts2 := res2.texts
	if !strings.Contains(texts2, "下一步：运营履约：核对已发/剩余数量与拆批计划") {
		t.Fatalf("recommended action missing without breakpoint\n%s", texts2)
	}
	if strings.Contains(texts2, "怎么处理：") || strings.Contains(texts2, "归你处理") || strings.Contains(texts2, "卡点 ") {
		t.Fatalf("no breakpoint must not show breakpoint labels\n%s", texts2)
	}
	if !strings.Contains(texts2, "查看过程与规则明细") {
		t.Fatalf("details fold should still be available\n%s", texts2)
	}
}
