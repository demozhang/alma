package app

// 「全部任务 · 跟单」Orca RailPage 对齐测试：
//   - 列表态：统一标题带「全部任务 + tabs」+ 下划线 7 视图（真实计数）+ 摘要提示 +
//     非卡片聚合提示行 + 通栏跟单行（真实字段）；不再画「跟单工作台」大标题/旧卡片。
//   - 点行进详情：标题带改「← 全部任务 + 单号·客户 + meta」、不再画 tabs；详情展示全部
//     真实字段 + 看板同步信息 + 编辑/填写/标记完成；返回清 openID/editID 回列表。
//   - 新建按钮进新建编辑页；详情编辑已有预填真实字段、取消回详情；标记完成仍按既有逻辑
//     填表并 POST status=done；视图切换仍调真实 /orders/followups?view=... 接口。
// 全部用本地假 Transport + 预置真实 state，不联网。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const cosFollowTestTenant = "TEN-FL"

func cosFollowTestItemA() cosFollowupItem {
	return cosFollowupItem{
		ID: "f-1", ExternalID: "10730", OrderNo: "SO-10730", ParentOrderNo: "PO-900",
		Customer: "石器时代", Goods: "热敏打印纸80X80无芯",
		FulfillmentStatus: "SIGNED", WarehouseMode: "自仓",
		OwnerUserID: "U-OWN", OwnerLabel: "王运营",
		NextStep: "电话催签收", NextFollowAt: "2026-12-30",
		LastContactAt: "2026-12-29", LastContactResult: "客户说周五回",
		Evidence: "回单号 A1", Status: "open", Priority: "high", Urgency: "today",
		UpdatedAt: "2026-12-30T01:00:00Z",
	}
}

func cosFollowTestItemB() cosFollowupItem {
	return cosFollowupItem{
		ID: "f-2", ExternalID: "10731", OrderNo: "SO-10731", ParentOrderNo: "PO-901",
		Customer: "小焦烧烤", Goods: "【小焦烧烤】餐盒专属链接",
		FulfillmentStatus: "PICKED", WarehouseMode: "自仓",
		OwnerUserID: "U-OWN2", OwnerLabel: "李运营",
		NextStep: "核对少拣", NextFollowAt: "2026-12-28",
		LastContactAt: "2026-12-27", LastContactResult: "未接",
		Evidence: "截图 B1", Status: "open", Priority: "normal", Urgency: "overdue",
		UpdatedAt: "2026-12-28T01:00:00Z",
	}
}

func cosFollowTestList(view string) *cosFollowupList {
	if view == "" {
		view = "open"
	}
	d := &cosFollowupList{
		TenantID:    cosFollowTestTenant,
		BusinessDay: "2026-12-30",
		View:        view,
		Summary: map[string]int{
			"open": 2, "today": 1, "overdue": 1, "no_next": 0, "mine": 2, "done": 1,
		},
		Total: 2,
		Items: []cosFollowupItem{cosFollowTestItemA(), cosFollowTestItemB()},
		Caveats: []string{
			"跟单为本地记录，不改源端",
		},
	}
	d.Groups.Customers = []cosFollowupGroup{{
		Name: "石器时代", Count: 2, Overdue: 1, Today: 1, Orders: []string{"10730", "10731"},
	}}
	d.Groups.Parents = []cosFollowupGroup{{
		Name: "PO-900", Count: 2, Overdue: 1, Today: 1, Orders: []string{"10730", "10731"},
	}}
	if view == "overdue" {
		d.Items = []cosFollowupItem{cosFollowTestItemB()}
		d.Total = 1
	}
	return d
}

type cosFollowFakeTransport struct {
	mu    sync.Mutex
	views []string
	saves []map[string]any
}

func (rt *cosFollowFakeTransport) snapshot() (views []string, saves []map[string]any) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]string(nil), rt.views...), append([]map[string]any(nil), rt.saves...)
}

func (rt *cosFollowFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	respond := func(code int, body string) *http.Response {
		return &http.Response{
			StatusCode: code,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}
	}
	switch {
	case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/orders/followups"):
		view := req.URL.Query().Get("view")
		if view == "" {
			view = "open"
		}
		rt.mu.Lock()
		rt.views = append(rt.views, view)
		rt.mu.Unlock()
		raw, _ := json.Marshal(cosFollowTestList(view))
		return respond(http.StatusOK, string(raw)), nil
	case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/orders/followups"):
		b, _ := io.ReadAll(req.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		rt.mu.Lock()
		rt.saves = append(rt.saves, m)
		rt.mu.Unlock()
		return respond(http.StatusOK, `{"ok":true}`), nil
	}
	return respond(http.StatusNotFound, `{"code":"NOT_FOUND"}`), nil
}

type cosFollowSyncSnap struct {
	tenant  string
	loading bool
	err     string
	links   map[string]cosBoardLinkInfo
	at      time.Time
}

func cosFollowSaveSync() cosFollowSyncSnap {
	cosBoardSyncSt.mu.Lock()
	defer cosBoardSyncSt.mu.Unlock()
	links := map[string]cosBoardLinkInfo{}
	for k, v := range cosBoardSyncSt.links {
		links[k] = v
	}
	return cosFollowSyncSnap{
		tenant: cosBoardSyncSt.tenant, loading: cosBoardSyncSt.loading,
		err: cosBoardSyncSt.err, links: links, at: cosBoardSyncSt.at,
	}
}

func cosFollowRestoreSync(s cosFollowSyncSnap) {
	cosBoardSyncSt.mu.Lock()
	defer cosBoardSyncSt.mu.Unlock()
	cosBoardSyncSt.tenant = s.tenant
	cosBoardSyncSt.loading = s.loading
	cosBoardSyncSt.err = s.err
	cosBoardSyncSt.links = s.links
	cosBoardSyncSt.at = s.at
}

type cosFollowTestEnv struct {
	app *App
	s   *cosPanel
	rt  *cosFollowFakeTransport
}

func cosFollowTestSetup(t *testing.T) *cosFollowTestEnv {
	t.Helper()
	oldFollow, oldIA := cosFollowSt, cosIASt
	oldSync := cosFollowSaveSync()
	t.Cleanup(func() {
		cosFollowSt, cosIASt = oldFollow, oldIA
		cosFollowRestoreSync(oldSync)
	})
	cosFollowSt = &cosFollowState{
		tenant:  cosFollowTestTenant,
		roleSig: cosFollowTestTenant + "|U-FL|owner",
		view:    "open",
		data:    cosFollowTestList("open"),
	}
	cosIASt = &cosIAState{
		tenant: cosFollowTestTenant, tasksTab: "follow",
		overviewTab: "brief", analysisTab: "kpi", docsTab: "files",
		rulesOpen: map[string]bool{},
	}
	cosBoardSyncSt.mu.Lock()
	cosBoardSyncSt.tenant = cosFollowTestTenant
	cosBoardSyncSt.loading = false
	cosBoardSyncSt.err = ""
	cosBoardSyncSt.at = time.Now()
	cosBoardSyncSt.links = map[string]cosBoardLinkInfo{
		"order:10731": {
			BoardID: "b1", BoardName: "承诺 OS 跟进", CardID: "c1",
			Title: "跟进订单 10731", Column: "doing", Status: "进行中",
		},
	}
	cosBoardSyncSt.mu.Unlock()
	rt := &cosFollowFakeTransport{}
	cl := &cosClient{
		base: "http://cos-follow.test", hc: &http.Client{Transport: rt},
		tenant: cosFollowTestTenant, tenantName: "盛包测试",
		role: "owner", userID: "U-FL",
	}
	panel := &cosPanel{client: cl, prefix: "fl-test-", section: cosSecBoard}
	return &cosFollowTestEnv{app: &App{}, s: panel, rt: rt}
}

func cosFollowTestRender(t *testing.T, env *cosFollowTestEnv) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1200).Children(func() {
			env.app.cosIATasksContent(c, env.s, themeLightForTest())
		})
	}, 1520, 1220)
	tt.Frame()
	return tt
}

func TestCosFollowOrcaListDetailAndBack(t *testing.T) {
	env := cosFollowTestSetup(t)
	tt := cosFollowTestRender(t, env)
	texts := strings.Join(tt.Texts(), "\n")

	for _, want := range []string{
		"全部任务", "任务", "流程看板", "按规则", "Agent 改进", "跟单",
		"待跟进 2", "今日/逾期 2", "逾期 1", "我负责 2", "未设跟进 0", "已完成 1", "全部",
		"新建跟单", "刷新",
		"业务日 2026-12-30 · 待跟进 2 · 今日 1 · 逾期 1 · 未设跟进 0 · 我负责 2 · 已完成 1",
		"按客户聚合（未完成）", "· 石器时代 · 2 单 · 逾期 1 · 今日 1 · 示例 10730、10731",
		"按父单聚合（未完成）", "· PO-900 · 2 单 · 逾期 1 · 今日 1 · 示例 10730、10731",
		"单号 · 客户", "紧急度", "下次跟进", "负责人",
		"SO-10730 · 石器时代", "SO-10731 · 小焦烧烤",
		"今日跟进", "逾期",
		"热敏打印纸80X80无芯 · 源端 已签收 · 仓模式 自仓 · 父单 PO-900",
		"下一步：电话催签收 · 上次联系：客户说周五回（2026-12-29） · 证据：回单号 A1",
		"【小焦烧烤】餐盒专属链接 · 源端 已拣货 · 仓模式 自仓 · 父单 PO-901",
		"下一步：核对少拣 · 上次联系：未接（2026-12-27） · 证据：截图 B1 · 看板：进行中（按看板列自动回写）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("跟单列表缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, bad := range []string{"跟单工作台", "＋新建跟单", "编辑/填写"} {
		if strings.Contains(texts, bad) {
			t.Errorf("跟单列表不应出现旧标题/旧卡片动作 %q\n%s", bad, texts)
		}
	}

	// 点行进详情：标题带改详情态（← 全部任务 + 单号·客户 + meta），不再画 tabs。
	if err := tt.Click("SO-10731 · 小焦烧烤"); err != nil {
		t.Fatalf("click 跟单行: %v", err)
	}
	tt.Frame()
	st := cosFollowGet()
	if st.openID != "10731" || st.editID != "" {
		t.Fatalf("点行后应进入查看详情 openID=%q editID=%q", st.openID, st.editID)
	}
	textsD := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 全部任务",
		"SO-10731 · 小焦烧烤",
		"逾期 · 负责人 李运营 · 下次跟进 2026-12-28",
		"单号", "SO-10731", "订单 external_id", "10731", "记录 ID", "f-2",
		"客户", "小焦烧烤", "商品", "【小焦烧烤】餐盒专属链接",
		"源端状态", "已拣货", "仓模式", "自仓", "父单", "PO-901",
		"紧急度", "优先级", "normal", "跟单状态", "待跟进（open）",
		"下一步", "核对少拣", "负责人", "李运营", "负责人账号", "U-OWN2",
		"下次跟进", "2026-12-28", "上次联系", "2026-12-27", "上次联系结果", "未接",
		"证据", "截图 B1", "更新时间", "2026-12-28T01:00:00Z",
		"看板同步", "进行中（按看板列自动回写）", "承诺 OS 跟进", "doing", "跟进订单 10731",
		"编辑/填写", "标记完成",
	} {
		if !strings.Contains(textsD, want) {
			t.Errorf("跟单详情缺 %q\n--- texts ---\n%s", want, textsD)
		}
	}
	for _, bad := range []string{"流程看板", "Agent 改进", "单号 · 客户", "刷新"} {
		if strings.Contains(textsD, bad) {
			t.Errorf("跟单详情不应仍显示列表内容 %q\n%s", bad, textsD)
		}
	}

	// 返回列表：清 openID/editID，标题带恢复「全部任务 + tabs」。
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click 返回: %v", err)
	}
	tt.Frame()
	st = cosFollowGet()
	if st.openID != "" || st.editID != "" {
		t.Fatalf("返回后应清详情态 openID=%q editID=%q", st.openID, st.editID)
	}
	textsBack := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全部任务", "流程看板", "单号 · 客户", "SO-10730 · 石器时代"} {
		if !strings.Contains(textsBack, want) {
			t.Errorf("返回列表缺 %q\n%s", want, textsBack)
		}
	}
}

func TestCosFollowOrcaNewAndEditReachable(t *testing.T) {
	env := cosFollowTestSetup(t)
	tt := cosFollowTestRender(t, env)

	// 列表「新建跟单」→ 新建编辑页（标题带=新建跟单，表单复用 cosFollowEditor）。
	if err := tt.Click("新建跟单"); err != nil {
		t.Fatalf("click 新建跟单: %v", err)
	}
	tt.Frame()
	st := cosFollowGet()
	if st.editID != "__new__" || st.openID != "" {
		t.Fatalf("新建应进入编辑态 editID=%q openID=%q", st.editID, st.openID)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"← 全部任务", "新建跟单", "保存", "取消"} {
		if !strings.Contains(texts, want) {
			t.Errorf("新建编辑页缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "流程看板") {
		t.Errorf("新建编辑页不应仍显示列表 tabs\n%s", texts)
	}
	// 返回回列表。
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click 返回(新建): %v", err)
	}
	tt.Frame()
	if got := cosFollowGet(); got.editID != "" || got.openID != "" {
		t.Fatalf("新建返回后应清详情态 editID=%q openID=%q", got.editID, got.openID)
	}

	// 点行进详情 → 编辑/填写 → 预填真实字段的编辑表单。
	if err := tt.Click("SO-10730 · 石器时代"); err != nil {
		t.Fatalf("click SO-10730 行: %v", err)
	}
	tt.Frame()
	if err := tt.Click("编辑/填写"); err != nil {
		t.Fatalf("click 编辑/填写: %v", err)
	}
	tt.Frame()
	st = cosFollowGet()
	if st.editID != "10730" || st.openID != "10730" {
		t.Fatalf("编辑已有应保持详情并进入编辑 editID=%q openID=%q", st.editID, st.openID)
	}
	if st.form.ExternalID != "10730" || st.form.NextStep != "电话催签收" ||
		st.form.OwnerLabel != "王运营" || st.form.NextFollowAt != "2026-12-30" ||
		st.form.LastContactResult != "客户说周五回" || st.form.Evidence != "回单号 A1" {
		t.Errorf("编辑表单未预填真实跟单字段：%+v", st.form)
	}
	textsE := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 全部任务", "SO-10730 · 石器时代", "编辑跟单 · 10730",
		"保存", "保存并标记完成", "取消",
	} {
		if !strings.Contains(textsE, want) {
			t.Errorf("编辑已有页缺 %q\n%s", want, textsE)
		}
	}
	// 取消回详情（不退出详情，仍可继续动作）。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	st = cosFollowGet()
	if st.editID != "" || st.openID != "10730" {
		t.Fatalf("取消编辑后应回详情 editID=%q openID=%q", st.editID, st.openID)
	}
	textsD := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(textsD, "编辑/填写") || !strings.Contains(textsD, "电话催签收") {
		t.Errorf("取消编辑后应回详情显示真实字段\n%s", textsD)
	}
}

func TestCosFollowOrcaViewSwitchUsesAPI(t *testing.T) {
	env := cosFollowTestSetup(t)
	tt := cosFollowTestRender(t, env)
	if err := tt.Click("逾期 1"); err != nil {
		t.Fatalf("click 逾期视图: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "切换逾期视图并拉取真实接口", func() bool {
		st := cosFollowGet()
		return st.view == "overdue" && !st.loading && st.data != nil && st.data.View == "overdue"
	})
	tt.Frame()
	views, _ := env.rt.snapshot()
	found := false
	for _, v := range views {
		if v == "overdue" {
			found = true
		}
	}
	if !found {
		t.Errorf("视图切换应调用真实 /orders/followups?view=overdue，实际 views=%v", views)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "SO-10731 · 小焦烧烤") {
		t.Errorf("逾期视图应展示命中跟单\n%s", texts)
	}
	if strings.Contains(texts, "SO-10730 · 石器时代") {
		t.Errorf("逾期视图不应展示未命中的今日跟单\n%s", texts)
	}
}

func TestCosFollowOrcaMarkDoneSubmitsDone(t *testing.T) {
	env := cosFollowTestSetup(t)
	tt := cosFollowTestRender(t, env)
	if err := tt.Click("SO-10731 · 小焦烧烤"); err != nil {
		t.Fatalf("click 行: %v", err)
	}
	tt.Frame()
	if err := tt.Click("标记完成"); err != nil {
		t.Fatalf("click 标记完成: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "标记完成提交 POST status=done", func() bool {
		_, saves := env.rt.snapshot()
		return len(saves) >= 1
	})
	_, saves := env.rt.snapshot()
	save := saves[0]
	if save["status"] != "done" || save["external_id"] != "10731" ||
		save["next_step"] != "核对少拣" || save["owner_label"] != "李运营" ||
		save["next_follow_at"] != "2026-12-28" || save["last_contact_at"] != "2026-12-27" ||
		save["last_contact_result"] != "未接" || save["evidence"] != "截图 B1" {
		t.Errorf("标记完成应填表并提交既有字段 + status=done，实际：%+v", save)
	}
	cosWaitFor(t, "保存成功后回列表并重拉", func() bool {
		st := cosFollowGet()
		return !st.busy && st.editID == "" && st.openID == "" && !st.loading && st.data != nil
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全部任务") || !strings.Contains(texts, "单号 · 客户") {
		t.Errorf("标记完成成功后应回跟单列表\n%s", texts)
	}
}
