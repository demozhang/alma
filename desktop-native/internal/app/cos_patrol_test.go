package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosPatrolPtr64(v int64) *int64 { return &v }

func cosPatrolResetState(t *testing.T, st *cosPatrolState) {
	t.Helper()
	old := cosPatrolSt
	cosPatrolSt = st
	t.Cleanup(func() { cosPatrolSt = old })
}

// ① 导航/右栏/路由权限：无人车导航与右栏均含「巡检」，owner/ops 可写、viewer 只读。
func TestCosPatrolNavAndPermission(t *testing.T) {
	uvd := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-U", tenantName: "无人车运营台账"}}
	nav := cosNavList(uvd)
	found := false
	for _, e := range nav {
		if e.sec == cosSecPatrol {
			found = true
			if e.label != "巡检" {
				t.Errorf("巡检导航 label = %q, want 巡检", e.label)
			}
		}
	}
	if !found {
		t.Fatal("无人车导航缺「巡检」入口")
	}
	def := cosUVDRightTabBySec(cosSecPatrol)
	if def == nil || def.label != "巡检" {
		t.Fatalf("无人车右栏缺巡检模块：%+v", def)
	}
	if got := cosUVDRightActiveTab(&cosPanel{section: cosSecPatrol}); got != cosSecPatrol {
		t.Errorf("巡检 section 的右栏 active tab = %q", got)
	}
	if cosSectionIcon(cosSecPatrol) == nil {
		t.Error("巡检分区缺图标")
	}
	if !cosPalSectionAllowedForUVD(cosSecPatrol) {
		t.Error("无人车 ⌘K 应允许跳到巡检")
	}
	if !cosUVDWorkbenchSidebarActive(cosSecPatrol) {
		t.Error("巡检应留在无人车统一侧栏壳内")
	}
	for _, tc := range []struct {
		role string
		want bool
	}{{"owner", true}, {"ops", true}, {"viewer", false}, {"", false}} {
		p := &cosPanel{client: &cosClient{role: tc.role}}
		if got := cosRoleCanWriteCard(p); got != tc.want {
			t.Errorf("cosRoleCanWriteCard(%q) = %v, want %v", tc.role, got, tc.want)
		}
	}
	if cosRoleCanWriteCard(nil) {
		t.Error("cosRoleCanWriteCard(nil) 应为 false")
	}
}

func cosPatrolTestRender(t *testing.T, role string, st *cosPatrolState) (string, *ui.Tester) {
	t.Helper()
	cosPatrolResetState(t, st)
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: role, userID: "USR-1"}
	panel := &cosPanel{client: c, prefix: "t-", section: cosSecPatrol}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(760).Height(2400).Children(func() {
			a.cosPatrolContent(ctx, panel, themeLightForTest())
		})
	}, 780, 2420)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n"), tt
}

// ② 最近巡检成功态：状态/时间/业务日/耗时/触发/摘要/步骤证据/人工告警/草稿/未核实原因 + AI 摘要。
func TestCosPatrolContentRendersRunEvidenceDraftsAndSummary(t *testing.T) {
	run := cosProactiveRun{
		ID: "PRA-1", Trigger: "manual", Day: "2026-12-31", Status: "ok",
		DurationMs: cosPatrolPtr64(1234),
		CreatedAt:  "2026-12-31T10:00:00+08:00", FinishedAt: "2026-12-31T10:00:01+08:00",
		Summary: cosProactiveSummary{
			Status: "ok", Day: "2026-12-31", Alerts: 15, Drafted: 9, Existing: 2, Cooldown: 1, Skipped: 3,
			Drafts: []cosProactiveDraft{{
				ApprovalID: "APV-1", Status: "pending", OldPlate: "鲁B20130T", NewPlate: "鲁B20109T",
				OldVehicle: "V1", NewVehicle: "V2", TaskCount: 3, Reason: "low_battery",
			}},
			ManualAlerts:    []json.RawMessage{json.RawMessage(`{"text":"任务 T1 车不一致"}`)},
			CandidateErrors: []cosProactiveCandidateError{{OldVehicle: "V3", Error: "no_fleet_candidate"}},
		},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "ok", Summary: "alerts=15 drafted=9"},
			{Seq: 2, Name: "verify_drafts", Status: "ok", Summary: "回读 2 个草稿；非正常状态 0 个",
				Drafts: []cosProactiveStepDraft{{ID: "APV-1", Status: "pending"}}},
			{Seq: 3, Name: "receipt", Status: "ok", Summary: "已记录；未写平台"},
		},
	}
	plan := cosProactivePlan{
		ID: "PLA-1", Status: "ok", Trigger: "manual", DurationMs: cosPatrolPtr64(2345),
		CreatedAt: "2026-12-31T10:05:00+08:00", FinishedAt: "2026-12-31T10:05:02+08:00",
		Text: "建议先核对待卸确认，再处理低电车辆。", EvidenceCount: 1,
		Steps: []cosProactivePlanStep{{Seq: 1, Name: "list_tasks", Status: "ok", ResultChars: 128}},
	}
	st := &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{run}, plans: []cosProactivePlan{plan}}
	texts, tt := cosPatrolTestRender(t, "owner", st)
	for _, want := range []string{
		"巡检历史（1）", "最近一次巡检", "成功",
		"时间 ", "业务日 2026-12-31", "耗时 1.2 秒", "触发 人工触发", "Run PRA-1",
		"发现告警 15 · 新草稿 9 · 已有 2 · 冷却 1 · 跳过 3",
		"扫描步骤证据", "步骤 1 · 扫描平台排布并生成草稿 · 完成", "alerts=15 drafted=9",
		"步骤 2 · 回读草稿状态 · 完成", "草稿 APV-1：已回读（待批）",
		"步骤 3 · 记录回执 · 完成",
		"需人工看告警（1）", "任务 T1 车不一致",
		"待确认草稿（1）", "鲁B20130T → 鲁B20109T", "审批 APV-1 · 趟数 3 · 原因 低电量", "待批",
		"未核实/跳过原因（1）", "旧车 V3 · 没有可用车队候选",
		"AI 摘要（只读，1）", "最近一次 AI 摘要", "证据步骤 1",
		"建议先核对待卸确认，再处理低电车辆。", "只读工具轨迹", "步骤 1 · list_tasks · 返回 128 字符",
		"AI 摘要只在点击时调用模型", "不会自动触发",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("巡检成功态缺 %q\n%s", want, texts)
		}
	}
	if _, ok := tt.Find("立即巡检"); !ok {
		t.Errorf("owner 应看到「立即巡检」按钮\n%s", texts)
	}
	if _, ok := tt.Find("AI 摘要"); !ok {
		t.Errorf("owner 应看到「AI 摘要」按钮\n%s", texts)
	}
}

// ③ 失败/未核实态：真实错误必须显示，不能把失败 run 的 0 计数伪装成 0 异常。
func TestCosPatrolContentFailedAndUnverifiedNotFakeZero(t *testing.T) {
	failed := cosProactiveRun{
		ID: "PRA-FAIL", Trigger: "scheduler", Day: "2026-12-31", Status: "failed", Error: "平台不可用：HTTP 502",
		DurationMs: cosPatrolPtr64(250), CreatedAt: "2026-12-31T11:00:00+08:00",
		Summary: cosProactiveSummary{Status: "skipped_platform_unavailable", Day: "2026-12-31"},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "failed", Summary: "平台不可用：HTTP 502"},
		},
	}
	st := &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{failed}}
	texts, _ := cosPatrolTestRender(t, "owner", st)
	for _, want := range []string{
		"最近一次巡检", "失败", "触发 定时触发",
		"失败原因：平台不可用：HTTP 502", "未核实：本轮巡检未成功", "不能当作 0 异常",
		"步骤 1 · 扫描平台排布并生成草稿 · 失败",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("失败态缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "发现告警 0 · 新草稿 0") {
		t.Errorf("失败 run 不应显示成功口径的 0 计数\n%s", texts)
	}

	unverified := cosProactiveRun{
		ID: "PRA-WARN", Trigger: "manual", Day: "2026-12-31", Status: "warning",
		DurationMs: cosPatrolPtr64(1600), CreatedAt: "2026-12-31T11:30:00+08:00",
		Summary: cosProactiveSummary{
			Status: "ok", Day: "2026-12-31", Alerts: 4, Drafted: 1,
			Drafts: []cosProactiveDraft{{ApprovalID: "APV-9", OldPlate: "鲁B1", NewPlate: "鲁B2", TaskCount: 1, Status: "pending"}},
		},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "ok", Summary: "alerts=4 drafted=1"},
			{Seq: 2, Name: "verify_drafts", Status: "warning", Summary: "回读 1 个草稿；非正常状态 1 个",
				Drafts: []cosProactiveStepDraft{{ID: "APV-X", Status: "missing"}}},
		},
	}
	texts2, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{unverified}})
	for _, want := range []string{
		"最近一次巡检", "未核实", "发现告警 4 · 新草稿 1",
		"未核实：存在未核实项", "步骤 2 · 回读草稿状态 · 未核实",
		"未核实：草稿 APV-X 回读状态异常（missing）", "待确认草稿（1）", "鲁B1 → 鲁B2",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("未核实态缺 %q\n%s", want, texts2)
		}
	}
}

// ④ viewer 只读：不展示「立即巡检」「AI 摘要」按钮；owner/ops 展示。
func TestCosPatrolViewerReadOnly(t *testing.T) {
	run := cosProactiveRun{
		ID: "PRA-1", Trigger: "manual", Day: "2026-12-31", Status: "ok", DurationMs: cosPatrolPtr64(1000),
		CreatedAt: "2026-12-31T10:00:00+08:00",
		Summary:   cosProactiveSummary{Status: "ok", Day: "2026-12-31"},
	}
	texts, tt := cosPatrolTestRender(t, "viewer", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{run}})
	if _, ok := tt.Find("立即巡检"); ok {
		t.Errorf("viewer 不应看到「立即巡检」按钮\n%s", texts)
	}
	if _, ok := tt.Find("AI 摘要"); ok {
		t.Errorf("viewer 不应看到「AI 摘要」按钮\n%s", texts)
	}
	if !strings.Contains(texts, "当前角色只读") {
		t.Errorf("viewer 应看到只读提示\n%s", texts)
	}
	if !strings.Contains(texts, "最近一次巡检") || !strings.Contains(texts, "成功") {
		t.Errorf("viewer 仍应看到巡检结果\n%s", texts)
	}
}

type cosPatrolTestReq struct {
	method string
	uri    string
	body   string
}

type cosPatrolTestLog struct {
	mu   sync.Mutex
	reqs []cosPatrolTestReq
}

func (l *cosPatrolTestLog) add(r cosPatrolTestReq) {
	l.mu.Lock()
	l.reqs = append(l.reqs, r)
	l.mu.Unlock()
}

func (l *cosPatrolTestLog) all() []cosPatrolTestReq {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]cosPatrolTestReq(nil), l.reqs...)
}

func cosPatrolTestServer(t *testing.T, log *cosPatrolTestLog) *httptest.Server {
	t.Helper()
	var runPosted, planPosted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		log.add(cosPatrolTestReq{method: r.Method, uri: r.URL.RequestURI(), body: string(b)})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-U/agent/proactive/runs" && r.Method == "GET":
			if runPosted.Load() {
				fmt.Fprint(w, `{"items":[{"id":"R-2","status":"ok","trigger":"manual","day":"2026-12-31","summary":{"status":"ok"},"steps":[]}],"count":1}`)
				return
			}
			fmt.Fprint(w, `{"items":[{"id":"R-1","status":"ok","trigger":"manual","day":"2026-12-31","duration_ms":1000,"created_at":"2026-12-31T10:00:00+08:00","summary":{"status":"ok","day":"2026-12-31","alerts":1,"drafted":0,"existing":0,"cooldown":0,"skipped":0,"drafts":[],"manual_alerts":[]},"steps":[]}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-U/agent/proactive/plans" && r.Method == "GET":
			if planPosted.Load() {
				fmt.Fprint(w, `{"items":[{"id":"P-2","status":"ok","trigger":"manual","text":"新只读摘要","steps":[]}],"count":1}`)
				return
			}
			fmt.Fprint(w, `{"items":[{"id":"P-1","status":"ok","trigger":"manual","text":"旧摘要","steps":[],"created_at":"2026-12-31T09:00:00+08:00"}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-U/agent/proactive/runs" && r.Method == "POST":
			runPosted.Store(true)
			fmt.Fprint(w, `{"ok":true,"run":{"id":"R-2","status":"ok","trigger":"manual","day":"2026-12-31","summary":{"status":"ok"},"steps":[]}}`)
		case r.URL.Path == "/v1/tenants/TEN-U/agent/proactive/plans" && r.Method == "POST":
			planPosted.Store(true)
			fmt.Fprint(w, `{"ok":true,"plan":{"id":"P-2","status":"ok","trigger":"manual","text":"新只读摘要","steps":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// ⑤ 首屏只 GET（不自动触发 LLM）；AI 摘要只 POST /plans，立即巡检 POST /runs，之后都刷新 runs+plans。
func TestCosPatrolTriggerPathsAndNoAutoLLM(t *testing.T) {
	log := &cosPatrolTestLog{}
	srv := cosPatrolTestServer(t, log)
	st := &cosPatrolState{}
	cosPatrolResetState(t, st)
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U", tenantName: "无人车运营台账", role: "owner"}
	panel := &cosPanel{client: c, prefix: "t-"}
	a := &App{}

	a.cosPatrolEnsure(panel)
	cosWaitFor(t, "initial patrol fetch", func() bool { return st.loaded && !st.loading })
	for _, r := range log.all() {
		if r.method != "GET" {
			t.Fatalf("首屏不应有写/触发请求：%+v", r)
		}
	}
	if len(st.runs) != 1 || st.runs[0].ID != "R-1" || len(st.plans) != 1 || st.plans[0].ID != "P-1" {
		t.Fatalf("首屏加载 runs/plans 失败：runs=%+v plans=%+v", st.runs, st.plans)
	}

	// 点 AI 摘要：只 POST /plans（不 POST /runs），随后刷新 runs+plans。
	before := len(log.all())
	a.cosPatrolTrigger(panel, "plan")
	cosWaitFor(t, "plan trigger", func() bool {
		return st.busy == "" && st.actionErr == "" && st.actionNote != "" && len(st.plans) > 0 && st.plans[0].ID == "P-2"
	})
	after := log.all()[before:]
	postPlans, postRuns := 0, 0
	getRuns, getPlans := 0, 0
	for _, r := range after {
		switch {
		case r.method == "POST" && r.uri == "/v1/tenants/TEN-U/agent/proactive/plans":
			postPlans++
		case r.method == "POST" && r.uri == "/v1/tenants/TEN-U/agent/proactive/runs":
			postRuns++
		case r.method == "GET" && strings.HasPrefix(r.uri, "/v1/tenants/TEN-U/agent/proactive/runs?limit=10"):
			getRuns++
		case r.method == "GET" && strings.HasPrefix(r.uri, "/v1/tenants/TEN-U/agent/proactive/plans?limit=10"):
			getPlans++
		}
	}
	if postPlans != 1 || postRuns != 0 {
		t.Fatalf("AI 摘要应只 POST plans：postPlans=%d postRuns=%d reqs=%+v", postPlans, postRuns, after)
	}
	if getRuns != 1 || getPlans != 1 {
		t.Fatalf("AI 摘要后应刷新 runs+plans：getRuns=%d getPlans=%d reqs=%+v", getRuns, getPlans, after)
	}

	// 点立即巡检：POST /runs，随后刷新 runs+plans。
	before = len(log.all())
	a.cosPatrolTrigger(panel, "run")
	cosWaitFor(t, "run trigger", func() bool {
		return st.busy == "" && st.actionErr == "" && st.actionNote != "" && len(st.runs) > 0 && st.runs[0].ID == "R-2"
	})
	after = log.all()[before:]
	postPlans, postRuns, getRuns, getPlans = 0, 0, 0, 0
	for _, r := range after {
		switch {
		case r.method == "POST" && r.uri == "/v1/tenants/TEN-U/agent/proactive/runs":
			postRuns++
			if strings.TrimSpace(r.body) != "{}" {
				t.Errorf("立即巡检 POST body = %q, want {}", r.body)
			}
		case r.method == "POST" && r.uri == "/v1/tenants/TEN-U/agent/proactive/plans":
			postPlans++
		case r.method == "GET" && strings.HasPrefix(r.uri, "/v1/tenants/TEN-U/agent/proactive/runs?limit=10"):
			getRuns++
		case r.method == "GET" && strings.HasPrefix(r.uri, "/v1/tenants/TEN-U/agent/proactive/plans?limit=10"):
			getPlans++
		}
	}
	if postRuns != 1 || postPlans != 0 {
		t.Fatalf("立即巡检应只 POST runs：postRuns=%d postPlans=%d reqs=%+v", postRuns, postPlans, after)
	}
	if getRuns != 1 || getPlans != 1 {
		t.Fatalf("立即巡检后应刷新 runs+plans：getRuns=%d getPlans=%d reqs=%+v", getRuns, getPlans, after)
	}
}

// ⑥ 立即巡检 POST 路径与超时：短超时下客户端真实中断，路径仍是 /agent/proactive/runs。
func TestCosPatrolRunPOSTPathAndTimeout(t *testing.T) {
	if cosPatrolRunTimeoutDefault < 180*time.Second {
		t.Errorf("立即巡检默认超时 = %v，应覆盖后端 180s 上限", cosPatrolRunTimeoutDefault)
	}
	if cosPatrolPlanTimeoutDefault < 90*time.Second {
		t.Errorf("AI 摘要默认超时 = %v，应覆盖后端 90s 上限", cosPatrolPlanTimeoutDefault)
	}
	oldRun, oldPlan := cosPatrolRunTimeout, cosPatrolPlanTimeout
	t.Cleanup(func() { cosPatrolRunTimeout, cosPatrolPlanTimeout = oldRun, oldPlan })

	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		// 模拟平台迟迟不返回：客户端超时断开后请求上下文会结束；
		// 给一个上限兜底，避免 httptest.Server.Close 等待未结束的 handler。
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	}))
	t.Cleanup(srv.Close)
	cosPatrolRunTimeout = 60 * time.Millisecond
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	start := time.Now()
	_, err := c.cosPatrolRunNowFor("TEN-U")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("服务端不返回时，立即巡检应按超时报错")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("超时未生效：耗时 %v", elapsed)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != "POST /v1/tenants/TEN-U/agent/proactive/runs" {
		t.Fatalf("立即巡检 POST 路径错误：%v", got)
	}
}

// ⑦ 接口 4xx detail 真实显示（不吞权限/平台错误）。
func TestCosPatrolTriggerSurfacesRealError(t *testing.T) {
	log := &cosPatrolTestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		log.add(cosPatrolTestReq{method: r.Method, uri: r.URL.RequestURI(), body: string(b)})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"detail":"当前角色只读，不能触发巡检"}`)
		default:
			fmt.Fprint(w, `{"items":[],"count":0}`)
		}
	}))
	t.Cleanup(srv.Close)
	st := &cosPatrolState{tenant: "TEN-U", loaded: true}
	cosPatrolResetState(t, st)
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U", role: "ops"}
	panel := &cosPanel{client: c, prefix: "t-"}
	a := &App{}
	a.cosPatrolTrigger(panel, "run")
	cosWaitFor(t, "patrol error", func() bool { return st.busy == "" && st.actionErr != "" })
	if !strings.Contains(st.actionErr, "立即巡检失败") || !strings.Contains(st.actionErr, "当前角色只读，不能触发巡检") {
		t.Fatalf("4xx detail 未真实显示：%q", st.actionErr)
	}
	if len(st.runs) != 0 || st.runsErr != "" {
		t.Fatalf("失败后刷新空历史应如实为空且无额外错误：runs=%v err=%q", st.runs, st.runsErr)
	}

	// 后端 run_once 的真实失败形状：HTTP 200 但 run.status=failed + run.error（不是 HTTP 4xx）。
	srv200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			fmt.Fprint(w, `{"ok":true,"run":{"id":"R-FAIL","status":"failed","trigger":"manual","error":"平台不可用：HTTP 502","summary":{"status":"skipped_platform_unavailable"},"steps":[]}}`)
			return
		}
		fmt.Fprint(w, `{"items":[],"count":0}`)
	}))
	t.Cleanup(srv200.Close)
	st2 := &cosPatrolState{tenant: "TEN-U", loaded: true}
	cosPatrolSt = st2
	panel2 := &cosPanel{client: &cosClient{base: srv200.URL, hc: srv200.Client(), tenant: "TEN-U", role: "ops"}, prefix: "t-"}
	a.cosPatrolTrigger(panel2, "run")
	cosWaitFor(t, "patrol 200 failed", func() bool { return st2.busy == "" && st2.actionErr != "" })
	if !strings.Contains(st2.actionErr, "立即巡检未成功") || !strings.Contains(st2.actionErr, "平台不可用：HTTP 502") {
		t.Fatalf("HTTP 200 的失败 run 未显示真实错误：%q", st2.actionErr)
	}
}
