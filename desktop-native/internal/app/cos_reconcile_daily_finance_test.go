package app

// 「每日应收应付」第 5 tab 守卫测试（mock HTTP + 纯函数 + 渲染）：
//   1. GET/PUT/confirm/day-confirm/edip-review 路径、day 参数、body 字段（usage_state/rent_paid 等）钉死；
//   2. 保存回读（PUT 返回落库行替换本地行）、汇总计算、5 态性质与 6 态使用标签；
//   3. 日应收默认平台账、覆盖需备注；EDIP 正常/unavailable 降级不阻塞；
//   4. viewer / 控制台 drill-in 只读；owner/ops 可写；错误中文；
//   5. 主文案无英文技术残留。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosDFInt(v int) *int { return &v }

func cosDFTestRow() cosReconDFRow {
	return cosReconDFRow{
		VehicleCode: "V1", PlateNo: "冀A12345", Model: "X6", ArchiveStatus: "active",
		LeaseStartDate: "2026-06-22", CostModelName: "大货箱青岛租赁成本",
		VehicleStatus: "renewal", UsageState: "active", TodayTaskCount: cosDFInt(4),
		BillingMode: "monthly_rent", DailyRentCents: cosDFInt(7000), DailyCostCents: cosDFInt(7000),
		CostSource: "system", RentPaid: true, RentPaidAt: "2026-12-01", RentPaidCents: cosDFInt(7000),
		Confirmed: true, ConfirmedBy: "ops", ConfirmedAt: "2026-12-30T01:00:00Z",
	}
}

// ---- 1. 接口路径/参数/body ----

func TestCosReconDFClients(t *testing.T) {
	var methods []string
	var bodies []map[string]any
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		methods = append(methods, r.Method)
		bodies = append(bodies, b)
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-U/reconcile/daily-finance":
			resp := map[string]any{
				"day": "2026-12-30", "rows": []any{cosDFTestRow()},
				"summary": map[string]any{"receivable_status": "confirmed", "receivable_cents": 2282500,
					"receivable_source": "platform", "receivable_confirmed_by": "ops"},
				"edip": map[string]any{"status": "ok", "income_cents": 2280000, "task_count": 9,
					"suppressed_count": 1, "review_status": "pending"},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case r.Method == "PUT" && r.URL.Path == "/v1/tenants/TEN-U/reconcile/daily-finance/V2":
			row := cosDFTestRow()
			row.VehicleCode, row.VehicleStatus, row.UsageState = "V2", "backup", "backup_in_use"
			_ = json.NewEncoder(w).Encode(row)
		case r.Method == "POST" && (r.URL.Path == "/v1/tenants/TEN-U/reconcile/daily-finance/confirm" ||
			r.URL.Path == "/v1/tenants/TEN-U/reconcile/daily-finance/day-confirm" ||
			r.URL.Path == "/v1/tenants/TEN-U/reconcile/daily-finance/edip-review"):
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}

	// GET：day 透传 + 解码（rows/summary/edip、指针 NULL≠0）。
	got, err := c.cosReconDFGetFor("TEN-U", "2026-12-30")
	if err != nil || got.Day != "2026-12-30" || len(got.Rows) != 1 {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	r0 := got.Rows[0]
	if r0.TodayTaskCount == nil || *r0.TodayTaskCount != 4 || r0.DailyRentCents == nil || *r0.DailyRentCents != 7000 {
		t.Fatalf("row decode: %+v", r0)
	}
	if got.Edip == nil || got.Edip.Status != "ok" || got.Edip.IncomeCents == nil || *got.Edip.IncomeCents != 2280000 {
		t.Fatalf("edip decode: %+v", got.Edip)
	}
	if got.Summary.ReceivableStatus != "confirmed" || got.Summary.ReceivableCents == nil || *got.Summary.ReceivableCents != 2282500 {
		t.Fatalf("summary decode: %+v", got.Summary)
	}
	// GET 无 day：不带 query（后端默认今天）。
	if _, err := c.cosReconDFGetFor("TEN-U", ""); err != nil || queries[len(queries)-1] != "" {
		t.Fatalf("empty day query = %q err=%v", queries[len(queries)-1], err)
	}

	// PUT：路径带 vehicle_code、query 带 day、body 含 usage_state/rent_paid、返回落库回读行。
	back, err := c.cosReconDFPutFor("TEN-U", "2026-12-30", "V2", map[string]any{
		"vehicle_status": "backup", "usage_state": "backup_in_use",
		"rent_paid": true, "rent_paid_cents": 7000, "notes": "测试",
	})
	if err != nil || back.VehicleCode != "V2" || back.UsageState != "backup_in_use" {
		t.Fatalf("put readback = %+v err=%v", back, err)
	}
	last := bodies[len(bodies)-1]
	if last["usage_state"] != "backup_in_use" || last["rent_paid"] != true || last["rent_paid_cents"] != float64(7000) || last["vehicle_status"] != "backup" {
		t.Fatalf("put body = %v", last)
	}
	if queries[len(queries)-1] != "day=2026-12-30" {
		t.Fatalf("put query = %q", queries[len(queries)-1])
	}

	// POST confirm：body 含 vehicle_codes/confirm。
	if err := c.cosReconDFConfirmFor("TEN-U", map[string]any{
		"day": "2026-12-30", "vehicle_codes": []string{"V1", "V2"}, "confirm": true, "note": "",
	}); err != nil {
		t.Fatal(err)
	}
	last = bodies[len(bodies)-1]
	if last["confirm"] != true || last["day"] != "2026-12-30" {
		t.Fatalf("confirm body = %v", last)
	}
	if codes, ok := last["vehicle_codes"].([]any); !ok || len(codes) != 2 {
		t.Fatalf("confirm codes = %v", last["vehicle_codes"])
	}

	// POST day-confirm：默认平台账（无 receivable_cents）；覆盖带 source=manual。
	if err := c.cosReconDFDayConfirmFor("TEN-U", map[string]any{"day": "2026-12-30", "note": ""}); err != nil {
		t.Fatal(err)
	}
	if _, has := bodies[len(bodies)-1]["receivable_cents"]; has {
		t.Fatalf("default day-confirm should not send amount: %v", bodies[len(bodies)-1])
	}

	// POST edip-review。
	if err := c.cosReconDFEdipReviewFor("TEN-U", map[string]any{
		"day": "2026-12-30", "review_status": "discrepancy", "note": "差 25 元",
	}); err != nil {
		t.Fatal(err)
	}
	last = bodies[len(bodies)-1]
	if last["review_status"] != "discrepancy" || last["note"] != "差 25 元" {
		t.Fatalf("edip-review body = %v", last)
	}

	want := []string{"GET", "GET", "PUT", "POST", "POST", "POST"}
	if strings.Join(methods, ",") != strings.Join(want, ",") {
		t.Fatalf("methods = %v", methods)
	}
}

func TestCosReconDFErrorChineseWithStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"只读角色不能执行此操作"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	err := c.cosReconDFConfirmFor("TEN-U", map[string]any{"day": "2026-12-30", "vehicle_codes": []string{"V1"}, "confirm": true})
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "只读角色") {
		t.Fatalf("err = %#v", err)
	}
	if msg := cosHumanError(err); !strings.Contains(msg, "没有权限") && !strings.Contains(msg, "只读角色") {
		t.Fatalf("human msg = %q", msg)
	}
}

// ---- 2. 纯函数 ----

func TestCosDFPureFuncs(t *testing.T) {
	// 元→分（整数运算）。
	for in, want := range map[string]int{"70": 7000, "70.5": 7050, "70.55": 7055, "0.01": 1, "1234.5": 123450} {
		got, ok := cosDFYuanToCents(in)
		if !ok || got != want {
			t.Errorf("yuan %q = %d/%v, want %d", in, got, ok, want)
		}
	}
	for _, bad := range []string{"abc", "-5", "70.555", ""} {
		if _, ok := cosDFYuanToCents(bad); ok {
			t.Errorf("yuan %q should fail", bad)
		}
	}
	// 5 态性质 / 6 态使用标签。
	if cosDFVehicleStatusLabel("renewal") != "续租" || cosDFVehicleStatusLabel("backup") != "备用" ||
		cosDFVehicleStatusLabel("temporary") != "临时" || cosDFVehicleStatusLabel("inactive") != "停用" ||
		cosDFVehicleStatusLabel("returned") != "退租" || cosDFVehicleStatusLabel("") != "未确认" {
		t.Error("vehicle status labels")
	}
	if cosDFUsageStateLabel("active") != "运营使用" || cosDFUsageStateLabel("backup_in_use") != "备用在用" ||
		cosDFUsageStateLabel("backup_idle") != "备用闲置" || cosDFUsageStateLabel("maintenance") != "维修" ||
		cosDFUsageStateLabel("inactive") != "停用" || cosDFUsageStateLabel("returned") != "退租" ||
		cosDFUsageStateLabel("") != "未确认" {
		t.Error("usage state labels")
	}
	if len(cosDFVehicleStatusOpts()) != 5 || len(cosDFUsageStateOpts()) != 6 {
		t.Error("opts length")
	}
	// 计费方式标注。
	if cosDFBillingModeLabel("monthly_rent") != "月租" || cosDFBillingModeLabel("free") != "免费车" ||
		cosDFBillingModeLabel("share") != "分成车" || cosDFBillingModeLabel("") != "" {
		t.Error("billing labels")
	}
	// 租赁期。
	if cosDFLeaseText("", "") != "—" || cosDFLeaseText("2026-06-22", "") != "2026-06-22 ~ —" {
		t.Error("lease text")
	}
	// 汇总计算：性质/使用/已付未付/成本/待补。
	rows := []cosReconDFRow{
		{VehicleCode: "V1", VehicleStatus: "renewal", UsageState: "active", DailyRentCents: cosDFInt(7000), DailyCostCents: cosDFInt(7000), RentPaid: true, RentPaidCents: cosDFInt(7000), Confirmed: true},
		{VehicleCode: "V2", VehicleStatus: "backup", UsageState: "backup_in_use", DailyRentCents: cosDFInt(7000), DailyCostCents: cosDFInt(7000)},
		{VehicleCode: "V3", VehicleStatus: "inactive", UsageState: "maintenance"}, // 待补成本
	}
	sm := cosDFSummarize(rows)
	if sm.Total != 3 || sm.Confirmed != 1 || sm.Unconfirmed != 2 || sm.PaidCount != 1 || sm.UnpaidCount != 2 {
		t.Fatalf("summary counts = %+v", sm)
	}
	if sm.RentCents != 14000 || sm.CostCents != 14000 || sm.PaidCentsSum != 7000 || sm.MissingCostCount != 1 {
		t.Fatalf("summary money = %+v", sm)
	}
	if sm.ByUsage["运营使用"] != 1 || sm.ByUsage["备用在用"] != 1 || sm.ByUsage["维修"] != 1 || sm.ByStatus["备用"] != 1 {
		t.Fatalf("summary by = %+v", sm)
	}
	// 本地筛选。
	if !cosDFRowVisible(&rows[1], "", "backup_in_use", "", "") || cosDFRowVisible(&rows[1], "", "active", "", "") {
		t.Error("usage filter")
	}
	if !cosDFRowVisible(&rows[0], "", "", "confirmed", "paid") || cosDFRowVisible(&rows[1], "", "", "unconfirmed", "unpaid") == false {
		t.Error("confirmed/paid filter")
	}
	if cosDFRowVisible(&rows[0], "backup", "", "", "") {
		t.Error("status filter should exclude renewal")
	}
	// PUT body 校验。
	if _, err := cosDFPutBody("bad", "", false, "", "", "", ""); err == nil {
		t.Error("bad status should fail")
	}
	if _, err := cosDFPutBody("", "bad", false, "", "", "", ""); err == nil {
		t.Error("bad usage should fail")
	}
	if _, err := cosDFPutBody("renewal", "active", true, "2026-13-99", "", "", ""); err == nil {
		t.Error("bad paid date should fail")
	}
	if _, err := cosDFPutBody("renewal", "active", true, "", "abc", "", ""); err == nil {
		t.Error("bad amount should fail")
	}
	body, err := cosDFPutBody("backup", "backup_in_use", true, "2026-12-01", "70.55", "凭证", "备注")
	if err != nil || body["vehicle_status"] != "backup" || body["usage_state"] != "backup_in_use" ||
		body["rent_paid"] != true || body["rent_paid_cents"] != 7055 {
		t.Fatalf("put body = %v err=%v", body, err)
	}
	if _, has := body["daily_rent_cents"]; has {
		t.Error("daily_rent_cents must not be hand-editable")
	}
	// 日应收：默认平台账不带金额；覆盖必须备注。
	if _, err := cosDFDayConfirmBody("2026-12-30", "", "常规确认", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cosDFDayConfirmBody("2026-12-30", "2280", "", "", ""); err == nil {
		t.Error("override without note should fail")
	}
	dbody, err := cosDFDayConfirmBody("2026-12-30", "2280.5", "客户减免", "", "")
	if err != nil || dbody["receivable_cents"] != 228050 || dbody["source"] != "manual" {
		t.Fatalf("day-confirm body = %v err=%v", dbody, err)
	}
	if _, err := cosDFDayConfirmBody("", "", "", "", ""); err == nil {
		t.Error("empty day should fail")
	}
	// EDIP 审核 body。
	if _, err := cosDFEdipReviewBody("2026-12-30", "bad", ""); err == nil {
		t.Error("bad review status should fail")
	}
	if _, err := cosDFEdipReviewBody("2026-12-30", "discrepancy", strings.Repeat("长", 501)); err == nil {
		t.Error("long note should fail")
	}
	// EDIP 差异/差异率。
	if got := cosDFEdipDiffText(cosDFInt(2280000), cosDFInt(2282500)); got != "-¥25.00" {
		t.Errorf("diff = %q", got)
	}
	if got := cosDFEdipDiffText(nil, cosDFInt(100)); got != "—" {
		t.Errorf("diff unknown = %q", got)
	}
	if got := cosDFEdipRatioText(cosDFInt(11000), cosDFInt(10000)); got != "+10.0%" {
		t.Errorf("ratio = %q", got)
	}
	if got := cosDFEdipRatioText(cosDFInt(100), cosDFInt(0)); got != "—" {
		t.Errorf("ratio zero recv = %q", got)
	}
	// 确认 body。
	if _, err := cosDFConfirmBody("2026-12-30", nil, true, ""); err == nil {
		t.Error("empty codes should fail")
	}
	if _, err := cosDFConfirmBody("", []string{"V1"}, true, ""); err == nil {
		t.Error("empty day should fail")
	}
	cbody, err := cosDFConfirmBody("2026-12-30", []string{"V1"}, false, "")
	if err != nil || cbody["confirm"] != false {
		t.Fatalf("confirm body = %v err=%v", cbody, err)
	}
	// 计费提示：备用在用照常计成本。
	a := &App{}
	row := cosReconDFRow{UsageState: "backup_in_use", DailyRentCents: cosDFInt(7000), CostSource: "system"}
	if line := a.cosDFMoneyLine(&row); !strings.Contains(line, "成本照常计") || !strings.Contains(line, "系统成本") {
		t.Errorf("money line = %q", line)
	}
	missing := cosReconDFRow{CostMissingReason: "未设置成本模型"}
	if line := a.cosDFMoneyLine(&missing); !strings.Contains(line, "待补") {
		t.Errorf("missing line = %q", line)
	}
}

// ---- 3/4. 渲染：owner 可写 / viewer 只读 / 控制台 drill-in 只读 / EDIP 降级 ----

func cosDFResetState(t *testing.T, st *cosReconDailyFinState) {
	t.Helper()
	old := cosreconDailyFinSt
	cosreconDailyFinSt = st
	cosTechOpenSt = map[string]bool{}
	cosListTextPrev = map[*string]string{}
	// EDIP 差异状态草稿来自落库值；渲染守卫不依赖拉取。
	t.Cleanup(func() { cosreconDailyFinSt = old })
}

func cosDFResp(rows ...cosReconDFRow) *cosReconDFResp {
	return &cosReconDFResp{Day: "2026-12-30", Rows: rows, Edip: &cosReconDFEdip{
		Status: "ok", IncomeCents: cosDFInt(2280000), TaskCount: cosDFInt(9), SuppressedCount: cosDFInt(1),
		ReviewStatus: "pending",
	}}
}

func cosDFRender(t *testing.T, panel *cosPanel, st *cosReconDailyFinState) string {
	t.Helper()
	cosDFResetState(t, st)
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2400).Children(func() {
			a.cosReconDailyFinTab(c, panel, themeLightForTest())
		})
	}, 1120, 2420)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func cosDFStateFor(cur string, data *cosReconDFResp, err string) *cosReconDailyFinState {
	st := &cosReconDailyFinState{tenant: cur, fetchedDay: "__seed__", data: data, err: err,
		batch: map[string]bool{}, edipReviewStatus: "pending"}
	st.day = cosListFilterState{DatePreset: cosDatePresetCustom, DateFrom: "2026-12-30", DateTo: "2026-12-30"}
	st.fetchedDay = st.day.cosListFilterDay()
	return st
}

func TestCosReconDailyFinRenderOwner(t *testing.T) {
	oldRs := cosreconcileSt
	cosreconcileSt = &cosreconcileState{data: &cosReconcileData{
		Platform: &cosPlatformCompareResp{Compare: cosPlatformCompare{PlatformCents: 2282500, PlatformDone: 9}},
	}}
	t.Cleanup(func() { cosreconcileSt = oldRs })
	row := cosDFTestRow()
	row2 := cosReconDFRow{VehicleCode: "V2", PlateNo: "冀A12345", VehicleStatus: "backup", UsageState: "backup_in_use", DailyRentCents: cosDFInt(7000), DailyCostCents: cosDFInt(7000), CostSource: "system"}
	row3 := cosReconDFRow{VehicleCode: "V3", PlateNo: "冀B99999", UsageState: "maintenance", CostMissingReason: "未设置成本模型"}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", cosDFResp(row, row2, row3), ""))
	cosBatch2Want(t, "daily finance owner", texts, []string{
		"每日应收应付", "重新加载", "车辆 3 台", "已确认 1", "未确认 2", "待补成本 1 台",
		"运营使用 1 · 备用在用 1 · 备用闲置 0 · 维修 1 · 停用 0 · 退租 0",
		"应付租金 ¥140.00", "每日总成本 ¥140.00",
		"性质：续租", "使用：运营使用", "已确认", "已付租金", "月租",
		"今日任务 4 趟", "日租金 ¥70.00（系统成本，系统算）",
		"冀A12345（同牌多车 2 台）",
		"差异状态：待核对",
		"保存差异审核", "批量确认", "确认日应收",
	})
	// EDIP 正常块数值。
	cosBatch2Want(t, "daily finance edip", texts, []string{
		"EDIP 收入 ¥22,800.00", "我方应收 ¥22,825.00", "差异 -¥25.00", "毛利 ¥22,685.00",
	})
	cosBatch2NoLeak(t, "daily finance owner", texts, []string{
		"renewal", "backup_in_use", "monthly_rent", "vehicle_status", "usage_state", "daily-finance",
	})
}

func TestCosReconDailyFinRenderViewerReadOnly(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "viewer", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", cosDFResp(cosDFTestRow()), ""))
	cosBatch2Want(t, "daily finance viewer", texts, []string{
		"只读成员仅可查看：每日确认需所有者或运营操作。",
	})
	for _, banned := range []string{"保存差异审核", "批量确认", "确认日应收", "加入批量"} {
		if strings.Contains(texts, banned) {
			t.Errorf("viewer must not see write control %q", banned)
		}
	}
}

func TestCosReconDailyFinRenderConsoleDrillReadOnly(t *testing.T) {
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	panel := &cosPanel{client: &cosClient{platform: true, tenant: "TEN-REAL"}, section: cosSecReconcile, prefix: "cosm-"}
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-U", Name: "无人车"})
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", cosDFResp(cosDFTestRow()), ""))
	cosBatch2Want(t, "daily finance console drill", texts, []string{
		"只读成员仅可查看：每日确认需所有者或运营操作。",
	})
	for _, banned := range []string{"保存差异审核", "批量确认", "确认日应收"} {
		if strings.Contains(texts, banned) {
			t.Errorf("console drill-in must be read-only, saw %q", banned)
		}
	}
}

func TestCosReconDailyFinRenderEdipUnavailable(t *testing.T) {
	resp := cosDFResp(cosDFTestRow())
	resp.Edip = &cosReconDFEdip{Status: "unavailable", Detail: "未配置 EDIP 只读凭证"}
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", resp, ""))
	cosBatch2Want(t, "daily finance edip unavailable", texts, []string{
		"未接入", "重试 EDIP 对比", "车辆确认与汇总不受影响",
		"EDIP 收入读取失败：未配置 EDIP 只读凭证",
		// 主流程不阻塞：汇总与逐车照常。
		"车辆 1 台", "应付租金 ¥70.00",
	})
}

func TestCosReconDailyFinRenderEdipUnavailableEnglishDetail(t *testing.T) {
	resp := cosDFResp(cosDFTestRow())
	resp.Edip = &cosReconDFEdip{Status: "unavailable", Detail: "edip request failed: dial tcp"}
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", resp, ""))
	if strings.Contains(texts, "dial tcp") {
		t.Error("english edip detail leaked in main text")
	}
	cosBatch2Want(t, "daily finance edip english detail", texts, []string{"未接入", "EDIP 收入读取失败，请稍后重试"})
}

func TestCosReconDailyFinRenderLoadError(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", nil, `HTTP 500: internal error`))
	if !strings.Contains(texts, "重试") {
		t.Errorf("error state should offer retry: %s", texts)
	}
	if strings.Contains(texts, "internal error") {
		t.Error("raw english error leaked in main text")
	}
}

func TestCosReconDailyFinRenderEmpty(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", cosDFResp(), ""))
	cosBatch2Want(t, "daily finance empty", texts, []string{"当日暂无车辆清单", "车辆档案同步每 30 分钟一次"})
}

func TestCosDFReceivablePrefersConfirmedThenPlatform(t *testing.T) {
	// 服务端确认值优先。
	st := cosDFStateFor("TEN-U", cosDFResp(), "")
	st.data.Summary.ReceivableCents = cosDFInt(111)
	if v := (&App{}).cosDFReceivableCents(st); v == nil || *v != 111 {
		t.Fatalf("server value should win: %v", v)
	}
	// 回落平台账（对账页 platform-compare 已加载）。
	oldRs := cosreconcileSt
	cosreconcileSt = &cosreconcileState{data: &cosReconcileData{
		Platform: &cosPlatformCompareResp{Compare: cosPlatformCompare{PlatformCents: 2282500}},
	}}
	t.Cleanup(func() { cosreconcileSt = oldRs })
	st2 := cosDFStateFor("TEN-U", cosDFResp(), "")
	if v := (&App{}).cosDFReceivableCents(st2); v == nil || *v != 2282500 {
		t.Fatalf("platform fallback: %v", v)
	}
	// 都没有 → nil（显示「—」，不阻塞）。
	cosreconcileSt = nil
	st3 := cosDFStateFor("TEN-U", cosDFResp(), "")
	if v := (&App{}).cosDFReceivableCents(st3); v != nil {
		t.Fatalf("unknown receivable should be nil: %v", v)
	}
}

func TestCosDFDayConfirmBlockShowsDefaultPlatform(t *testing.T) {
	oldRs := cosreconcileSt
	cosreconcileSt = &cosreconcileState{data: &cosReconcileData{
		Platform: &cosPlatformCompareResp{Compare: cosPlatformCompare{PlatformCents: 2282500, PlatformDone: 9}},
	}}
	t.Cleanup(func() { cosreconcileSt = oldRs })
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-U"}, prefix: "cosm-"}
	texts := cosDFRender(t, panel, cosDFStateFor("TEN-U", cosDFResp(cosDFTestRow()), ""))
	cosBatch2Want(t, "day confirm default platform", texts, []string{
		"日应收确认（口径：平台账", "当日应收 ¥22,825.00", "待确认", "确认日应收",
	})
	// 覆盖需备注的校验在纯函数测试（cosDFDayConfirmBody）里钉死；
	// headless 渲染器不输出输入框占位符，主文案只守卫按钮与默认口径。
}

// 第 5 个 tab 已挂进对账操作区（tab 表守卫，防回归）。
func TestCosReconOpsSectionHasDailyTab(t *testing.T) {
	b, err := os.ReadFile("cos_reconcile_ops.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `{"daily", "每日应收应付"}`) || !strings.Contains(s, "a.cosReconDailyFinTab(c, s, p)") {
		t.Fatal("daily tab not wired into cosReconOpsSection")
	}
}
