package app

// 任务生成单流程测试（httptest 假后端，真实 HTTP）：
//   - 发送叫车群消息 → 本地预筛 → 异步 parse → 预填（拦截 AI）
//   - parse 失败/无结果 → 恢复输入、同文再次发送照常走 AI（不丢消息）
//   - 测算预览 / 二次确认 / 改输入使预览失效
//   - 逐台顺序：报价 → 建单（到达时间按提交时刻重算）→ 自动调车 → 回读
//   - 单条失败不中止后续；跳过不写成成功；409 单号已存在不重复提交；
//     回读失败如实显示；重试只跑失败/未完成项且单号不变

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type cosTaskFormCall struct {
	Method string
	Path   string
	Body   map[string]any
	Raw    string
}

type cosTaskFormTestRec struct {
	OrderNo      string
	CommitmentID string
	TaskID       string
	QuoteID      string
	PlateHint    string
	PromisedAt   string
	WindowStart  string
	WindowEnd    string
	OrderType    string
	Boxes        string
	AutoDone     bool
	AutoSkipped  string
	AutoPlate    string
	AutoVehicle  string
}

type cosTaskFormFixture struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	calls []cosTaskFormCall

	// 可调行为
	parseStatus    int
	parseOverride  string
	planAvailable  int // >0 时只给前 N 台推荐车辆；0=全部推荐
	planOldArrival bool
	catalogStatus  int

	quoteFn    func(body map[string]any, n int) (int, string)
	dispatchFn func(body map[string]any, n int) (int, string)
	autoFn     func(body map[string]any, n int) (int, string)
	readbackFn func(commitID string, n int) (int, string)

	quoteN      int
	dispatchN   int
	autoN       int
	readbackN   int
	recs        map[string]*cosTaskFormTestRec
	recByCommit map[string]*cosTaskFormTestRec
	recByTask   map[string]*cosTaskFormTestRec
}

func cosTaskFormStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return ""
}

func cosTaskFormTestTravel(km float64) int {
	m := int(math.Ceil(km / 30 * 60))
	if m < 15 {
		m = 15
	}
	return m
}

var cosTaskFormTestSites = map[string]struct {
	Name   string
	KM     float64
	Source string
	Trips  int
}{
	"316FN":   {"顺丰速运（后屯店）", 12.3, "coordinate_estimate", 0},
	"316Z036": {"顺丰速运（永清分店）", 8.8, "coordinate_estimate", 0},
	"316BH":   {"顺丰速运（北昌新苑店）", 15.9, "history_avg", 3},
	"316BE":   {"顺丰速运（东湾分店）", 6.5, "coordinate_estimate", 0},
	"316Z070": {"顺丰速运（杨税务1店）", 21.1, "history_avg", 1},
	"316BG":   {"顺丰速运（固安分店）", 10.2, "coordinate_estimate", 0},
	"316Z065": {"顺丰速运（永清同场营业分店）", 18.4, "coordinate_estimate", 0},
}

func cosTaskFormTestParseJSON(text string) string {
	orig, _ := json.Marshal(text)
	return `{
  "original": ` + string(orig) + `,
  "kind": "multi_station",
  "requests": [
    {"site_code":"316FN","site_name":"顺丰速运（后屯店）","quantity":4,"role":"dest","source_text":"FN4 辆"},
    {"site_code":"316Z036","site_name":"顺丰速运（永清分店）","quantity":3,"role":"dest"},
    {"site_code":"316BH","site_name":"顺丰速运（北昌新苑店）","quantity":3,"role":"dest"},
    {"site_code":"316BE","site_name":"顺丰速运（东湾分店）","quantity":1,"role":"dest"},
    {"site_code":"316Z070","site_name":"顺丰速运（杨税务1店）","quantity":1,"role":"dest"},
    {"site_code":"316BG","site_name":"顺丰速运（固安分店）","quantity":2,"role":"dest"},
    {"site_code":"316Z065","site_name":"顺丰速运（永清同场营业分店）","quantity":1,"role":"dest"}
  ],
  "origin": {"code":"316DA","name":"顺丰速运（花园道店）","city_area":"廊坊"},
  "vehicle_lines": [],
  "unresolved": [],
  "warnings": ["316FN 无历史均距，按坐标估算（非实测）"],
  "note": "测试解析说明"
}`
}

func newCosTaskFormFixture(t *testing.T) *cosTaskFormFixture {
	t.Helper()
	f := &cosTaskFormFixture{
		t:           t,
		recs:        map[string]*cosTaskFormTestRec{},
		recByCommit: map[string]*cosTaskFormTestRec{},
		recByTask:   map[string]*cosTaskFormTestRec{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *cosTaskFormFixture) record(call cosTaskFormCall) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *cosTaskFormFixture) snapshotCalls() []cosTaskFormCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]cosTaskFormCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *cosTaskFormFixture) countCalls(method, suffix string) int {
	n := 0
	for _, c := range f.snapshotCalls() {
		if c.Method == method && strings.HasSuffix(c.Path, suffix) {
			n++
		}
	}
	return n
}

func (f *cosTaskFormFixture) readbackCalls(commitID string) []cosTaskFormCall {
	var out []cosTaskFormCall
	for _, c := range f.snapshotCalls() {
		if c.Method == http.MethodGet && strings.Contains(c.Path, "/transport/dispatches/") && strings.HasSuffix(c.Path, "/"+commitID) {
			out = append(out, c)
		}
	}
	return out
}

func (f *cosTaskFormFixture) countReadbackCalls() int {
	n := 0
	for _, c := range f.snapshotCalls() {
		if c.Method == http.MethodGet && strings.Contains(c.Path, "/transport/dispatches/") {
			n++
		}
	}
	return n
}

func (f *cosTaskFormFixture) callsTo(method, suffix string) []cosTaskFormCall {
	var out []cosTaskFormCall
	for _, c := range f.snapshotCalls() {
		if c.Method == method && strings.HasSuffix(c.Path, suffix) {
			out = append(out, c)
		}
	}
	return out
}

func (f *cosTaskFormFixture) panel(role string) *cosPanel {
	c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-TF-UVD", tenantName: "无人车运营（测试）",
		role: role, roleLabel: "运营", userID: "USR-OPS"}
	return &cosPanel{client: c, prefix: "tft-", section: cosSecInbox}
}

func (f *cosTaskFormFixture) writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	if status <= 0 {
		status = 200
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (f *cosTaskFormFixture) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	path := r.URL.Path
	f.record(cosTaskFormCall{Method: r.Method, Path: path, Body: body, Raw: string(raw)})
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/transport/task-form/catalog"):
		if f.catalogStatus != 0 {
			f.writeJSON(w, f.catalogStatus, `{"code":"CATALOG_FAILED","detail":"站点目录服务暂不可用"}`)
			return
		}
		f.writeJSON(w, 200, cosTaskFormFlowCatalogJSON)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/transport/task-form/parse"):
		text := cosTaskFormStr(body, "text")
		if f.parseStatus >= 400 {
			f.writeJSON(w, f.parseStatus, `{"code":"PARSE_FAILED","detail":"解析服务暂不可用"}`)
			return
		}
		if f.parseOverride != "" {
			f.writeJSON(w, 200, f.parseOverride)
			return
		}
		f.writeJSON(w, 200, cosTaskFormTestParseJSON(text))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/transport/task-form/plan"):
		f.writeJSON(w, 200, f.buildPlanJSON(body))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/transport/quotes"):
		f.mu.Lock()
		f.quoteN++
		n := f.quoteN
		fn := f.quoteFn
		f.mu.Unlock()
		if fn != nil {
			st, b := fn(body, n)
			f.writeJSON(w, st, b)
			return
		}
		st, b := f.defaultQuote(body, n)
		f.writeJSON(w, st, b)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/transport/dispatches"):
		f.mu.Lock()
		f.dispatchN++
		n := f.dispatchN
		fn := f.dispatchFn
		f.mu.Unlock()
		if fn != nil {
			st, b := fn(body, n)
			f.writeJSON(w, st, b)
			return
		}
		st, b := f.defaultDispatch(body, n)
		f.writeJSON(w, st, b)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/transport/auto-dispatch"):
		f.mu.Lock()
		f.autoN++
		n := f.autoN
		fn := f.autoFn
		f.mu.Unlock()
		if fn != nil {
			st, b := fn(body, n)
			f.writeJSON(w, st, b)
			return
		}
		st, b := f.defaultAuto(body, n)
		f.writeJSON(w, st, b)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/transport/dispatches"):
		f.writeJSON(w, 404, `{"detail":"缺少承诺号"}`)
	case r.Method == http.MethodGet && strings.Contains(path, "/transport/dispatches/"):
		id := path[strings.LastIndex(path, "/")+1:]
		f.mu.Lock()
		f.readbackN++
		n := f.readbackN
		fn := f.readbackFn
		f.mu.Unlock()
		if fn != nil {
			st, b := fn(id, n)
			f.writeJSON(w, st, b)
			return
		}
		st, b := f.defaultReadback(id)
		f.writeJSON(w, st, b)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/chat/stream"):
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"普通问答照常回复\",\"model\":\"deepseek-flash\"}}\n\n")
	default:
		f.writeJSON(w, 404, `{"detail":"not found: `+path+`"}`)
	}
}

const cosTaskFormFlowCatalogJSON = `{
  "origin_default": {"code":"316DA","name":"顺丰速运（花园道店）","city_area":"廊坊"},
  "stations": [
    {"code":"316BE","name":"顺丰速运（东湾分店）","city_area":"廊坊","aliases":["BE"],"source":"alias"},
    {"code":"316BG","name":"顺丰速运（固安分店）","city_area":"廊坊","aliases":["BG"],"source":"alias"},
    {"code":"316BH","name":"顺丰速运（北昌新苑店）","city_area":"廊坊","aliases":["BH"],"source":"merged"},
    {"code":"316FN","name":"顺丰速运（后屯店）","city_area":"廊坊","aliases":["FN"],"source":"alias"},
    {"code":"316Z036","name":"顺丰速运（永清分店）","city_area":"廊坊","aliases":["Z036"],"source":"alias"},
    {"code":"316Z065","name":"顺丰速运（永清同场营业分店）","city_area":"廊坊","aliases":["Z065"],"source":"alias","coord_source":"same_name_upstream"},
    {"code":"316Z070","name":"顺丰速运（杨税务1店）","city_area":"廊坊","aliases":["Z070"],"source":"alias"}
  ],
  "models": [
    {"code":"X6","model":"X6","label":"X6","fleet_count":15},
    {"code":"X3","model":"X3","label":"X3","fleet_count":0},
    {"code":"W","model":"W","label":"W","fleet_count":0}
  ],
  "note": "站点目录测试"
}`

func (f *cosTaskFormFixture) buildPlanJSON(body map[string]any) string {
	originCode := cosTaskFormStr(body, "origin")
	model := cosTaskFormStr(body, "vehicle_model")
	departAt := cosTaskFormStr(body, "depart_at")
	if departAt == "" {
		departAt = time.Now().UTC().Format(time.RFC3339)
	}
	departT, _ := time.Parse(time.RFC3339, departAt)
	if f.planOldArrival {
		departAt = "2026-01-01T00:00:00Z"
		departT, _ = time.Parse(time.RFC3339, departAt)
	}
	rows, _ := body["rows"].([]any)
	type unit struct {
		UnitNo         int     `json:"unit_no"`
		DestCode       string  `json:"dest_code"`
		DestName       string  `json:"dest_name"`
		DistanceKM     float64 `json:"distance_km"`
		DistanceSource string  `json:"distance_source"`
		HistoryTrips   int     `json:"history_trips"`
		TravelMinutes  int     `json:"travel_minutes"`
		ArrivalAt      string  `json:"arrival_at"`
		VehicleCode    string  `json:"vehicle_code"`
		PlateNo        string  `json:"plate_no"`
		Verdict        string  `json:"verdict"`
	}
	units := make([]unit, 0)
	total := 0
	for _, r := range rows {
		rm, _ := r.(map[string]any)
		site := cosTaskFormStr(rm, "site")
		qty := 0
		if v, ok := rm["quantity"].(float64); ok {
			qty = int(v)
		}
		meta, ok := cosTaskFormTestSites[site]
		if !ok {
			meta.Name = site
			meta.KM = 10
			meta.Source = "coordinate_estimate"
		}
		travel := cosTaskFormTestTravel(meta.KM)
		for n := 0; n < qty; n++ {
			total++
			units = append(units, unit{
				UnitNo: total, DestCode: site, DestName: meta.Name,
				DistanceKM: meta.KM, DistanceSource: meta.Source, HistoryTrips: meta.Trips,
				TravelMinutes: travel,
				ArrivalAt:     departT.Add(time.Duration(travel) * time.Minute).UTC().Format(time.RFC3339),
				Verdict:       "no_vehicle",
			})
		}
	}
	avail := total
	if avail < 12 {
		avail = 12
	}
	vehicles := make([]map[string]any, 0, avail+3)
	for i := 1; i <= avail; i++ {
		vehicles = append(vehicles, map[string]any{
			"vehicle_code": fmt.Sprintf("X6T%04d", i), "plate_no": fmt.Sprintf("冀A%05d", 10000+i),
			"model": "X6", "status": "online", "db_status": "idle", "today_trips": i % 3,
			"derived_status": "online", "recommended": false, "blocked_reason": "",
		})
	}
	vehicles = append(vehicles,
		map[string]any{"vehicle_code": "X6T9001", "plate_no": "冀A90001", "model": "X6", "status": "online",
			"db_status": "idle", "today_trips": 3, "derived_status": "online", "recommended": false, "blocked_reason": "over_trip_limit"},
		map[string]any{"vehicle_code": "X6T9002", "plate_no": "冀A90002", "model": "X6", "status": "charging",
			"db_status": "offline", "today_trips": 0, "derived_status": "charging", "recommended": false, "blocked_reason": "charging"},
		map[string]any{"vehicle_code": "X6T9003", "plate_no": "冀A90003", "model": "X6", "status": "offline",
			"db_status": "offline", "today_trips": 0, "derived_status": "offline", "recommended": false, "blocked_reason": "offline"},
	)
	recN := total
	if f.planAvailable > 0 && f.planAvailable < recN {
		recN = f.planAvailable
	}
	for i := 0; i < len(units) && i < recN; i++ {
		units[i].VehicleCode = fmt.Sprintf("X6T%04d", i+1)
		units[i].PlateNo = fmt.Sprintf("冀A%05d", 10000+i+1)
		units[i].Verdict = "recommended"
	}
	for i := 0; i < len(vehicles) && i < recN; i++ {
		if vehicles[i]["vehicle_code"] == fmt.Sprintf("X6T%04d", i+1) {
			vehicles[i]["recommended"] = true
		}
	}
	out := map[string]any{
		"origin": map[string]any{"code": originCode, "name": "顺丰速运（花园道店）", "city_area": "廊坊"},
		"model":  model, "depart_at": departAt, "rows": rows, "units": units, "vehicles": vehicles,
		"summary":  map[string]any{"total_units": total, "recommended": recN, "unassigned": total - recN},
		"notes":    []string{"里程上限未假装核对（实时 distance_km 多为空）"},
		"warnings": []string{"测试后端提醒：坐标估算非实测，请核对"},
		"source":   "platform",
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (f *cosTaskFormFixture) defaultQuote(body map[string]any, n int) (int, string) {
	out := map[string]any{
		"id": fmt.Sprintf("QT-%04d", n), "status": "accepted", "currency": "CNY",
		"vehicle": body["vehicle"], "trips": 1, "distance_km": body["distance_km"],
		"route_from": body["route_from"], "route_to": body["route_to"],
		"billable": body["billable"], "total_cents": 12345,
	}
	b, _ := json.Marshal(out)
	return 201, string(b)
}

func (f *cosTaskFormFixture) defaultDispatch(body map[string]any, n int) (int, string) {
	orderNo := cosTaskFormStr(body, "order_no")
	rec := &cosTaskFormTestRec{
		OrderNo: orderNo, CommitmentID: fmt.Sprintf("CMT-%04d", n), TaskID: fmt.Sprintf("TSK-%04d", n),
		QuoteID: cosTaskFormStr(body, "quote_id"), PlateHint: cosTaskFormStr(body, "plate_hint"),
		PromisedAt: cosTaskFormStr(body, "promised_at"), WindowStart: cosTaskFormStr(body, "window_start"),
		WindowEnd: cosTaskFormStr(body, "window_end"), OrderType: cosTaskFormStr(body, "order_type"),
		Boxes: cosTaskFormStr(body, "boxes"),
	}
	f.mu.Lock()
	f.recs[orderNo] = rec
	f.recByCommit[rec.CommitmentID] = rec
	f.recByTask[rec.TaskID] = rec
	f.mu.Unlock()
	out := map[string]any{
		"commitment": map[string]any{"id": rec.CommitmentID, "status": "pending", "promised_at": rec.PromisedAt,
			"external_task_no": orderNo, "window_start_at": rec.WindowStart, "window_end_at": rec.WindowEnd},
		"task": map[string]any{"id": rec.TaskID, "status": "queued", "title": "无人车任务 " + orderNo,
			"context": map[string]any{"plate_hint": rec.PlateHint, "order_no": orderNo}},
		"quote": map[string]any{"id": rec.QuoteID}, "receipts": []any{}, "received": 0,
	}
	b, _ := json.Marshal(out)
	return 201, string(b)
}

func (f *cosTaskFormFixture) defaultAuto(body map[string]any, n int) (int, string) {
	taskID := cosTaskFormStr(body, "task_id")
	f.mu.Lock()
	rec := f.recByTask[taskID]
	f.mu.Unlock()
	if rec == nil {
		return 200, `{"dispatched":[],"skipped":[],"run_id":"ADR-EMPTY"}`
	}
	hint := rec.PlateHint
	if strings.HasPrefix(hint, "X6T9") {
		rec.AutoDone = true
		rec.AutoSkipped = "plate_hint_unavailable"
		out := map[string]any{
			"dispatched": []any{},
			"skipped": []any{map[string]any{"task_id": taskID, "reason": "plate_hint_unavailable",
				"plate_hint": hint, "blocked_by": []any{}}},
			"run_id": "ADR-1",
		}
		b, _ := json.Marshal(out)
		return 200, string(b)
	}
	vehicle := hint
	if vehicle == "" {
		vehicle = "X6T0001"
	}
	plate := strings.Replace(vehicle, "X6T", "冀A", 1)
	rec.AutoDone = true
	rec.AutoPlate = plate
	rec.AutoVehicle = vehicle
	out := map[string]any{
		"dispatched": []any{map[string]any{"task_id": taskID, "vehicle": vehicle, "plate_no": plate}},
		"skipped":    []any{}, "run_id": "ADR-1",
	}
	b, _ := json.Marshal(out)
	return 200, string(b)
}

func (f *cosTaskFormFixture) defaultReadback(commitID string) (int, string) {
	f.mu.Lock()
	rec := f.recByCommit[commitID]
	f.mu.Unlock()
	if rec == nil {
		return 404, `{"code":"COMMITMENT_NOT_FOUND","detail":"承诺不存在"}`
	}
	taskStatus := "queued"
	receipts := []any{}
	received := 0
	actualPlate := ""
	if rec.AutoDone && rec.AutoSkipped == "" {
		taskStatus = "enroute"
		actualPlate = rec.AutoPlate
		receipts = append(receipts, map[string]any{"id": "RCPT-1", "trip_no": 1, "plate_no": rec.AutoPlate,
			"arrived_at": time.Now().UTC().Format(time.RFC3339), "late": false})
		received = 1
	}
	out := map[string]any{
		"commitment": map[string]any{"id": rec.CommitmentID, "status": "in_progress", "promised_at": rec.PromisedAt},
		"task": map[string]any{"id": rec.TaskID, "status": taskStatus,
			"context": map[string]any{"plate_hint": rec.PlateHint, "actual_plate": actualPlate}},
		"quote": nil, "receipts": receipts, "received": received,
	}
	b, _ := json.Marshal(out)
	return 200, string(b)
}

func cosTaskFormTestReset(t *testing.T) {
	t.Helper()
	old := cosTaskFormSt
	t.Cleanup(func() { cosTaskFormSt = old })
	cosTaskFormSt = &cosTaskFormState{billable: true, orderType: cosTaskFormOrderTypeTemp}
}

func cosTaskFormWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

// cosTaskFormWBGlobals 无人车租户的聊天全局态（不拉盛包 work-inbox）。
func cosTaskFormWBGlobals(t *testing.T) (*cosWorkInboxState, *cosWBState) {
	t.Helper()
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
	wi := &cosWorkInboxState{tenant: "TEN-TF-UVD", role: cosUVDChatRoleKey, busy: map[string]bool{}, actErr: map[string]string{}}
	wb := &cosWBState{tenant: "TEN-TF-UVD", roleTenant: "TEN-TF-UVD", rolePinned: true, chat: map[string][]cosWorkChatMsg{}}
	cosWISt, cosWBSt = wi, wb
	return wi, wb
}

func cosTaskFormTestTester(t *testing.T, a *App, panel *cosPanel, width, height int) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(width)).Height(float32(height)).Children(func() {
			a.cosTaskFormOverlay(c, panel, themeLightForTest())
		})
	}, width, height)
	return tt
}

func cosTaskFormSeedForm(t *testing.T, a *App, panel *cosPanel, rows []cosTaskFormRow) *cosTaskFormState {
	t.Helper()
	st := cosTaskFormGet()
	st.tenant = "TEN-TF-UVD"
	st.open = true
	st.origin = "316DA"
	st.billable = true
	st.orderType = cosTaskFormOrderTypeTemp
	st.rows = append([]cosTaskFormRow(nil), rows...)
	a.cosTaskFormLoadCatalog(panel, false)
	cosTaskFormWait(t, "站点目录加载", func() bool {
		return st.catalog != nil && st.catalogLoading == false && st.catalogErr == ""
	})
	if st.vehicleModel == "" {
		t.Fatalf("目录到达后应默认选最大可报价车型，catalog=%+v", st.catalog)
	}
	return st
}

func TestCosTaskFormPlanAndSubmitSequentialFlow(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	f.planOldArrival = true // 预览 ETA 是旧的；提交必须按当前时刻重算
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{{Site: "316FN", Quantity: 2}, {Site: "316BH", Quantity: 1}})
	if st.vehicleModel != "X6" {
		t.Fatalf("默认车型 = %q，want X6", st.vehicleModel)
	}
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if len(st.plan.Units) != 3 || st.plan.Summary.TotalUnits != 3 {
		t.Fatalf("plan units = %d（%+v）", len(st.plan.Units), st.plan.Summary)
	}
	// 预览里的到达时间来自旧 plan（2026-01-01T00:25:00Z 等），
	// 确认阶段的「可能未派」= 指定了 blocked 车 + 不指定 两台。
	batchID := st.batchID
	if len(batchID) != 8 {
		t.Fatalf("batchID = %q", batchID)
	}
	// 车辆选择：#01 保留推荐 X6T0001；#02 指定超限车 X6T9001（默认 auto 返回 plate_hint_unavailable）；
	// #03 不指定，待调车（auto 由后端算法派）
	cosTaskFormSelectVehicle(st, 2, "X6T9001")
	cosTaskFormSelectVehicle(st, 3, "")
	if n := cosTaskFormPossibleUnassigned(st); n != 2 {
		t.Fatalf("可能未派 = %d，want 2", n)
	}
	if !strings.Contains(cosTaskFormSelectedVehicleLine("X6T9001", cosTaskFormVehicleByCode(st.plan, "X6T9001"), true, st.plan.Units[1]), "手动指定") {
		t.Fatalf("手动指定车辆文案应标手动指定")
	}
	// 二次确认入口只进入确认态，不提交
	cosTaskFormConfirmOpen(st)
	if !st.confirming || f.countCalls("POST", "/transport/quotes") != 0 {
		t.Fatalf("点确认建单不应直接提交：confirming=%v quotes=%d", st.confirming, f.countCalls("POST", "/transport/quotes"))
	}
	before := time.Now().Add(-2 * time.Second)
	a.cosTaskFormSubmit(panel, false)
	if !st.submitting {
		t.Fatal("提交应立刻进入 submitting 进度态")
	}
	cosTaskFormWait(t, "逐台提交完成", func() bool {
		return !st.submitting && len(st.results) == 3 && st.results[st.resultOrder[2]].Status != cosTaskFormStatusPending
	})
	after := time.Now().Add(2 * time.Second)

	// 顺序断言：每台的报价 → 建单 → 自动调车 → 回读严格递增，且下一台在第一台回读之后才报价（禁并发）
	calls := f.snapshotCalls()
	idxOf := func(pred func(cosTaskFormCall) bool) int {
		for i, c := range calls {
			if pred(c) {
				return i
			}
		}
		return -1
	}
	dispatches := f.callsTo("POST", "/transport/dispatches")
	if len(dispatches) != 3 {
		t.Fatalf("dispatches 调用数 = %d，want 3", len(dispatches))
	}
	unitOrder := make([]string, 3)
	unitTravel := []int{cosTaskFormTestTravel(12.3), cosTaskFormTestTravel(12.3), cosTaskFormTestTravel(15.9)}
	for i, c := range dispatches {
		orderNo := cosTaskFormStr(c.Body, "order_no")
		unitOrder[i] = orderNo
		wantSuffix := fmt.Sprintf("-%02d", i+1)
		if !strings.HasPrefix(orderNo, "TMP-") || !strings.HasSuffix(orderNo, wantSuffix) || !strings.Contains(orderNo, "-"+batchID+"-") {
			t.Errorf("第 %d 台幂等单号格式不对：%q（batch %s）", i+1, orderNo, batchID)
		}
		if len(orderNo) > 80 {
			t.Errorf("单号超 80 字符：%q", orderNo)
		}
		dIdx := idxOf(func(x cosTaskFormCall) bool {
			return x.Method == "POST" && strings.HasSuffix(x.Path, "/transport/dispatches") && cosTaskFormStr(x.Body, "order_no") == orderNo
		})
		qIdx := -1
		for j := dIdx - 1; j >= 0; j-- {
			if calls[j].Method == "POST" && strings.HasSuffix(calls[j].Path, "/transport/quotes") {
				qIdx = j
				break
			}
		}
		if qIdx < 0 || qIdx > dIdx {
			t.Errorf("第 %d 台没有先报价后建单（quote=%d dispatch=%d）", i+1, qIdx, dIdx)
		}
		// 报价必须用本台所属站点（按顺序：FN, FN, BH）
		qBody := calls[qIdx].Body
		wantTo := "316FN 顺丰速运（后屯店）"
		if i == 2 {
			wantTo = "316BH 顺丰速运（北昌新苑店）"
		}
		if qBody["route_to"] != wantTo || qBody["route_from"] != "316DA 顺丰速运（花园道店）" {
			t.Errorf("第 %d 台报价路由不对：%v → %v", i+1, qBody["route_from"], qBody["route_to"])
		}
		if qBody["vehicle"] != "X6" || qBody["trips"] != float64(1) || qBody["billable"] != true {
			t.Errorf("第 %d 台报价字段不对：%+v", i+1, qBody)
		}
		if _, ok := qBody["customer_id"]; ok {
			t.Errorf("第 %d 台报价不应带 customer_id", i+1)
		}
		// 建单：promised_at/window_end 按提交时刻+行程分钟重算（不沿用旧 plan ETA）
		wantHint := []string{"X6T0001", "X6T9001", ""}[i]
		if got := cosTaskFormStr(c.Body, "plate_hint"); got != wantHint {
			t.Errorf("第 %d 台 plate_hint = %q，want %q", i+1, got, wantHint)
		}
		if got := cosTaskFormStr(c.Body, "role"); got != "operations" {
			t.Errorf("第 %d 台 role = %q", i+1, got)
		}
		if got := cosTaskFormStr(c.Body, "boxes"); got != "1" {
			t.Errorf("第 %d 台 boxes = %q", i+1, got)
		}
		if got := cosTaskFormStr(c.Body, "order_type"); got != "临时需求" {
			t.Errorf("第 %d 台 order_type = %q", i+1, got)
		}
		ws, e1 := time.Parse(time.RFC3339, cosTaskFormStr(c.Body, "window_start"))
		we, e2 := time.Parse(time.RFC3339, cosTaskFormStr(c.Body, "window_end"))
		pr, e3 := time.Parse(time.RFC3339, cosTaskFormStr(c.Body, "promised_at"))
		if e1 != nil || e2 != nil || e3 != nil {
			t.Errorf("第 %d 台时间不是 RFC3339：%v %v %v", i+1, e1, e2, e3)
			continue
		}
		if we.Sub(ws) != time.Duration(unitTravel[i])*time.Minute {
			t.Errorf("第 %d 台到达窗 = %v，want %d 分钟", i+1, we.Sub(ws), unitTravel[i])
		}
		if !pr.Equal(we) {
			t.Errorf("第 %d 台 promised_at 应等于 window_end（%v vs %v）", i+1, pr, we)
		}
		if ws.Before(before) || ws.After(after) {
			t.Errorf("第 %d 台 window_start 应为提交时刻：%v（应落在 %v..%v）", i+1, ws, before, after)
		}
		if cosTaskFormStr(c.Body, "promised_at") == "2026-01-01T00:25:00Z" {
			t.Errorf("第 %d 台沿用了旧 plan 的 arrival", i+1)
		}
		// auto-dispatch：无论是否指定车辆都调用，且在本台 dispatch 之后
		rec := f.recs[orderNo]
		if rec == nil {
			t.Fatalf("第 %d 台 dispatches 未记录", i+1)
		}
		aIdx := idxOf(func(x cosTaskFormCall) bool {
			return x.Method == "POST" && strings.HasSuffix(x.Path, "/transport/auto-dispatch") &&
				cosTaskFormStr(x.Body, "task_id") == rec.TaskID
		})
		if aIdx < dIdx {
			t.Errorf("第 %d 台 auto-dispatch(%d) 应在 dispatch(%d) 之后", i+1, aIdx, dIdx)
		}
		// 回读：GET /transport/dispatches/{commitment_id} 在 auto 之后
		rIdx := idxOf(func(x cosTaskFormCall) bool {
			return x.Method == "GET" && strings.HasSuffix(x.Path, "/transport/dispatches/"+rec.CommitmentID)
		})
		if rIdx < aIdx {
			t.Errorf("第 %d 台回读(%d) 应在 auto-dispatch(%d) 之后", i+1, rIdx, aIdx)
		}
		if i > 0 {
			if dIdx < idxOf(func(x cosTaskFormCall) bool {
				return x.Method == "GET" && strings.HasSuffix(x.Path, "/transport/dispatches/"+f.recs[unitOrder[i-1]].CommitmentID)
			}) {
				t.Errorf("第 %d 台应在第 %d 台回读完成后才开始（存在并发）", i+1, i)
			}
		}
	}
	if f.countCalls("POST", "/transport/quotes") != 3 {
		t.Errorf("报价调用数 = %d，want 3", f.countCalls("POST", "/transport/quotes"))
	}
	if f.countCalls("POST", "/transport/auto-dispatch") != 3 {
		t.Errorf("auto-dispatch 调用数 = %d，want 3（未指定车辆也要调用）", f.countCalls("POST", "/transport/auto-dispatch"))
	}
	if f.countReadbackCalls() != 3 {
		t.Errorf("回读 GET 调用数 = %d，want 3", f.countReadbackCalls())
	}

	// 逐条结果
	r1 := st.results[unitOrder[0]]
	r2 := st.results[unitOrder[1]]
	r3 := st.results[unitOrder[2]]
	if r1 == nil || r2 == nil || r3 == nil {
		t.Fatalf("结果缺失：%+v", st.results)
	}
	if r1.Status != cosTaskFormStatusDispatched || r1.Dispatched == nil || r1.Readback == nil || r1.ReadbackErr != "" {
		t.Errorf("#01 结果不对：%+v", r1)
	}
	if r2.Status != cosTaskFormStatusSkipped || r2.Skipped == nil || r2.Skipped.Reason != "plate_hint_unavailable" || r2.Readback == nil {
		t.Errorf("#02 应为 skipped/plate_hint_unavailable 且有回读：%+v", r2)
	}
	if r3.Status != cosTaskFormStatusDispatched || r3.Dispatched == nil || r3.Dispatched.PlateNo == "" {
		t.Errorf("#03 不指定车辆也应按算法派车并回读：%+v", r3)
	}
	if r1.OrderNo != unitOrder[0] || r2.OrderNo != unitOrder[1] || r3.OrderNo != unitOrder[2] {
		t.Errorf("结果单号应与提交单号一致")
	}
	if r1.CommitmentID == "" || r1.TaskID == "" || r1.QuoteID == "" {
		t.Errorf("#01 缺少 quote/commitment/task id：%+v", r1)
	}

	// 双击防重：同批次再次提交不应新增任何写请求
	quotesBefore := f.countCalls("POST", "/transport/quotes")
	a.cosTaskFormSubmit(panel, false)
	if st.submitErr == "" || !strings.Contains(st.submitErr, "不会重复建单") {
		t.Errorf("同批次再次提交应被拦截并提示，submitErr=%q", st.submitErr)
	}
	if n := f.countCalls("POST", "/transport/quotes"); n != quotesBefore {
		t.Errorf("重复提交不应新增报价调用：%d → %d", quotesBefore, n)
	}
	if st.submittedBatch != batchID {
		t.Errorf("submittedBatch = %q，want %q", st.submittedBatch, batchID)
	}

	// 渲染：结果保留、估算标记、回读/跳过原因都如实显示
	tt := cosTaskFormTestTester(t, a, panel, 1200, 2400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"建单结果", "已处理 3 台", "已建单 · 已预排", "已建单 · 未预排",
		"指定车辆 X6T9001 当前不可用（不换车）", "内部预排车辆：", "回读：", "承诺 CMT-", "回读：承诺 CMT-",
		"提交时重算预计到达", "本批次已提交；要建新一批", "清空结果",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("提交后浮层缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "正在建单") {
		t.Errorf("提交完成后不应还显示正在建单\n%s", texts)
	}
	// 清空结果：结果清空，同时让已提交批次的预览失效（避免同批次重复建单）
	if !strings.Contains(texts, "重试失败项") {
		// 本次无失败项：不应出现重试按钮
	} else {
		t.Errorf("无失败项时不应出现重试按钮\n%s", texts)
	}
	cosTaskFormClearResults(st)
	if len(st.results) != 0 || st.plan != nil || st.submittedBatch != "" {
		t.Errorf("清空结果后状态不对：results=%d plan=%v submittedBatch=%q", len(st.results), st.plan != nil, st.submittedBatch)
	}
}

func TestCosTaskFormConfirmPreviewAndInvalidation(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	f.planAvailable = 12 // 15 台里 12 台有推荐车，3 台 no_vehicle
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{
		{Site: "316FN", Quantity: 4}, {Site: "316Z036", Quantity: 3}, {Site: "316BH", Quantity: 3},
		{Site: "316BE", Quantity: 1}, {Site: "316Z070", Quantity: 1}, {Site: "316BG", Quantity: 2}, {Site: "316Z065", Quantity: 1},
	})
	// 目录搜索：316Z065 / 316BG 能搜到（编码/别名/名称）
	if list := cosTaskFormFilterStations(st.catalog, "Z065", false); len(list) != 1 || list[0].Code != "316Z065" {
		t.Errorf("搜索 Z065 应找到 316Z065：%+v", list)
	}
	if list := cosTaskFormFilterStations(st.catalog, "BG", false); len(list) != 1 || list[0].Code != "316BG" {
		t.Errorf("搜索 BG 应找到 316BG：%+v", list)
	}
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if len(st.plan.Units) != 15 {
		t.Fatalf("units = %d，want 15", len(st.plan.Units))
	}
	unassigned := 0
	for _, u := range st.plan.Units {
		if u.VehicleCode == "" && u.Verdict == "no_vehicle" {
			unassigned++
		}
	}
	if unassigned != 3 {
		t.Fatalf("no_vehicle 台数 = %d，want 3", unassigned)
	}
	tt := cosTaskFormTestTester(t, a, panel, 1300, 3000)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"任务生成单", "预览", "15 台 · X6 · ", "出发", "3 台待排", "待排",
		"里程 · 预计到达", "历史3趟", "估算", "12.3km 估算 · 25分 · ", "10.2km 估算 · 21分 · ",
		"15.9km 历史3趟 · 32分 · ", "21.1km 历史1趟 · 43分 · ",
		"316Z065", "316BG", "改选 #01", "确认建单", "说明 · 1 条提醒",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("预览浮层缺 %q\n%s", want, texts)
		}
	}
	// 默认只留结果与摘要：测算说明、后端提醒/说明和批次号都收起，不占屏。
	for _, hidden := range []string{"推荐车辆来源：", "车辆来源：实时平台车辆", "测试后端提醒", "里程上限未假装核对", "到达时间 = 出发时间", "批次 ", "历史均距（3 趟）", "坐标估算（非实测）", "估算（非实测）"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("测算说明默认应隐藏 %q\n%s", hidden, texts)
		}
	}
	// 点「测算说明」才看到后端原始提醒、说明、来源、公式和批次号；再点收起。
	if err := tt.Click("说明 · 1 条提醒"); err != nil {
		t.Fatalf("点击说明失败：%v", err)
	}
	tt.Frame()
	detailTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起", "车辆来源：实时平台车辆",
		"到达时间 = 出发时间 + 行程（按 30 km/h，最低 15 分钟），由后端测算，不可手填。",
		"说明：里程上限未假装核对（实时 distance_km 多为空）",
		"提醒：测试后端提醒：坐标估算非实测，请核对", "批次 ", "重试沿用同一单号",
	} {
		if !strings.Contains(detailTexts, want) {
			t.Errorf("展开后的测算说明缺 %q\n%s", want, detailTexts)
		}
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点击收起失败：%v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "车辆来源：实时平台车辆") || strings.Contains(texts, "重试沿用同一单号") {
		t.Errorf("收起后测算说明应再次隐藏\n%s", texts)
	}
	// 短表里估算行写「估算」；历史行写「历史N趟」，不能混标成估算。
	sawHistory := false
	for _, line := range tt.Texts() {
		if strings.Contains(line, "km 历史3趟 · ") {
			sawHistory = true
			if strings.Contains(line, "估算") {
				t.Errorf("历史均距行不应被标成估算：%q", line)
			}
		}
	}
	if !sawHistory {
		t.Errorf("没有找到历史均距的短表行\n%s", texts)
	}
	// 到达时间不可手填：不存在「到达时间」输入框/占位符
	for _, tx := range tt.Texts() {
		if tx == "到达时间" || tx == "预计到达" || tx == "输入到达时间" {
			t.Errorf("不应出现到达时间输入框标签：%q", tx)
		}
	}

	// 点确认建单 → 二次确认区（不提交）
	if err := tt.Click("确认建单"); err != nil {
		t.Fatalf("点击确认建单失败：%v\n%s", err, texts)
	}
	tt.Frame()
	if !st.confirming {
		t.Fatal("点确认建单应进入确认区")
	}
	if f.countCalls("POST", "/transport/quotes") != 0 {
		t.Fatal("确认区阶段不应提交")
	}
	ctexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"确认建单", "15 台 · 7 站 · X6 · 临时需求 · ", "可能未预排：3 台",
		"返回修改", "（估算）", "预计到达", "到达时间按提交时重算；估算距离不是实测。",
		"只建单和系统内预排，不会给无人车下发任务。", "01", "316FN", "316BG",
	} {
		if !strings.Contains(ctexts, want) {
			t.Errorf("确认区缺 %q\n%s", want, ctexts)
		}
	}
	for _, gone := range []string{"确认建单并调车", "已自动派车", "自动调车结果：已派车"} {
		if strings.Contains(ctexts, gone) {
			t.Errorf("确认区仍承诺真实调车 %q\n%s", gone, ctexts)
		}
	}
	// 返回修改 → 回到表单，plan 仍在
	if err := tt.Click("返回修改"); err != nil {
		t.Fatalf("点击返回修改失败：%v", err)
	}
	tt.Frame()
	if st.confirming || st.plan == nil {
		t.Fatalf("返回修改后应回到表单且保留预览：confirming=%v plan=%v", st.confirming, st.plan != nil)
	}
	// 改输入（计费）→ 旧 plan 立即失效，确认建单入口消失，必须重新测算
	if err := tt.Click("计费：开"); err != nil {
		t.Fatalf("点击计费开关失败：%v", err)
	}
	tt.Frame()
	if st.plan != nil || st.batchID != "" || st.billable {
		t.Fatalf("改计费后旧 plan 应失效：plan=%v batch=%q billable=%v", st.plan != nil, st.batchID, st.billable)
	}
	after := strings.Join(tt.Texts(), "\n")
	if strings.Contains(after, "确认建单") {
		t.Errorf("预览失效后不应再出现确认建单按钮\n%s", after)
	}
	for _, want := range []string{"计费：关", "测算并生成预览"} {
		if !strings.Contains(after, want) {
			t.Errorf("改计费后缺 %q\n%s", want, after)
		}
	}
	if _, ok := tt.Find("确认建单"); ok {
		t.Errorf("旧预览的确认建单入口应消失")
	}
}

func TestCosTaskFormInputChangesInvalidatePlan(t *testing.T) {
	mk := func() *cosTaskFormState {
		return &cosTaskFormState{
			tenant: "T", origin: "316DA", vehicleModel: "X6", billable: true, orderType: cosTaskFormOrderTypeTemp,
			rows:    []cosTaskFormRow{{Site: "316FN", Quantity: 2}},
			plan:    &cosTaskFormPlanResp{Units: []cosTaskFormUnit{{UnitNo: 1, VehicleCode: "X6T0001"}}},
			batchID: "batch001", selected: map[int]string{1: "X6T0001"}, confirming: true, vehiclePicker: 1,
		}
	}
	muts := []struct {
		name string
		fn   func(*cosTaskFormState)
	}{
		{"起点", func(s *cosTaskFormState) { cosTaskFormSetOrigin(s, "316BG") }},
		{"站点", func(s *cosTaskFormState) { cosTaskFormSetRowSite(s, 0, "316BG") }},
		{"数量+", func(s *cosTaskFormState) { cosTaskFormChangeQty(s, 0, 1) }},
		{"添加终点", func(s *cosTaskFormState) { cosTaskFormAddRow(s) }},
		{"删除终点", func(s *cosTaskFormState) { cosTaskFormRemoveRow(s, 0) }},
		{"车型", func(s *cosTaskFormState) { cosTaskFormSetModel(s, "X3") }},
		{"计费", func(s *cosTaskFormState) { cosTaskFormSetBillable(s, false) }},
		{"单类型", func(s *cosTaskFormState) { cosTaskFormSetOrderType(s, cosTaskFormOrderTypePlan) }},
	}
	for _, m := range muts {
		st := mk()
		m.fn(st)
		if st.plan != nil || st.batchID != "" || st.selected != nil || st.confirming || st.vehiclePicker != 0 {
			t.Errorf("改%s后旧 plan 应失效并清确认/选择：plan=%v batch=%q selected=%v confirming=%v picker=%d",
				m.name, st.plan != nil, st.batchID, st.selected, st.confirming, st.vehiclePicker)
		}
	}
	// 数量夹取 1..20
	st := mk()
	st.rows[0].Quantity = 20
	cosTaskFormChangeQty(st, 0, 1)
	if st.rows[0].Quantity != 20 {
		t.Errorf("数量上限应夹在 20：%d", st.rows[0].Quantity)
	}
	st.rows[0].Quantity = 1
	cosTaskFormChangeQty(st, 0, -1)
	if st.rows[0].Quantity != 1 {
		t.Errorf("数量下限应夹在 1：%d", st.rows[0].Quantity)
	}
	// 改选车辆不让 plan 失效（只是覆盖每台车辆选择）
	st = mk()
	cosTaskFormSelectVehicle(st, 1, "")
	if st.plan == nil || st.batchID == "" {
		t.Errorf("改选车辆不应让已测算预览失效")
	}
	if st.selected[1] != "" {
		t.Errorf("选「不指定」应存空串：%q", st.selected[1])
	}
	// 校验：空站点/超 60 台/超 20 台 不允许测算
	if msg := cosTaskFormValidateForm(&cosTaskFormState{origin: "316DA", vehicleModel: "X6", rows: []cosTaskFormRow{{Site: "", Quantity: 1}}}); !strings.Contains(msg, "还没选") {
		t.Errorf("空站点校验 = %q", msg)
	}
	if msg := cosTaskFormValidateForm(&cosTaskFormState{origin: "316DA", vehicleModel: "X6", rows: []cosTaskFormRow{{Site: "A", Quantity: 20}, {Site: "B", Quantity: 20}, {Site: "C", Quantity: 20}, {Site: "D", Quantity: 1}}}); !strings.Contains(msg, "60") {
		t.Errorf("合计上限校验 = %q", msg)
	}
	if msg := cosTaskFormValidateForm(&cosTaskFormState{origin: "316DA", vehicleModel: "X6", rows: []cosTaskFormRow{{Site: "A", Quantity: 21}}}); !strings.Contains(msg, "1..20") {
		t.Errorf("单站上限校验 = %q", msg)
	}
}

func TestCosTaskFormSubmitFailureSkipConflictReadbackRetry(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{
		{Site: "316FN", Quantity: 1}, {Site: "316Z036", Quantity: 1},
		{Site: "316BH", Quantity: 1}, {Site: "316Z070", Quantity: 1},
	})
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if len(st.plan.Units) != 4 {
		t.Fatalf("units = %d，want 4", len(st.plan.Units))
	}
	// 假后端故障注入：
	//   单元1：报价第一次 500，重试报价成功；
	//   单元2：自动调车 skipped no_vehicle；
	//   单元3：建单返回 409 ORDER_ALREADY_DISPATCHED；
	//   单元4：自动调车 dispatched，但回读第一次 500。
	var orderNos []string
	// 预先按 plan 顺序与日期推算幂等单号（提交当天）
	nowGuess := time.Now()
	for i := 1; i <= 4; i++ {
		orderNos = append(orderNos, cosTaskFormOrderNo(nowGuess, st.batchID, i))
	}
	f.quoteFn = func(body map[string]any, n int) (int, string) {
		if n == 1 {
			return 500, `{"code":"QUOTE_UNAVAILABLE","detail":"报价服务暂不可用"}`
		}
		return f.defaultQuote(body, n)
	}
	f.autoFn = func(body map[string]any, n int) (int, string) {
		taskID := cosTaskFormStr(body, "task_id")
		if n == 1 {
			// 第一台进入 auto-dispatch 的是单元2（单元1 报价失败未建单）
			f.mu.Lock()
			if rec := f.recByTask[taskID]; rec != nil {
				rec.AutoDone = true
				rec.AutoSkipped = "no_vehicle"
			}
			f.mu.Unlock()
			return 200, `{"dispatched":[],"skipped":[{"task_id":"` + taskID + `","reason":"no_vehicle","blocked_by":[]}],"run_id":"ADR-NOV"}`
		}
		return f.defaultAuto(body, n)
	}
	f.dispatchFn = func(body map[string]any, n int) (int, string) {
		// 第二台进入 dispatches 的是单元3（单元1 报价失败未建单）
		if n == 2 {
			orderNo := cosTaskFormStr(body, "order_no")
			return 409, `{"code":"ORDER_ALREADY_DISPATCHED","detail":"客户单号 ` + orderNo + ` 已派过车（承诺 CMT-OLD），不要重复派。"}`
		}
		return f.defaultDispatch(body, n)
	}
	f.readbackFn = func(commitID string, n int) (int, string) {
		// 第一次回读是单元2（成功）；第二次是单元4（失败）；重试时第三次是单元4 重读（成功）
		if n == 2 {
			return 500, `{"code":"READBACK_FAILED","detail":"回读服务暂不可用"}`
		}
		return f.defaultReadback(commitID)
	}

	a.cosTaskFormSubmit(panel, false)
	cosTaskFormWait(t, "首轮提交完成", func() bool {
		return !st.submitting && len(st.results) == 4 && st.progressDone == 4
	})
	// 单号以实际提交为准（跨午夜极端情况用实际请求单号对齐结果）
	dispatches := f.callsTo("POST", "/transport/dispatches")
	if len(dispatches) != 3 {
		t.Fatalf("首轮 dispatches 调用数 = %d，want 3（单元1 报价失败未建单）", len(dispatches))
	}
	order1 := orderNos[0]
	order2 := cosTaskFormStr(dispatches[0].Body, "order_no")
	order3 := cosTaskFormStr(dispatches[1].Body, "order_no")
	order4 := cosTaskFormStr(dispatches[2].Body, "order_no")
	r1, r2, r3, r4 := st.results[order1], st.results[order2], st.results[order3], st.results[order4]
	if r1 == nil || r2 == nil || r3 == nil || r4 == nil {
		t.Fatalf("结果单号与预期不一致：%v", st.resultOrder)
	}
	if r1.Status != cosTaskFormStatusFailed || !strings.Contains(r1.Err, "报价失败") || !strings.Contains(r1.Err, "QUOTE_UNAVAILABLE") || r1.QuoteID != "" {
		t.Errorf("单元1 应报价失败且可重试：%+v", r1)
	}
	if r2.Status != cosTaskFormStatusSkipped || r2.Skipped == nil || r2.Skipped.Reason != "no_vehicle" || r2.Readback == nil || r2.ReadbackErr != "" {
		t.Errorf("单元2 应 skipped no_vehicle 并回读成功：%+v", r2)
	}
	if r3.Status != cosTaskFormStatusConflict || !r3.Conflict || r3.CommitmentID != "" || !strings.Contains(r3.Err, "ORDER_ALREADY_DISPATCHED") {
		t.Errorf("单元3 应 409 单号已存在且不报成功：%+v", r3)
	}
	if r4.Status != cosTaskFormStatusDispatched || r4.Dispatched == nil || r4.ReadbackErr == "" || r4.Readback != nil {
		t.Errorf("单元4 应已派车但回读失败如实记录：%+v", r4)
	}
	// 单条失败不中止：单元2/3/4 都实际调用过；单元3 不应触发 auto/回读
	if f.countCalls("POST", "/transport/quotes") != 4 {
		t.Errorf("首轮报价调用数 = %d，want 4", f.countCalls("POST", "/transport/quotes"))
	}
	if f.countCalls("POST", "/transport/auto-dispatch") != 2 {
		t.Errorf("首轮 auto 调用数 = %d，want 2（单元2 跳过 + 单元4）", f.countCalls("POST", "/transport/auto-dispatch"))
	}
	if f.countReadbackCalls() != 2 {
		t.Errorf("首轮回读调用数 = %d，want 2（单元2 + 单元4 失败）", f.countReadbackCalls())
	}
	if r3.CommitmentID != "" || len(f.readbackCalls("CMT-0002")) != 0 {
		t.Errorf("409 的单元3 不应有承诺/回读")
	}

	// 渲染：失败原因/跳过中文原因/409 文案/回读失败/重试按钮（只有单元1+单元4 可重试）
	tt := cosTaskFormTestTester(t, a, panel, 1300, 3000)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"失败原因：报价失败：", "QUOTE_UNAVAILABLE", "幂等单号：" + order1,
		"当前没有合适车辆（不硬排）", "（no_vehicle）", "已建单 · 未预排",
		"单号已存在（未重复提交）", "ORDER_ALREADY_DISPATCHED",
		"已建单，回读失败：", "READBACK_FAILED", "重试失败项（2）",
		"内部预排车辆：", "仅建单并系统内预排，不会给无人车下发任务。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("首轮结果缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "成功派车") || strings.Contains(texts, "已派车：1") {
		t.Errorf("skipped/409 不应被写成成功\n%s", texts)
	}
	retryUnits := cosTaskFormRetryUnits(st)
	if len(retryUnits) != 2 {
		t.Fatalf("可重试 = %d，want 2（单元1 失败 + 单元4 回读失败）", len(retryUnits))
	}
	retrySet := map[string]bool{}
	for _, u := range retryUnits {
		retrySet[u.OrderNo] = true
	}
	if !retrySet[order1] || !retrySet[order4] || retrySet[order2] || retrySet[order3] {
		t.Errorf("重试范围不对：%v", retrySet)
	}

	// 重试：只补失败/未完成项，已成功（单元2）和 409（单元3）不重跑，单号不变
	a.cosTaskFormSubmit(panel, true)
	cosTaskFormWait(t, "重试完成", func() bool {
		r1b := st.results[order1]
		r4b := st.results[order4]
		return !st.submitting && r1b != nil && r1b.Status == cosTaskFormStatusDispatched &&
			r4b != nil && r4b.ReadbackErr == "" && r4b.Readback != nil
	})
	if got := f.countCalls("POST", "/transport/quotes"); got != 5 {
		t.Errorf("重试后报价调用数 = %d，want 5（只补单元1）", got)
	}
	if got := f.countCalls("POST", "/transport/dispatches"); got != 4 {
		t.Errorf("重试后 dispatches 调用数 = %d，want 4（只补单元1；409 单元3 不重提）", got)
	}
	if got := f.countCalls("POST", "/transport/auto-dispatch"); got != 3 {
		t.Errorf("重试后 auto 调用数 = %d，want 3（只补单元1；单元4 只补回读）", got)
	}
	if got := f.countReadbackCalls(); got != 4 {
		t.Errorf("重试后回读调用数 = %d，want 4（单元1 + 单元4 重读；单元2 不重读）", got)
	}
	// 单元1 重试 dispatch 的单号必须与首轮失败时一致（幂等）
	ds := f.callsTo("POST", "/transport/dispatches")
	if len(ds) >= 4 {
		if got := cosTaskFormStr(ds[3].Body, "order_no"); got != order1 {
			t.Errorf("单元1 重试单号 = %q，want %q（必须稳定）", got, order1)
		}
	}
	// 已成功的单元2 没有被重新调用 quote/auto
	if q := f.callsTo("POST", "/transport/quotes"); len(q) >= 5 {
		for _, c := range q[4:] {
			if strings.Contains(cosTaskFormStr(c.Body, "route_to"), "316Z036") {
				t.Errorf("已成功的单元2（Z036）不应在重试中被重新报价")
			}
		}
	}
	r1b := st.results[order1]
	r4b := st.results[order4]
	if r1b.Status != cosTaskFormStatusDispatched || r1b.Readback == nil || r1b.ReadbackErr != "" {
		t.Errorf("单元1 重试后应已派车并回读成功：%+v", r1b)
	}
	if r4b.Status != cosTaskFormStatusDispatched || r4b.Readback == nil || r4b.ReadbackErr != "" {
		t.Errorf("单元4 重试后回读应成功：%+v", r4b)
	}
	if r2b := st.results[order2]; r2b.Status != cosTaskFormStatusSkipped || r2b.Readback == nil {
		t.Errorf("已 skipped 的单元2 不应被重跑/改写：%+v", r2b)
	}
	if r3b := st.results[order3]; r3b.Status != cosTaskFormStatusConflict || !r3b.Conflict {
		t.Errorf("409 单元3 不应被重试改写：%+v", r3b)
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已处理 4 台：已预排 2 · 未预排 1 · 预排未完成 0 · 失败 0 · 单号冲突 1", "单号已存在（未重复提交）"} {
		if !strings.Contains(after, want) {
			t.Errorf("重试后结果缺 %q\n%s", want, after)
		}
	}
	if _, ok := tt.Find("重试失败项（2）"); ok {
		t.Errorf("全部可重试项完成后不应再出现重试按钮")
	}
}
