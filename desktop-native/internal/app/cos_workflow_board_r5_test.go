package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// R5 缺客户名：平台没有源端补名接口。催办必须找盛包数据运维，且必须用源单号，
// 不能再用内部行号 @盛包仓管（用户截图：卡片 2187…-01、草稿却写单号 925）。
func TestCosBoardMentionDraftR5UsesSourceOrderAndDataOps(t *testing.T) {
	in := cosBoardInstance{
		RuleID: "R5", WorkflowID: "r5_customer_fix", WorkflowName: "R5 缺客户名补录流程",
		ObjectID: "925", Order: &cosBoardOrderBrief{OrderNo: "2187949303009118-01"},
		CurrentStepName: "运营核对并补客户名",
	}
	if got := cosBoardSubject(in); got != "2187949303009118-01" {
		t.Fatalf("subject = %q, want source order no", got)
	}
	got := cosBoardMentionDraft(in)
	want := "@盛包数据运维 请跟进：R5 缺客户名补录流程 · 单号 2187949303009118-01（请在 WayLink 补齐客户名；目前先在承诺 OS 登记，待 WayLink 支持写入后由审批同步） —— 承诺 OS 流程看板"
	if got != want {
		t.Fatalf("R5 draft = %q\nwant %q", got, want)
	}
	// 没有源单号才回退内部行号；非 R5 仍沿用 @盛包仓管。
	in2 := cosBoardInstance{RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环", ObjectID: "10270"}
	if got := cosBoardMentionDraft(in2); !strings.HasPrefix(got, "@盛包仓管 请跟进：R10 部分发货未发齐闭环 · 单号 10270") {
		t.Fatalf("R10 draft changed unexpectedly: %q", got)
	}
}

func TestCosBoardR5DetailShowsWhereAndOrder(t *testing.T) {
	oldBoard := cosboardSt
	cosboardSt = &cosboardState{
		expanded: map[string]bool{},
		adv:      map[string]*cosboardAdv{},
		mention:  map[string]*cosboardMention{},
	}
	t.Cleanup(func() { cosboardSt = oldBoard })
	oldFold := cosOMFoldOpen
	cosOMFoldOpen = map[string]bool{}
	t.Cleanup(func() { cosOMFoldOpen = oldFold })

	in := cosBoardInstance{
		ID: "SWF-R5-TEST", RuleID: "R5", WorkflowID: "r5_customer_fix",
		WorkflowName: "R5 缺客户名补录流程", ObjectType: "order", ObjectID: "925",
		Owner: "运营履约", Status: "in_progress", StatusLabel: "进行中",
		CurrentStep: "ops_fix_customer", CurrentStepName: "运营核对并补客户名",
		CanAdvance: true, AdvanceLabel: "已核对并提交",
		AgentStateLabel: "待运营处理：运营核对并补客户名",
		Order: &cosBoardOrderBrief{
			OrderNo: "2187949303009118-01", Customer: "",
			Goods: "热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】", BusinessDate: "2026-10-19",
		},
		Steps: []cosBoardStep{
			{Key: "ops_fix_customer", Name: "运营核对并补客户名", Owner: "运营", Kind: "manual", Hint: "核对客户归属并补录/修正客户名；不要在群里公开客户隐私。"},
			{Key: "wait_customer_fix", Name: "等待客户名补齐回读", Owner: "系统", Kind: "wait", Hint: "runner 回读 customer_name/matched_customer_name，有值后自动销项。"},
			{Key: "done", Name: "已关单（客户名回读）", Owner: "系统", Kind: "end", Hint: "只认源数据回读，不认口头已补。"},
		},
		History: []cosBoardHistoryItem{
			{At: "2026-12-30T00:06:00Z", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 2 次）"},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-X"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1400).Children(func() {
			(&App{}).cosboardDetail(c, panel, themeLightForTest(), in)
		})
	}, 1020, 1440)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单 2187949303009118-01（内部编号 925）", "未填客户名", "热敏打印纸80X80无芯",
		"先在承诺 OS 登记：在下方填写核对后的客户名（仅留记录，不会改动订单）",
		"补全客户名：由数据运维（IT）在 WayLink 补齐；WayLink 支持写入后，再通过审批同步",
		"补齐后系统会自动核对并结束；这里登记不会改客户名，也不能直接结束（能否结束只以 WayLink 的核对结果为准）",
		"补全客户归属（先在承诺 OS 登记）", "保存客户名（先登记）",
		"当前步骤：运营核对客户归属（需在 WayLink 补全）",
		"已核对并通知 IT，等待平台核对", "@盛包数据运维 提醒补客户名（发到 #订单·履约）",
		"复制单号", "查看处理步骤与沟通记录",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("R5 detail missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"已核对并提交", "运营核对并补客户名", "Agent：待运营处理", "@盛包仓管", "累计第 2 次",
		"源端", "回读", "关单", "闭单", "补名", "客户名缺失", "内部行号", "催补名", "Agent：",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("R5 detail should not show misleading text %q\n%s", bad, texts)
		}
	}

	// 展开步骤与催办记录：看得到修正后的步骤文案和历史，不再默认铺满。
	if err := tt.Click("查看处理步骤与沟通记录"); err != nil {
		t.Fatalf("open R5 steps fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起处理步骤与沟通记录", "运营核对客户归属（先在承诺 OS 登记）",
		"由数据运维（IT）在 WayLink 补齐（支持写入后通过审批同步）", "等待客户名",
		"履约值班助手 在 #订单·履约平台内催办（累计第 2 次）",
	} {
		if !strings.Contains(opened, want) {
			t.Fatalf("opened R5 steps missing %q\n%s", want, opened)
		}
	}

	// 催办：对象改盛包数据运维，不再 @仓管。
	if err := tt.Click("@盛包数据运维 提醒补客户名（发到 #订单·履约）"); err != nil {
		t.Fatalf("open R5 mention: %v", err)
	}
	tt.Frame()
	mention := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(mention, "发到 #订单·履约 · 提及：盛包数据运维 · 发布人=你（人点才发）") {
		t.Fatalf("R5 mention target/note wrong\n%s", mention)
	}

	// 推进按钮语义：只记录「已核对并通知 IT」，不是平台补录成功。
	if err := tt.Click("已核对并通知 IT，等待平台核对"); err != nil {
		t.Fatalf("click R5 advance label: %v", err)
	}
	tt.Frame()
	confirm := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(confirm, "确认「已核对并通知 IT，等待平台核对」？") || !strings.Contains(confirm, "处理后将进入「等待客户名补齐核对」") {
		t.Fatalf("R5 advance confirm text wrong\n%s", confirm)
	}
}

func TestCosBoardSaveCustomerClientAndRecordedDisplay(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"instance":{"id":"SWF-R5-1","rule_id":"R5","workflow_id":"r5_customer_fix","status":"in_progress","current_step":"ops_fix_customer","customer_fix":{"customer_name":"石器时代 / 亚运村店","note":"核对签收单","submitted_by":"盛包运营履约","submitted_at":"2026-12-30T07:40:00Z","status":"pending_source_write","status_label":"已在平台记录；待源端回写（WayLink 写口开放后）","source_written":false}}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-R5"
	res, err := c.cosBoardSaveCustomer("SWF-R5-1", "石器时代 / 亚运村店", "核对签收单")
	if err != nil {
		t.Fatalf("cosBoardSaveCustomer err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-R5/app-plugins/shengbao-waylink/workflows/instances/SWF-R5-1/customer-attribution" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.Contains(gotBody, "石器时代 / 亚运村店") || !strings.Contains(gotBody, "customer_name") || !strings.Contains(gotBody, "核对签收单") {
		t.Fatalf("body = %q", gotBody)
	}
	if res == nil || res.Instance == nil || res.Instance.CustomerFix == nil || res.Instance.CustomerFix.SourceWritten {
		t.Fatalf("res = %+v", res)
	}
	// 无身份：报错不静默
	c2 := &cosClient{}
	if _, err := c2.cosBoardSaveCustomer("SWF-R5-1", "x", ""); err == nil {
		t.Fatal("未登录应报错")
	}
	// 已记录客户名的显示：状态为「待源端回写/未写源端」
	oldBoard := cosboardSt
	cosboardSt = &cosboardState{
		expanded: map[string]bool{}, adv: map[string]*cosboardAdv{},
		mention: map[string]*cosboardMention{}, cust: map[string]*cosboardCustForm{},
	}
	t.Cleanup(func() { cosboardSt = oldBoard })
	oldFold := cosOMFoldOpen
	cosOMFoldOpen = map[string]bool{}
	t.Cleanup(func() { cosOMFoldOpen = oldFold })
	in := cosBoardInstance{
		ID: "SWF-R5-1", RuleID: "R5", WorkflowID: "r5_customer_fix", WorkflowName: "R5 缺客户名补录流程",
		ObjectType: "order", ObjectID: "925", Owner: "运营履约", Status: "in_progress",
		CurrentStep: "ops_fix_customer", CurrentStepName: "运营核对并补客户名", CanAdvance: true,
		Order: &cosBoardOrderBrief{OrderNo: "2187949303009118-01", Customer: "", Goods: "打印纸"},
		CustomerFix: &cosBoardCustomerFix{
			CustomerName: "石器时代 / 亚运村店", Note: "核对签收单", SubmittedBy: "盛包运营履约",
			SubmittedAt: "2026-12-30T07:40:00Z", Status: "pending_source_write",
			StatusLabel: "已在平台记录；待源端回写（WayLink 写口开放后）", SourceWritten: false,
		},
	}
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-X"}, prefix: "cosm-"}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1000).Height(1400).Children(func() {
			(&App{}).cosboardDetail(ctx, panel, themeLightForTest(), in)
		})
	}, 1020, 1440)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已记录客户名：石器时代 / 亚运村店", "提交人 盛包运营履约",
		"尚未写入 WayLink；能否结束只以 WayLink 的核对结果为准（支持写入后，再由审批同步）。",
		"保存客户名（先登记）",
		"已在承诺 OS 登记，待同步到 WayLink（支持写入后）",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("R5 saved display missing %q\n%s", want, texts)
		}
	}
	// 只读角色：不显示保存按钮，只提示等待。
	panelV := &cosPanel{client: &cosClient{role: "viewer", tenant: "TEN-X"}, prefix: "cosm-"}
	tt2 := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1000).Height(1400).Children(func() {
			(&App{}).cosboardDetail(ctx, panelV, themeLightForTest(), in)
		})
	}, 1020, 1440)
	tt2.Frame()
	textsV := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(textsV, "当前账号仅可查看：请负责人或运营登记客户名。") {
		t.Fatalf("viewer 应只提示等待\n%s", textsV)
	}
	if strings.Contains(textsV, "保存客户名（先登记）") {
		t.Fatalf("viewer 不应出现保存按钮\n%s", textsV)
	}
}
