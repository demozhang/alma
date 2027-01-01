package app

// 统一工作台 · 库存新 View 模板（table）测试：
//   - 新骨架：标题带 / 一句话 / 建议≤3 / 工具栏 / 高密度表 / 右侧当前对象详情；
//     不出现旧 cosIAPageHead 与旧工程口吻页头。
//   - 真实 state 种子 + 本地假 Transport（不发真实网络）：risk/movement_type/核账分类
//     筛选与核账搜索走真实 loader 参数；chip 点击帧中途清空 st.data 不崩（快照防护）。
//   - 点行选中详情（余额/流水/核账证据）；空态/错误/缺汇总不造假、不补 0。
//   - 无人车旧内容仍可达，cos_sections.go dispatch 仍走旧分支。

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

const cosWBITestTenant = "TEN-WBI"

type cosWBIFakeTransport struct {
	mu    sync.Mutex
	calls map[string]int
}

func (rt *cosWBIFakeTransport) snapshot() map[string]int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make(map[string]int, len(rt.calls))
	for k, v := range rt.calls {
		out[k] = v
	}
	return out
}

func cosWBIResponse(req *http.Request, code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func cosWBIBalanceSummaryMap() map[string]any {
	return map[string]any{
		"total":                  5477,
		"sku_count":              5477,
		"spec_count":             10,
		"warehouse_count":        1,
		"warehouses":             []string{"平谷-亚冷仓"},
		"unit_count":             11,
		"threshold_set":          302,
		"threshold_coverage":     5.5,
		"threshold_breach":       103,
		"low_nonnegative":        95,
		"negative":               239,
		"negative_rate":          4.4,
		"zero_quantity_rows":     4950,
		"positive_quantity_rows": 508,
		"risk_counts": map[string]int{
			"negative": 239, "low": 95, "zero": 4927, "no_threshold": 17, "normal": 199,
		},
		"snapshot_min": "2026-12-30 10:37:43",
		"snapshot_max": "2026-12-30 10:37:43",
	}
}

func cosWBIMovementSummaryMap() map[string]any {
	return map[string]any{
		"total": 2965,
		"by_type": []map[string]any{
			{"code": "INBOUND", "label": "入库", "count": 64},
			{"code": "OUTBOUND", "label": "其他出库", "count": 17},
			{"code": "PICKING_OUT", "label": "拣货出库", "count": 2493},
			{"code": "ADJUSTMENT", "label": "库存调整", "count": 291},
		},
		"by_reason":         []any{},
		"warehouses":        []string{"平谷-亚冷仓"},
		"date_min":          "2026-12-09",
		"date_max":          "2026-12-30",
		"missing_source_no": 81,
		"missing_remark":    12,
		"missing_operator":  3,
	}
}

func cosWBIBalanceRows() []cosInvRow {
	mk := func(id, goods, sku string, qty, th float64, state, label string) cosInvRow {
		return cosInvRow{
			ExternalID: id, State: state, StateLabel: label,
			Fields: map[string]any{
				"goods_name": goods, "spec_summary": "规格 " + goods, "sku_code": sku,
				"quantity": qty, "inventory_unit": "件", "warning_threshold": th,
				"warehouse_name": "平谷-亚冷仓", "location_name": "默认仓位",
				"update_time": "2026-12-30 10:00:00",
			},
		}
	}
	return []cosInvRow{
		mk("A-1", "货品 A", "SKU-A", -256, 0, "negative", "负库存"),
		mk("B-1", "货品 B", "SKU-B", 4, 10, "low", "达到预警阈值"),
		mk("C-1", "货品 C", "SKU-C", 88, 10, "normal", "正常"),
	}
}

func cosWBIBalanceRowsFor(risk string) []cosInvRow {
	all := cosWBIBalanceRows()
	if risk == "" {
		return all
	}
	var out []cosInvRow
	for _, r := range all {
		switch risk {
		case "negative":
			if r.State == "negative" {
				out = append(out, r)
			}
		case "threshold_breach":
			if r.State == "negative" || r.State == "low" {
				out = append(out, r)
			}
		case "low":
			if r.State == "low" {
				out = append(out, r)
			}
		default:
			if r.State == risk {
				out = append(out, r)
			}
		}
	}
	return out
}

func cosWBIMovementRows() []cosInvRow {
	return []cosInvRow{
		{
			ExternalID: "M-IN", MovementTypeLabel: "入库", ReasonLabel: "采购入库",
			Fields: map[string]any{
				"movement_type": "INBOUND", "goods_name": "货品 A", "spec_summary": "规格 A",
				"sku_code": "SKU-A", "quantity_change": float64(64),
				"quantity_before": float64(0), "quantity_after": float64(64),
				"inventory_unit": "件", "source_no": "", "operator_name": "张三",
				"warehouse_name": "平谷-亚冷仓", "create_time": "2026-12-30 09:00:00",
				"remark": "期初导入",
			},
		},
		{
			ExternalID: "M-PICK", MovementTypeLabel: "拣货出库", ReasonLabel: "订单拣货",
			Fields: map[string]any{
				"movement_type": "PICKING_OUT", "goods_name": "货品 B", "spec_summary": "规格 B",
				"sku_code": "SKU-B", "quantity_change": float64(-2),
				"quantity_before": float64(64), "quantity_after": float64(62),
				"inventory_unit": "件", "source_no": "PICK-001", "operator_name": "李四",
				"warehouse_name": "平谷-亚冷仓", "create_time": "2026-12-30 09:30:00",
			},
		},
	}
}

func cosWBIMovementRowsFor(mtype string) []cosInvRow {
	all := cosWBIMovementRows()
	if mtype == "" {
		return all
	}
	var out []cosInvRow
	for _, r := range all {
		if strings.EqualFold(cosStrField(r.Fields, "movement_type"), mtype) {
			out = append(out, r)
		}
	}
	return out
}

func cosWBIRecCategories() []cosInvRecCategory {
	return []cosInvRecCategory{
		{Code: "missing_opening", Label: "缺期初/缺入库", Count: 228, Recommendation: "先查漏导期初或采购入库"},
		{Code: "opening_insufficient", Label: "期初有记录仍为负", Count: 6, Recommendation: "核对期初偏低/漏入库/超卖"},
	}
}

func cosWBIRecRows() []cosInvRecRow {
	return []cosInvRecRow{
		{
			BalanceID: "R-1", ExternalID: "R-1", SkuCode: "SKU-A", GoodsName: "货品 A",
			SpecSummary: "规格 A", InventoryUnit: "件", Quantity: -256,
			WarehouseName: "平谷-亚冷仓", LocationName: "默认仓位",
			UpdateTime: "2026-12-30 10:00:00", Category: "missing_opening",
			CategoryLabel: "缺期初/缺入库", Recommendation: "先查漏导期初或采购入库",
			MovementCount: 0,
		},
		{
			BalanceID: "R-2", ExternalID: "R-2", SkuCode: "SKU-B", GoodsName: "货品 B",
			SpecSummary: "规格 B", InventoryUnit: "件", Quantity: -3,
			WarehouseName: "平谷-亚冷仓", LocationName: "默认仓位",
			UpdateTime: "2026-12-30 10:00:00", Category: "opening_insufficient",
			CategoryLabel: "期初有记录仍为负", Recommendation: "核对期初偏低/漏入库/超卖",
			MovementCount: 2, InboundCount: 1, PickingCount: 1,
			PickingQuantity: -13, MissingSourceCount: 1,
			FirstMovement: &cosInvRecMovementEvidence{
				ExternalID: "M1", MovementType: "INBOUND", MovementLabel: "入库",
				ReasonLabel: "采购入库", CreateTime: "2026-12-09 09:00:00",
				QuantityBefore: 0, QuantityChange: 10, QuantityAfter: 10,
				SourceNoMiss: true, OperatorName: "张三",
			},
			LastMovement: &cosInvRecMovementEvidence{
				ExternalID: "M2", MovementType: "PICKING_OUT", MovementLabel: "拣货出库",
				ReasonLabel: "订单拣货", CreateTime: "2026-12-10 09:00:00",
				QuantityBefore: 10, QuantityChange: -13, QuantityAfter: -3,
				SourceNo: "PICK-002", OperatorName: "李四",
			},
		},
	}
}

func cosWBIFilterRecRows(rows []cosInvRecRow, category, q string) []cosInvRecRow {
	needle := strings.ToLower(strings.TrimSpace(q))
	var out []cosInvRecRow
	for _, r := range rows {
		if category != "" && r.Category != category {
			continue
		}
		if needle != "" {
			hay := strings.ToLower(strings.Join([]string{r.GoodsName, r.SkuCode, r.BalanceID, r.ExternalID}, " "))
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func cosWBIBalanceBody(risk string, rows []cosInvRow) string {
	total := 5477
	if risk != "" {
		total = len(rows)
	}
	b, _ := json.Marshal(map[string]any{
		"view": "balance", "generated_at": "2026-12-30T10:37:43Z",
		"summary": map[string]any{"balance": cosWBIBalanceSummaryMap(), "movement": nil},
		"rows":    rows, "total": total, "limit": 50, "offset": 0,
		"caveats": []string{"只读快照；本页不改库存、不改预警阈值、不自动补货。"},
	})
	return string(b)
}

func cosWBIMovementBody(mtype string, rows []cosInvRow) string {
	total := 2965
	if mtype != "" {
		total = len(rows)
	}
	b, _ := json.Marshal(map[string]any{
		"view": "movement", "generated_at": "2026-12-30T10:37:43Z",
		"summary": map[string]any{
			"balance": cosWBIBalanceSummaryMap(), "movement": cosWBIMovementSummaryMap(),
		},
		"rows": rows, "total": total, "limit": 50, "offset": 0,
		"caveats": []string{"只读快照；流水只认 A 库存流水。"},
	})
	return string(b)
}

func cosWBIRecBody(category, q string, rows []cosInvRecRow) string {
	total := 239
	if category != "" || strings.TrimSpace(q) != "" {
		total = len(rows)
	}
	b, _ := json.Marshal(map[string]any{
		"generated_at": "2026-12-30T10:37:43Z",
		"ledger_scope": "A 库存流水",
		"summary": map[string]any{
			"negative": 239, "threshold_negative": 8,
			"categories":           cosWBIRecCategories(),
			"category_counts":      map[string]int{"missing_opening": 228, "opening_insufficient": 6},
			"negative_qty_by_unit": map[string]float64{"件": -259},
			"snapshot_max":         "2026-12-30 10:37:43",
			"movements": map[string]any{
				"total": 2965, "linked_to_active_balance": 239,
				"by_type": []map[string]any{
					{"code": "INBOUND", "label": "入库", "count": 64},
				},
				"inbound_count": 64, "inbound_missing_source_no": 64,
				"outbound_count": 17, "outbound_missing_source_no": 17,
			},
		},
		"categories": cosWBIRecCategories(),
		"rows":       rows, "total": total, "limit": 50, "offset": 0,
		"caveats": []string{"只读快照；只认 A 库存流水。"},
	})
	return string(b)
}

func (rt *cosWBIFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	q := req.URL.Query()
	switch {
	case strings.HasSuffix(path, "/inventory/reconcile"):
		category, needle := q.Get("category"), q.Get("q")
		rt.mu.Lock()
		rt.calls["reconcile|"+category+"|"+needle]++
		rt.mu.Unlock()
		rows := cosWBIFilterRecRows(cosWBIRecRows(), category, needle)
		return cosWBIResponse(req, http.StatusOK, cosWBIRecBody(category, needle, rows)), nil
	case strings.HasSuffix(path, "/inventory"):
		view, risk, mtype := q.Get("view"), q.Get("risk"), q.Get("movement_type")
		rt.mu.Lock()
		rt.calls[view+"|"+risk+"|"+mtype]++
		rt.mu.Unlock()
		if view == "movement" {
			return cosWBIResponse(req, http.StatusOK,
				cosWBIMovementBody(mtype, cosWBIMovementRowsFor(mtype))), nil
		}
		return cosWBIResponse(req, http.StatusOK,
			cosWBIBalanceBody(risk, cosWBIBalanceRowsFor(risk))), nil
	}
	return cosWBIResponse(req, http.StatusNotFound, `{"code":"NOT_FOUND"}`), nil
}

type cosWBITestEnv struct {
	app *App
	s   *cosPanel
	rt  *cosWBIFakeTransport
}

func cosWBISetup(t *testing.T, role string) *cosWBITestEnv {
	t.Helper()
	oldInv := cosInventorySt
	oldSel := cosWBISel
	cosInventorySt = nil
	cosWBISel = cosWBISelState{}
	t.Cleanup(func() {
		cosInventorySt = oldInv
		cosWBISel = oldSel
	})
	rt := &cosWBIFakeTransport{calls: map[string]int{}}
	cl := &cosClient{
		base: "http://cos-wbi.test", hc: &http.Client{Transport: rt},
		tenant: cosWBITestTenant, tenantName: "盛包测试", role: role,
	}
	panel := &cosPanel{client: cl, prefix: "wbi-test-", section: cosSecInventory}
	return &cosWBITestEnv{app: &App{}, s: panel, rt: rt}
}

func cosWBISeedBalance() {
	rows := cosWBIBalanceRows()
	cosInventorySt = &cosInventoryState{
		tenant: cosWBITestTenant, view: "balance",
		data: &cosInvResp{
			View: "balance", GeneratedAt: "2026-12-30T10:37:43Z",
			Summary: cosInvSummaryWrap{Balance: *cosWBIBalanceSummaryFromMap()},
			Rows:    rows, Total: 5477, Limit: 50, Offset: 0,
			Caveats: []string{"只读快照；本页不改库存、不改预警阈值、不自动补货。"},
		},
		rows: rows,
	}
}

// cosWBIBalanceSummaryFromMap 把假 Transport 的同一份 summary 转成结构体，避免两处口径漂移。
func cosWBIBalanceSummaryFromMap() *cosInvBalanceSummary {
	raw, _ := json.Marshal(cosWBIBalanceSummaryMap())
	var out cosInvBalanceSummary
	_ = json.Unmarshal(raw, &out)
	return &out
}

func cosWBIRender(t *testing.T, env *cosWBITestEnv) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1100).Children(func() {
			env.app.cosWorkbenchInventoryView(c, env.s, themeLightForTest())
		})
	}, 1520, 1120)
	tt.Frame()
	return tt
}

func cosWBICountExact(texts []string, want string) int {
	n := 0
	for _, t := range texts {
		if t == want {
			n++
		}
	}
	return n
}

func TestCosWorkbenchInventoryViewTemplate(t *testing.T) {
	env := cosWBISetup(t, "ops")
	cosWBISeedBalance()
	tt := cosWBIRender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"库存", "库存余额", "库存流水", "负库存核账",
		"数据截至 2026-12-30 10:37:43", "刷新", "已加载 3 / 共 5477 条（快照 2026-12-30 10:37:43）",
		"风险：全部 5477", "筛选",
		"商品 / SKU", "仓库 · 仓位", "现存量", "预警阈值", "水位", "更新时间",
		"货品 A · SKU-A", "货品 B · SKU-B", "货品 C · SKU-C",
		"平谷-亚冷仓 · 默认仓位", "-256 件", "4 件", "88 件",
		"未设阈值", "负库存", "达到预警阈值", "正常",
		"2026-12-30 10:00:00",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("库存列表缺 %q\n%s", want, texts)
		}
	}
	// Orca 式收敛（2027-01-02）：7 个风险视图收进「风险：…」下拉（不再横排被搜索框挤出可视区），
	// 下拉里计数一个不少；仓库/原因/日期收进「筛选」，默认不铺第二行 chip。
	if err := tt.Click("风险：全部 5477"); err != nil {
		t.Fatalf("点风险下拉失败: %v", err)
	}
	tt.Frame()
	menu := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"全部 5477", "负库存 239", "阈值触发 103", "低库存（非负） 95",
		"零库存 4927", "有货未设阈值 17", "正常 199",
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("风险下拉缺 %q\n%s", want, menu)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("平谷-亚冷仓"); ok {
		t.Errorf("库存默认态不应铺开仓库 chip（应收进「筛选」）")
	}
	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("点库存筛选开关失败: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "仓库") || !strings.Contains(opened, "平谷-亚冷仓") {
		t.Errorf("展开库存筛选后应显示仓库 chip\n%s", opened)
	}
	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("关库存筛选失败: %v", err)
	}
	tt.Frame()
	// Orca 对齐：列表页不再有「一句话/建议」横幅、右详情栏、旧页头。
	for _, bad := range []string{"建议先看", "库存详情", "未选", "从左侧选择一行", "平谷-亚冷仓 · 库存余额与流水（只读"} {
		if strings.Contains(texts, bad) {
			t.Errorf("库存列表不应出现 %q\n%s", bad, texts)
		}
	}
	if n := cosWBICountExact(tt.Texts(), "库存"); n != 1 {
		t.Errorf("标题带「库存」应只出现一次，got %d\n%s", n, texts)
	}

	// 点行 A → 详情页（同区域带返回）：真实余额详情，缺字段如实说明，不补 0。
	if err := tt.Click("货品 A"); err != nil {
		t.Fatalf("click row A: %v", err)
	}
	tt.Frame()
	textsA := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 库存", "余额 #A-1", "现存量", "预警阈值", "仓库/仓位",
		"来源与口径", "来源：盛包 waylink 库存余额",
		"已预占 / 可用 / 在途：当前接口未提供（不补 0）。",
	} {
		if !strings.Contains(textsA, want) {
			t.Errorf("余额 A 详情缺 %q\n%s", want, textsA)
		}
	}
	if strings.Contains(textsA, "商品 / SKU") {
		t.Errorf("详情页不应仍显示列表表头\n%s", textsA)
	}
	// 返回列表，再点 B：旧详情不残留。
	if err := tt.Click("← 库存"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if err := tt.Click("货品 B"); err != nil {
		t.Fatalf("click row B: %v", err)
	}
	tt.Frame()
	textsB := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(textsB, "余额 #B-1") || !strings.Contains(textsB, "← 库存") {
		t.Errorf("选择行 B 后应显示其详情\n%s", textsB)
	}
	if strings.Contains(textsB, "余额 #A-1") {
		t.Errorf("选择行 B 后不该残留行 A 详情\n%s", textsB)
	}
}

func TestCosWorkbenchInventoryViewFiltersAndViews(t *testing.T) {
	env := cosWBISetup(t, "ops")
	cosWBISeedBalance()
	tt := cosWBIRender(t, env)

	// 风险视图（「风险：…」下拉）：真实 loader 参数，点击帧中途清空 st.data 不崩（快照防护）。
	if err := tt.Click("风险：全部 5477"); err != nil {
		t.Fatalf("open 风险 dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("负库存 239"); err != nil {
		t.Fatalf("choose 负库存: %v", err)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	cosWaitFor(t, "负库存筛选收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.view == "balance" && st.risk == "negative" &&
			!st.loading && st.data != nil && st.err == ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"货品 A · SKU-A", "负库存", "已加载 1 / 共 1 条"} {
		if !strings.Contains(texts, want) {
			t.Errorf("负库存筛选后缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"货品 B · SKU-B", "货品 C · SKU-C"} {
		if strings.Contains(texts, bad) {
			t.Errorf("负库存筛选后不该出现 %q\n%s", bad, texts)
		}
	}
	if calls := env.rt.snapshot(); calls["balance|negative|"] != 1 {
		t.Errorf("负库存筛选应恰好请求一次 balance/negative：%#v", calls)
	}

	// 阈值触发视图 → 真实 risk=threshold_breach。
	if err := tt.Click("风险：负库存 239"); err != nil {
		t.Fatalf("open 风险 dropdown after negative: %v", err)
	}
	tt.Frame()
	if err := tt.Click("阈值触发 103"); err != nil {
		t.Fatalf("choose 阈值触发: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "阈值触发筛选收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.risk == "threshold_breach" && !st.loading &&
			st.data != nil && len(st.rows) == 2
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"货品 A · SKU-A", "货品 B · SKU-B"} {
		if !strings.Contains(texts, want) {
			t.Errorf("阈值触发筛选后缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "货品 C · SKU-C") {
		t.Errorf("阈值触发筛选后不该出现正常行\n%s", texts)
	}
	if calls := env.rt.snapshot(); calls["balance|threshold_breach|"] != 1 {
		t.Errorf("阈值触发筛选应请求一次：%#v", calls)
	}

	// 切到库存流水 tab：真实 movement loader + 类型视图 + 流水详情。
	if err := tt.Click("库存流水"); err != nil {
		t.Fatalf("click 库存流水 tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "库存流水加载收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.view == "movement" && !st.loading && st.data != nil && st.err == ""
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"时间", "类型", "商品 / SKU", "数量变动", "变动前 → 后", "来源单号", "操作人 / 仓",
		"货品 A · SKU-A", "入库", "+64 件", "0 → 64 件", "缺来源单号",
		"货品 B · SKU-B", "拣货出库", "-2 件", "64 → 62 件", "来源单号 PICK-001",
		"张三 · 平谷-亚冷仓", "李四 · 平谷-亚冷仓",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("库存流水视图缺 %q\n%s", want, texts)
		}
	}
	// 类型视图收进「类型：…」下拉；选项与计数一个不少（展开核对）。
	if err := tt.Click("类型：全部 2965"); err != nil {
		t.Fatalf("open 类型 dropdown: %v", err)
	}
	tt.Frame()
	mvMenu := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"入库 64", "其他出库 17", "拣货出库 2493", "库存调整 291"} {
		if !strings.Contains(mvMenu, want) {
			t.Errorf("类型下拉缺 %q\n%s", want, mvMenu)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// 点流水行看详情：缺来源单号如实标。
	if err := tt.Click("货品 A"); err != nil {
		t.Fatalf("click movement row A: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 库存", "流水 #M-IN", "入库 +64 件", "来源",
		"缺来源单号（不能自动追溯上游单据；备注仅供参考）", "备注", "期初导入",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("流水详情缺 %q\n%s", want, texts)
		}
	}
	// 返回列表，类型视图「入库 64」→ 真实 movement_type=INBOUND。
	if err := tt.Click("← 库存"); err != nil {
		t.Fatalf("click back from movement detail: %v", err)
	}
	tt.Frame()
	if err := tt.Click("类型：全部 2965"); err != nil {
		t.Fatalf("open 类型 dropdown again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("入库 64"); err != nil {
		t.Fatalf("choose 入库: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "入库筛选收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.view == "movement" && st.mtype == "INBOUND" &&
			!st.loading && st.data != nil && len(st.rows) == 1
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "货品 A · SKU-A") || strings.Contains(texts, "货品 B · SKU-B") {
		t.Errorf("入库筛选结果不对\n%s", texts)
	}
	if calls := env.rt.snapshot(); calls["movement||INBOUND"] != 1 {
		t.Errorf("入库筛选应请求一次 movement/INBOUND：%#v", calls)
	}

	// 切到负库存核账 tab：真实 reconcile loader + 分类/搜索 + 证据详情。
	if err := tt.Click("负库存核账"); err != nil {
		t.Fatalf("click 负库存核账 tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "负库存核账加载收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.view == "reconcile" && !st.loading &&
			st.recData != nil && st.err == ""
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"分类：全部 239",
		"分类", "数量", "预警阈值", "仓库 · 仓位", "更新时间",
		"货品 A · SKU-A", "货品 B · SKU-B", "缺期初/缺入库", "期初有记录仍为负",
		"搜索",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("负库存核账视图缺 %q\n%s", want, texts)
		}
	}
	// 核账分类收进「分类：…」下拉；选项与计数一个不少。
	if err := tt.Click("分类：全部 239"); err != nil {
		t.Fatalf("open 分类 dropdown: %v", err)
	}
	tt.Frame()
	catMenu := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全部 239", "缺期初/缺入库 228", "期初有记录仍为负 6"} {
		if !strings.Contains(catMenu, want) {
			t.Errorf("核账分类下拉缺 %q\n%s", want, catMenu)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// 点核账行 B → 详情页：证据/来源真实展示。
	if err := tt.Click("货品 B"); err != nil {
		t.Fatalf("click rec row B: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 库存", "核账建议", "流水 2 笔：入库 1 · 其他出库 0 · 调整 0 · 拣货 1",
		"其中缺来源单号 1 笔", "流水证据（A 库存流水）",
		"首条流水：", "最后流水：", "来源与同步水位", "A 库存流水", "快照 2026-12-30 10:37:43",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("核账详情缺 %q\n%s", want, texts)
		}
	}
	// 返回列表，点核账行 A（无流水）：如实说明无证据。
	if err := tt.Click("← 库存"); err != nil {
		t.Fatalf("click back from rec detail: %v", err)
	}
	tt.Frame()
	if err := tt.Click("货品 A"); err != nil {
		t.Fatalf("click rec row A: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "无库存流水记录：没有可核对的入库/出库证据，需仓管核查是否漏同步或补录。") {
		t.Errorf("无流水核账行应如实显示无证据\n%s", texts)
	}
	// 返回列表，核账真实搜索 q：设置输入后点「搜索」→ 服务端 q 过滤。
	if err := tt.Click("← 库存"); err != nil {
		t.Fatalf("click back from rec A detail: %v", err)
	}
	tt.Frame()
	st := cosInventoryGet()
	st.recQInput = "货品 B"
	tt.Frame()
	if rs := tt.FindAll("搜索"); len(rs) > 0 {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Y < rs[j].Y })
		rr := rs[0]
		tt.ClickAt(rr.X+rr.W/2, rr.Y+rr.H/2)
	} else {
		t.Fatalf("找不到搜索按钮")
	}
	tt.Frame()
	cosWaitFor(t, "核账搜索收敛", func() bool {
		s2 := cosInventoryGet()
		return s2 != nil && s2.view == "reconcile" && s2.recQ == "货品 B" &&
			!s2.loading && s2.recData != nil && len(s2.recRows) == 1
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"搜索：货品 B", "货品 B · SKU-B"} {
		if !strings.Contains(texts, want) {
			t.Errorf("核账搜索后缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "货品 A · SKU-A") {
		t.Errorf("核账搜索后不该显示未命中行\n%s", texts)
	}
	if calls := env.rt.snapshot(); calls["reconcile||货品 B"] != 1 {
		t.Errorf("核账搜索应请求一次 reconcile/q：%#v", calls)
	}
	// 清除搜索 → 恢复全部 2 行；分类视图走真实 category 过滤。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "清除核账搜索收敛", func() bool {
		s2 := cosInventoryGet()
		return s2 != nil && s2.recQ == "" && !s2.loading && s2.recData != nil && len(s2.recRows) == 2
	})
	tt.Frame()
	if err := tt.Click("分类：全部 239"); err != nil {
		t.Fatalf("open 分类 dropdown again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("缺期初/缺入库 228"); err != nil {
		t.Fatalf("choose rec category: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "核账分类筛选收敛", func() bool {
		s2 := cosInventoryGet()
		return s2 != nil && s2.recCategory == "missing_opening" && !s2.loading &&
			s2.recData != nil && len(s2.recRows) == 1
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "货品 A · SKU-A") || strings.Contains(texts, "货品 B · SKU-B") {
		t.Errorf("核账分类筛选结果不对\n%s", texts)
	}
	if calls := env.rt.snapshot(); calls["reconcile|missing_opening|"] != 1 {
		t.Errorf("核账分类筛选应请求一次：%#v", calls)
	}
}

func TestCosWorkbenchInventoryViewErrorAndEmptyNoFake(t *testing.T) {
	// 1) 错误态：不铺假数字/假行，给真实重试。
	env := cosWBISetup(t, "ops")
	cosInventorySt = &cosInventoryState{
		tenant: cosWBITestTenant, view: "balance",
		err: "库存数据拉取失败（HTTP 500）",
	}
	tt := cosWBIRender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"服务暂时不可用", "重试",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("库存错误态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"负库存 239", "全部 5477", "0 行", "当前筛选下没有数据", "货品 A",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("库存错误态不应出现 %q\n%s", bad, texts)
		}
	}

	// 2) 缺汇总 + 空行：如实空态，不补 0 / 不画假计数。
	cosInventorySt = &cosInventoryState{
		tenant: cosWBITestTenant, view: "balance",
		data: &cosInvResp{View: "balance", Rows: nil, Total: 0},
	}
	tt2 := cosWBIRender(t, env)
	texts = strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{
		"当前筛选下没有数据", "已加载 0 / 共 0 条",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("缺汇总空态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"全部 0", "负库存 0", "0 行", "货品 A", "当前没有命中规则"} {
		if strings.Contains(texts, bad) {
			t.Errorf("缺汇总空态不应出现 %q\n%s", bad, texts)
		}
	}
}

func TestCosWorkbenchInventoryViewRefreshWiring(t *testing.T) {
	env := cosWBISetup(t, "ops")
	cosWBISeedBalance()
	tt := cosWBIRender(t, env)
	// 顶栏刷新（cosRefreshSectionData → cosInventoryRefresh）触发真实库存 loader。
	calls0 := env.rt.snapshot()["balance||"]
	env.app.cosRefreshSectionData(env.s)
	cosWaitFor(t, "顶栏刷新触发库存重载", func() bool {
		st := cosInventoryGet()
		return st != nil && !st.loading && st.data != nil &&
			env.rt.snapshot()["balance||"] > calls0
	})
	tt.Frame()
	// 新模板标题带「刷新」按钮同样走 cosInventoryRefresh。
	calls1 := env.rt.snapshot()["balance||"]
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "库存模板刷新按钮触发重载", func() bool {
		st := cosInventoryGet()
		return st != nil && !st.loading && st.data != nil &&
			env.rt.snapshot()["balance||"] > calls1
	})
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "货品 A · SKU-A") {
		t.Errorf("刷新后库存表未恢复真实行")
	}
}

func TestCosWorkbenchInventoryViewUnmannedKeepsOldAndDispatch(t *testing.T) {
	env := cosWBISetup(t, "ops")
	cosWBISeedBalance()
	env.s.client.tenantName = "无人车测试租户"
	if !cosTenantIsUnmanned(env.s) {
		t.Fatalf("tenantName 含无人车应判为无人车租户")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1400).Height(1800).Children(func() {
			env.app.cosInventoryContent(c, env.s, themeLightForTest())
		})
	}, 1420, 1820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "平谷-亚冷仓 · 库存余额与流水（只读；不改库存、不改阈值、不自动补货；不同单位不合计数量）") {
		t.Errorf("无人车旧库存页内容被破坏\n%s", texts)
	}
	// cos_sections.go dispatch：库存 case 仍按 cosTenantIsUnmanned 走旧内容，否则走新模板。
	srcBytes, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatalf("read cos_sections.go: %v", err)
	}
	src := string(srcBytes)
	start := strings.Index(src, "case cosSecInventory:")
	if start < 0 {
		t.Fatalf("cos_sections.go 找不到 case cosSecInventory")
	}
	end := strings.Index(src[start:], "case cosSecOrders:")
	if end < 0 {
		t.Fatalf("cos_sections.go 找不到库存分支后的 case cosSecOrders")
	}
	branch := src[start : start+end]
	for _, want := range []string{
		"if cosTenantIsUnmanned(s)",
		"a.cosUVDWorkbenchContent(c, s, p)",
		"a.cosUnifiedWorkbenchContent(c, s, p)",
	} {
		if !strings.Contains(branch, want) {
			t.Errorf("库存 dispatch 分支缺 %q\n%s", want, branch)
		}
	}
	right := cosWBTestReadFile(t, "cos_workbench_right_tabs.go")
	if !strings.Contains(right, "a.cosWorkbenchInventoryView(c, s, p)") {
		t.Errorf("右栏模块 dispatch 缺库存新模板 a.cosWorkbenchInventoryView")
	}
}
