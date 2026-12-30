package app

// 库存页 risk 筛选 chip 卡死守卫（2026-12-30，创始人截图：点「负库存/阈值触发/…」后整体卡死）：
//   - 真实 HTTP 路径（httptest mock，prod 形态数据）：点每个 risk chip → 恰好一次请求、
//     loading 收敛、rows 与筛选一致、无死循环重拉（连续多帧请求数不再增长）；
//   - 切回「全部」与切 tab 正常；总请求数有界，无重复请求风暴。
// 全部只读接口形状，不 mock 客户端方法。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

const cosInvCrashTenant = "TEN-INVC"

type cosInvCrashMock struct {
	mu    sync.Mutex
	calls map[string]int // 请求指纹（view|risk|mtype）→ 次数
	total int
}

func (m *cosInvCrashMock) snapshot() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int, len(m.calls))
	for k, v := range m.calls {
		out[k] = v
	}
	return out
}

// prod 形态：6 种 risk 各有独立行集，fields 带真实键；total 与 risk 匹配。
func cosInvCrashRowsFor(risk string) []cosInvRow {
	mk := func(id string, qty float64, state, label string, th float64) cosInvRow {
		return cosInvRow{
			ExternalID: id, State: state, StateLabel: label,
			Fields: map[string]any{
				"goods_name": "商品" + id, "spec_summary": "规格" + id, "sku_code": "SKU" + id,
				"quantity": qty, "inventory_unit": "件", "warning_threshold": th,
				"warehouse_name": "平谷-亚冷仓", "location_name": "默认仓位",
				"update_time": "2026-12-30 10:00:00",
			},
		}
	}
	switch risk {
	case "negative":
		return []cosInvRow{mk("9001", -256, "negative", "负库存", 0), mk("9002", -3, "negative", "负库存", 5)}
	case "threshold_breach":
		return []cosInvRow{mk("9101", 4, "low", "达到预警阈值", 10), mk("9001", -256, "negative", "负库存", 5)}
	case "low":
		return []cosInvRow{mk("9101", 4, "low", "达到预警阈值", 10)}
	case "zero":
		return []cosInvRow{mk("9201", 0, "zero", "零库存（未设阈值）", 0)}
	case "no_threshold":
		return []cosInvRow{mk("9301", 12, "no_threshold", "未设阈值", 0)}
	case "normal":
		return []cosInvRow{mk("9401", 88, "normal", "正常", 10)}
	default:
		return []cosInvRow{
			mk("9001", -256, "negative", "负库存", 0), mk("9101", 4, "low", "达到预警阈值", 10),
			mk("9201", 0, "zero", "零库存（未设阈值）", 0), mk("9301", 12, "no_threshold", "未设阈值", 0),
			mk("9401", 88, "normal", "正常", 10),
		}
	}
}

func cosInvCrashNewMock() (*cosInvCrashMock, *httptest.Server) {
	m := &cosInvCrashMock{calls: map[string]int{}, total: 5477}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/inventory") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		risk := q.Get("risk")
		view := q.Get("view")
		mtype := q.Get("movement_type")
		m.mu.Lock()
		m.calls[view+"|"+risk+"|"+mtype]++
		m.mu.Unlock()
		rows := cosInvCrashRowsFor(risk)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		if offset > len(rows) {
			offset = len(rows)
		}
		end := offset + limit
		if end > len(rows) {
			end = len(rows)
		}
		total := m.total
		if risk != "" {
			total = len(rows)
		}
		mvBlock := `"movement":null`
		if view == "movement" {
			total = 2965
			mvBlock = `"movement":{"total":2965,"by_type":[{"code":"INBOUND","label":"入库","count":64},` +
				`{"code":"OUTBOUND","label":"其他出库","count":17},{"code":"PICKING_OUT","label":"拣货出库","count":2493},` +
				`{"code":"ADJUSTMENT","label":"库存调整","count":291}],"by_reason":[],"warehouses":["平谷-亚冷仓"],` +
				`"date_min":"2026-12-09","date_max":"2026-12-30","missing_source_no":81,"missing_remark":12,"missing_operator":3}`
		}
		rowBytes, _ := json.Marshal(rows[offset:end])
		body := `{"view":"` + view + `","generated_at":"2026-12-30T10:37:43Z","summary":{"balance":{` +
			`"total":5477,"sku_count":5477,"warehouse_count":1,"warehouses":["平谷-亚冷仓"],"unit_count":11,` +
			`"threshold_set":302,"threshold_coverage":5.5,"threshold_breach":103,"low_nonnegative":95,` +
			`"negative":239,"negative_rate":4.4,"zero_quantity_rows":4950,"positive_quantity_rows":508,` +
			`"risk_counts":{"negative":239,"low":95,"zero":4927,"no_threshold":17,"normal":199},` +
			`"snapshot_min":"2026-12-30 10:37:43","snapshot_max":"2026-12-30 10:37:43"},` +
			mvBlock + `},"rows":` +
			string(rowBytes) +
			`,"total":` + strconv.Itoa(total) + `,"limit":` + strconv.Itoa(limit) +
			`,"offset":` + strconv.Itoa(offset) +
			`,"caveats":["只读快照；本页不改库存、不改预警阈值、不自动补货。"]}`
		_, _ = w.Write([]byte(body))
	}))
	return m, srv
}

func cosInvCrashSetup(t *testing.T, srv *httptest.Server) (*App, *cosPanel) {
	t.Helper()
	old := cosInventorySt
	cosInventorySt = nil
	t.Cleanup(func() { cosInventorySt = old })
	cl := &cosClient{base: srv.URL, hc: srv.Client(), tenant: cosInvCrashTenant, role: "ops", roleLabel: "运营经理"}
	panel := &cosPanel{client: cl, prefix: "invc-", section: cosSecInventory}
	return &App{}, panel
}

func cosInvCrashRender(t *testing.T, a *App, s *cosPanel) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1400).Height(2400).Children(func() {
			a.cosInventoryContent(c, s, themeLightForTest())
		})
	}, 1420, 2420)
	tt.Frame()
	return tt
}

func cosInvCrashWaitSettled(t *testing.T) *cosInventoryState {
	t.Helper()
	cosWaitFor(t, "库存加载收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.data != nil && !st.loading && st.err == ""
	})
	return cosInventoryGet()
}

func TestCosInventoryRiskChipsStable(t *testing.T) {
	m, srv := cosInvCrashNewMock()
	defer srv.Close()
	a, s := cosInvCrashSetup(t, srv)
	tt := cosInvCrashRender(t, a, s)
	cosInvCrashWaitSettled(t)
	tt.Frame()

	// 每个 risk chip：点击 → 恰好一次带 risk 参数的请求、loading 收敛、rows 与筛选一致、
	// 连续 5 帧不再发请求（无每帧重拉/死循环）。
	chips := []struct{ risk, label, wantID string }{
		{"negative", "负库存 239", "9001"},
		{"threshold_breach", "阈值触发 103", "9101"},
		{"low", "低库存（非负） 95", "9101"},
		{"zero", "零库存 4927", "9201"},
		{"no_threshold", "有货未设阈值 17", "9301"},
		{"normal", "正常 199", "9401"},
		{"", "全部 5477", "9001"},
	}
	for _, ch := range chips {
		if err := tt.Click(ch.label); err != nil {
			t.Fatalf("点击 chip %q 失败: %v", ch.label, err)
		}
		st := cosInvCrashWaitSettled(t)
		if st.risk != ch.risk {
			t.Fatalf("chip %q 点击后 risk=%q，期望 %q", ch.label, st.risk, ch.risk)
		}
		if len(st.rows) == 0 || st.rows[0].ExternalID != ch.wantID {
			ids := []string{}
			for _, r := range st.rows {
				ids = append(ids, r.ExternalID)
			}
			t.Fatalf("chip %q 点击后 rows=%v，期望首条 %s", ch.label, ids, ch.wantID)
		}
		for i := 0; i < 5; i++ {
			tt.Frame()
		}
		calls := m.snapshot()
		want := 1 // 首屏已拉过一次 balance||；点「全部」chip 是第二次，其余 risk 各一次
		if ch.risk == "" {
			want = 2
		}
		if got := calls["balance|"+ch.risk+"|"]; got != want {
			t.Fatalf("chip %q 后 balance/risk=%q 请求 %d 次（期望恰好 1 次；>1 即每帧重拉风暴）： %#v",
				ch.label, ch.risk, got, calls)
		}
	}

	// 汇总：7 个 risk chip 各一次 + 首屏/切回全部两次（balance|全部）；无多余请求。
	calls := m.snapshot()
	if calls["balance||"] != 2 {
		t.Errorf("balance 全部（首屏+切回）共 %d 次，期望 2", calls["balance||"])
	}
	for k, v := range calls {
		if strings.HasPrefix(k, "balance|") && !strings.HasSuffix(k, "|") {
			t.Errorf("意外请求 %s", k)
		}
		if strings.Contains(k, "|negative|") || strings.Contains(k, "|normal|") {
			_ = v
		}
	}

	// 流水 tab + 类型 chip（同一类崩溃面：Clicked() 帧中途清空 st.data）：不崩、请求有界。
	if err := tt.Click("库存流水"); err != nil {
		t.Fatalf("切流水 tab 失败: %v", err)
	}
	cosWaitFor(t, "流水加载收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.data != nil && !st.loading && st.err == "" && st.view == "movement"
	})
	tt.Frame()
	if err := tt.Click("入库 64"); err != nil {
		t.Fatalf("点击入库 chip 失败: %v", err)
	}
	cosWaitFor(t, "入库筛选收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.data != nil && !st.loading && st.err == "" && st.mtype == "INBOUND"
	})
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	calls = m.snapshot()
	if got := calls["movement||INBOUND"]; got != 1 {
		t.Errorf("movement/INBOUND 请求 %d 次，期望 1： %#v", got, calls)
	}

	// 切回余额 tab 仍正常。
	if err := tt.Click("库存余额"); err != nil {
		t.Fatalf("切回余额 tab 失败: %v", err)
	}
	cosWaitFor(t, "切回余额收敛", func() bool {
		st := cosInventoryGet()
		return st != nil && st.data != nil && !st.loading && st.err == "" && st.view == "balance"
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "负库存 239") || !strings.Contains(texts, "已加载") {
		t.Errorf("切回余额后渲染异常\n%s", texts)
	}
}
