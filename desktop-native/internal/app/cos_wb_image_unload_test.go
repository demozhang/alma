package app

// 会话工作台「发图 = 卸货确认」测试（2026-12-31）：
//   · 图片三选一只在无人车能力 + owner/ops 可见；viewer 无入口不可写；非无人车旧行为不变；
//   · 选「1 卸货确认」→ 带【图片分类：卸货确认】+ image_purpose=unload_photo → 定位今日到站待卸
//     任务 → 真实 POST /platform/tasks/{id}/confirm-unload → 成功/失败/多候选/幂等如实显示；
//   · 其他选项/未选/回答说不是现场照/OP 空车/多候选取消 均不写；400 有货单自动 proxy=true 重试一次。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const cosWBImageTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

type cosWBImageConfirmReq struct {
	Path   string
	TaskID string
	Proxy  bool
	Body   map[string]any
}

type cosWBImageConfirmReply struct {
	Status int
	Body   map[string]any
}

type cosWBImageUnloadFixture struct {
	mu             sync.Mutex
	srv            *httptest.Server
	chatRequests   []map[string]any
	taskQueries    []string
	confirmReqs    []cosWBImageConfirmReq
	rejectPaths    []string
	streamAnswer   string
	unloadRequest  map[string]any
	taskItems      []map[string]any
	tasksStatus    int
	confirmReplies []cosWBImageConfirmReply
}

func newCosWBImageUnloadFixture(t *testing.T) *cosWBImageUnloadFixture {
	t.Helper()
	f := &cosWBImageUnloadFixture{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/chat/stream"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.chatRequests = append(f.chatRequests, body)
			ans, ur := f.streamAnswer, f.unloadRequest
			f.mu.Unlock()
			resp := map[string]any{"answer": ans, "model": "deepseek-flash"}
			if ur != nil {
				resp["unload_request"] = ur
			}
			b, _ := json.Marshal(map[string]any{"type": "done", "response": resp})
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
		case strings.HasSuffix(p, "/platform/tasks"):
			day := r.URL.Query().Get("day")
			f.mu.Lock()
			if day != "" {
				f.taskQueries = append(f.taskQueries, day)
			}
			st := f.tasksStatus
			items := append([]map[string]any(nil), f.taskItems...)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if st >= 400 {
				w.WriteHeader(st)
				_, _ = io.WriteString(w, `{"code":"PLATFORM_UNAVAILABLE","detail":"平台任务读取失败"}`)
				return
			}
			if day == "" {
				day = cosOpsToday()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"day": day, "items": items})
		case strings.Contains(p, "/platform/tasks/") && strings.HasSuffix(p, "/confirm-unload"):
			seg := strings.TrimSuffix(p, "/confirm-unload")
			idx := strings.LastIndex(seg, "/")
			taskID := seg[idx+1:]
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			proxy, _ := body["proxy"].(bool)
			f.mu.Lock()
			f.confirmReqs = append(f.confirmReqs, cosWBImageConfirmReq{Path: p, TaskID: taskID, Proxy: proxy, Body: body})
			rep := cosWBImageConfirmReply{Status: 200, Body: map[string]any{"ok": true}}
			if len(f.confirmReplies) > 0 {
				rep = f.confirmReplies[0]
				f.confirmReplies = f.confirmReplies[1:]
			}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(rep.Status)
			_ = json.NewEncoder(w).Encode(rep.Body)
		case strings.Contains(p, "/approvals/") && strings.HasSuffix(p, "/reject"):
			f.mu.Lock()
			f.rejectPaths = append(f.rejectPaths, p)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{}`)
		case strings.HasSuffix(p, "/platform/ops-alerts"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"read_only":true,"counts":{},"low_battery":[],"task_delay":[],"pending_unload":[]}`)
		case strings.HasSuffix(p, "/platform/vehicle-summary"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"total":0,"counts":{}}`)
		case strings.HasSuffix(p, "/screen-brief"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"title":"","lines":[]}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"detail":"not found"}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *cosWBImageUnloadFixture) setStream(answer string, ur map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streamAnswer = answer
	f.unloadRequest = ur
}

func (f *cosWBImageUnloadFixture) setTasks(items ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taskItems = items
}

func (f *cosWBImageUnloadFixture) setConfirmReplies(reps ...cosWBImageConfirmReply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.confirmReplies = reps
}

func (f *cosWBImageUnloadFixture) confirms() []cosWBImageConfirmReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cosWBImageConfirmReq(nil), f.confirmReqs...)
}

func (f *cosWBImageUnloadFixture) rejects() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.rejectPaths...)
}

func (f *cosWBImageUnloadFixture) chats() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.chatRequests...)
}

func (f *cosWBImageUnloadFixture) queries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.taskQueries...)
}

func cosWBImageTaskRow(id int, no, plate, status string, extra map[string]any) map[string]any {
	row := map[string]any{
		"task_id": id, "task_no": no, "plate_no": plate, "status": status,
		"billing": 1, "unloaded_at": nil,
	}
	for k, v := range extra {
		row[k] = v
	}
	return row
}

// cosWBImageTestSetup 建一个无人车工作台测试面板：能力表/全局状态隔离并恢复。
func cosWBImageTestSetup(t *testing.T, f *cosWBImageUnloadFixture, tenant, tenantName, role string, caps map[string]bool) (*App, *cosPanel, *cosWBState) {
	t.Helper()
	oldWB, oldOps, oldUnmanned, oldMain := cosWBSt, cosOpsAlertsSt, cosUnmannedSt, cosMainSt
	t.Cleanup(func() { cosWBSt, cosOpsAlertsSt, cosUnmannedSt, cosMainSt = oldWB, oldOps, oldUnmanned, oldMain })
	t.Setenv("COS_CAPABILITY_GATE", "on")
	cosTenantCapReset()
	t.Cleanup(cosTenantCapReset)
	if caps != nil {
		cosTenantCapMu.Lock()
		cosTenantCapByTenant[tenant] = &cosTenantCapEntry{ok: true, caps: caps, at: time.Now()}
		cosTenantCapMu.Unlock()
	}
	cosWBSt = &cosWBState{tenant: tenant, chat: map[string][]cosWorkChatMsg{}}
	cosOpsAlertsSt = &cosOpsAlertsState{}
	cosUnmannedSt = &cosUnmannedState{tenant: tenant}
	c := &cosClient{
		base: f.srv.URL, hc: f.srv.Client(), tenant: tenant, tenantName: tenantName,
		role: role, roleLabel: "运营", userID: "USR-" + role, email: "test@example.com",
	}
	panel := &cosPanel{client: c, prefix: "uvd-img-", section: cosSecInbox}
	cosMainSt = panel
	return &App{}, panel, cosWBSt
}

func cosWBImageRender(t *testing.T, a *App, panel *cosPanel, wb *cosWBState) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1100).Height(1000).Children(func() {
			a.cosWorkbenchThread(ctx, panel, themeLightForTest(), nil, wb, nil)
		})
	}, 1120, 1020)
	tt.Frame()
	return tt
}

func cosWBImageWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

func cosWBImageUVDCaps() map[string]bool {
	return map[string]bool{cosCapKeyUnmannedWorkspace: true, cosCapKeyOpsAlerts: true, cosCapKeyDailyFinance: true, cosCapKeyFinanceTabs: true}
}

// 三选一：上传图片后出现清晰三选项，默认未选不自动确认；点击可切换选中。
func TestCosWBImageUnloadChooserAndSelection(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	// 能力表说无人车（租户名不含「无人车」也成立：不硬编码租户名）。
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-UVD", "华北运营主体甲", "ops", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	wb.imageNames = []string{"snow-truck.png"}
	tt := cosWBImageRender(t, a, panel, wb)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"图片处理：", "1 卸货确认", "2 异常", "3 其他", "未选分类：不自动确认卸货"} {
		if !strings.Contains(texts, want) {
			t.Errorf("图片三选一缺 %q\n%s", want, texts)
		}
	}
	if wb.imagePurpose != "" {
		t.Fatalf("默认不应预选图片分类，got %q", wb.imagePurpose)
	}
	if err := tt.Click("1 卸货确认"); err != nil {
		t.Fatalf("点击 1 卸货确认 失败: %v", err)
	}
	tt.Frame()
	if wb.imagePurpose != cosWBImagePurposeUnload {
		t.Fatalf("点选后 imagePurpose = %q，want unload", wb.imagePurpose)
	}
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "已选：卸货确认") {
		t.Errorf("选中后应显示已选说明\n%s", got)
	}
	if err := tt.Click("2 异常"); err != nil {
		t.Fatalf("点击 2 异常 失败: %v", err)
	}
	tt.Frame()
	if wb.imagePurpose != cosWBImagePurposeException {
		t.Fatalf("切到异常后 imagePurpose = %q", wb.imagePurpose)
	}
	if err := tt.Click("3 其他"); err != nil {
		t.Fatalf("点击 3 其他 失败: %v", err)
	}
	tt.Frame()
	if wb.imagePurpose != cosWBImagePurposeOther {
		t.Fatalf("切到其他后 imagePurpose = %q", wb.imagePurpose)
	}
	// 移除最后一张图后分类清空，不残留到下一张图。
	a.cosWBRemoveImage(0)
	if wb.imagePurpose != "" {
		t.Fatalf("移除图片后应清空分类，got %q", wb.imagePurpose)
	}
}

// 能力注册表门控：能力说无人车才有三选一；能力关闭即使名字叫无人车也不显示；旧回退/非无人车/viewer 兼容。
func TestCosWBImageUnloadCapabilityGateAndLegacyFallback(t *testing.T) {
	cases := []struct {
		name       string
		tenantName string
		role       string
		caps       map[string]bool
		gateOff    bool
		want       bool
	}{
		{"能力=无人车(名字不含无人车)", "华北运营主体甲", "ops", map[string]bool{cosCapKeyUnmannedWorkspace: true}, false, true},
		{"能力=盛包(名字叫无人车也不显示)", "无人车运营台账", "owner", map[string]bool{cosCapKeyUnmannedWorkspace: false, cosCapKeyShengbaoWorkspace: true}, false, false},
		{"能力=无人车但viewer只读", "无人车运营台账", "viewer", map[string]bool{cosCapKeyUnmannedWorkspace: true}, false, false},
		{"旧后端回退(开关off+名字含无人车)", "无人车运营台账", "ops", nil, true, true},
		{"旧后端回退(开关off+盛包)", "盛包运营", "owner", nil, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCosWBImageUnloadFixture(t)
			a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-GATE", tc.tenantName, tc.role, tc.caps)
			if tc.gateOff {
				t.Setenv("COS_CAPABILITY_GATE", "off")
			}
			wb.images = []string{cosWBImageTestPNG}
			tt := cosWBImageRender(t, a, panel, wb)
			texts := strings.Join(tt.Texts(), "\n")
			has := strings.Contains(texts, "1 卸货确认")
			if has != tc.want {
				t.Fatalf("三选一可见=%v，want %v\n%s", has, tc.want, texts)
			}
			if !tc.want && strings.Contains(texts, "图片处理：") {
				t.Fatalf("不可见时不应显示图片处理条\n%s", texts)
			}
		})
	}
}

// 选「1 卸货确认」→ 带前缀/结构化字段 → 真实 confirm-unload(task id) → 成功回执 + 作废重复审批。
func TestCosWBImageUnloadAutoConfirmSingleCandidate(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	f.setStream("识别到车牌 鲁B20146T，DP-261224-161 已到站待卸。",
		map[string]any{"id": "APV-IMG-1", "plate_no": "鲁B20146T"})
	f.setTasks(
		cosWBImageTaskRow(276270, "DP-261224-161", "鲁B20146T", "arrived", nil),
		cosWBImageTaskRow(276271, "DP-261224-162", "鲁B99999T", "arrived", nil),
	)
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-AUTO", "华北运营主体甲", "ops", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	wb.imageNames = []string{"车牌.png"}
	wb.input = "雪地里的货车车牌照"
	tt := cosWBImageRender(t, a, panel, wb)
	if err := tt.Click("1 卸货确认"); err != nil {
		t.Fatalf("点击 1 卸货确认: %v", err)
	}
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送: %v", err)
	}
	roleKey := cosUVDChatRoleKey
	cosWBImageWait(t, "自动确认完成", func() bool {
		msgs := wb.chat[roleKey]
		return !wb.busy && len(msgs) >= 2 && msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateDone
	})
	chats := f.chats()
	if len(chats) != 1 {
		t.Fatalf("chat 请求数 = %d，want 1", len(chats))
	}
	body := chats[0]
	if got := body["question"]; got != "【图片分类：卸货确认】雪地里的货车车牌照" {
		t.Errorf("question = %v", got)
	}
	if got := body["image_purpose"]; got != "unload_photo" {
		t.Errorf("image_purpose = %v，want unload_photo", got)
	}
	if _, ok := body["image_purpose_note"]; ok {
		t.Errorf("卸货确认不应带 image_purpose_note: %v", body["image_purpose_note"])
	}
	if imgs, _ := body["images"].([]any); len(imgs) != 1 {
		t.Errorf("images 应带 1 张，got %v", body["images"])
	}
	if qs := f.queries(); len(qs) == 0 || qs[0] != cosOpsToday() {
		t.Errorf("定位今日任务应带 day=%s，got %v", cosOpsToday(), qs)
	}
	creqs := f.confirms()
	if len(creqs) != 1 {
		t.Fatalf("confirm-unload 调用 %d 次，want 1：%+v", len(creqs), creqs)
	}
	wantPath := "/v1/tenants/TEN-IMG-AUTO/platform/tasks/276270/confirm-unload"
	if creqs[0].Path != wantPath || creqs[0].TaskID != "276270" || creqs[0].Proxy {
		t.Errorf("confirm-unload 请求不对：%+v (want path=%s)", creqs[0], wantPath)
	}
	rejs := f.rejects()
	if len(rejs) != 1 || rejs[0] != "/v1/tenants/TEN-IMG-AUTO/approvals/APV-IMG-1/reject" {
		t.Errorf("成功后应作废重复本地确认卡，reject=%v", rejs)
	}
	msgs := wb.chat[roleKey]
	if msgs[0].ImagePurpose != cosWBImagePurposeUnload {
		t.Errorf("用户消息应记录图片分类 unload，got %q", msgs[0].ImagePurpose)
	}
	if !strings.Contains(msgs[1].Unload.Message, "✅ 已自动确认卸货：DP-261224-161") {
		t.Errorf("回执文案不对：%q", msgs[1].Unload.Message)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"卸货确认", "已确认卸货", "✅ 已自动确认卸货：DP-261224-161", "图片分类：卸货确认"} {
		if !strings.Contains(texts, want) {
			t.Errorf("会话渲染缺 %q\n%s", want, texts)
		}
	}
}

// 只发图片不写字也可发送（旧 Slack 同款默认问句），仍按所选分类带前缀/字段。
func TestCosWBImageUnloadImageOnlySendUsesDefaultQuestion(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	f.setStream("看到图片", nil)
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-ONLY", "华北运营主体甲", "ops", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	wb.input = ""
	tt := cosWBImageRender(t, a, panel, wb)
	if err := tt.Click("1 卸货确认"); err != nil {
		t.Fatalf("点击 1 卸货确认: %v", err)
	}
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("带图空文本时应允许点击发送: %v", err)
	}
	roleKey := cosUVDChatRoleKey
	cosWBImageWait(t, "图片-only 发送完成", func() bool {
		return !wb.busy && len(wb.chat[roleKey]) >= 2
	})
	chats := f.chats()
	if len(chats) != 1 {
		t.Fatalf("chat 请求数 = %d", len(chats))
	}
	wantQ := "【图片分类：卸货确认】" + cosWBImageDefaultQuestion
	if got := chats[0]["question"]; got != wantQ {
		t.Errorf("question = %v，want %v", got, wantQ)
	}
	msgs := wb.chat[roleKey]
	if msgs[0].Text != cosWBImageDefaultQuestion {
		t.Errorf("用户气泡默认问句 = %q", msgs[0].Text)
	}
	// 没生成 unload_request → 如实「未自动确认」，绝不写平台。
	cosWBImageWait(t, "未生成确认卡时如实提示", func() bool {
		return msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateSkipped
	})
	if len(f.confirms()) != 0 {
		t.Fatalf("没有确认卡不应写平台: %+v", f.confirms())
	}
}

// 取消/其他选项/未选/回答说不是现场照/OP 空车 一律不写平台。
func TestCosWBImageUnloadNonUnloadChoicesDoNotWrite(t *testing.T) {
	type tc struct {
		name          string
		clickLabel    string
		answer        string
		tasks         []map[string]any
		wantQuestion  string
		wantPurpose   string
		wantNote      string
		wantState     string
		wantMsgSubstr string
		noUnloadCard  bool
	}
	row := func() []map[string]any {
		return []map[string]any{cosWBImageTaskRow(300, "DP-261224-300", "鲁B20146T", "arrived", nil)}
	}
	cases := []tc{
		{
			name: "选2异常", clickLabel: "2 异常", answer: "识别到车牌 鲁B20146T，DP-261224-300 到站待卸。",
			tasks: row(), wantQuestion: "【图片分类：异常】看一下这张图", wantPurpose: "other", wantNote: "异常",
			noUnloadCard: true,
		},
		{
			name: "选3其他", clickLabel: "3 其他", answer: "识别到车牌 鲁B20146T，DP-261224-300 到站待卸。",
			tasks: row(), wantQuestion: "【图片分类：其他】看一下这张图", wantPurpose: "other", wantNote: "其他",
			noUnloadCard: true,
		},
		{
			name: "默认未选不自动确认", clickLabel: "", answer: "识别到车牌 鲁B20146T，DP-261224-300 到站待卸。",
			tasks: row(), wantQuestion: "看一下这张图", wantPurpose: "other",
			noUnloadCard: true,
		},
		{
			name: "回答说不是现场照", clickLabel: "1 卸货确认",
			answer: "图上两张都是车尾牌照照，不是卸货现场照，需要补一张现场卸货照；DP-261224-300 已到站待卸。",
			tasks:  row(), wantQuestion: "【图片分类：卸货确认】看一下这张图", wantPurpose: "unload_photo",
			wantState: cosWBUnloadStateSkipped, wantMsgSubstr: "请按提示补拍",
		},
		{
			name: "OP空车completed排除", clickLabel: "1 卸货确认",
			answer: "识别到 OP-48852396 已完成。",
			tasks: []map[string]any{cosWBImageTaskRow(301, "OP-48852396", "鲁B20146T", "completed",
				map[string]any{"billing": 0})},
			wantQuestion: "【图片分类：卸货确认】看一下这张图", wantPurpose: "unload_photo",
			wantState: cosWBUnloadStateSkipped, wantMsgSubstr: "没有找到",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newCosWBImageUnloadFixture(t)
			f.setStream(c.answer, map[string]any{"id": "APV-IMG-NOWRITE", "plate_no": "鲁B20146T"})
			f.setTasks(c.tasks...)
			a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-NOWRITE", "华北运营主体甲", "ops", cosWBImageUVDCaps())
			wb.images = []string{cosWBImageTestPNG}
			wb.input = "看一下这张图"
			tt := cosWBImageRender(t, a, panel, wb)
			if c.clickLabel != "" {
				if err := tt.Click(c.clickLabel); err != nil {
					t.Fatalf("点击 %s: %v", c.clickLabel, err)
				}
				tt.Frame()
			}
			if err := tt.Click("发送"); err != nil {
				t.Fatalf("点击发送: %v", err)
			}
			roleKey := cosUVDChatRoleKey
			cosWBImageWait(t, "SSE 完成", func() bool {
				return !wb.busy && len(wb.chat[roleKey]) >= 2
			})
			chats := f.chats()
			if len(chats) != 1 {
				t.Fatalf("chat 请求数 = %d", len(chats))
			}
			if got := chats[0]["question"]; got != c.wantQuestion {
				t.Errorf("question = %v，want %v", got, c.wantQuestion)
			}
			if got := chats[0]["image_purpose"]; got != c.wantPurpose {
				t.Errorf("image_purpose = %v，want %v", got, c.wantPurpose)
			}
			gotNote, _ := chats[0]["image_purpose_note"].(string)
			if gotNote != c.wantNote {
				t.Errorf("image_purpose_note = %q，want %q", gotNote, c.wantNote)
			}
			msgs := wb.chat[roleKey]
			if c.noUnloadCard {
				// 给模型一点时间跑完（若有异步）；确认零写入。
				time.Sleep(30 * time.Millisecond)
				if msgs[1].Unload != nil {
					t.Errorf("非卸货确认选项不应产生卸货确认卡: %+v", msgs[1].Unload)
				}
			} else {
				cosWBImageWait(t, "未自动确认态", func() bool {
					return msgs[1].Unload != nil && msgs[1].Unload.State == c.wantState
				})
				if !strings.Contains(msgs[1].Unload.Message, c.wantMsgSubstr) {
					t.Errorf("提示不含 %q: %q", c.wantMsgSubstr, msgs[1].Unload.Message)
				}
			}
			if creqs := f.confirms(); len(creqs) != 0 {
				t.Fatalf("不应调用 confirm-unload，got %+v", creqs)
			}
			if rejs := f.rejects(); len(rejs) != 0 {
				t.Fatalf("不应驳回审批，got %v", rejs)
			}
		})
	}
}

// 平台已卸货（幂等回读）时不重复写、不假失败，并作废重复审批。
func TestCosWBImageUnloadAlreadyUnloadedIsIdempotent(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	f.setStream("识别到车牌 鲁B20146T，DP-261224-161 已完成。",
		map[string]any{"id": "APV-IMG-DONE", "plate_no": "鲁B20146T"})
	f.setTasks(cosWBImageTaskRow(401, "DP-261224-161", "鲁B20146T", "completed",
		map[string]any{"unloaded_at": "2026-12-25T16:40:51"}))
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-DONE", "华北运营主体甲", "ops", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	wb.input = "车牌照片"
	tt := cosWBImageRender(t, a, panel, wb)
	_ = tt.Click("1 卸货确认")
	tt.Frame()
	_ = tt.Click("发送")
	roleKey := cosUVDChatRoleKey
	cosWBImageWait(t, "幂等成功态", func() bool {
		msgs := wb.chat[roleKey]
		return !wb.busy && len(msgs) >= 2 && msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateAlreadyDone
	})
	if len(f.confirms()) != 0 {
		t.Fatalf("平台已卸货不应再写 confirm-unload: %+v", f.confirms())
	}
	rejs := f.rejects()
	if len(rejs) != 1 || !strings.Contains(rejs[0], "/approvals/APV-IMG-DONE/reject") {
		t.Errorf("幂等已卸货后应作废重复审批，got %v", rejs)
	}
	msgs := wb.chat[roleKey]
	if !strings.Contains(msgs[1].Unload.Message, "平台已确认卸货：DP-261224-161") {
		t.Errorf("幂等文案不对：%q", msgs[1].Unload.Message)
	}
}

// 多候选：不自动写，给选择；点某个候选才写且只写该 task id；点取消不写。
func TestCosWBImageUnloadMultiCandidateNeedsChoice(t *testing.T) {
	setup := func(t *testing.T) (*cosWBImageUnloadFixture, *App, *cosPanel, *cosWBState, *ui.Tester) {
		f := newCosWBImageUnloadFixture(t)
		f.setStream("识别到车牌 鲁B20146T，已到站待卸。",
			map[string]any{"id": "APV-IMG-MULTI", "plate_no": "鲁B20146T"})
		f.setTasks(
			cosWBImageTaskRow(501, "DP-261224-501", "鲁B20146T", "arrived", nil),
			cosWBImageTaskRow(502, "DP-261224-502", "鲁B20146T", "completed", nil),
		)
		a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-MULTI", "华北运营主体甲", "ops", cosWBImageUVDCaps())
		wb.images = []string{cosWBImageTestPNG}
		wb.input = "车牌照片"
		tt := cosWBImageRender(t, a, panel, wb)
		_ = tt.Click("1 卸货确认")
		tt.Frame()
		_ = tt.Click("发送")
		roleKey := cosUVDChatRoleKey
		cosWBImageWait(t, "多候选待选择", func() bool {
			msgs := wb.chat[roleKey]
			return !wb.busy && len(msgs) >= 2 && msgs[1].Unload != nil &&
				msgs[1].Unload.State == cosWBUnloadStatePendingChoice
		})
		return f, a, panel, wb, tt
	}

	t.Run("多候选不自动写-点选才写", func(t *testing.T) {
		f, _, panel, wb, tt := setup(t)
		if creqs := f.confirms(); len(creqs) != 0 {
			t.Fatalf("多候选不应自动写平台: %+v", creqs)
		}
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"找到 2 个可能匹配的待卸任务", "待选择（未写入）", "DP-261224-501", "DP-261224-502", "确认 DP-261224-501", "确认 DP-261224-502", "取消（不确认）"} {
			if !strings.Contains(texts, want) {
				t.Errorf("多候选卡片缺 %q\n%s", want, texts)
			}
		}
		if err := tt.Click("确认 DP-261224-502"); err != nil {
			t.Fatalf("点击候选失败: %v", err)
		}
		roleKey := cosUVDChatRoleKey
		cosWBImageWait(t, "候选确认完成", func() bool {
			msgs := wb.chat[roleKey]
			return len(msgs) >= 2 && msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateDone
		})
		creqs := f.confirms()
		if len(creqs) != 1 || creqs[0].TaskID != "502" || creqs[0].Proxy {
			t.Fatalf("应只确认所选候选 502：%+v", creqs)
		}
		rejs := f.rejects()
		if len(rejs) != 1 || !strings.Contains(rejs[0], "/approvals/APV-IMG-MULTI/reject") {
			t.Errorf("候选确认成功后应作废重复审批：%v", rejs)
		}
		msgs := wb.chat[roleKey]
		if !strings.Contains(msgs[1].Unload.Message, "✅ 已确认卸货：DP-261224-502") {
			t.Errorf("候选成功文案不对：%q", msgs[1].Unload.Message)
		}
		tt.Frame()
		after := strings.Join(tt.Texts(), "\n")
		if strings.Contains(after, "取消（不确认）") || strings.Contains(after, "确认 DP-261224-501") {
			t.Errorf("确认后候选按钮应消失\n%s", after)
		}
		_ = panel
	})

	t.Run("多候选点取消不写", func(t *testing.T) {
		f, _, _, wb, tt := setup(t)
		tt.Frame()
		if err := tt.Click("取消（不确认）"); err != nil {
			t.Fatalf("点击取消失败: %v", err)
		}
		tt.Frame()
		roleKey := cosUVDChatRoleKey
		msgs := wb.chat[roleKey]
		if msgs[1].Unload == nil || msgs[1].Unload.State != cosWBUnloadStateCancelled {
			t.Fatalf("取消后状态应为 cancelled: %+v", msgs[1].Unload)
		}
		if !strings.Contains(msgs[1].Unload.Message, "已取消：未确认卸货（未写入平台）") {
			t.Errorf("取消文案不对：%q", msgs[1].Unload.Message)
		}
		if creqs := f.confirms(); len(creqs) != 0 {
			t.Fatalf("取消不应写平台: %+v", creqs)
		}
		if rejs := f.rejects(); len(rejs) != 0 {
			t.Fatalf("取消不应驳回审批: %v", rejs)
		}
		after := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(after, "已取消") || strings.Contains(after, "确认 DP-261224-501") {
			t.Errorf("取消后 UI 不应再给确认按钮\n%s", after)
		}
	})
}

// viewer：无三选一入口；即使伪造状态发送也不带卸货用途、不自动确认、不可写。
func TestCosWBImageUnloadViewerNoEntryAndNoWrite(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	f.setStream("识别到车牌 鲁B20146T，DP-261224-161 已到站待卸。",
		map[string]any{"id": "APV-IMG-VIEWER", "plate_no": "鲁B20146T"})
	f.setTasks(cosWBImageTaskRow(601, "DP-261224-161", "鲁B20146T", "arrived", nil))
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-VIEWER", "无人车运营台账", "viewer", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	tt := cosWBImageRender(t, a, panel, wb)
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "1 卸货确认") || strings.Contains(texts, "图片处理：") {
		t.Fatalf("viewer 不应看到三选一入口\n%s", texts)
	}
	// 即使旧草稿/伪造状态里有 unload，也强制忽略（只读不可写）。
	wb.imagePurpose = cosWBImagePurposeUnload
	wb.input = "看一下车牌"
	_ = tt.Click("发送")
	roleKey := cosUVDChatRoleKey
	cosWBImageWait(t, "viewer 发送完成", func() bool {
		return !wb.busy && len(wb.chat[roleKey]) >= 2
	})
	chats := f.chats()
	if len(chats) != 1 {
		t.Fatalf("chat 请求数 = %d", len(chats))
	}
	if got := chats[0]["question"]; got != "看一下车牌" {
		t.Errorf("viewer question 不应带卸货确认前缀：%v", got)
	}
	if got := chats[0]["image_purpose"]; got != "other" {
		t.Errorf("viewer image_purpose = %v，want other", got)
	}
	time.Sleep(30 * time.Millisecond)
	if len(f.confirms()) != 0 || len(f.rejects()) != 0 {
		t.Fatalf("viewer 不应触发任何写入：confirm=%+v reject=%v", f.confirms(), f.rejects())
	}
	msgs := wb.chat[roleKey]
	if msgs[1].Unload != nil {
		t.Fatalf("viewer 不应产生卸货确认卡: %+v", msgs[1].Unload)
	}
	// 直接调候选确认也必须被角色闸拦住（不依赖 UI 隐藏）。
	uc := &cosWBUnloadConfirm{State: cosWBUnloadStatePendingChoice, Candidates: []cosWBUnloadCandidate{{TaskID: 601, TaskNo: "DP-261224-161"}}}
	a.cosWBUnloadPick(panel, uc, cosWBUnloadCandidate{TaskID: 601, TaskNo: "DP-261224-161"})
	a.cosWBUnloadCancel(panel, uc)
	time.Sleep(30 * time.Millisecond)
	if len(f.confirms()) != 0 || uc.State != cosWBUnloadStatePendingChoice {
		t.Fatalf("viewer 直接调确认/取消应无效：confirms=%v state=%s", f.confirms(), uc.State)
	}
}

// 400「有货单只认网点小程序确认卸货」自动 proxy=true 重试一次；其它 400 不重试；已 proxy=true 不重复重试。
func TestCosWBConfirmUnload400ProxyRetryOnce(t *testing.T) {
	t.Run("proxy=false遇到有货单400重试一次proxy=true成功", func(t *testing.T) {
		f := newCosWBImageUnloadFixture(t)
		f.setConfirmReplies(
			cosWBImageConfirmReply{Status: 400, Body: map[string]any{"code": "PLATFORM_REJECTED", "detail": "有货单只认网点小程序确认卸货，Web 不代点"}},
			cosWBImageConfirmReply{Status: 200, Body: map[string]any{"ok": true}},
		)
		c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-IMG-RETRY", role: "ops"}
		res, err := c.platformConfirmUnloadResult(101, false)
		if err != nil || res == nil || !res.OK {
			t.Fatalf("重试应成功：res=%+v err=%v", res, err)
		}
		creqs := f.confirms()
		if len(creqs) != 2 {
			t.Fatalf("应重试一次共 2 次调用，got %d：%+v", len(creqs), creqs)
		}
		if creqs[0].TaskID != "101" || creqs[0].Proxy || creqs[1].TaskID != "101" || !creqs[1].Proxy {
			t.Fatalf("重试序列不对：%+v", creqs)
		}
	})
	t.Run("proxy=true已代点400不重试", func(t *testing.T) {
		f := newCosWBImageUnloadFixture(t)
		f.setConfirmReplies(
			cosWBImageConfirmReply{Status: 400, Body: map[string]any{"code": "PLATFORM_REJECTED", "detail": "有货单只认网点小程序确认卸货，Web 不代点"}},
			cosWBImageConfirmReply{Status: 200, Body: map[string]any{"ok": true}},
		)
		c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-IMG-RETRY", role: "ops"}
		if _, err := c.platformConfirmUnloadResult(101, true); err == nil {
			t.Fatal("proxy=true 的 400 应原样报错，不重试")
		}
		if creqs := f.confirms(); len(creqs) != 1 || !creqs[0].Proxy {
			t.Fatalf("只应调用 1 次 proxy=true：%+v", creqs)
		}
	})
	t.Run("其它400不重试", func(t *testing.T) {
		f := newCosWBImageUnloadFixture(t)
		f.setConfirmReplies(cosWBImageConfirmReply{Status: 400, Body: map[string]any{"code": "PLATFORM_REJECTED", "detail": "不能代点卸货: 车不在终点站"}})
		c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-IMG-RETRY", role: "ops"}
		_, err := c.platformConfirmUnloadResult(101, false)
		if err == nil || !strings.Contains(err.Error(), "车不在终点站") {
			t.Fatalf("应透传业务 400：%v", err)
		}
		if creqs := f.confirms(); len(creqs) != 1 {
			t.Fatalf("其它 400 不应重试：%+v", creqs)
		}
	})
	t.Run("自动确认遇到有货单400重试一次成功", func(t *testing.T) {
		f := newCosWBImageUnloadFixture(t)
		f.setStream("识别到车牌 鲁B20146T，DP-261224-161 已到站待卸。",
			map[string]any{"id": "APV-IMG-400", "plate_no": "鲁B20146T"})
		f.setTasks(cosWBImageTaskRow(701, "DP-261224-161", "鲁B20146T", "arrived", nil))
		f.setConfirmReplies(
			cosWBImageConfirmReply{Status: 400, Body: map[string]any{"code": "PLATFORM_REJECTED", "detail": "有货单只认网点小程序确认卸货，Web 不代点"}},
			cosWBImageConfirmReply{Status: 200, Body: map[string]any{"ok": true}},
		)
		a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-400", "华北运营主体甲", "ops", cosWBImageUVDCaps())
		wb.images = []string{cosWBImageTestPNG}
		wb.imagePurpose = cosWBImagePurposeUnload
		wb.input = "车牌照片"
		a.cosWBSend(panel, wb.input)
		roleKey := cosUVDChatRoleKey
		cosWBImageWait(t, "重试确认成功", func() bool {
			msgs := wb.chat[roleKey]
			return !wb.busy && len(msgs) >= 2 && msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateDone
		})
		creqs := f.confirms()
		if len(creqs) != 2 || creqs[0].Proxy || !creqs[1].Proxy {
			t.Fatalf("应 proxy=false → proxy=true 重试一次：%+v", creqs)
		}
		msgs := wb.chat[roleKey]
		if !strings.Contains(msgs[1].Unload.Message, "已自动确认卸货：DP-261224-161") {
			t.Errorf("重试成功回执不对：%q", msgs[1].Unload.Message)
		}
	})
}

// 失败中文提示：平台拒绝时如实显示失败（不假成功、不显示 HTTP 英文堆栈、不驳回审批）。
func TestCosWBImageUnloadFailureChinese(t *testing.T) {
	f := newCosWBImageUnloadFixture(t)
	f.setStream("识别到车牌 鲁B20146T，DP-261224-161 已到站待卸。",
		map[string]any{"id": "APV-IMG-FAIL", "plate_no": "鲁B20146T"})
	f.setTasks(cosWBImageTaskRow(801, "DP-261224-161", "鲁B20146T", "arrived", nil))
	f.setConfirmReplies(cosWBImageConfirmReply{Status: 400, Body: map[string]any{"code": "PLATFORM_REJECTED", "detail": "不能代点卸货: 车不在终点站"}})
	a, panel, wb := cosWBImageTestSetup(t, f, "TEN-IMG-FAIL", "华北运营主体甲", "ops", cosWBImageUVDCaps())
	wb.images = []string{cosWBImageTestPNG}
	wb.imagePurpose = cosWBImagePurposeUnload
	wb.input = "车牌照片"
	tt := cosWBImageRender(t, a, panel, wb)
	_ = tt.Click("发送")
	roleKey := cosUVDChatRoleKey
	cosWBImageWait(t, "确认失败终态", func() bool {
		msgs := wb.chat[roleKey]
		return !wb.busy && len(msgs) >= 2 && msgs[1].Unload != nil && msgs[1].Unload.State == cosWBUnloadStateFailed
	})
	msgs := wb.chat[roleKey]
	msg := msgs[1].Unload.Message
	for _, want := range []string{"确认卸货失败：DP-261224-161", "不能代点卸货", "车不在终点站"} {
		if !strings.Contains(msg, want) {
			t.Errorf("失败提示缺 %q：%q", want, msg)
		}
	}
	if strings.Contains(msg, "✅") || strings.Contains(msg, "已确认卸货") {
		t.Errorf("失败不能假成功：%q", msg)
	}
	if len(f.rejects()) != 0 {
		t.Errorf("失败不应作废本地审批：%v", f.rejects())
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"卸货确认", "确认失败", "确认卸货失败：DP-261224-161", "车不在终点站"} {
		if !strings.Contains(texts, want) {
			t.Errorf("失败 UI 缺 %q\n%s", want, texts)
		}
	}
}

// 纯函数：任务号提取（DP/OP/长号）、车牌归一、候选匹配（OP 空车排除、代点目标、已卸行）。
func TestCosWBMatchUnloadTargetsPure(t *testing.T) {
	nos := cosWBExtractTaskNos("识别到鲁B20146T，DP-261224-161 / OP-48852396 / DP-261225-M143601-1771 已到站待卸。")
	wantNos := []string{"DP-261224-161", "OP-48852396", "DP-261225-M143601-1771"}
	if strings.Join(nos, ",") != strings.Join(wantNos, ",") {
		t.Fatalf("任务号提取 = %v，want %v", nos, wantNos)
	}
	if got := cosWBNormalizePlate(" 鲁B·20146t "); got != "鲁B20146T" {
		t.Fatalf("车牌归一 = %q", got)
	}
	boolPtr := func(v bool) *bool { return &v }
	items := []cosPlatformTask{
		{TaskID: 1, TaskNo: "DP-A", PlateNo: "鲁B20146T", Status: "arrived", Billing: 1},
		{TaskID: 2, TaskNo: "OP-EMPTY-2", PlateNo: "鲁B20146T", Status: "completed", Billing: 0},
		{TaskID: 0, TaskNo: "OP-48852396", PlateNo: "鲁B20146T", Status: "completed", Billing: 0},
		{TaskID: 3, TaskNo: "DP-DONE", PlateNo: "鲁B20146T", Status: "completed", Billing: 1, UnloadedAt: "2026-12-25T10:00:00"},
		{TaskID: 4, TaskNo: "DP-PLAN", PlateNo: "鲁B20146T", Status: "planned", Billing: 1},
		// 代点目标：确认 unload_target_task_id，proxy=true，显示 target 单号。
		{TaskID: 5, TaskNo: "DP-PROXY", PlateNo: "鲁B20146T", Status: "planned", Billing: 1,
			UnloadTargetCanProxyUnload: boolPtr(true), UnloadTargetTaskID: 9, UnloadTargetTaskNo: "DP-TARGET"},
	}
	targets, already := cosWBMatchUnloadTargets(items, nil, "鲁B•20146T")
	if len(already) != 1 || already[0] != "DP-DONE" {
		t.Fatalf("已卸行 = %v，want [DP-DONE]", already)
	}
	if len(targets) != 2 {
		t.Fatalf("候选 = %+v，want 2 个（DP-A 与代点 DP-TARGET；OP 空车/planned 排除）", targets)
	}
	if targets[0].TaskID != 1 || targets[0].Proxy || targets[0].TaskNo != "DP-A" {
		t.Errorf("普通候选不对：%+v", targets[0])
	}
	if targets[1].TaskID != 9 || !targets[1].Proxy || targets[1].TaskNo != "DP-TARGET" {
		t.Errorf("代点候选不对：%+v", targets[1])
	}
	// 回答给任务号时按任务号匹配（即使车牌不同）；已卸只按已卸行。
	targets2, _ := cosWBMatchUnloadTargets(items, []string{"DP-A"}, "")
	if len(targets2) != 1 || targets2[0].TaskID != 1 {
		t.Fatalf("按任务号匹配不对：%+v", targets2)
	}
	// 回答说不是现场照则拒绝自动确认。
	if !cosWBAnswerRefusesUnload("这张不是卸货现场照，需要补拍") || cosWBAnswerRefusesUnload("已到站待卸，请确认") {
		t.Fatal("拒绝自动确认文案判定不对")
	}
}

// 线程持久化：图片分类与卸货确认状态/回执随消息落盘并恢复，不含 base64/密钥。
func TestCosWBImageUnloadThreadPersistence(t *testing.T) {
	msgs := []cosWorkChatMsg{
		{RoleKey: cosUVDChatRoleKey, Role: "user", Text: "车牌照片", ImagePurpose: cosWBImagePurposeUnload,
			Images: []cosWBChatImage{{Name: "a.png", Preview: cosWBImageTestPNG}}},
		{RoleKey: cosUVDChatRoleKey, Role: "assistant", Text: "识别到车牌",
			Unload: &cosWBUnloadConfirm{
				State: cosWBUnloadStatePendingChoice, Message: "找到 2 个可能匹配的待卸任务",
				Candidates: []cosWBUnloadCandidate{{TaskID: 1, TaskNo: "DP-A", PlateNo: "鲁B20146T"}, {TaskID: 2, TaskNo: "DP-B", Proxy: true}},
				ApprovalID: "APV-1",
			}},
	}
	stored := cosWBRuntimeToStored(msgs)
	if len(stored) != 2 {
		t.Fatalf("stored = %+v", stored)
	}
	if stored[0].ImagePurpose != cosWBImagePurposeUnload || stored[1].Unload == nil ||
		stored[1].Unload.State != cosWBUnloadStatePendingChoice || len(stored[1].Unload.Candidates) != 2 {
		t.Fatalf("持久化字段丢失：%+v / %+v", stored[0], stored[1].Unload)
	}
	blob, _ := json.Marshal(stored)
	if strings.Contains(string(blob), "content_base64") || strings.Contains(string(blob), "api_key") {
		t.Fatalf("线程不应保存敏感字段: %s", blob)
	}
	back := cosWBStoredToRuntime(stored)
	if len(back) != 2 || back[0].ImagePurpose != cosWBImagePurposeUnload || back[1].Unload == nil ||
		back[1].Unload.State != cosWBUnloadStatePendingChoice || len(back[1].Unload.Candidates) != 2 ||
		back[1].Unload.Candidates[1].Proxy != true {
		t.Fatalf("恢复字段不对：%+v", back)
	}
}
