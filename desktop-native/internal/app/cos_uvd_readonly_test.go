package app

// UP0-04 无人车只读闭环守卫测试：跨日待卸 / 查单 / 任务详情（只读）。
// 覆盖：日期窗口/分组/中文映射纯函数；只读 GET 契约与旧后端 404/403/422/502 降级；
// 分页加载更多/查单过滤/详情打开；渲染四态（加载/空/错/有数据）+ 详情全字段 + 窄屏；
// 只读证明（源码与客户端不含任何写方法/确认卸货写口）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosUVDWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("cosUVDWaitFor 超时")
}

// ---- 纯函数 ----

func TestCosUVDReadonlyWindowAndLabels(t *testing.T) {
	today := "2027-01-01"
	cases := map[string][2]string{
		"3d":        {"2026-12-30", "2027-01-01"},
		"7d":        {"2026-12-26", "2027-01-01"},
		"yesterday": {"2026-12-31", "2026-12-31"},
		"today":     {"2027-01-01", "2027-01-01"},
		"":          {"2026-12-30", "2027-01-01"},
	}
	for preset, want := range cases {
		from, to := cosUVDReadonlyWindow(preset, today)
		if from != want[0] || to != want[1] {
			t.Fatalf("window(%q)=%s~%s want %s~%s", preset, from, to, want[0], want[1])
		}
	}
	if l := cosUVDReadonlyDateLabel("2027-01-01", today); l != "今日 2027-01-01" {
		t.Fatalf("today label=%q", l)
	}
	if l := cosUVDReadonlyDateLabel("2026-12-31", today); l != "昨日 2026-12-31" {
		t.Fatalf("yesterday label=%q", l)
	}
	if l := cosUVDReadonlyDateLabel("2026-12-30", today); l != "前日 2026-12-30" {
		t.Fatalf("day-before label=%q", l)
	}
	if l := cosUVDReadonlyDateLabel("2026-12-25", today); l != "2026-12-25" {
		t.Fatalf("older label=%q", l)
	}
	// 状态中文词典覆盖 9 态（settled/abnormal 不落英文）
	for raw, want := range map[string]string{
		"planned": "待发车", "dispatched": "已发车", "enroute": "在途", "arrived": "已到站",
		"unloaded": "已卸货", "completed": "已完成", "settled": "已结算", "cancelled": "已取消",
		"abnormal": "异常", "": "—", "weird": "weird",
	} {
		if got := cosUVDStatusCN(raw); got != want {
			t.Fatalf("statusCN(%q)=%q want %q", raw, got, want)
		}
	}
	// 整合兼容：cosUVDStatusCN 委托 UP0-02 单源（别名/空白同口径，不再维护平行词典）。
	for _, alias := range []string{"canceled", " Arrived ", "weird_backend", ""} {
		if got, want := cosUVDStatusCN(alias), cosUVDTaskStatusLabel(alias); got != want {
			t.Fatalf("cosUVDStatusCN(%q)=%q 与单源 cosUVDTaskStatusLabel=%q 不一致", alias, got, want)
		}
	}
	if got := cosUVDTimeText("2026-12-31 10:20:30"); got != "12-31 10:20" {
		t.Fatalf("timeText=%q", got)
	}
	if got := cosUVDTimeText("2026-12-31T10:20:30+08:00"); got != "12-31 10:20" {
		t.Fatalf("timeText rfc3339=%q", got)
	}
	if got := cosUVDTimeText("不是时间"); got != "不是时间" {
		t.Fatalf("timeText raw=%q", got)
	}
	m90 := 90.0
	m30 := 30.0
	x90 := cosPlatformPendingUnload{WaitingMinutes: &m90}
	x30 := cosPlatformPendingUnload{WaitingMinutes: &m30}
	xNil := cosPlatformPendingUnload{}
	if got := cosUVDPendingWaitingText(x90, 60); !strings.Contains(got, "已等待 90 分钟") || !strings.Contains(got, "超 60 分钟") {
		t.Fatalf("waiting90=%q", got)
	}
	if got := cosUVDPendingWaitingText(x30, 60); got != "已等待 30 分钟" {
		t.Fatalf("waiting30=%q", got)
	}
	if got := cosUVDPendingWaitingText(xNil, 60); got != "缺到站时间" {
		t.Fatalf("waitingNil=%q", got)
	}
	if cosUVDFloatText(nil) != "—" || cosUVDFloatText(&m90) != "90" {
		t.Fatal("floatText mismatch")
	}
	if cosUVDAnyInt(float64(1001)) != 1001 || cosUVDAnyText(float64(1001)) != "1001" || cosUVDAnyText(nil) != "" {
		t.Fatal("any helpers mismatch")
	}
	// 分组：日期倒序 + 同组保持后端顺序
	groups := cosUVDGroupPendingByDate([]cosPlatformPendingUnload{
		{TaskNo: "Y1", TaskDate: "2026-12-31"},
		{TaskNo: "T1", TaskDate: "2027-01-01"},
		{TaskNo: "T2", TaskDate: "2027-01-01"},
		{TaskNo: "B1", TaskDate: "2026-12-30"},
		{TaskNo: "X", TaskDate: ""},
	}, today)
	if len(groups) != 4 || groups[0].Date != "2027-01-01" || groups[3].Date != "日期未知" {
		t.Fatalf("groups=%+v", groups)
	}
	if len(groups[0].Items) != 2 || groups[0].Items[0].TaskNo != "T1" || groups[0].Label != "今日 2027-01-01" {
		t.Fatalf("today group=%+v", groups[0])
	}
	// payload 摘要不丢字段名且限长
	if b := cosUVDPayloadBrief(map[string]any{"note": "补确认", "actor": "ops-1"}); !strings.Contains(b, "补确认") || !strings.Contains(b, "ops-1") {
		t.Fatalf("payload brief=%q", b)
	}
	if b := cosUVDPayloadBrief(nil); b != "" {
		t.Fatalf("nil payload=%q", b)
	}
}

// ---- 客户端只读契约（GET only + 错误分类） ----

func TestCosUVDReadonlyClientOnlyGetAndErrorKinds(t *testing.T) {
	var mu sync.Mutex
	var reqs []string
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.RequestURI())
		m := mode
		mu.Unlock()
		if r.Method != http.MethodGet {
			t.Errorf("只读客户端只应发 GET，收到 %s %s", r.Method, r.URL.Path)
			w.WriteHeader(405)
			return
		}
		if m == "old404" {
			w.WriteHeader(404)
			return
		}
		if m == "task404" {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"TASK_NOT_FOUND","detail":"平台未找到该任务（task_id=999）","request_id":"r1"}`)
			return
		}
		if m == "forbidden" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"detail":"UNMANNED_TENANT_REQUIRED: 无人车平台数据仅限无人车租户读取"}`)
			return
		}
		if m == "invalid" {
			w.WriteHeader(422)
			fmt.Fprint(w, `{"code":"PARAM_INVALID","detail":"limit 需在 1–200 之间（收到：999）","request_id":"r2"}`)
			return
		}
		if m == "platform502" {
			w.WriteHeader(502)
			fmt.Fprint(w, `{"code":"PLATFORM_UNAVAILABLE","detail":"平台读取失败（3 天均不可用）","request_id":"r3"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/platform/pending-unloads"):
			fmt.Fprint(w, `{"read_only":true,"source":"platform live","from":"2026-12-30","to":"2027-01-01","total":1,"returned":1,"limit":20,"offset":0,"has_more":false,"thresholds":{"unload_wait_minutes":60},"counts_by_day":{"2026-12-31":1},"items":[{"kind":"pending_unload","task_id":301,"task_no":"DP-301","confirm_task_id":301,"confirm_task_no":"DP-301","task_date":"2026-12-31","plate_no":"鲁B301","origin":"A","dest":"B","status":"arrived","status_label":"已到站","arrived_at":"2026-12-31 08:00:00","waiting_minutes":90,"proxy":true,"proxy_why":"有货单","severity":"error","text":"已到站待卸"}],"warnings":[]}`)
		case strings.HasSuffix(r.URL.Path, "/platform/tasks"):
			fmt.Fprint(w, `{"read_only":true,"source":"platform live","mode":"default","day":"","from":"2026-12-30","to":"2027-01-01","total":1,"returned":1,"limit":20,"offset":0,"has_more":false,"counts":{"arrived":1},"effective_counts":{"completed":1},"items":[{"task_id":301,"task_no":"DP-301","task_date":"2026-12-31","status":"arrived","effective_status":"completed","status_label":"已到站","effective_status_label":"已完成","canonical_status":"completed","canonical_status_label":"已完成","plate_no":"鲁B301","origin":"A","dest":"B","pending_unload":true}],"warnings":[]}`)
		default:
			fmt.Fprint(w, `{"read_only":true,"detail_source":"platform_detail","task":{"task_id":301,"task_no":"DP-301","raw_status":"arrived","raw_status_label":"已到站"},"timeline":[],"evidence":{"count":0,"items":[]},"missing_fields":[],"warnings":[]}`)
		}
	}))
	defer srv.Close()
	c := &cosClient{tenant: "TEN-RO", base: srv.URL, hc: srv.Client()}

	d, err := c.platformPendingUnloads("2026-12-30", "2027-01-01", 20, 0)
	if err != nil {
		t.Fatalf("pending unloads: %v", err)
	}
	if d.Total != 1 || len(d.Items) != 1 || d.Items[0].TaskNo != "DP-301" || d.Items[0].WaitingMinutes == nil || *d.Items[0].WaitingMinutes != 90 {
		t.Fatalf("pending decode=%+v", d)
	}
	if d.Items[0].Proxy != true || d.Items[0].StatusLabel != "已到站" {
		t.Fatalf("pending item decode=%+v", d.Items[0])
	}
	q, err := c.platformTasksQuery(cosTaskQueryOpts{Q: "DP-301", Status: "arrived", From: "2026-12-30", To: "2027-01-01", Limit: 20, Offset: 0})
	if err != nil || q.Total != 1 || len(q.Items) != 1 || !q.Items[0].PendingUnload || q.Items[0].EffectiveStatusLabel != "已完成" {
		t.Fatalf("query decode=%+v err=%v", q, err)
	}
	det, err := c.platformTaskDetail(301, "2026-12-31")
	if err != nil || det.Task.TaskNo != "DP-301" || det.Task.RawStatusLabel != "已到站" {
		t.Fatalf("detail decode=%+v err=%v", det, err)
	}
	mu.Lock()
	gotReqs := append([]string(nil), reqs...)
	mu.Unlock()
	if len(gotReqs) != 3 {
		t.Fatalf("reqs=%v", gotReqs)
	}
	for _, rq := range gotReqs {
		if !strings.HasPrefix(rq, "GET /v1/tenants/TEN-RO/platform/") {
			t.Fatalf("unexpected request %q", rq)
		}
	}
	for _, want := range []string{"from=2026-12-30", "to=2027-01-01", "limit=20"} {
		if !strings.Contains(gotReqs[0], want) {
			t.Fatalf("pending query params missing %q: %q", want, gotReqs[0])
		}
	}
	joined := strings.Join(gotReqs, "\n")
	for _, want := range []string{"q=DP-301", "status=arrived", "from=2026-12-30", "to=2027-01-01", "limit=20",
		"/platform/tasks/301?day=2026-12-31"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("requests missing %q:\n%s", want, joined)
		}
	}

	setMode := func(m string) {
		mu.Lock()
		mode = m
		mu.Unlock()
	}
	// 旧后端 404（无 RFC7807 code）→ 可识别降级
	setMode("old404")
	_, err = c.platformPendingUnloads("2026-12-30", "2027-01-01", 20, 0)
	if err == nil || !cosUVDErrIsOldBackend(err) || cosUVDErrStatus(err) != 404 {
		t.Fatalf("old backend err=%v", err)
	}
	if txt := cosUVDErrText(err, "跨日待卸"); !strings.Contains(txt, "暂不可用（HTTP 404") {
		t.Fatalf("old backend text=%q", txt)
	}
	// 任务不存在 404（带 code）→ 不是旧后端，给平台中文 detail
	setMode("task404")
	_, err = c.platformTaskDetail(999, "")
	if err == nil || cosUVDErrIsOldBackend(err) || cosUVDErrStatus(err) != 404 {
		t.Fatalf("task404 err=%v", err)
	}
	if txt := cosUVDErrText(err, "任务详情"); !strings.Contains(txt, "平台未找到该任务") {
		t.Fatalf("task404 text=%q", txt)
	}
	// 403 → 无权限中文
	setMode("forbidden")
	_, err = c.platformTasksQuery(cosTaskQueryOpts{Limit: 20})
	if err == nil || cosUVDErrStatus(err) != 403 {
		t.Fatalf("forbidden err=%v", err)
	}
	if txt := cosUVDErrText(err, "查单"); !strings.Contains(txt, "无权限") || !strings.Contains(txt, "仅无人车租户可读") {
		t.Fatalf("forbidden text=%q", txt)
	}
	// 422 → 中文 detail 直出
	setMode("invalid")
	_, err = c.platformPendingUnloads("", "", 999, 0)
	if txt := cosUVDErrText(err, "跨日待卸"); !strings.Contains(txt, "limit 需在 1–200 之间") {
		t.Fatalf("invalid text=%q", txt)
	}
	// 502 → 中文 + 可重试
	setMode("platform502")
	_, err = c.platformPendingUnloads("", "", 0, 0)
	if txt := cosUVDErrText(err, "跨日待卸"); !strings.Contains(txt, "平台读取失败") {
		t.Fatalf("502 text=%q", txt)
	}
	// 整合兼容（UP0-11）：诊断原文保留 HTTP 状态/RFC7807 code/request_id，供 cosErrRefLine/cosHumanTraceID
	// 在独立行与「复制诊断信息」里使用；主文案仍走 cosUVDErrText（中文人话）。
	diag := cosUVDErrDiagRaw(err)
	if !strings.Contains(diag, "HTTP 502") || !strings.Contains(diag, `"request_id":"r3"`) {
		t.Fatalf("502 diag raw=%q", diag)
	}
	if ref := cosErrRefLine(diag); !strings.Contains(ref, "HTTP 502") || !strings.Contains(ref, "PLATFORM_UNAVAILABLE") || !strings.Contains(ref, "追踪号 r3") {
		t.Fatalf("502 diag ref=%q", ref)
	}
	if !cosUXErrRetryable(diag) {
		t.Fatalf("502 应可重试：diag=%q", diag)
	}
}

// ---- 状态流：只读拉取 / 分页 / 查单 / 详情 ----

func cosUVDTestPanel(srv *httptest.Server, role string) *cosPanel {
	return &cosPanel{client: &cosClient{tenant: "TEN-RO", tenantName: "无人车运营台账", role: role, base: srv.URL, hc: srv.Client()}}
}

func TestCosUVDReadonlyStateFetchPaginationAndDetail(t *testing.T) {
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	st := cosUVDReadonlyGet()
	var mu sync.Mutex
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("非 GET：%s %s", r.Method, r.URL.Path)
		}
		mu.Lock()
		reqs = append(reqs, r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/platform/pending-unloads"):
			off := r.URL.Query().Get("offset")
			if off == "20" {
				items := make([]map[string]any, 5)
				for i := 0; i < 5; i++ {
					items[i] = map[string]any{"task_id": 100 + 20 + i, "task_no": fmt.Sprintf("DP-P-%d", 20+i), "task_date": "2026-12-31", "status": "arrived"}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"read_only": true, "from": "2026-12-30", "to": "2027-01-01", "total": 25, "returned": 5,
					"limit": 20, "offset": 20, "has_more": false, "items": items,
					"counts_by_day": map[string]int{"2026-12-31": 25}, "thresholds": map[string]float64{"unload_wait_minutes": 60},
				})
				return
			}
			items := make([]map[string]any, 20)
			for i := 0; i < 20; i++ {
				items[i] = map[string]any{"task_id": 100 + i, "task_no": fmt.Sprintf("DP-P-%d", i), "task_date": "2027-01-01", "status": "arrived", "waiting_minutes": float64(90 - i)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"read_only": true, "from": "2026-12-30", "to": "2027-01-01", "total": 25, "returned": 20,
				"limit": 20, "offset": 0, "has_more": true, "items": items,
				"counts_by_day": map[string]int{"2027-01-01": 20, "2026-12-31": 5}, "thresholds": map[string]float64{"unload_wait_minutes": 60},
			})
		case strings.HasSuffix(r.URL.Path, "/platform/tasks"):
			if r.URL.Query().Get("offset") == "20" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"read_only": true, "from": "2026-12-30", "to": "2027-01-01", "total": 21, "returned": 1,
					"limit": 20, "offset": 20, "has_more": false,
					"items": []map[string]any{{"task_id": 121, "task_no": "DP-Q-20", "task_date": "2026-12-31", "status": "arrived"}},
				})
				return
			}
			items := make([]map[string]any, 20)
			for i := 0; i < 20; i++ {
				items[i] = map[string]any{"task_id": 101 + i, "task_no": fmt.Sprintf("DP-Q-%d", i), "task_date": "2027-01-01", "status": "arrived", "pending_unload": i == 0}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"read_only": true, "from": "2026-12-30", "to": "2027-01-01", "total": 21, "returned": 20,
				"limit": 20, "offset": 0, "has_more": true, "items": items,
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"read_only": true, "detail_source": "platform_detail",
				"task":     map[string]any{"task_id": 501, "task_no": "DP-501", "task_date": "2026-12-31", "raw_status": "arrived", "raw_status_label": "已到站", "effective_status": "completed", "effective_status_label": "已完成", "canonical_status": "completed", "canonical_status_label": "已完成"},
				"timeline": []map[string]any{{"at": "2026-12-31 10:00:00", "kind": "task_field", "key": "arrived_at", "label": "到站"}},
				"evidence": map[string]any{"count": 0, "items": []any{}}, "missing_fields": []any{}, "warnings": []any{},
			})
		}
	}))
	defer srv.Close()

	a := &App{}
	s := cosUVDTestPanel(srv, "viewer")

	// 跨日待卸：首页 20 条 + 加载更多 5 条（不再截断 12）
	a.cosUVDReadonlyLoadPending(s, true)
	cosUVDWaitFor(t, func() bool { return st.pendLoaded && st.pendData != nil })
	if st.pendErr != nil || st.pendData.Total != 25 || len(st.pendData.Items) != 20 || !st.pendData.HasMore {
		t.Fatalf("pending first page: err=%v data=%+v", st.pendErr, st.pendData)
	}
	a.cosUVDReadonlyLoadPendingMore(s)
	cosUVDWaitFor(t, func() bool { return !st.pendMore && len(st.pendData.Items) == 25 })
	if st.pendData.HasMore || st.pendData.Total != 25 {
		t.Fatalf("pending more: %+v", st.pendData)
	}
	// 查单：带 q/status，加载更多合并去重
	st.searchQ, st.searchStatus = "DP-Q", "arrived"
	a.cosUVDReadonlyRunSearch(s, false)
	cosUVDWaitFor(t, func() bool { return st.searchLoaded && !st.searchLoading })
	if st.searchErr != nil || st.searchData == nil || st.searchData.Total != 21 || len(st.searchData.Items) != 20 || !st.searchData.HasMore {
		t.Fatalf("search first page: err=%v data=%+v", st.searchErr, st.searchData)
	}
	a.cosUVDReadonlyRunSearch(s, true)
	cosUVDWaitFor(t, func() bool { return !st.searchMore && st.searchData != nil && len(st.searchData.Items) == 21 })
	if st.searchData.HasMore {
		t.Fatalf("search more has_more should be false: %+v", st.searchData)
	}
	// 详情：day 传入、切到详情页、只读
	prevData := st.detailData
	_ = prevData
	a.cosUVDReadonlyOpenDetail(s, 501, "2026-12-31", cosUVDReadonlyTabQuery)
	cosUVDWaitFor(t, func() bool { return !st.detailLoading && (st.detailData != nil || st.detailErr != nil) })
	if st.detailErr != nil || st.detailData == nil || st.detailData.Task.TaskNo != "DP-501" {
		t.Fatalf("detail load: err=%v data=%+v", st.detailErr, st.detailData)
	}
	if st.tab != cosUVDReadonlyTabDet || st.detailFrom != cosUVDReadonlyTabQuery {
		t.Fatalf("detail tab state: %+v", st)
	}
	mu.Lock()
	all := strings.Join(reqs, "\n")
	mu.Unlock()
	from3d, to3d := cosUVDReadonlyWindow("3d", cosOpsToday())
	for _, want := range []string{
		"from=" + from3d, "to=" + to3d, "limit=20", // default 3d window（按今天算，不写死日期）
		"offset=20", "q=DP-Q", "status=arrived",
		"/platform/tasks/501?day=2026-12-31",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("requests missing %q:\n%s", want, all)
		}
	}
}

// ---- 渲染四态 + 详情 + 窄屏 ----

func cosUVDRenderCard(t *testing.T, w int, h int, role string, setup func(st *cosUVDReadonlyState), fn func(tt *ui.Tester, a *App, s *cosPanel)) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	st := cosUVDReadonlyGet()
	setup(st)
	st.tenant = "TEN-RO"
	a := New()
	s := &cosPanel{client: &cosClient{tenant: "TEN-RO", tenantName: "无人车运营台账", role: role}}
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosUVDReadonlyCard(c, s, a.palette(c))
	}, w, h)
	tt.SetScale(2)
	tt.Frame()
	fn(tt, a, s)
}

func cosUVDTestPendingItems(n int, date string) []cosPlatformPendingUnload {
	out := make([]cosPlatformPendingUnload, 0, n)
	for i := 0; i < n; i++ {
		w := float64(90 - i)
		out = append(out, cosPlatformPendingUnload{
			Kind: "pending_unload", TaskID: float64(200 + i), TaskNo: fmt.Sprintf("DP-PEND-%02d", i),
			ConfirmTaskID: float64(200 + i), TaskDate: date, PlateNo: "鲁B20001T",
			Origin: "起点A", Dest: "终点B", Status: "arrived", StatusLabel: "已到站",
			ArrivedAt: date + " 08:00:00", WaitingMinutes: &w,
			Proxy: i == 0, Severity: func() string {
				if i == 0 {
					return "error"
				}
				return "warning"
			}(),
			Text: fmt.Sprintf("车辆 鲁B20001T 任务 DP-PEND-%02d 已到站待卸", i),
		})
	}
	return out
}

func TestCosUVDReadonlyCardPendingStatesAndNoTruncation(t *testing.T) {
	today := cosOpsToday()
	win3From, win3To := cosUVDReadonlyWindow("3d", today)
	yestFrom, _ := cosUVDReadonlyWindow("yesterday", today)
	// 有数据：13 条（>12）跨今日/昨日/前日分组；不再截断 12 条；等待超 60 标红；代点徽标
	items := append(cosUVDTestPendingItems(13, today), cosPlatformPendingUnload{
		Kind: "pending_unload", TaskID: float64(900), TaskNo: "DP-YEST", TaskDate: yestFrom,
		Status: "completed", StatusLabel: "已完成", ArrivedAt: "", WaitingMinutes: nil, Severity: "warning",
	}, cosPlatformPendingUnload{
		Kind: "pending_unload", TaskID: float64(901), TaskNo: "DP-PREV", TaskDate: win3From,
		PlateNo: "鲁B900", Origin: "A", Dest: "B", Status: "arrived", StatusLabel: "已到站", WaitingMinutes: fptr(120), Severity: "error",
	})
	cosUVDRenderCard(t, 480, 1600, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendData = &cosPlatformPendingUnloads{
			ReadOnly: true, From: win3From, To: win3To,
			Total: 15, Returned: 15, Limit: 20, Offset: 0, HasMore: false,
			Items: items,
		}
		st.pendData.Thresholds.UnloadWaitMinutes = 60
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"跨日待卸 / 查单 / 详情（只读）", "共 15 条待卸 · 已显示 15 条",
			"今日 " + today + " · 13 条", "昨日 ", "前日 ",
			"DP-PEND-00", "DP-PEND-12", "已等待 90 分钟（超 60 分钟）", "有货单代点", "缺到站时间",
			"已显示全部 15 条（分页上限 200/页；不截断 12 条）",
			"详情", "复制单号",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("pending render missing %q\n%s", want, texts)
			}
		}
		// 只读卡不出现写按钮标签（确认卸货/派车/改车/保存由源码守卫 + 本段按钮标签断言）
		for _, forbidden := range []string{"派车", "改车", "保存"} {
			if strings.Contains(texts, forbidden) {
				t.Fatalf("只读卡不应渲染写操作 %q：%s", forbidden, texts)
			}
		}
	})

	// 加载态
	cosUVDRenderCard(t, 480, 700, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoading = true
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("跨日待卸 / 查单 / 详情（只读）") {
			t.Fatalf("loading render missing title: %v", tt.Texts())
		}
	})

	// 空态
	cosUVDRenderCard(t, 480, 700, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendData = &cosPlatformPendingUnloads{ReadOnly: true, From: today, To: today, Total: 0, Limit: 20}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("所选日期范围内没有待卸任务（到站未卸，或已完成缺卸货确认；已卸货/OP- 空车不计）。") {
			t.Fatalf("empty state missing: %v", tt.Texts())
		}
		if !tt.HasText("这里只能查看，不能直接确认卸货；请回到上方「报警 / 装卸确认」卡，由负责人或运营核对后确认。") {
			t.Fatalf("empty readonly hint missing: %v", tt.Texts())
		}
	})

	// 旧后端 404 降级：明示未部署、不提重试、不崩
	cosUVDRenderCard(t, 480, 700, "owner", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendErr = &cosUVDReadErr{Status: 404, Label: "跨日待卸"}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "跨日待卸暂不可用（服务端未部署该只读接口）") ||
			!strings.Contains(texts, "今日运营其余模块不受影响") {
			t.Fatalf("old backend degrade missing:\n%s", texts)
		}
		if tt.HasText("重试") {
			t.Fatalf("old backend 404 should not show retry: %s", texts)
		}
	})

	// 平台 502：中文错误 + 重试按钮
	cosUVDRenderCard(t, 480, 700, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendErr = &cosUVDReadErr{Status: 502, Label: "跨日待卸", Code: "PLATFORM_UNAVAILABLE", Detail: "平台读取失败（3 天均不可用）"}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "平台读取失败（3 天均不可用）") || !strings.Contains(texts, "重试") {
			t.Fatalf("502 error/retry missing:\n%s", texts)
		}
	})

	// 403 无权限：中文提示 + 说明，不给重试；诊断行保留 RFC7807 code/request_id 可复制（UP0-11）
	t.Cleanup(func() { cosUXCopyNote = "" })
	cosUVDRenderCard(t, 480, 700, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendErr = &cosUVDReadErr{Status: 403, Label: "跨日待卸", Detail: "仅无人车租户可读（租户数据隔离）",
			Raw: `{"code":"UNMANNED_TENANT_REQUIRED","detail":"仅无人车租户可读（租户数据隔离）","request_id":"REQ-RO-403"}`}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "仅无人车租户可读（租户数据隔离）（无权限，HTTP 403）") ||
			!strings.Contains(texts, "owner/ops/viewer 均可只读") {
			t.Fatalf("403 state missing:\n%s", texts)
		}
		if !strings.Contains(texts, "追踪号 REQ-RO-403") || !strings.Contains(texts, "复制诊断信息") {
			t.Fatalf("403 诊断行缺失（UP0-11）：\n%s", texts)
		}
		if tt.HasText("重试") {
			t.Fatalf("403 should not show retry: %s", texts)
		}
		if err := tt.Click("复制诊断信息"); err != nil {
			t.Fatalf("点复制诊断信息: %v", err)
		}
		tt.Frame()
		if got := tt.Clipboard(); !strings.Contains(got, "HTTP 403") || !strings.Contains(got, "UNMANNED_TENANT_REQUIRED") || !strings.Contains(got, "REQ-RO-403") {
			t.Fatalf("403 复制诊断信息应保留 HTTP/code/request_id：%q", got)
		}
	})

	// 窄屏 360：能渲染、换行不崩
	cosUVDRenderCard(t, 360, 900, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendData = &cosPlatformPendingUnloads{
			ReadOnly: true, From: today, To: today, Total: 2, Returned: 2, Limit: 20,
			Items: []cosPlatformPendingUnload{
				{TaskNo: "DP-NARROW-1", TaskDate: today, Status: "arrived", StatusLabel: "已到站", WaitingMinutes: fptr(75), Severity: "error", Proxy: true, Origin: "一个很长很长的起点站名字", Dest: "一个很长很长的终点站名字"},
				{TaskNo: "DP-NARROW-2", TaskDate: today, Status: "completed", StatusLabel: "已完成", Severity: "warning"},
			},
		}
		st.pendData.Thresholds.UnloadWaitMinutes = 60
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("DP-NARROW-1") || !tt.HasText("DP-NARROW-2") {
			t.Fatalf("narrow render missing rows: %v", tt.Texts())
		}
	})
}

func TestCosUVDReadonlyCardSearchAndDetailRender(t *testing.T) {
	today := cosOpsToday()
	winFrom, _ := cosUVDReadonlyWindow("3d", today)
	// 查单页：有结果（含待卸徽标）
	cosUVDRenderCard(t, 480, 1100, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabQuery
		st.searchLoaded = true
		st.searchQ = "鲁B12345"
		st.searchData = &cosPlatformTasksQueryResp{
			ReadOnly: true, From: winFrom, To: today, Total: 1, Returned: 1, HasMore: false,
			Items: []cosPlatformQueryTask{{
				TaskID: 301, TaskNo: "DP-261231-777", TaskDate: today, Status: "arrived", EffectiveStatus: "arrived",
				StatusLabel: "已到站", EffectiveStatusLabel: "已到站", PlateNo: "鲁B12345T",
				Origin: "起点A", Dest: "终点B", PlannedDepartAt: today + " 09:00:00", PendingUnload: true,
			}},
		}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"匹配 1 条 · 已显示 1 条", "DP-261231-777", "DP-261231-777", "已到站", "待卸", "鲁B12345T",
			"起点A → 终点B", "计划发车", "详情", "复制单号", "已显示全部 1 条",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("search render missing %q\n%s", want, texts)
			}
		}
	})

	// 查单空态
	cosUVDRenderCard(t, 480, 700, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabQuery
		st.searchLoaded = true
		st.searchData = &cosPlatformTasksQueryResp{From: today, To: today, Total: 0, Returned: 0}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("没有匹配的任务（窗口 " + today + " ~ " + today + "）。可换关键词/状态，或把日期范围切到近7天。") {
			t.Fatalf("search empty missing: %v", tt.Texts())
		}
	})

	// 详情：完整字段（源状态+规范映射/报警基础/车辆站点计费/时间线/证据/mission/回执/缺失字段/警告降级）
	detail := cosTaskDetailResp{
		ReadOnly: true, DetailSource: "platform_detail",
		Task: cosTaskDetailTask{
			TaskID: 501, TaskNo: "DP-261231-501", TaskDate: today,
			RawStatus: "arrived", RawStatusLabel: "已到站", EffectiveStatus: "completed",
			EffectiveStatusLabel: "已完成", CanonicalStatus: "completed", CanonicalStatusLabel: "已完成",
			SourceChannel: "excel", TaskType: "normal", TaskMode: "scheduled", CustomerName: "顺丰",
			Remark: "易碎",
		},
		Vehicle: cosTaskDetailVehicle{
			PlateNo: "鲁B55501T", VehicleCode: "V502", AssignedVehicleCode: "V501",
			ActualVehicleCode: "V502", PlanPlateNo: "鲁B55500T", Swapped: true,
			Live: &cosTaskDetailLiveVehicle{Code: "V502", PlateNo: "鲁B55501T", Status: "online", Online: true, BatteryPercent: fptr(9.5)},
		},
		Sites:   cosTaskDetailSites{Origin: "起点A", Dest: "终点B", RouteCode: "R-501"},
		Billing: cosTaskDetailBilling{Billing: 1, EstimatedFare: fptr(18.8), PricingRuleCode: "PR-501", ActualDistanceKM: fptr(12.3)},
		PendingUnload: &cosPlatformPendingUnload{
			TaskNo: "DP-261231-501", Status: "arrived", StatusLabel: "已到站", WaitingMinutes: fptr(90), Severity: "error", Proxy: true,
		},
		Timeline: []cosTaskDetailTimelineItem{
			{At: "2026-12-31 09:00:00", Kind: "task_field", Key: "planned_depart_at", Label: "计划发车", Planned: true},
			{At: "2026-12-31 09:10:00", Kind: "task_field", Key: "arrived_at", Label: "到站"},
			{At: "2026-12-31 09:30:00", Kind: "platform_event", EventType: "transition", EventTypeLabel: "状态变更", FromStatusLabel: "在途", ToStatusLabel: "已到站", Operator: "sync"},
			{At: "2026-12-31 10:00:00", Kind: "platform_event", EventType: "confirm_unload", EventTypeLabel: "确认卸货", Operator: "ops-1", Payload: map[string]any{"note": "补确认", "actor": "ops-1"}},
		},
		Evidence: cosTaskDetailEvidence{
			Source: "platform_task_proof", Count: 1, URLNote: "平台交付凭证只返回 file_uuid 引用，不提供可访问 URL",
			Items: []cosTaskDetailProof{{ProofType: "photo", ProofTypeLabel: "抓拍", Source: "qr_unload", FileUUID: "uuid-photo-1", ConfirmedAt: "2026-12-31 09:20:00", Actor: "sf-1", Data: map[string]any{"door": 1}}},
		},
		Mission: map[string]any{"mission_sub_id": 88, "mission_status": 3},
		Receipt: cosTaskDetailReceipt{
			Source: "platform_readonly", ArrivedAt: "2026-12-31 09:10:00", CompletedAt: "2026-12-31 10:10:00",
			ConfirmEvent: &cosTaskDetailConfirmEvent{EventType: "confirm_unload", EventTypeLabel: "确认卸货", At: "2026-12-31 10:00:00", Operator: "ops-1", Payload: map[string]any{"note": "补确认"}},
			Note:         "只读回执：来自平台任务行时间戳与事件；本接口不提交/不改写任何状态。",
		},
		MissingFields: []cosTaskDetailMissingField{
			{Field: "matched_mission_id", Note: "平台未提供"},
			{Field: "source_version", Note: "平台未提供"},
			{Field: "stops", Note: "平台未提供结构化经停（仅 route_code 与起终点）"},
		},
		Warnings: []string{"平台交付凭证读取失败：proofs 503"},
	}
	detail.Alerts.Thresholds.LowBatteryPct = 15
	detail.Alerts.Thresholds.TaskDelayMinutes = 10
	detail.Alerts.Thresholds.UnloadWaitMinutes = 60
	detail.Alerts.PendingUnload = detail.PendingUnload
	detail.Alerts.TaskDelay = &cosTaskDetailDelayAlert{Text: "任务 DP-261231-501 已过计划发车 25 分钟仍未发车（鲁B55501T）"}
	detail.Alerts.VehicleLowBattery = &cosTaskDetailBatteryAlert{Text: "车辆 鲁B55501T 电量 9.5%（阈值 15%），建议关注"}

	cosUVDRenderCard(t, 480, 2600, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 501
		st.detailDay = today
		st.detailFrom = cosUVDReadonlyTabPend
		st.detailData = &detail
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"DP-261231-501", "生效 已完成", "源 已到站", "规范 已完成",
			"源状态 arrived（已到站）", "生效状态 completed（已完成）", "规范 completed（已完成）",
			"① 报警基础（与无人车报警同阈值，只读）", "待卸：已等待 90 分钟（超 60 分钟）（超时，有货单代点）",
			"延误：任务 DP-261231-501 已过计划发车 25 分钟仍未发车", "低电：车辆 鲁B55501T 电量 9.5%",
			"阈值：低电<15% · 任务延误>10 分钟 · 待卸等待>60 分钟",
			"② 车辆 / 站点 / 计费", "鲁B55501T", "换过车（分派 V501 → 实跑 V502）", "车辆当前快照：在线 · 电量 9.5%",
			"起点A → 终点B · 线路 R-501", "计费 billing=1（顺丰收费） · 估价 ¥18.80 · 规则 PR-501 · 实跑 12.3 km",
			"来源 excel · 类型 normal · 模式 scheduled · 客户 顺丰", "备注：易碎",
			"③ 时间线（4 条，源状态事件 + 任务时间戳）", "计划发车（计划）", "状态变更（在途 → 已到站） · 操作人 sync",
			"确认卸货 · 操作人 ops-1", "补确认",
			"④ 交付凭证 / 证据（1 条）", "抓拍", "引用 uuid-photo-1", "复制证据引用", "平台交付凭证只返回 file_uuid 引用",
			"⑤ 关联 mission", "mission_sub_id", "⑥ 回执（只读摘要，不是写回执）", "最近确认事件：确认卸货",
			"只读回执：来自平台任务行时间戳与事件", "⑦ 平台未提供字段（不编造）", "matched_mission_id：平台未提供",
			"stops：平台未提供结构化经停", "读取警告（逐项降级，不编造）", "平台交付凭证读取失败：proofs 503",
			"返回列表", "刷新", "复制单号", "复制任务ID",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("detail render missing %q\n%s", want, texts)
			}
		}
		// 详情只读：不出现派车/改车/保存等写操作按钮（“确认卸货”只作为时间线事件标签出现，不是按钮）
		for _, forbidden := range []string{"派车", "改车", "保存"} {
			if strings.Contains(texts, forbidden) {
				t.Fatalf("detail render must be read-only, found %q:\n%s", forbidden, texts)
			}
		}
	})

	// 详情：旧后端 404 降级 / TASK_NOT_FOUND / list_fallback 警告
	cosUVDRenderCard(t, 480, 700, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 501
		st.detailErr = &cosUVDReadErr{Status: 404, Label: "任务详情"}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("任务详情暂不可用（服务端未部署该只读接口）") {
			t.Fatalf("detail old backend degrade missing: %v", tt.Texts())
		}
	})
	cosUVDRenderCard(t, 480, 700, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 999
		st.detailErr = &cosUVDReadErr{Status: 404, Label: "任务详情", Code: "TASK_NOT_FOUND", Detail: "平台未找到该任务（task_id=999）"}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "平台未找到该任务（task_id=999）") || !strings.Contains(texts, "可返回列表重新选择任务") {
			t.Fatalf("task-not-found missing:\n%s", texts)
		}
	})
	fallback := detail
	fallback.DetailSource = "list_fallback"
	cosUVDRenderCard(t, 480, 1600, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 501
		st.detailData = &fallback
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if !tt.HasText("平台详情接口不可用，已降级为当日任务列表行（事件时间线/凭证可能不完整，见警告）。") {
			t.Fatalf("fallback warning missing: %v", tt.Texts())
		}
	})
}

func TestCosUVDReadonlyClickDetailCopyAndSearchButton(t *testing.T) {
	today := cosOpsToday()
	// 单行待卸：点「详情」→ 切详情页并记录 id/day；点「复制单号」→ copyNote 记录
	cosUVDRenderCard(t, 480, 900, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabPend
		st.pendLoaded = true
		st.pendData = &cosPlatformPendingUnloads{
			ReadOnly: true, From: today, To: today, Total: 1, Returned: 1, Limit: 20,
			Items: []cosPlatformPendingUnload{{
				TaskID: float64(777), TaskNo: "DP-CLICK-777", TaskDate: today, Status: "arrived",
				StatusLabel: "已到站", WaitingMinutes: fptr(20), Severity: "warning", Origin: "A", Dest: "B",
			}},
		}
		st.pendData.Thresholds.UnloadWaitMinutes = 60
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		if err := tt.Click("复制单号"); err != nil {
			t.Fatalf("click 复制单号: %v", err)
		}
		tt.Frame()
		st := cosUVDReadonlyGet()
		if st.copyNote != "已复制：DP-CLICK-777" {
			t.Fatalf("copyNote=%q", st.copyNote)
		}
		if err := tt.Click("详情"); err != nil {
			t.Fatalf("click 详情: %v", err)
		}
		tt.Frame()
		st = cosUVDReadonlyGet()
		if st.tab != cosUVDReadonlyTabDet || st.detailID != 777 || st.detailDay != today || st.detailFrom != cosUVDReadonlyTabPend {
			t.Fatalf("detail state after click: tab=%q id=%d day=%q from=%q", st.tab, st.detailID, st.detailDay, st.detailFrom)
		}
		// hc=nil → 明确中文错误（未登录/未登录态），不崩
		if st.detailErr == nil || !strings.Contains(cosUVDErrText(st.detailErr, "任务详情"), "未登录") {
			t.Fatalf("detailErr=%v", st.detailErr)
		}
	})

	// 查单：点「查单」按钮触发只读 GET（httptest），结果回填状态
	var mu sync.Mutex
	var hits int
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		gotQuery = r.URL.RawQuery
		mu.Unlock()
		if r.Method != http.MethodGet {
			t.Errorf("查单 must be GET, got %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"read_only":true,"from":"2026-12-30","to":"2027-01-01","total":1,"returned":1,"has_more":false,"items":[{"task_id":888,"task_no":"DP-SEARCH-888","task_date":"2027-01-01","status":"arrived","status_label":"已到站","effective_status_label":"已到站"}]}`)
	}))
	defer srv.Close()
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	st := cosUVDReadonlyGet()
	st.tenant = "TEN-RO"
	st.tab = cosUVDReadonlyTabQuery
	st.searchLoaded = true // 不让首帧自动查；点按钮再查
	st.searchQ = "DP-SEARCH-888"
	a := New()
	s := cosUVDTestPanel(srv, "ops")
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosUVDReadonlyCard(c, s, a.palette(c))
	}, 480, 900)
	tt.SetScale(2)
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索: %v", err)
	}
	cosUVDWaitFor(t, func() bool { return st.searchLoaded && !st.searchLoading && st.searchData != nil })
	mu.Lock()
	h := hits
	gq := gotQuery
	mu.Unlock()
	if h != 1 || !strings.Contains(gq, "q=DP-SEARCH-888") || !strings.Contains(gq, "limit=20") {
		t.Fatalf("查单 request hits=%d query=%q", h, gq)
	}
	tt.Frame()
	if !tt.HasText("DP-SEARCH-888") {
		t.Fatalf("查单 result not rendered: %v", tt.Texts())
	}
}

// ---- 只读证明 / 集成守卫 ----

func TestCosUVDReadonlySourceHasNoWritePaths(t *testing.T) {
	files := []string{"cos_uvd_readonly.go", "cos_uvd_readonly_view.go"}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		src := string(b)
		for _, forbidden := range []string{
			"http.MethodPost", "http.MethodPut", "http.MethodPatch", "http.MethodDelete",
			`"/confirm-unload"`, "c.do(\"POST\"", "c.do(\"PUT\"", "c.do(\"PATCH\"", "c.do(\"DELETE\"",
			"confirmUnload(", "cosOpsAlertsConfirmUnload(",
		} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s 含写路径标记 %q（UP0-04 必须纯只读）", f, forbidden)
			}
		}
	}
	// 视图里不得渲染写操作按钮标签
	vb, _ := os.ReadFile("cos_uvd_readonly_view.go")
	view := string(vb)
	for _, label := range []string{`Label: "确认卸货"`, `Label: "派车"`, `Label: "改车"`, `Label: "保存"`} {
		if strings.Contains(view, label) {
			t.Fatalf("视图含写按钮 %q", label)
		}
	}
	// 只读调用必须走 GET（客户端只调用一次 http.MethodGet / c.do）
	cb, _ := os.ReadFile("cos_uvd_readonly.go")
	if !strings.Contains(string(cb), "http.MethodGet") || !strings.Contains(string(cb), `"/platform/pending-unloads"`) ||
		!strings.Contains(string(cb), `"/platform/tasks"`) || !strings.Contains(string(cb), `"/platform/tasks/%d"`) {
		t.Fatal("只读客户端缺少预期 GET 端点")
	}
	// 已挂到今日运营主内容（右栏今日运营模块）
	bb, _ := os.ReadFile("cos_unmanned_brief.go")
	if !strings.Contains(string(bb), "a.cosUVDReadonlyCard(c, s, p)") {
		t.Fatal("今日运营未挂载 cosUVDReadonlyCard")
	}
}

// ---- 竞态守卫（评审 A1/A2）：乱序响应/加载中切条件/load-more 与新一轮查询互不覆盖 ----

func TestCosUVDReadonlyDetailOutOfOrderResponseDiscarded(t *testing.T) {
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-RO/platform/tasks/501":
			time.Sleep(150 * time.Millisecond)
			fmt.Fprint(w, `{"read_only":true,"task":{"task_id":501,"task_no":"DP-501","raw_status":"arrived","raw_status_label":"已到站"},"timeline":[],"evidence":{"count":0,"items":[]},"missing_fields":[],"warnings":[]}`)
		case "/v1/tenants/TEN-RO/platform/tasks/502":
			time.Sleep(10 * time.Millisecond)
			fmt.Fprint(w, `{"read_only":true,"task":{"task_id":502,"task_no":"DP-502","raw_status":"enroute","raw_status_label":"在途"},"timeline":[],"evidence":{"count":0,"items":[]},"missing_fields":[],"warnings":[]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	a := &App{}
	s := cosUVDTestPanel(srv, "ops")
	s.client.tenant = "TEN-RO"
	st := cosUVDReadonlyGet()

	a.cosUVDReadonlyOpenDetail(s, 501, "2027-01-01", cosUVDReadonlyTabPend)
	time.Sleep(10 * time.Millisecond)
	a.cosUVDReadonlyOpenDetail(s, 502, "2027-01-01", cosUVDReadonlyTabPend)
	cosUVDWaitFor(t, func() bool { return !st.detailLoading && st.detailData != nil })
	if st.detailID != 502 || st.detailData.Task.TaskID != 502 || st.detailData.Task.TaskNo != "DP-502" {
		t.Fatalf("新详情应优先：detailID=%d data=%+v", st.detailID, st.detailData.Task)
	}
	// 等 501 慢响应回来，必须被丢弃（不覆盖 502）
	time.Sleep(220 * time.Millisecond)
	if st.detailID != 502 || st.detailData == nil || st.detailData.Task.TaskID != 502 || st.detailData.Task.TaskNo != "DP-502" {
		t.Fatalf("旧详情覆盖了新详情：detailID=%d data=%+v", st.detailID, st.detailData)
	}
	if st.detailErr != nil {
		t.Fatalf("详情不应报错：%v", st.detailErr)
	}
}

func TestCosUVDReadonlyPendingWindowSwitchDuringLoadNotDropped(t *testing.T) {
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	today := cosOpsToday()
	from3, _ := cosUVDReadonlyWindow("3d", today)
	from7, _ := cosUVDReadonlyWindow("7d", today)
	var mu sync.Mutex
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		from := r.URL.Query().Get("from")
		to := r.URL.Query().Get("to")
		mu.Lock()
		reqs = append(reqs, r.URL.RequestURI())
		mu.Unlock()
		if from == from3 {
			time.Sleep(120 * time.Millisecond)
			fmt.Fprintf(w, `{"read_only":true,"from":%q,"to":%q,"total":1,"returned":1,"limit":20,"has_more":false,"items":[{"task_id":1,"task_no":"DP-3D","task_date":%q,"status":"arrived"}]}`, from3, to, today)
			return
		}
		if from == from7 {
			time.Sleep(10 * time.Millisecond)
			fmt.Fprintf(w, `{"read_only":true,"from":%q,"to":%q,"total":1,"returned":1,"limit":20,"has_more":false,"items":[{"task_id":2,"task_no":"DP-7D","task_date":%q,"status":"arrived"}]}`, from7, to, today)
			return
		}
		w.WriteHeader(400)
	}))
	defer srv.Close()
	a := &App{}
	s := cosUVDTestPanel(srv, "owner")
	st := cosUVDReadonlyGet()
	st.tenant = "TEN-RO"
	st.pendWindow = "3d"

	a.cosUVDReadonlyLoadPending(s, true)
	time.Sleep(10 * time.Millisecond)
	// 加载中切到 7 天：必须立即按新窗口发请求，而不是被 pendLoading 丢弃
	st.pendWindow = "7d"
	a.cosUVDReadonlyLoadPending(s, true)
	cosUVDWaitFor(t, func() bool { return st.pendLoaded && !st.pendLoading })
	if st.pendData == nil || st.pendData.From != from7 || st.pendData.To != today {
		t.Fatalf("切窗口后数据应是 7d：got %+v", st.pendData)
	}
	if len(st.pendData.Items) != 1 || st.pendData.Items[0].TaskNo != "DP-7D" {
		t.Fatalf("切窗口后应显示 7d 结果：%+v", st.pendData.Items)
	}
	// 3d 慢响应迟到：不得覆盖 7d
	time.Sleep(200 * time.Millisecond)
	if st.pendData == nil || st.pendData.From != from7 || len(st.pendData.Items) != 1 || st.pendData.Items[0].TaskNo != "DP-7D" {
		t.Fatalf("旧窗口响应覆盖了新窗口：%+v", st.pendData)
	}
	mu.Lock()
	n := len(reqs)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("切窗口应发 2 次请求（3d/7d 各一），实际 %d: %v", n, reqs)
	}
}

func TestCosUVDReadonlySearchCondSwitchAndMoreInvalidatedByNewQuery(t *testing.T) {
	t.Cleanup(func() { cosUVDReadonlyResetForTenant("") })
	cosUVDReadonlyResetForTenant("TEN-RO")
	today := cosOpsToday()
	from3, to3 := cosUVDReadonlyWindow("3d", today)
	var mu sync.Mutex
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		mu.Lock()
		reqs = append(reqs, r.URL.RequestURI())
		mu.Unlock()
		switch q.Get("q") {
		case "ARRIVED":
			// 条件切换：旧条件慢响应
			time.Sleep(120 * time.Millisecond)
			fmt.Fprintf(w, `{"read_only":true,"from":%q,"to":%q,"total":1,"returned":1,"has_more":false,"items":[{"task_id":11,"task_no":"DP-ARRIVED","task_date":%q,"status":"arrived"}]}`, from3, to3, today)
			return
		case "PLANNED":
			time.Sleep(10 * time.Millisecond)
			fmt.Fprintf(w, `{"read_only":true,"from":%q,"to":%q,"total":1,"returned":1,"has_more":false,"items":[{"task_id":12,"task_no":"DP-PLANNED","task_date":%q,"status":"planned"}]}`, from3, to3, today)
			return
		case "OLD":
			if q.Get("offset") == "20" {
				time.Sleep(120 * time.Millisecond)
				fmt.Fprint(w, `{"read_only":true,"from":"2026-12-30","to":"2027-01-01","total":21,"returned":1,"has_more":false,"items":[{"task_id":21,"task_no":"DP-OLD-MORE","task_date":"2026-12-31","status":"arrived"}]}`)
				return
			}
			items := make([]string, 0, 20)
			for i := 0; i < 20; i++ {
				items = append(items, fmt.Sprintf(`{"task_id":%d,"task_no":"DP-OLD-%d","task_date":"2026-12-31","status":"arrived"}`, i+1, i+1))
			}
			fmt.Fprintf(w, `{"read_only":true,"from":"2026-12-30","to":"2027-01-01","total":21,"returned":20,"has_more":true,"items":[%s]}`, strings.Join(items, ","))
			return
		case "NEW":
			time.Sleep(10 * time.Millisecond)
			fmt.Fprint(w, `{"read_only":true,"from":"2026-12-30","to":"2027-01-01","total":1,"returned":1,"has_more":false,"items":[{"task_id":99,"task_no":"DP-NEW","task_date":"2027-01-01","status":"planned"}]}`)
			return
		}
		w.WriteHeader(400)
	}))
	defer srv.Close()
	a := &App{}
	s := cosUVDTestPanel(srv, "viewer")
	st := cosUVDReadonlyGet()
	st.tenant = "TEN-RO"

	// ① 查单加载中切状态条件：旧条件慢响应不覆盖新条件
	st.searchQ = "ARRIVED"
	a.cosUVDReadonlyRunSearch(s, false)
	time.Sleep(10 * time.Millisecond)
	st.searchQ = "PLANNED"
	a.cosUVDReadonlyRunSearch(s, false) // 加载中仍应发新请求
	cosUVDWaitFor(t, func() bool { return st.searchLoaded && !st.searchLoading })
	if st.searchData == nil || len(st.searchData.Items) != 1 || st.searchData.Items[0].TaskNo != "DP-PLANNED" {
		t.Fatalf("切条件后应显示新结果：%+v", st.searchData)
	}
	time.Sleep(200 * time.Millisecond)
	if st.searchData == nil || len(st.searchData.Items) != 1 || st.searchData.Items[0].TaskNo != "DP-PLANNED" {
		t.Fatalf("旧条件响应覆盖了新条件：%+v", st.searchData)
	}
	mu.Lock()
	if len(reqs) != 2 {
		mu.Unlock()
		t.Fatalf("切条件应发 2 次请求，实际 %v", reqs)
	}
	mu.Unlock()

	// ② load-more 在途时发起新一轮查询：旧页 2 迟到不得写回新结果
	st.searchQ = "OLD"
	st.searchStatus = ""
	a.cosUVDReadonlyRunSearch(s, false)
	cosUVDWaitFor(t, func() bool { return st.searchLoaded && !st.searchLoading && st.searchData != nil })
	if len(st.searchData.Items) != 20 || !st.searchData.HasMore {
		t.Fatalf("OLD 首页状态错：%+v", st.searchData)
	}
	a.cosUVDReadonlyRunSearch(s, true) // 慢 load-more（120ms）
	time.Sleep(10 * time.Millisecond)
	st.searchQ = "NEW"
	a.cosUVDReadonlyRunSearch(s, false) // 快新查询（10ms）
	cosUVDWaitFor(t, func() bool {
		return !st.searchLoading && st.searchData != nil && len(st.searchData.Items) == 1 && st.searchData.Items[0].TaskNo == "DP-NEW"
	})
	time.Sleep(200 * time.Millisecond) // 等 OLD 的 load-more 迟到
	if st.searchData == nil || len(st.searchData.Items) != 1 || st.searchData.Items[0].TaskNo != "DP-NEW" || st.searchData.Total != 1 || st.searchData.HasMore {
		t.Fatalf("旧 load-more 覆盖了新查询：%+v", st.searchData)
	}
	if st.searchMore {
		t.Fatal("旧 load-more 迟到不应把 searchMore 留成 true")
	}
}
