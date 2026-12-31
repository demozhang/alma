package app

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

// cosWBChatFixture：httptest 服务端，模拟真实 /chat/stream（SSE）、work-inbox 刷新、
// 确认卡 approve/reject 既有接口；记录请求路径/驳回备注，用于验证按钮真的走真实 API。
type cosWBChatFixture struct {
	t       *testing.T
	srv     *httptest.Server
	base    func() *cosWorkInboxResp
	mu      sync.Mutex
	paths   []string
	notes   []string
	stream  string
	failApp bool
	failRej bool
	failAdv bool
	failNdg bool
	appr    map[string]bool
	rej     map[string]bool
	adv     map[string]bool
	ndg     map[string]bool
	// apprStatus 确认卡批准响应里后端真实 write_status；空则按 pending_approval 回。
	apprStatus string
	inboxN     int
}

func newCosWBChatFixture(t *testing.T, base func() *cosWorkInboxResp) *cosWBChatFixture {
	t.Helper()
	f := &cosWBChatFixture{t: t, base: base, appr: map[string]bool{}, rej: map[string]bool{},
		adv: map[string]bool{}, ndg: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		f.mu.Lock()
		f.paths = append(f.paths, r.Method+" "+path)
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/chat/stream"):
			body := f.stream
			f.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, body)
			return
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/work-inbox"):
			f.inboxN++
			f.mu.Unlock()
			d := f.inboxSnapshot()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(d)
			return
		case r.Method == http.MethodPost && strings.Contains(path, "/confirmation-cards/") && strings.HasSuffix(path, "/approve"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tenants/TEN-WI/confirmation-cards/"), "/approve")
			fail := f.failApp
			status := f.apprStatus
			if status == "" {
				status = "pending_approval"
			}
			if !fail {
				f.appr[id] = true
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"code":"CARD_APPROVE_FAILED"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"card": map[string]any{
					"id": id, "status": "approved", "write_status": status,
				},
			})
			return
		case r.Method == http.MethodPost && strings.Contains(path, "/confirmation-cards/") && strings.HasSuffix(path, "/reject"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tenants/TEN-WI/confirmation-cards/"), "/reject")
			var body struct {
				Note string `json:"note"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.notes = append(f.notes, body.Note)
			fail := f.failRej
			if !fail {
				f.rej[id] = true
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"code":"CARD_REJECT_FAILED"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		case r.Method == http.MethodPost && strings.Contains(path, "/delegations/") && strings.HasSuffix(path, "/nudge"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tenants/TEN-WI/delegations/"), "/nudge")
			fail := f.failNdg
			if !fail {
				f.ndg[id] = true
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"code":"NUDGE_FAILED"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		case r.Method == http.MethodPost && strings.Contains(path, "/workflows/instances/") && strings.HasSuffix(path, "/advance"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tenants/TEN-WI/app-plugins/"+cosAlertsPlugin+"/workflows/instances/"), "/advance")
			fail := f.failAdv
			if !fail {
				f.adv[id] = true
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"code":"ADVANCE_FAILED"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"state":"advanced"}`)
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/v1/tenants/TEN-WI/confirmation-cards"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[{"id":"CC-1","status":"pending","title":"10720 申请改期到 12-31","summary":"客户申请改期到 12-31","reason":"规则 R10 命中：改期需要运营确认","action_type":"reschedule","order_no":"SO-10720","rule_id":"R10","created_at":"2026-12-30T03:00:00Z"}]}`)
			return
		case r.Method == http.MethodGet && strings.Contains(path, "/app-plugins/"+cosAlertsPlugin+"/workflows"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"instances":[{"id":"SWF-2","rule_id":"R10","workflow_name":"待确认流程","status":"in_progress","status_label":"进行中","current_step":"ops_confirm","current_step_name":"运营确认","owner":"运营经理","object_type":"order","object_id":"10720","order":{"order_no":"SO-10001","customer":"石器时代","goods":"餐盒","business_date":"2026-12-30","fulfillment_status":"PAID"},"steps":[{"key":"ops_confirm","name":"运营确认","owner":"运营经理","hint":"核对订单与客户"},{"key":"close","name":"完结","owner":"系统"}],"history":[{"at":"2026-12-30T03:00:00Z","note":"已创建流程","actor":"系统"}]}],"total":1}`)
			return
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/slack/mentions"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[],"count":0}`)
			return
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/slack/automation-rules"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[{"id":"ARL-1","name":"超期提醒","trigger_type":"schedule.cron","enabled":true},{"id":"ARL-2","name":"关键词催办","trigger_type":"keyword","enabled":true},{"id":"ARL-3","name":"停用规则","trigger_type":"mention","enabled":false}],"count":3}`)
			return
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/autopilot/status"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"last_run_at":"2026-12-30T03:20:00Z","open_auto_delegations":2,"throttle_seconds":600}`)
			return
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/order-patrol"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, cosPatrolTestLatestJSON())
			return
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/order-patrol/run"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true,"report":`+cosPatrolTestReportJSON()+`}`)
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/v1/tenants/TEN-WI/delegations/"):
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"delegation":{"id":"D-1","goal":"给出 R3 积压的催拆建议（含催拆对象）","success_criteria":"给出可执行的催拆建议","waiting_reason":"等待负责人回执","rule_id":"R3","object_type":"order","object_id":"8116","customer":"客户乙","status":"pending","nudge_count":1,"max_nudge":3,"escalation_level":0,"escalate_to":"运营经理"},"receipt":null}`)
			return
		default:
			f.mu.Unlock()
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *cosWBChatFixture) inboxSnapshot() *cosWorkInboxResp {
	d := f.base()
	f.mu.Lock()
	defer f.mu.Unlock()
	out := *d
	out.Items = make([]cosWorkInboxItem, 0, len(d.Items))
	for _, it := range d.Items {
		if it.Kind == "card" && (f.appr[it.RefID] || f.rej[it.RefID]) {
			continue
		}
		out.Items = append(out.Items, it)
	}
	todoByRole := map[string]int{}
	todoTotal := 0
	for _, it := range out.Items {
		if it.State == "todo" {
			todoByRole[it.RoleKey]++
			todoTotal++
		}
	}
	out.Roles = append([]cosWorkInboxRole(nil), d.Roles...)
	for i := range out.Roles {
		if out.Roles[i].Key == "运营经理" {
			out.Roles[i].Todo = todoByRole["运营经理"]
		}
	}
	out.Counts.Todo = todoTotal
	return &out
}

func (f *cosWBChatFixture) setStream(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stream = s
}

func (f *cosWBChatFixture) setFail(app, rej bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failApp, f.failRej = app, rej
}

func (f *cosWBChatFixture) setApproveStatus(status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apprStatus = status
}

func (f *cosWBChatFixture) setItemFail(adv, ndg bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failAdv, f.failNdg = adv, ndg
}

func (f *cosWBChatFixture) count(sub string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if strings.Contains(p, sub) {
			n++
		}
	}
	return n
}

func (f *cosWBChatFixture) notesCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.notes...)
}

func (f *cosWBChatFixture) inboxCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inboxN
}

func cosWBChatWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

func cosWBChatPanel(f *cosWBChatFixture) *cosPanel {
	c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	return &cosPanel{client: c, prefix: "wbt-"}
}

func cosWBChatStreamBody() string {
	return strings.Join([]string{
		`data: {"type":"status","text":"正在读取当前页面上下文并分析问题…"}`,
		`data: {"type":"tool","tool":"query_work_inbox","args":{"role_label":"运营经理","limit":5},"chars":128}`,
		`data: {"type":"view","view":{"key":"work_inbox","label":"工作台","kind":"conversation"}}`,
		`data: {"type":"item","item":{"id":"flow:SWF-2","type":"flow","state":"todo","role_key":"运营经理","title":"协议待办：SO-10001","rule_id":"R10","actions":["advance"],"object":{"id":"10001","order_no":"SO-10001"}}}`,
		`data: {"type":"card","card":{"id":"CC-1","work_item_id":"card:CC-1","title":"协议确认卡：10720","state":"todo","role_key":"运营经理","rule_id":"R10","actions":["approve","reject"],"object":{"id":"10720","order_no":"SO-10720","customer":"石器时代"},"waited_minutes":42}}`,
		`data: {"type":"delta","text":"R10 还有 117 件待确认。"}`,
		`data: {"type":"done","response":{"answer":"R10 还有 117 件待确认。","model":"deepseek-flash","trace_id":"TRACE-WB","tool_trace":[{"tool":"query_work_inbox","result_chars":128}]}}`,
		"",
	}, "\n\n")
}

// TestCosWBChatDecisionCardApproveKeyboardAndResolved 覆盖：
// SSE view/item/card + 工具折叠（真实 args/字符数）+ 决策卡 1..n 键位提示与真实批准 +
// 成功后显示已批准并禁用重复提交 + 点击会话 item/card 行设置 wb.selectedID + 无推荐星标。
func TestCosWBChatDecisionCardApproveKeyboardAndResolved(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp { return cosWBTestData(3) })
	f.setStream(cosWBChatStreamBody())
	panel := cosWBChatPanel(f)
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.rightCollapsed = true // 本用例验会话意见卡/确认卡；右栏展开时同批意见卡已去重（另测）
	a := &App{}
	a.cosWBSend(panel, "R10 还有多少没确认？")
	cosWBChatWait(t, "SSE 完成", func() bool {
		return !wb.busy && len(wb.chat[wi.role]) >= 2
	})
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 || msgs[1].Role != "assistant" {
		t.Fatalf("messages = %+v", msgs)
	}
	if len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].Tool != "query_work_inbox" || msgs[1].ToolCalls[0].Chars != 128 {
		t.Fatalf("tool 事件未保存 args/chars：%+v", msgs[1].ToolCalls)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"SO-10001",
		"协议待办 · R10",
		"在右栏查看 ↗",
		"标记本步完成",
		"协议确认卡：10720",
		"待拍板 · 需要你处理",
		"需要你处理",
		"↗",
		"1 批准", "2 驳回",
		"驳回备注",
		"已查询 1 项数据",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("会话决策卡缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "★") {
		t.Errorf("协议没有推荐字段，不应显示 ★\n%s", texts)
	}
	if strings.Contains(texts, "视图 · 工作台") {
		t.Errorf("工作台对话不应再显示「视图 · 工作台」噪音\n%s", texts)
	}
	if strings.Contains(texts, `"role_label": "运营经理"`) {
		t.Errorf("工具参数默认折叠不应直接显示\n%s", texts)
	}
	// 展开工具轨迹：Orca 两层展开——第一层是紧凑人话单行（动作+字符数），原始工具名/JSON 不进主行。
	if err := tt.Click("已查询 1 项数据"); err != nil {
		t.Fatalf("点击工具折叠失败: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"128 字符", "已查询 1 项数据", "查岗位待办"} {
		if !strings.Contains(expanded, want) {
			t.Errorf("展开工具轨迹缺 %q\n%s", want, expanded)
		}
	}
	for _, bad := range []string{"query_work_inbox", `"role_label"`, `"limit"`} {
		if strings.Contains(expanded, bad) {
			t.Errorf("工具第一层不应直接暴露 %q\n%s", bad, expanded)
		}
	}
	// 第二层：点单条工具行才看人话参数（这条旧消息没上报返回内容，如实说明）。
	if err := tt.Click("查岗位待办"); err != nil {
		t.Fatalf("点击工具行失败: %v", err)
	}
	tt.Frame()
	detail := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"查询条件", "岗位", "运营经理", "最多返回", "5 条", "本次未记录返回内容（旧消息或后端未上报）"} {
		if !strings.Contains(detail, want) {
			t.Errorf("展开单条工具详情缺 %q\n%s", want, detail)
		}
	}
	for _, bad := range []string{`"role_label"`, `"limit"`, "query_work_inbox"} {
		if strings.Contains(detail, bad) {
			t.Errorf("单条工具详情人话版不应再出现 %q\n%s", bad, detail)
		}
	}
	// 点击意见卡头部/「在右栏查看」→ 对应工作项成为右栏当前事项。
	if err := tt.Click("SO-10001"); err != nil {
		t.Fatalf("点击会话 item 行失败: %v", err)
	}
	tt.Frame()
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("点击 item 行后 selectedID = %q，want flow:SWF-2", wb.selectedID)
	}
	wb.selectedID = ""
	if err := tt.Click("在右栏查看 ↗"); err != nil {
		t.Fatalf("点击在右栏查看失败: %v", err)
	}
	tt.Frame()
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("点击在右栏查看后 selectedID = %q，want flow:SWF-2", wb.selectedID)
	}
	if err := tt.Click("协议确认卡：10720"); err != nil {
		t.Fatalf("点击会话 card 行失败: %v", err)
	}
	tt.Frame()
	if wb.selectedID != "card:CC-1" {
		t.Fatalf("点击 card 行后 selectedID = %q，want card:CC-1", wb.selectedID)
	}
	// 键盘 1 = 批准：走既有确认卡 approve 接口。
	tt.Key(0, ui.Key1)
	tt.Frame()
	cosWBChatWait(t, "批准接口被调用并刷新收件箱", func() bool {
		return f.count("/confirmation-cards/CC-1/approve") == 1 &&
			wb.cardDecisions["card:CC-1"] == "approve" &&
			wi.fetching == false && f.inboxCalls() >= 1
	})
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"✓", "已批准"} {
		if !strings.Contains(after, want) {
			t.Errorf("批准成功后缺 %q\n%s", want, after)
		}
	}
	for _, bad := range []string{"1 批准", "2 驳回", "待拍板 · 需要你处理", "驳回备注"} {
		if strings.Contains(after, bad) {
			t.Errorf("批准成功后不应还显示 %q\n%s", bad, after)
		}
	}
	// 已决后按钮禁用：再点「批准」不应重复提交。
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("找不到已变灰的批准按钮: %v", err)
	}
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	if n := f.count("/confirmation-cards/CC-1/approve"); n != 1 {
		t.Fatalf("已批准后重复提交了 %d 次 approve 请求", n)
	}
}

// TestCosWBChatRejectNoteFailureThenSuccess 覆盖：
// 驳回备注是真实输入并随既有 reject 接口提交；失败显示错误且保持可操作、不误标已驳回；
// 再次成功后变灰显示已驳回；无批准动作时不显示批准按钮。
func TestCosWBChatRejectNoteFailureThenSuccess(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp {
		d := cosWBTestData(1)
		d.Items[0].ID, d.Items[0].RefID, d.Items[0].Title = "card:CC-2", "CC-2", "10888 改期申请"
		return d
	})
	f.setFail(false, true) // 第一次驳回失败
	panel := cosWBChatPanel(f)
	data := cosWBTestData(1)
	data.Items[0].ID, data.Items[0].RefID, data.Items[0].Title = "card:CC-2", "CC-2", "10888 改期申请"
	data.Items[0].Actions = []string{"reject"}
	wi, wb := cosWBTestGlobals(t, panel, data)
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "有一张改期卡待你拍板。",
		Cards: []cosWorkStructuredCard{{
			ID: "CC-2", WorkItemID: "card:CC-2", Title: "10888 改期申请", State: "todo",
			RoleKey: "运营经理", RuleID: "R10", Actions: []string{"reject"},
			Object:        cosWorkStructuredObject{Type: "order", ID: "10888", OrderNo: "SO-10888", Customer: "石器时代"},
			WaitedMinutes: 15,
		}},
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"1 驳回", "驳回备注", "待拍板 · 需要你处理"} {
		if !strings.Contains(texts, want) {
			t.Errorf("驳回卡缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"批准", "★", "视图 ·"} {
		if strings.Contains(texts, bad) {
			t.Errorf("只有 reject 动作的卡不应出现 %q\n%s", bad, texts)
		}
	}
	// 在备注输入框真实输入。
	r, ok := tt.Find("驳回备注")
	if !ok {
		t.Fatalf("找不到驳回备注标签")
	}
	tt.ClickAt(r.X+r.W+120, r.Y+r.H/2)
	tt.Frame()
	tt.Type("金额算错了")
	tt.Frame()
	if got := *cosWBCardNote(wb, "card:CC-2"); got != "金额算错了" {
		t.Fatalf("备注输入未绑定 = %q", got)
	}
	// 第一次驳回：接口 500，保留错误且仍可操作。
	if err := tt.Click("1 驳回"); err != nil {
		t.Fatalf("点击 1 驳回失败: %v", err)
	}
	cosWBChatWait(t, "驳回失败写入", func() bool {
		return f.count("/confirmation-cards/CC-2/reject") == 1 &&
			wi.actErr["card:CC-2"] != "" && !wi.busy["card:CC-2"]
	})
	notes := f.notesCopy()
	if len(notes) != 1 || notes[0] != "金额算错了" {
		t.Fatalf("reject 请求备注 = %v，want [金额算错了]", notes)
	}
	tt.Frame()
	failed := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"失败：", "驳回失败（HTTP 500）", "待拍板 · 需要你处理", "1 驳回"} {
		if !strings.Contains(failed, want) {
			t.Errorf("失败后缺 %q\n%s", want, failed)
		}
	}
	if strings.Contains(failed, "已驳回") {
		t.Errorf("驳回失败不能误标已驳回\n%s", failed)
	}
	if got := *cosWBCardNote(wb, "card:CC-2"); got != "金额算错了" {
		t.Errorf("失败后备注不应丢失 = %q", got)
	}
	// 第二次驳回：成功，变灰显示已驳回并清掉备注输入。
	f.setFail(false, false)
	if err := tt.Click("1 驳回"); err != nil {
		t.Fatalf("重试 1 驳回失败: %v", err)
	}
	cosWBChatWait(t, "驳回成功并刷新", func() bool {
		return f.count("/confirmation-cards/CC-2/reject") == 2 &&
			wb.cardDecisions["card:CC-2"] == "reject" &&
			wi.fetching == false && f.inboxCalls() >= 1
	})
	tt.Frame()
	done := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"✓", "已驳回"} {
		if !strings.Contains(done, want) {
			t.Errorf("驳回成功后缺 %q\n%s", want, done)
		}
	}
	for _, bad := range []string{"1 驳回", "待拍板 · 需要你处理", "驳回备注", "失败："} {
		if strings.Contains(done, bad) {
			t.Errorf("驳回成功后不应还显示 %q\n%s", bad, done)
		}
	}
	if got := *cosWBCardNote(wb, "card:CC-2"); got != "" {
		t.Errorf("驳回成功后备注应清空 = %q", got)
	}
	notes = f.notesCopy()
	if len(notes) != 2 || notes[1] != "金额算错了" {
		t.Fatalf("重试备注 = %v", notes)
	}
}

// TestCosWBChatApproveOnlyCardHasNoNoteInput 覆盖：批准函数不支持 note，只有 approve 动作时
// 不显示任何备注输入框（不造假输入）；点击批准按钮走真实 API。
func TestCosWBChatApproveOnlyCardHasNoNoteInput(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp {
		d := cosWBTestData(1)
		d.Items[0].ID, d.Items[0].RefID, d.Items[0].Title = "card:CC-3", "CC-3", "10999 改期申请"
		return d
	})
	panel := cosWBChatPanel(f)
	data := cosWBTestData(1)
	data.Items[0].ID, data.Items[0].RefID, data.Items[0].Title = "card:CC-3", "CC-3", "10999 改期申请"
	data.Items[0].Actions = []string{"approve"}
	wi, wb := cosWBTestGlobals(t, panel, data)
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "这张卡只需要批准。",
		Cards: []cosWorkStructuredCard{{
			ID: "CC-3", WorkItemID: "card:CC-3", Title: "10999 改期申请", State: "todo",
			RoleKey: "运营经理", RuleID: "R10", Actions: []string{"approve"},
		}},
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"1 批准", "待拍板 · 需要你处理"} {
		if !strings.Contains(texts, want) {
			t.Errorf("批准卡缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"驳回", "驳回备注", "★", "已核对", "视图 ·"} {
		if strings.Contains(texts, bad) {
			t.Errorf("approve-only 卡不应出现 %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("1 批准"); err != nil {
		t.Fatalf("点击 1 批准失败: %v", err)
	}
	cosWBChatWait(t, "approve 接口被调用", func() bool {
		return f.count("/confirmation-cards/CC-3/approve") == 1 &&
			wb.cardDecisions["card:CC-3"] == "approve" && wi.fetching == false
	})
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(after, "已批准") || strings.Contains(after, "1 批准") {
		t.Errorf("批准成功后状态不对\n%s", after)
	}
}

// TestCosWBChatResolvedEvidenceFromInbox 覆盖：收件箱最新数据里 id 已不在 todo →
// 卡显示灰勾已回答、item 显示灰勾已处理、按钮禁用不可提交；没有真实依据不能标已决。
func TestCosWBChatResolvedEvidenceFromInbox(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp { return cosWBTestData(0) })
	panel := cosWBChatPanel(f)
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "这些是之前的历史事项。",
		Items: []cosWorkStructuredItem{{
			ID: "flow:OLD-9", Type: "flow", State: "todo", RoleKey: "运营经理",
			Title: "旧流程：SO-OLD-9", RuleID: "R10", Actions: []string{"advance"},
		}},
		Cards: []cosWorkStructuredCard{{
			ID: "CC-9", WorkItemID: "card:CC-9", Title: "旧确认卡：CC-9", State: "todo",
			RoleKey: "运营经理", RuleID: "R10", Actions: []string{"approve", "reject"},
		}},
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"✓", "已回答", "已处理", "旧确认卡：CC-9", "旧流程：SO-OLD-9"} {
		if !strings.Contains(texts, want) {
			t.Errorf("已决行缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"1 批准", "2 驳回", "驳回备注", "待拍板 · 需要你处理", "去处理", "在右侧查看"} {
		if strings.Contains(texts, bad) {
			t.Errorf("收件箱里已不在的卡/事项不应显示 %q\n%s", bad, texts)
		}
	}
	// 已决按钮禁用：点击批准不会发请求。
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("找不到已变灰的批准按钮: %v", err)
	}
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	if n := f.count("/approve"); n != 0 {
		t.Fatalf("已决卡仍调用了 approve：%d", n)
	}
	if wb.selectedID != "" {
		t.Fatalf("unexpected selectedID = %q", wb.selectedID)
	}
}

// TestCosWBChatScrollPill 覆盖：会话滚动离开值班摘要后浮出「需要你 N 件 · 查看」
// （N=真实 todo 计数），点击回到顶部后消失；未滚出时不出现。
func TestCosWBChatScrollPill(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	msgs := make([]cosWorkChatMsg, 0, 24)
	for i := 0; i < 24; i++ {
		msgs = append(msgs, cosWorkChatMsg{
			RoleKey: "运营经理", Role: "user",
			Text: "测试消息：这是一条较长的会话内容，用来让会话流超过一屏，方便验证滚动浮出胶囊。",
		})
	}
	wb.chat[wi.role] = msgs
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1200).Height(430).Children(func() {
			a.cosUnifiedWorkbenchContent(ctx, panel, themeLightForTest())
		})
	}, 1220, 450)
	tt.Frame()
	if wb.scroll == nil || wb.scroll.MaxY <= 0 {
		t.Fatalf("会话未形成可滚动区域：scroll=%+v", wb.scroll)
	}
	if wb.summaryH <= 0 {
		t.Fatalf("未测到摘要高度")
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "需要你 3 件 · 查看") {
		t.Fatalf("未滚动时不应出现浮出胶囊")
	}
	// 滚动到摘要区域以下（ScrollState.Y 即真实滚动位置）。
	wb.scroll.Y = wb.summaryH + 20
	if wb.scroll.Y > wb.scroll.MaxY {
		t.Fatalf("测试内容不足：Y=%v MaxY=%v", wb.scroll.Y, wb.scroll.MaxY)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "需要你 3 件 · 查看") {
		t.Fatalf("滚动离开摘要后应浮出胶囊\n%s", texts)
	}
	if err := tt.Click("需要你 3 件 · 查看"); err != nil {
		t.Fatalf("点击浮出胶囊失败: %v", err)
	}
	tt.Frame()
	if wb.scroll.Y != 0 {
		t.Fatalf("点击胶囊后 scroll.Y = %v，want 0", wb.scroll.Y)
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "需要你 3 件 · 查看") {
		t.Fatalf("回到顶部后胶囊应消失")
	}
}

// TestCosWBChatViewerCannotDecide：viewer 只读，决策卡不显示可执行的 key 位与备注输入。
func TestCosWBChatViewerCannotDecide(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "viewer", roleLabel: "销售经理", userID: "USR-V"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "待你拍板。",
		Cards: []cosWorkStructuredCard{{
			ID: "CC-1", WorkItemID: "card:CC-1", Title: "协议确认卡：10720", State: "todo",
			RoleKey: "运营经理", Actions: []string{"approve", "reject"},
		}},
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"只读账号：等待审批人/负责人处理", "批准", "驳回"} {
		if !strings.Contains(texts, want) {
			t.Errorf("viewer 卡缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"1 批准", "2 驳回", "驳回备注"} {
		if strings.Contains(texts, bad) {
			t.Errorf("viewer 不应看到可操作控件 %q\n%s", bad, texts)
		}
	}
}
