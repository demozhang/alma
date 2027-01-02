package app

// UP0-02 + UP0-11 整合守卫（2027-01-01）：
//   · 状态单源：不再有 UP0-11 平行词典（cosPlatformTaskStatusDisplay/cosTaskCount 已删）。
//   · 评审非阻断小问题：cosUXCopyNote 按错误行 keyed（不串「已复制」）；403 诊断保留 RFC7807 code/request_id；
//     报警横幅失败中文 + 重试（httptest 真实计数）；抽屉遮罩点击关闭 / 标题带标签切换。
//   · prod web 热更（0a7fd7122 = 聊天热修 + 任务生成单）在整合后仍保留（建单入口/浮层/代理头）。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// P2-1：错误行复制回执按原始错误 hash 分账，不同错误行之间不串「已复制」。
func TestCosUVDIntegrationErrCopyReceiptScopedPerError(t *testing.T) {
	cosUXGuardSetup(t)
	p := themeLightForTest()
	renderErr := func(raw string) *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(620).Height(260).Children(func() {
				cosErrLine(c, p, raw)
			})
		}, 640, 280)
		tt.Frame()
		return tt
	}
	rawA := `平台任务拉取失败（HTTP 500）：{"code":"PLATFORM_UPSTREAM","detail":"boom","request_id":"REQ-A"}`
	rawB := `平台任务拉取失败（HTTP 500）：{"code":"PLATFORM_UPSTREAM","detail":"boom","request_id":"REQ-B"}`

	ttA := renderErr(rawA)
	if err := ttA.Click("复制诊断信息"); err != nil {
		t.Fatalf("点复制诊断信息: %v", err)
	}
	ttA.Frame()
	if !strings.Contains(strings.Join(ttA.Texts(), "\n"), "已复制") {
		t.Fatalf("复制后应有可见回执「已复制」\n%s", strings.Join(ttA.Texts(), "\n"))
	}
	// 另一条错误行（不同 raw）不应继承上一行的「已复制」。
	ttB := renderErr(rawB)
	if txt := strings.Join(ttB.Texts(), "\n"); strings.Contains(txt, "已复制") {
		t.Errorf("另一条错误行不应显示上一行的「已复制」\n%s", txt)
	}
	// 同一条错误再次渲染：本行回执仍在（按 raw hash 命中）。
	ttA2 := renderErr(rawA)
	if txt := strings.Join(ttA2.Texts(), "\n"); !strings.Contains(txt, "已复制") {
		t.Errorf("同一错误行重渲染应保留本行「已复制」\n%s", txt)
	}
}

// P2-2：403 主文案中文人话不改写原始错误；复制诊断信息保留 RFC7807 code/request_id，且无无效重试。
func TestCosUVDIntegration403KeepsRFC7807Diagnostics(t *testing.T) {
	panel := cosUXGuardSetup(t)
	a := &App{}
	raw := `平台任务不可用（HTTP 403）：{"code":"FORBIDDEN","detail":"无权访问平台任务","request_id":"REQ-403-RAW"}`
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD", err: raw}
	tt := cosUXRenderBrief(t, a, panel, 640, 900)
	txt := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"没有权限查看今日运营", "追踪号 REQ-403-RAW", "复制诊断信息"} {
		if !strings.Contains(txt, want) {
			t.Errorf("403 错误态缺 %q\n%s", want, txt)
		}
	}
	for _, bad := range []string{"HTTP 403", "FORBIDDEN", "重试", "今日暂无任务"} {
		if strings.Contains(txt, bad) {
			t.Errorf("403 主文案不应显示 %q（不混空态/技术枚举/无效重试）\n%s", bad, txt)
		}
	}
	if err := tt.Click("复制诊断信息"); err != nil {
		t.Fatalf("403 点复制诊断信息: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "HTTP 403") || !strings.Contains(got, "FORBIDDEN") || !strings.Contains(got, "REQ-403-RAW") {
		t.Errorf("403 复制诊断信息应保留原始 RFC7807 code/request_id：%q", got)
	}
}

// P2-4：报警横幅失败显示中文人话 + 可重试；点重试真实触发重新请求（httptest 计数）；403 不给重试。
func TestCosUVDIntegrationAlertsBannerErrorRetry(t *testing.T) {
	panel := cosUXGuardSetup(t)
	a := &App{}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tenants/TEN-UVD/platform/ops-alerts":
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"read_only":true,"source":"platform","day":"2026-12-31","counts":{"total":0},"low_battery":[],"task_delay":[],"pending_unload":[]}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"detail":"not found"}`))
		}
	}))
	defer srv.Close()

	// 首帧无 hc：cosOpsAlertsEnsure 直接返回，只渲染已有错误（避免自动拉取干扰重试计数）。
	panel.client.base = srv.URL
	panel.client.hc = nil
	cosOpsAlertsSt.mu.Lock()
	cosOpsAlertsSt.tenant = "TEN-UVD"
	cosOpsAlertsSt.loading = false
	cosOpsAlertsSt.data = nil
	cosOpsAlertsSt.at = time.Now()
	cosOpsAlertsSt.err = `无人车运营报警拉取失败（HTTP 500）：{"code":"UPSTREAM","detail":"boom"}`
	cosOpsAlertsSt.mu.Unlock()
	render := func() *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(640).Height(420).Children(func() {
				a.cosOpsAlertsBanner(c, panel, themeLightForTest())
			})
		}, 660, 440)
		tt.Frame()
		return tt
	}
	tt := render()
	txt := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"无人车运营报警读取失败", "服务暂时不可用", "重试"} {
		if !strings.Contains(txt, want) {
			t.Errorf("报警横幅失败态缺 %q\n%s", want, txt)
		}
	}
	for _, bad := range []string{"HTTP 500", "UPSTREAM", "boom"} {
		if strings.Contains(txt, bad) {
			t.Errorf("报警横幅失败态不应露技术枚举 %q\n%s", bad, txt)
		}
	}

	// 给上真实 HTTP 客户端后点重试 → 触发一次 /platform/ops-alerts 请求并恢复数据。
	panel.client.hc = srv.Client()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点报警横幅重试: %v", err)
	}
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cosOpsAlertsSt.mu.Lock()
		loading := cosOpsAlertsSt.loading
		cosOpsAlertsSt.mu.Unlock()
		if !loading {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if hits.Load() != 1 {
		t.Errorf("点重试应重新请求 /platform/ops-alerts 一次：hits=%d", hits.Load())
	}
	if d := cosOpsAlertsSnapshot(); d == nil {
		t.Errorf("重试后应写入报警数据")
	}

	// 403：无权限人话但无重试按钮（4xx 不重试）。
	cosOpsAlertsSt.mu.Lock()
	cosOpsAlertsSt.loading = false
	cosOpsAlertsSt.data = nil
	cosOpsAlertsSt.err = `无人车运营报警拉取失败（HTTP 403）：{"code":"FORBIDDEN","detail":"无权访问"}`
	cosOpsAlertsSt.mu.Unlock()
	panel.client.hc = nil
	tt = render()
	txt = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(txt, "无人车运营报警读取失败") {
		t.Errorf("403 报警横幅应显示中文错误\n%s", txt)
	}
	if strings.Contains(txt, "重试") {
		t.Errorf("403 报警横幅不应给重试按钮\n%s", txt)
	}
}

// P2-4 + 基线保留：窄屏抽屉遮罩点击关闭；标题带标签在打开时切到「今日运营 · 收起」；
// 同时验证 prod 热更（任务生成单 0a7fd7122）的「建单」入口仍在无人车工作台。
func TestCosUVDIntegrationDrawerMaskTitleAndTaskFormEntry(t *testing.T) {
	panel := cosUXGuardSetup(t)
	panel.section = cosSecWorkbench
	a := &App{}
	cosUXBriefState(&cosPlatformTasks{
		Day: "2026-12-31", Total: 2, Source: "platform",
		Counts: map[string]int{"enroute": 1, "planned": 1},
		Items: []cosPlatformTask{
			{TaskNo: "DP-261231-001", PlateNo: "鲁B20132T", Status: "enroute", EffectiveStatus: "enroute", Origin: "A", Dest: "B"},
			{TaskNo: "DP-261231-002", PlateNo: "鲁B30094T", Status: "planned", EffectiveStatus: "planned", Origin: "A", Dest: "B"},
		},
	}, &cosVehicleSummary{Total: 2, Counts: map[string]int{"online": 2}})
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(390).Height(1100).Children(func() {
			a.cosUVDWorkbenchContent(c, panel, themeLightForTest())
		})
	}, 390, 1100)
	tt.Frame()
	if !tt.HasText("建单") {
		t.Errorf("整合后应保留 prod 热更的任务生成单入口「建单」\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if err := tt.Click("今日运营"); err != nil {
		t.Fatalf("点今日运营模块入口: %v", err)
	}
	tt.Frame()
	dt := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(dt, "模块 · 今日运营") {
		t.Fatalf("抽屉未打开\n%s", dt)
	}
	if !strings.Contains(dt, "今日运营 · 收起") {
		t.Errorf("抽屉打开时标题带入口应显示「今日运营 · 收起」\n%s", dt)
	}
	// 390 宽抽屉宽 366（winW-24），左侧遮罩约 24px：点遮罩空白处应关闭。
	tt.ClickAt(6, 550)
	tt.Frame()
	if closed := strings.Join(tt.Texts(), "\n"); strings.Contains(closed, "模块 · 今日运营") {
		t.Errorf("点击抽屉遮罩应关闭抽屉\n%s", closed)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "今日运营") {
		t.Errorf("遮罩关闭后标题带应恢复「今日运营」入口")
	}

	// 标题带「今日运营 · 收起」按钮回调：直接渲染主线程验证点击后 drawerOpen=false
	//（窄屏抽屉 overlay 打开时会盖住标题带，UI 点击由遮罩/Esc/关闭按钮关；按钮本身也要能收）。
	rs := cosUVDRightGet()
	rs.drawer = true
	rs.drawerOpen = true
	rs.menuOpen = false
	rs.lastSec = cosSecWorkbench
	wb := cosWBGet()
	ttTitle := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(390).Height(700).Children(func() {
			a.cosWorkbenchThread(c, panel, themeLightForTest(), nil, wb, nil)
		})
	}, 390, 720)
	ttTitle.Frame()
	if !strings.Contains(strings.Join(ttTitle.Texts(), "\n"), "今日运营 · 收起") {
		t.Fatalf("打开抽屉时标题带入口应为「今日运营 · 收起」\n%s", strings.Join(ttTitle.Texts(), "\n"))
	}
	if err := ttTitle.Click("今日运营 · 收起"); err != nil {
		t.Fatalf("点标题带收起按钮: %v", err)
	}
	ttTitle.Frame()
	if rs.drawerOpen {
		t.Errorf("点「今日运营 · 收起」应把抽屉置为收起")
	}
}

// 源码守卫：状态单源（无平行词典/旧 cosTaskCount）、复制回执分账、热修入口未丢。
func TestCosUVDIntegrationSingleSourceAndHotfixSourceGuard(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	brief := read("cos_unmanned_brief.go")
	wb := read("cos_uvd_workbench.go")
	unified := read("cos_unified_workbench.go")
	uiSrc := read("cos_ui.go")
	statusSrc := read("cos_uvd_task_status.go")
	for _, banned := range []string{"func cosPlatformTaskStatusDisplay", "func cosTaskCount", "func cosPlatformTaskStatusLabel(st string) string {\n\tswitch"} {
		if strings.Contains(brief, banned) {
			t.Errorf("cos_unmanned_brief.go 仍含平行状态词典片段 %q（必须以 cos_uvd_task_status.go 为单源）", banned)
		}
	}
	for _, want := range []string{"cosUVDTaskCopyText(tk)", "cosErrLineWithMessage", "cosUXCopyReceiptLine", "cosUVDTaskStatusBadge"} {
		if !strings.Contains(brief, want) {
			t.Errorf("cos_unmanned_brief.go 缺整合片段 %q", want)
		}
	}
	for _, want := range []string{"cosUVDDrawerOverlay", "cosTaskFormOverlay", "cosUVDTaskDisplayCounts", "平台标记已完成", "今天先做什么"} {
		if !strings.Contains(wb, want) {
			t.Errorf("cos_uvd_workbench.go 缺整合片段 %q", want)
		}
	}
	for _, want := range []string{"wb-task-form", "cosTaskFormIntercept", "cosWBThreadTitle", "wb-uvd-right-drawer", "wb-uvd-right-expand"} {
		if !strings.Contains(unified, want) {
			t.Errorf("cos_unified_workbench.go 缺整合/热修片段 %q", want)
		}
	}
	// Orca 风格去掉了助手消息头的 Re: 主题，真实首条用户消息标题仍在本地会话 helper 里。
	if !strings.Contains(read("cos_wb_threads_local.go"), "cosWBThreadSubject") {
		t.Errorf("cos_wb_threads_local.go 缺真实会话主题片段 %q", "cosWBThreadSubject")
	}
	if !strings.Contains(uiSrc, "已复制诊断信息:") || !strings.Contains(statusSrc, "cosUVDTaskStatusDefs") {
		t.Errorf("cos_ui.go/cos_uvd_task_status.go 缺回执分账或 9 态单源")
	}
}
