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
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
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

// ② 最近巡检成功态：摘要优先（指标/紧凑步骤/草稿独立节/AI 摘要），默认不暴露原始 ID 与技术串。
func TestCosPatrolContentRendersRunEvidenceDraftsAndSummary(t *testing.T) {
	run := cosProactiveRun{
		ID: "PRA-1", Trigger: "manual", Day: "2026-12-31", Status: "ok",
		DurationMs: cosPatrolPtr64(1234),
		CreatedAt:  "2026-12-31T10:00:00+08:00", FinishedAt: "2026-12-31T10:00:01+08:00",
		Summary: cosProactiveSummary{
			Status: "ok", Day: "2026-12-31", Alerts: 15, Drafted: 9, Existing: 2, Cooldown: 1, Skipped: 3,
			CandidateSource: "platform.match-candidates",
			Drafts: []cosProactiveDraft{{
				ApprovalID: "APV-1", Status: "pending", OldPlate: "鲁B20130T", NewPlate: "鲁B20109T",
				OldVehicle: "V1", NewVehicle: "V2", TaskCount: 3, Reason: "low_battery",
			}},
			ManualAlerts:    []json.RawMessage{json.RawMessage(`{"text":"任务 T1 车不一致"}`)},
			CandidateErrors: []cosProactiveCandidateError{{OldVehicle: "V3", Error: "no_fleet_candidate"}},
		},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "ok", Summary: "alerts=15 drafted=9 existing=2 skipped=3"},
			{Seq: 2, Name: "verify_drafts", Status: "ok", Summary: "回读 1 个草稿；非正常状态 0 个",
				Drafts: []cosProactiveStepDraft{{ID: "APV-1", Status: "pending"}}},
			{Seq: 3, Name: "receipt", Status: "ok", Summary: "Goal/Run/Step/成功标准/耗时已记录；未写平台"},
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
		"最近一次巡检", "成功",
		"时间", "业务日", "2026-12-31", "耗时", "1.2 秒", "触发", "人工触发",
		"发现告警", "新草稿", "已有草稿", "冷却 1 · 跳过 3",
		"扫描步骤", "步骤 1", "扫描平台排布并生成草稿", "回读草稿状态", "记录回执", "查看步骤详情",
		"需人工看告警（1）", "任务 T1 车不一致",
		"待确认草稿（1）", "鲁B20130T → 鲁B20109T", "原因 低电量 · 涉及任务 3 条", "待批",
		"未生成草稿的候选（1）", "旧车 V3 · 没有可用车队候选",
		"AI 摘要（只读，1）", "最近一次 AI 摘要", "证据步骤", "1 步",
		"建议先核对待卸确认，再处理低电车辆。", "查看只读工具轨迹",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("巡检成功态缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{
		"PRA-1", "APV-1", "alerts=", "platform.match-candidates", "PLA-1", "list_tasks",
		"Run ", "Plan ", "审批 APV", "趟数", "巡检历史（1）",
	} {
		if strings.Contains(texts, hidden) {
			t.Errorf("未展开主视图不应出现 %q\n%s", hidden, texts)
		}
	}
	for _, label := range []string{"立即巡检", "AI 摘要", "刷新"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("owner 应看到「%s」按钮\n%s", label, texts)
		}
	}

	// 步骤详情折叠：展开后人话化摘要 + 草稿回读聚合 + 候选来源人话。
	if err := tt.Click("查看步骤详情"); err != nil {
		t.Fatalf("click 查看步骤详情: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"发现告警 15 · 新草稿 9 · 已有草稿 2 · 跳过 3",
		"已回读 1 个草稿（待批 1）",
		"已记录本次回执，未写平台",
		"候选来源：平台候选匹配",
		"收起步骤详情",
	} {
		if !strings.Contains(expanded, want) {
			t.Errorf("展开步骤详情缺 %q\n%s", want, expanded)
		}
	}
	if strings.Contains(expanded, "APV-1") {
		t.Errorf("正常草稿回读不应列审批 ID\n%s", expanded)
	}
	if err := tt.Click("收起步骤详情"); err != nil {
		t.Fatalf("click 收起步骤详情: %v", err)
	}
	tt.Frame()
	collapsed := strings.Join(tt.Texts(), "\n")
	for _, hidden := range []string{"alerts=15", "已回读 1 个草稿", "已记录本次回执", "候选来源：平台候选匹配"} {
		if strings.Contains(collapsed, hidden) {
			t.Errorf("收起步骤详情后不应显示 %q\n%s", hidden, collapsed)
		}
	}
	if _, ok := tt.Find("查看步骤详情"); !ok {
		t.Errorf("收起后应恢复「查看步骤详情」按钮\n%s", collapsed)
	}

	// 工具轨迹默认折叠，展开用人话工具名（原始 list_tasks 仅留在 JSON）。
	if err := tt.Click("查看只读工具轨迹"); err != nil {
		t.Fatalf("click 查看只读工具轨迹: %v", err)
	}
	tt.Frame()
	trace := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"步骤 1 · 查询任务列表 · 返回 128 字符", "收起只读工具轨迹"} {
		if !strings.Contains(trace, want) {
			t.Errorf("展开只读工具轨迹缺 %q\n%s", want, trace)
		}
	}
	if strings.Contains(trace, "list_tasks") {
		t.Errorf("工具轨迹不应裸露原始工具名 list_tasks\n%s", trace)
	}
}

// ③ 失败/未核实态：真实错误必须显示，不能把失败 run 的 0 计数伪装成 0 异常；未核实默认展示详情与警示。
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
	texts, tt := cosPatrolTestRender(t, "owner", st)
	for _, want := range []string{
		"最近一次巡检", "失败", "定时触发",
		"失败原因：平台不可用：HTTP 502", "未核实：本轮巡检未成功", "不能当作 0 异常",
		"步骤 1", "扫描平台排布并生成草稿", "收起步骤详情",
		"本轮未生成待确认草稿",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("失败态缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{"发现告警 0", "本轮没有发现告警", "PRA-FAIL"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("失败态不应显示 %q\n%s", hidden, texts)
		}
	}
	if _, ok := tt.Find("立即巡检"); !ok {
		t.Errorf("失败态仍应保留 owner 操作按钮\n%s", texts)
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
	texts2, tt2 := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{unverified}})
	for _, want := range []string{
		"最近一次巡检", "未核实", "发现告警", "新草稿",
		"未核实：存在未核实项", "需核对", "不代表全量",
		"扫描步骤", "回读草稿状态", "收起步骤详情",
		"发现告警 4 · 新草稿 1", "未核实草稿 APV-X（未找到（未核实））",
		"待确认草稿（1）", "鲁B1 → 鲁B2", "涉及任务 1 条",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("未核实态缺 %q\n%s", want, texts2)
		}
	}
	for _, hidden := range []string{"APV-9", "趟数", "原因 —", "涉及任务 0 条", "PRA-WARN"} {
		if strings.Contains(texts2, hidden) {
			t.Errorf("未核实态不应显示 %q\n%s", hidden, texts2)
		}
	}
	// 未核实 run 的步骤详情默认可见；手动收起后隐藏未核实警示，再展开恢复。
	if err := tt2.Click("收起步骤详情"); err != nil {
		t.Fatalf("click 收起步骤详情: %v", err)
	}
	tt2.Frame()
	if got := strings.Join(tt2.Texts(), "\n"); strings.Contains(got, "未核实草稿 APV-X") {
		t.Errorf("手动收起后不应显示未核实草稿 ID\n%s", got)
	}
	if err := tt2.Click("查看步骤详情"); err != nil {
		t.Fatalf("click 查看步骤详情: %v", err)
	}
	tt2.Frame()
	if got := strings.Join(tt2.Texts(), "\n"); !strings.Contains(got, "未核实草稿 APV-X") {
		t.Errorf("重新展开后应恢复未核实草稿 ID\n%s", got)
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
	if strings.Contains(texts, "card writer") {
		t.Errorf("viewer 提示不应含内部词 card writer\n%s", texts)
	}
	if !strings.Contains(texts, "最近一次巡检") || !strings.Contains(texts, "成功") {
		t.Errorf("viewer 仍应看到巡检结果\n%s", texts)
	}
	if _, ok := tt.Find("刷新"); !ok {
		t.Errorf("viewer 也应有刷新按钮\n%s", texts)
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

func cosPatrolTestRun(id, day, trigger, runStatus, sumStatus string) cosProactiveRun {
	return cosProactiveRun{
		ID: id, Trigger: trigger, Day: day, Status: runStatus,
		DurationMs: cosPatrolPtr64(1000), CreatedAt: "2026-12-31T10:00:00+08:00",
		Summary: cosProactiveSummary{Status: sumStatus, Day: day},
	}
}

// ⑧ 状态推导：summary 失败也显示失败；未核实回读/运行中/成功都能区分。
func TestCosPatrolRunStatusDerivation(t *testing.T) {
	cases := []struct {
		name string
		run  cosProactiveRun
		key  string
		text string
	}{
		{"成功", cosProactiveRun{Status: "ok", Summary: cosProactiveSummary{Status: "ok"}}, "ok", "成功"},
		{"summary 跳过平台不可用→失败", cosProactiveRun{Status: "ok", Summary: cosProactiveSummary{Status: "skipped_platform_unavailable"}}, "failed", "失败"},
		{"summary failed→失败", cosProactiveRun{Status: "ok", Summary: cosProactiveSummary{Status: "failed"}}, "failed", "失败"},
		{"run failed→失败", cosProactiveRun{Status: "failed", Summary: cosProactiveSummary{Status: "ok"}}, "failed", "失败"},
		{"warning→未核实", cosProactiveRun{Status: "warning", Summary: cosProactiveSummary{Status: "ok"}}, "warning", "未核实"},
		{"running→运行中", cosProactiveRun{Status: "running"}, "running", "运行中"},
		{"回读异常→未核实", cosProactiveRun{Status: "ok", Summary: cosProactiveSummary{Status: "ok"}, Steps: []cosProactiveStep{{
			Seq: 2, Name: "verify_drafts", Status: "ok", Drafts: []cosProactiveStepDraft{{ID: "APV-X", Status: "missing"}},
		}}}, "warning", "未核实"},
	}
	for _, tc := range cases {
		if got := cosPatrolRunStatusKey(tc.run); got != tc.key {
			t.Errorf("%s: key = %q, want %q", tc.name, got, tc.key)
		}
		if got := cosPatrolRunStatusText(tc.run); got != tc.text {
			t.Errorf("%s: text = %q, want %q", tc.name, got, tc.text)
		}
	}
	if got := cosPatrolSummaryStatusText("skipped_platform_unavailable"); !strings.Contains(got, "平台数据不可用") {
		t.Errorf("summary 状态人话化 = %q", got)
	}
}

// ⑨ 步骤详情默认折叠 + 展开/收起切换（成功 run）。
func TestCosPatrolStepDetailsDefaultCollapsedAndToggle(t *testing.T) {
	run := cosProactiveRun{
		ID: "PRA-STEP", Trigger: "manual", Day: "2026-12-31", Status: "ok",
		DurationMs: cosPatrolPtr64(1000), CreatedAt: "2026-12-31T10:00:00+08:00",
		Summary: cosProactiveSummary{Status: "ok", Day: "2026-12-31", Alerts: 4, Drafted: 2, Existing: 2},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "ok", Summary: "alerts=4 drafted=2 existing=2 skipped=0"},
		},
	}
	texts, tt := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{run}})
	if _, ok := tt.Find("查看步骤详情"); !ok {
		t.Fatalf("默认应有「查看步骤详情」按钮\n%s", texts)
	}
	for _, hidden := range []string{"alerts=", "发现告警 4 · 新草稿 2 · 已有草稿 2 · 跳过 0"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("默认折叠不应显示 %q\n%s", hidden, texts)
		}
	}
	if err := tt.Click("查看步骤详情"); err != nil {
		t.Fatalf("click 查看步骤详情: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"发现告警 4 · 新草稿 2 · 已有草稿 2 · 跳过 0", "收起步骤详情"} {
		if !strings.Contains(expanded, want) {
			t.Errorf("展开后缺 %q\n%s", want, expanded)
		}
	}
	if err := tt.Click("收起步骤详情"); err != nil {
		t.Fatalf("click 收起步骤详情: %v", err)
	}
	tt.Frame()
	collapsed := strings.Join(tt.Texts(), "\n")
	if strings.Contains(collapsed, "发现告警 4 · 新草稿 2") {
		t.Errorf("收起后详情仍显示\n%s", collapsed)
	}
	if _, ok := tt.Find("查看步骤详情"); !ok {
		t.Errorf("收起后按钮未恢复\n%s", collapsed)
	}
}

// ⑩ 切租户重置视图展开状态（步骤/工具轨迹/历史/草稿全部回到默认折叠）。
func TestCosPatrolTenantChangeResetsViewState(t *testing.T) {
	log := &cosPatrolTestLog{}
	srv := cosPatrolTestServer(t, log)
	st := &cosPatrolState{
		tenant: "OLD-TENANT", showAllDrafts: true, showStepDetails: true, hideStepDetails: true,
		showPlanSteps: true, showAllHistory: true, planOpen: map[string]bool{"OLD|item|1": true},
	}
	cosPatrolResetState(t, st)
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U", tenantName: "无人车运营台账", role: "owner"}
	panel := &cosPanel{client: c, prefix: "t-"}
	a := &App{}
	a.cosPatrolFetch(panel)
	cosWaitFor(t, "tenant change patrol fetch", func() bool { return st.loaded && !st.loading })
	if st.tenant != "TEN-U" {
		t.Fatalf("tenant = %q, want TEN-U", st.tenant)
	}
	if st.showAllDrafts || st.showStepDetails || st.hideStepDetails || st.showPlanSteps || st.showAllHistory || len(st.planOpen) != 0 {
		t.Errorf("切租户后视图状态未重置：%+v", st)
	}
}

// ⑪ 历史默认最多 3 条 + 查看全部/收起；AI 摘要位于更早巡检之前；紧凑行无 PRA/PLA ID。
func TestCosPatrolHistoryLimitAndAIBeforeHistory(t *testing.T) {
	runs := []cosProactiveRun{
		cosPatrolTestRun("PRA-1", "2026-12-31", "manual", "ok", "ok"),
		cosPatrolTestRun("PRA-2", "2026-12-30", "scheduler", "ok", "ok"),
		cosPatrolTestRun("PRA-3", "2026-12-29", "scheduler", "failed", "ok"),
		cosPatrolTestRun("PRA-4", "2026-12-28", "scheduler", "warning", "ok"),
		cosPatrolTestRun("PRA-5", "2026-12-27", "scheduler", "ok", "ok"),
		cosPatrolTestRun("PRA-6", "2026-12-26", "scheduler", "ok", "ok"),
	}
	runs[2].Error = "平台不可用：HTTP 502"
	plans := []cosProactivePlan{
		{ID: "PLA-1", Status: "ok", Trigger: "manual", DurationMs: cosPatrolPtr64(1200), CreatedAt: "2026-12-31T10:05:00+08:00", EvidenceCount: 2, Text: "最新摘要正文"},
		{ID: "PLA-2", Status: "failed", Trigger: "manual", DurationMs: cosPatrolPtr64(900), CreatedAt: "2026-12-30T10:05:00+08:00", Error: "模型超时"},
	}
	st := &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: runs, plans: plans}
	texts, tt := cosPatrolTestRender(t, "owner", st)
	aiIdx := strings.Index(texts, "AI 摘要（只读，2）")
	histIdx := strings.Index(texts, "更早的巡检（5）")
	if aiIdx < 0 || histIdx < 0 {
		t.Fatalf("缺少 AI 摘要或更早巡检标题\n%s", texts)
	}
	if aiIdx > histIdx {
		t.Errorf("AI 摘要应位于更早的巡检之前：ai=%d hist=%d", aiIdx, histIdx)
	}
	earlierAI := strings.Index(texts, "更早的 AI 摘要（1）")
	if earlierAI < 0 || earlierAI > histIdx {
		t.Errorf("更早的 AI 摘要也应位于更早的巡检之前：earlierAI=%d hist=%d", earlierAI, histIdx)
	}
	for _, want := range []string{
		"更早的巡检（5）", "业务日 2026-12-30", "业务日 2026-12-29", "业务日 2026-12-28",
		"失败原因：平台不可用：HTTP 502", "查看全部 5 次",
		"最新摘要正文", "失败原因：模型超时",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("历史/AI 默认视图缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{
		"业务日 2026-12-27", "业务日 2026-12-26", "PRA-", "PLA-", "触发 定时触发",
	} {
		if strings.Contains(texts, hidden) {
			t.Errorf("默认视图不应出现 %q\n%s", hidden, texts)
		}
	}
	if _, ok := tt.Find("查看全部 5 次"); !ok {
		t.Fatalf("缺少「查看全部 5 次」按钮\n%s", texts)
	}
	if err := tt.Click("查看全部 5 次"); err != nil {
		t.Fatalf("click 查看全部: %v", err)
	}
	tt.Frame()
	full := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"业务日 2026-12-27", "业务日 2026-12-26", "收起"} {
		if !strings.Contains(full, want) {
			t.Errorf("展开全部历史缺 %q\n%s", want, full)
		}
	}
	if _, ok := tt.Find("收起"); !ok {
		t.Fatalf("展开后应有「收起」按钮\n%s", full)
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起: %v", err)
	}
	tt.Frame()
	again := strings.Join(tt.Texts(), "\n")
	if strings.Contains(again, "业务日 2026-12-27") {
		t.Errorf("收起后应恢复只显示 3 条\n%s", again)
	}
	if _, ok := tt.Find("查看全部 5 次"); !ok {
		t.Errorf("收起后应恢复「查看全部 5 次」按钮\n%s", again)
	}
}

// ⑫ 未展开主视图不含原始 PRA/APV/alerts=/候选来源/工具名；展开底部 JSON 折叠后才出现。
func TestCosPatrolCollapsedMainHidesIDsAndRawJSONFolds(t *testing.T) {
	run := cosProactiveRun{
		ID: "PRA-RAW", Trigger: "manual", Day: "2026-12-31", Status: "ok",
		DurationMs: cosPatrolPtr64(1000), CreatedAt: "2026-12-31T10:00:00+08:00",
		Summary: cosProactiveSummary{
			Status: "ok", Day: "2026-12-31", Alerts: 4, Drafted: 2, Existing: 2,
			CandidateSource: "platform.match-candidates",
			Drafts: []cosProactiveDraft{{
				ApprovalID: "APV-RAW", Status: "pending", OldPlate: "鲁B1", NewPlate: "鲁B2",
				Reason: "low_battery", TaskCount: 1,
			}},
		},
		Steps: []cosProactiveStep{
			{Seq: 1, Name: "observe_plan_draft", Status: "ok", Summary: "alerts=4 drafted=2 existing=2 skipped=0"},
			{Seq: 2, Name: "verify_drafts", Status: "ok", Summary: "回读 1 个草稿；非正常状态 0 个",
				Drafts: []cosProactiveStepDraft{{ID: "APV-RAW", Status: "pending"}}},
		},
	}
	plan := cosProactivePlan{
		ID: "PLA-RAW", Status: "ok", Trigger: "manual", CreatedAt: "2026-12-31T10:05:00+08:00",
		EvidenceCount: 1, Text: "摘要正文",
		Steps: []cosProactivePlanStep{{Seq: 1, Name: "list_tasks", Status: "ok", ResultChars: 12}},
	}
	newState := func() *cosPatrolState {
		return &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{run}, plans: []cosProactivePlan{plan}}
	}
	texts, _ := cosPatrolTestRender(t, "owner", newState())
	for _, hidden := range []string{
		"PRA-", "APV-", "alerts=", "platform.match-candidates", "PLA-", "list_tasks",
		"Run ", "Plan ", "审批 ",
	} {
		if strings.Contains(texts, hidden) {
			t.Errorf("未展开主视图不应出现 %q\n%s", hidden, texts)
		}
	}
	for _, want := range []string{"查看规则巡检原始数据（JSON）", "查看 AI 摘要原始数据（JSON）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("底部缺技术折叠 %q\n%s", want, texts)
		}
	}

	// 展开规则巡检原始 JSON：原始 ID/计数/候选来源出现。
	_, ttRun := cosPatrolTestRender(t, "owner", newState())
	if err := ttRun.Click("查看规则巡检原始数据（JSON）"); err != nil {
		t.Fatalf("click rule JSON fold: %v", err)
	}
	ttRun.Frame()
	rawRun := strings.Join(ttRun.Texts(), "\n")
	for _, want := range []string{"PRA-RAW", "APV-RAW", "alerts=4", "platform.match-candidates"} {
		if !strings.Contains(rawRun, want) {
			t.Errorf("展开规则巡检 JSON 缺 %q\n%s", want, rawRun)
		}
	}
	// 展开 AI 摘要原始 JSON：Plan ID 与原始工具名出现。
	_, ttPlan := cosPatrolTestRender(t, "owner", newState())
	if err := ttPlan.Click("查看 AI 摘要原始数据（JSON）"); err != nil {
		t.Fatalf("click plan JSON fold: %v", err)
	}
	ttPlan.Frame()
	rawPlan := strings.Join(ttPlan.Texts(), "\n")
	for _, want := range []string{"PLA-RAW", "list_tasks"} {
		if !strings.Contains(rawPlan, want) {
			t.Errorf("展开 AI 摘要 JSON 缺 %q\n%s", want, rawPlan)
		}
	}
}

// ⑬ 待确认草稿：最多 10 条 + 显示全部；空字段不显示零噪声；无 APV ID。
func TestCosPatrolDraftLimitAndNoEmptyMetaNoise(t *testing.T) {
	drafts := make([]cosProactiveDraft, 0, 12)
	for i := 0; i < 12; i++ {
		d := cosProactiveDraft{
			ApprovalID: fmt.Sprintf("APV-D%d", i), Status: "pending",
			OldPlate: fmt.Sprintf("鲁B%04d", i+1), NewPlate: fmt.Sprintf("鲁B%04d", i+101),
		}
		switch i {
		case 0:
			d.Existing = true
		case 1:
			d.Reason = "low_battery"
		case 2:
			d.TaskCount = 2
		}
		drafts = append(drafts, d)
	}
	run := cosProactiveRun{
		ID: "PRA-D", Trigger: "manual", Day: "2026-12-31", Status: "ok",
		DurationMs: cosPatrolPtr64(1000), CreatedAt: "2026-12-31T10:00:00+08:00",
		Summary: cosProactiveSummary{Status: "ok", Day: "2026-12-31", Drafts: drafts},
	}
	texts, tt := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{run}})
	for _, want := range []string{
		"待确认草稿（12）", "显示全部 12 条", "已存在", "原因 低电量", "涉及任务 2 条",
		"鲁B0001 → 鲁B0101", "鲁B0010 → 鲁B0110",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("草稿节缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "鲁B0011 → 鲁B0111") || strings.Contains(texts, "鲁B0012 → 鲁B0112") {
		t.Errorf("默认不应超过 10 条\n%s", texts)
	}
	for _, hidden := range []string{"APV-", "审批 ", "趟数", "原因 —", "涉及任务 0"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("草稿节不应显示零噪声/审批 ID %q\n%s", hidden, texts)
		}
	}
	if _, ok := tt.Find("显示全部 12 条"); !ok {
		t.Fatalf("缺少「显示全部 12 条」按钮\n%s", texts)
	}
	if err := tt.Click("显示全部 12 条"); err != nil {
		t.Fatalf("click 显示全部: %v", err)
	}
	tt.Frame()
	full := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"鲁B0011 → 鲁B0111", "鲁B0012 → 鲁B0112"} {
		if !strings.Contains(full, want) {
			t.Errorf("显示全部后缺 %q\n%s", want, full)
		}
	}
	if strings.Contains(full, "APV-") {
		t.Errorf("显示全部草稿仍不应裸露审批 ID\n%s", full)
	}
}

// ⑭ 空态（owner/viewer 区分）、加载、拉取失败+重试、旧数据保留+刷新失败提示、action 提示色块。
func TestCosPatrolEmptyStatesErrorsAndActionFeedback(t *testing.T) {
	// owner 空态
	texts, ttOwner := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true})
	for _, want := range []string{
		"暂无巡检记录", "点击上方「立即巡检」", "只生成本地待确认草稿，不写平台",
		"AI 摘要（只读，0）", "暂无 AI 摘要", "不会自动调用模型",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("owner 空态缺 %q\n%s", want, texts)
		}
	}
	if _, ok := ttOwner.Find("刷新"); !ok {
		t.Errorf("刷新按钮应存在\n%s", texts)
	}
	if err := ttOwner.Click("刷新"); err != nil {
		t.Errorf("点击刷新不应失败：%v", err)
	}
	ttOwner.Frame()

	// viewer 空态：区分只读提示，不展示 owner 操作引导。
	viewerTexts, _ := cosPatrolTestRender(t, "viewer", &cosPatrolState{tenant: "TEN-UVD", loaded: true})
	for _, want := range []string{"暂无巡检记录", "当前角色只读", "暂无 AI 摘要"} {
		if !strings.Contains(viewerTexts, want) {
			t.Errorf("viewer 空态缺 %q\n%s", want, viewerTexts)
		}
	}
	if strings.Contains(viewerTexts, "点击上方「立即巡检」") || strings.Contains(viewerTexts, "card writer") {
		t.Errorf("viewer 空态不应出现 owner 引导/内部词\n%s", viewerTexts)
	}

	// runs 拉取失败（无旧数据）：错误块 + 重试，不伪装空态。
	errTexts, ttErr := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runsErr: "boom"})
	for _, want := range []string{"巡检历史拉取失败：boom", "重试"} {
		if !strings.Contains(errTexts, want) {
			t.Errorf("runs 错误态缺 %q\n%s", want, errTexts)
		}
	}
	if strings.Contains(errTexts, "暂无巡检记录") {
		t.Errorf("runs 拉取失败不应伪装空态\n%s", errTexts)
	}
	if _, ok := ttErr.Find("重试"); !ok {
		t.Errorf("runs 错误态缺少重试按钮\n%s", errTexts)
	}

	// runs 刷新失败但有旧数据：旧数据仍展示 + 刷新失败提示。
	okRun := cosPatrolTestRun("PRA-OLD", "2026-12-31", "manual", "ok", "ok")
	oldTexts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{okRun}, runsErr: "boom"})
	for _, want := range []string{"最近一次巡检", "刷新失败，以下为上次结果：boom", "重试"} {
		if !strings.Contains(oldTexts, want) {
			t.Errorf("runs 有旧数据刷新失败缺 %q\n%s", want, oldTexts)
		}
	}

	// plans 刷新失败但有旧摘要：旧摘要仍展示 + 刷新失败提示 + 重试。
	oldPlan := cosProactivePlan{ID: "PLA-OLD", Status: "ok", CreatedAt: "2026-12-31T10:05:00+08:00", EvidenceCount: 1, Text: "旧摘要正文"}
	planErrTexts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{
		tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{okRun}, plans: []cosProactivePlan{oldPlan}, plansErr: "plans boom",
	})
	for _, want := range []string{"最近一次 AI 摘要", "旧摘要正文", "刷新失败，以下为上次结果：plans boom", "重试"} {
		if !strings.Contains(planErrTexts, want) {
			t.Errorf("plans 有旧数据刷新失败缺 %q\n%s", want, planErrTexts)
		}
	}

	// 首次加载中。
	loadingTexts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loading: true})
	if !strings.Contains(loadingTexts, "正在读取巡检数据…") {
		t.Errorf("加载态缺提示\n%s", loadingTexts)
	}

	// actionErr / actionNote 用语义色块（文本仍真实显示）。
	actionErrTexts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{okRun}, actionErr: "立即巡检失败：平台错误"})
	if !strings.Contains(actionErrTexts, "立即巡检失败：平台错误") {
		t.Errorf("actionErr 未显示\n%s", actionErrTexts)
	}
	actionNoteTexts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{okRun}, actionNote: "AI 摘要已生成（只读，不写平台、不建审批）"})
	if !strings.Contains(actionNoteTexts, "AI 摘要已生成（只读，不写平台、不建审批）") {
		t.Errorf("actionNote 未显示\n%s", actionNoteTexts)
	}
}

// ⑮ AI 摘要正文按 Markdown 渲染：模型返回的 **粗体**、编号列表不原样显示标记。
func TestCosPatrolPlanMarkdownRendered(t *testing.T) {
	plan := cosProactivePlan{
		ID: "PLA-MD", Status: "ok", Trigger: "manual",
		CreatedAt: "2026-12-31T10:05:00+08:00",
		Text:      "**重点** 先核对两条待卸。\n\n1. 第一件事\n2. 第二件事",
	}
	texts, _ := cosPatrolTestRender(t, "owner", &cosPatrolState{
		tenant: "TEN-UVD", loaded: true, plans: []cosProactivePlan{plan},
	})
	for _, want := range []string{"重点", "先核对两条待卸", "第一件事", "第二件事"} {
		if !strings.Contains(texts, want) {
			t.Errorf("Markdown 渲染后缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "**") {
		t.Errorf("Markdown 标记不应原样显示\n%s", texts)
	}
}

// ⑯ 技术错误人话化：401 Invalid token / Python 异常不在主视图裸露，原始 error 仍留在技术 JSON。
func TestCosPatrolTechnicalErrorsHumanized(t *testing.T) {
	failed := cosProactiveRun{
		ID: "PRA-401", Trigger: "scheduler", Day: "2026-12-31", Status: "failed",
		Error:   "平台返回 HTTP 401: {'detail':'Invalid token'}",
		Summary: cosProactiveSummary{Status: "failed", Day: "2026-12-31"},
		Steps: []cosProactiveStep{{
			Seq: 1, Name: "observe_plan_draft", Status: "failed",
			Summary: "平台返回 HTTP 401: {'detail':'Invalid token'}",
		}},
	}
	old := cosProactiveRun{
		ID: "PRA-ATTR", Trigger: "scheduler", Day: "2026-12-30", Status: "failed",
		Error:   "AttributeError: module 'app.services.ops_autopilot' has no attribute 'scan_and_draft'",
		Summary: cosProactiveSummary{Status: "failed"},
	}
	st := &cosPatrolState{tenant: "TEN-UVD", loaded: true, runs: []cosProactiveRun{failed, old}}
	texts, _ := cosPatrolTestRender(t, "owner", st)
	for _, want := range []string{
		"平台访问令牌无效或已过期，请刷新平台凭据后重试",
		"巡检后台服务出错，未完成核实",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("技术错误未人话化，缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{"Invalid token", "AttributeError", "scan_and_draft"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("主视图不应裸露原始技术错误 %q\n%s", hidden, texts)
		}
	}
	// 展开规则巡检原始 JSON：原始 error 仍可查。
	_, tt := cosPatrolTestRender(t, "owner", st)
	if err := tt.Click("查看规则巡检原始数据（JSON）"); err != nil {
		t.Fatalf("click rule JSON fold: %v", err)
	}
	tt.Frame()
	raw := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Invalid token", "AttributeError"} {
		if !strings.Contains(raw, want) {
			t.Errorf("原始数据折叠缺原始错误 %q\n%s", want, raw)
		}
	}
}

// ⑰ AI 摘要失败原因人话化：后台 AttributeError 不在主视图裸露，原始 error 仍在 AI 摘要 JSON 折叠。
func TestCosPatrolPlanErrorsHumanized(t *testing.T) {
	attrErr := "AttributeError: 'dict' object has no attribute 'payload_model'"
	latest := cosProactivePlan{
		ID: "PLA-FAIL", Status: "failed", Trigger: "manual", DurationMs: cosPatrolPtr64(4), EvidenceCount: 0,
		CreatedAt: "2026-12-31T20:39:00+08:00", Error: attrErr,
	}
	older := cosProactivePlan{
		ID: "PLA-FAIL-2", Status: "failed", Trigger: "manual", DurationMs: cosPatrolPtr64(4),
		CreatedAt: "2026-12-31T20:38:00+08:00", Error: attrErr,
	}
	noTools := cosProactivePlan{
		ID: "PLA-NOTOOL", Status: "failed", Trigger: "scheduler", DurationMs: cosPatrolPtr64(1200),
		CreatedAt: "2026-12-31T20:37:00+08:00", Error: "模型没有调用任何只读工具；无证据的建议不采用",
	}
	st := &cosPatrolState{tenant: "TEN-UVD", loaded: true, plans: []cosProactivePlan{latest, older, noTools}}
	texts, tt := cosPatrolTestRender(t, "owner", st)
	for _, want := range []string{
		"AI 摘要后台服务出错，未生成建议（详情见技术详情）",
		"模型没有调用任何只读工具；无证据的建议不采用",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("AI 摘要错误未人话化，缺 %q\n%s", want, texts)
		}
	}
	for _, hidden := range []string{"AttributeError", "payload_model"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("AI 摘要主视图不应裸露原始技术错误 %q\n%s", hidden, texts)
		}
	}
	// 展开 AI 摘要原始 JSON：原始 error 仍可查（历史失败也不隐藏）。
	if err := tt.Click("查看 AI 摘要原始数据（JSON）"); err != nil {
		t.Fatalf("click plan JSON fold: %v", err)
	}
	tt.Frame()
	raw := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"AttributeError", "payload_model"} {
		if !strings.Contains(raw, want) {
			t.Errorf("AI 摘要原始数据折叠缺原始错误 %q\n%s", want, raw)
		}
	}
}
