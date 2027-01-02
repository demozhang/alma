package app

// 对话转任务 M0 守卫（续）：candidate_kind 筛选 / 纠正反馈 / 忽略合并 / accept null /
// 写失败不重试 / viewer 只读 / 导出包导入（多会话/单会话/超限/重复/大文件引导）/
// 导航与能力裁剪 / 响应式 + 44 触控 + 截图。共用 cos_chat_import_test.go 的 mock/助手。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// =========================================================================
// 4) candidate_kind 标签/提示/筛选 + 置信度/实体匹配/会议议题
// =========================================================================

func TestCosChatImportCandidateKindsFiltersAndNotices(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	panel := cosChatImportTestPanel(srv.srv, "TEN-K", "ops", "运营经理")
	a := &App{}
	st := cosChatImportGet()
	task := cosChatImportTestCandidate("cand_task_aaaaaa11", "task", "uvd", "unload_confirm", "任务卡 确认卸货", "pending")
	task.MatchedEntityStatus = "matched"
	task.Confidence = 0.9
	decision := cosChatImportTestCandidate("cand_decision_bbbbbb22", "decision", "shengbao", "会议决策", "决策卡 排班调整", "pending")
	decision.Segment = "预算评审"
	decision.MatchedEntityStatus = "unmatched"
	decision.MissingFields = nil
	question := cosChatImportTestCandidate("cand_question_cccccc33", "question", "uvd", "客户投诉", "问题卡 谁负责交付", "needs_info")
	question.MatchedEntityStatus = "pending"
	question.MissingFields = []string{"owner_name"}
	risk := cosChatImportTestCandidate("cand_risk_dddddd44", "risk", "shengbao", "合同风险", "风险卡 合同即将到期", "pending")
	risk.MatchedEntityStatus = "pending"
	cosChatImportSeed(st, "TEN-K", []cosChatImportCandidate{task, decision, question, risk})
	tt := cosChatImportRender(t, a, panel, 1440, 2400)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"任务卡 确认卸货", "决策卡 排班调整", "问题卡 谁负责交付", "风险卡 合同即将到期",
		"任务", "决策", "问题", "风险",
		"意图：确认卸货", "意图：会议决策", "意图：客户投诉", "意图：合同风险",
		"决策类：只记录，不生成待办",
		"待澄清：请补充信息或负责人",
		"风险提示：建议人工复核，不自动处理",
		"需要澄清：请补充缺失字段或备注",
		"实体：已匹配", "实体：未匹配", "实体：待确认",
		"议题：预算评审", "置信 90%", "风险 · 只读检查",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("候选卡缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 只有 task 卡有「确认并生成待办」；点它只打开 task 卡的确认面板。
	if err := tt.Click("确认并生成待办"); err != nil {
		t.Fatalf("click 确认并生成待办: %v", err)
	}
	tt.Frame()
	if got := cosChatImportGet().panelID; got != task.ID {
		t.Fatalf("确认面板应开在 task 候选上，got %q want %q", got, task.ID)
	}
	// 非 task 候选（决策/问题/风险）不出现主按钮。
	cosChatImportSeed(cosChatImportGet(), "TEN-K", []cosChatImportCandidate{decision, question, risk})
	tt2 := cosChatImportRender(t, a, panel, 1440, 2000)
	if got := strings.Join(tt2.Texts(), "\n"); strings.Contains(got, "确认并生成待办") {
		t.Errorf("决策/问题/风险卡不应显示确认并生成待办\n%s", got)
	}

	// candidate_kind 筛选 + 领域 + 状态 + 空筛选清空。
	cosChatImportSeed(cosChatImportGet(), "TEN-K", []cosChatImportCandidate{task, decision, question, risk})
	tt3 := cosChatImportRender(t, a, panel, 1440, 2400)
	if err := tt3.Click("决策"); err != nil {
		t.Fatalf("click kind chip 决策: %v\n%s", err, strings.Join(tt3.Texts(), "\n"))
	}
	tt3.Frame()
	texts3 := strings.Join(tt3.Texts(), "\n")
	if !strings.Contains(texts3, "决策卡 排班调整") || strings.Contains(texts3, "任务卡 确认卸货") || strings.Contains(texts3, "问题卡 谁负责交付") || strings.Contains(texts3, "风险卡 合同即将到期") {
		t.Errorf("kind=决策 筛选不对\n%s", texts3)
	}
	if !strings.Contains(texts3, "全部 1") {
		t.Errorf("kind 筛选后状态页签计数应更新为全部 1\n%s", texts3)
	}
	if err := tt3.Click("全部类型"); err != nil {
		t.Fatalf("click 全部类型: %v", err)
	}
	tt3.Frame()
	if err := tt3.Click("无人车"); err != nil {
		t.Fatalf("click 无人车 chip: %v", err)
	}
	tt3.Frame()
	texts3 = strings.Join(tt3.Texts(), "\n")
	if !strings.Contains(texts3, "任务卡 确认卸货") || !strings.Contains(texts3, "问题卡 谁负责交付") || strings.Contains(texts3, "决策卡 排班调整") {
		t.Errorf("domain=无人车 筛选不对\n%s", texts3)
	}
	if err := tt3.Click("全部领域"); err != nil {
		t.Fatalf("click 全部领域: %v", err)
	}
	tt3.Frame()
	if err := tt3.Click("需补充 1"); err != nil {
		t.Fatalf("click 需补充 tab: %v", err)
	}
	tt3.Frame()
	texts3 = strings.Join(tt3.Texts(), "\n")
	if !strings.Contains(texts3, "问题卡 谁负责交付") || strings.Contains(texts3, "任务卡 确认卸货") || strings.Contains(texts3, "决策卡 排班调整") {
		t.Errorf("status=需补充 筛选不对\n%s", texts3)
	}
	if err := tt3.Click("已接受"); err != nil {
		t.Fatalf("click 已接受 tab: %v", err)
	}
	tt3.Frame()
	texts3 = strings.Join(tt3.Texts(), "\n")
	if !strings.Contains(texts3, "没有符合条件的候选") || !strings.Contains(texts3, "清空筛选") {
		t.Errorf("空筛选态缺文案\n%s", texts3)
	}
	if err := tt3.Click("清空筛选"); err != nil {
		t.Fatalf("click 清空筛选: %v", err)
	}
	tt3.Frame()
	texts3 = strings.Join(tt3.Texts(), "\n")
	for _, want := range []string{"任务卡 确认卸货", "决策卡 排班调整", "问题卡 谁负责交付", "风险卡 合同即将到期"} {
		if !strings.Contains(texts3, want) {
			t.Errorf("清空筛选后缺 %q\n%s", want, texts3)
		}
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 5) 编辑 candidate_kind / task_type / fields + 纠正反馈
// =========================================================================

func cosChatImportTestPatchResp(base cosChatImportCandidate, body map[string]any) (int, string) {
	if f, ok := body["fields"].(map[string]any); ok {
		if base.Fields == nil {
			base.Fields = map[string]any{}
		}
		for k, v := range f {
			base.Fields[k] = v
		}
		left := []string{}
		for _, mf := range base.MissingFields {
			if _, filled := f[mf]; !filled {
				left = append(left, mf)
			}
		}
		base.MissingFields = left
	}
	if v, _ := body["task_type"].(string); v != "" {
		base.TaskType = v
		left := base.MissingFields[:0]
		for _, mf := range base.MissingFields {
			if mf != "task_type" {
				left = append(left, mf)
			}
		}
		base.MissingFields = left
	}
	if v, _ := body["candidate_kind"].(string); v != "" {
		base.CandidateKind = v
	}
	if v, _ := body["status"].(string); v != "" {
		base.Status = v
	}
	if v, _ := body["merged_into"].(string); v != "" {
		base.MergedInto = v
	}
	b, _ := json.Marshal(base)
	return 200, string(b)
}

func TestCosChatImportEditKindTaskTypeFieldsAndFeedback(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	base := cosChatImportTestCandidate("cand_edit_123456", "task", "uvd", "unload_confirm", "确认卸货 鲁B30054T", "pending")
	srv.patch = func(id string, body map[string]any) (int, string) {
		return cosChatImportTestPatchResp(base, body)
	}
	var hookEntries []cosChatImportFeedback
	cosChatImportFeedbackHook = func(e cosChatImportFeedback) { hookEntries = append(hookEntries, e) }
	panel := cosChatImportTestPanel(srv.srv, "TEN-E", "ops", "运营经理")
	a := &App{}
	cosChatImportSeed(cosChatImportGet(), "TEN-E", []cosChatImportCandidate{base})
	tt := cosChatImportRender(t, a, panel, 1400, 2400)
	if err := tt.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑: %v\n%s", err, strings.Join(tt.Texts(), "\n"))
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"纠正候选（改类型/意图/字段）", "候选类型", "类型：任务", "意图（任务类型）", "意图类型：确认卸货",
		"编辑字段 负责人", "编辑字段 截止时间", "编辑字段 验收标准", "编辑字段 车架号",
		"纠正原因", "意图错", "字段错", "缺字段", "纠正并保存", "标记需补充", "取消",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("编辑面板缺 %q\n%s", want, texts)
		}
	}
	// 改 candidate_kind → 决策。
	if err := tt.Click("类型：任务"); err != nil {
		t.Fatalf("open 类型 selector: %v", err)
	}
	tt.Frame()
	if menu := strings.Join(tt.Texts(), "\n"); !strings.Contains(menu, "类型：决策") || !strings.Contains(menu, "类型：问题") {
		t.Fatalf("类型下拉菜单缺选项\n%s", menu)
	}
	if err := tt.Click("类型：决策"); err != nil {
		t.Fatalf("choose 类型：决策: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "类型：决策") {
		t.Fatalf("candidate_kind 选择未生效\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 改 task_type → 异常/阻塞/故障（后端内置字典 uvd.incident）。
	if err := tt.Click("意图类型：确认卸货"); err != nil {
		t.Fatalf("open task_type selector: %v", err)
	}
	tt.Frame()
	menu2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"意图类型：卸货确认", "意图类型：异常/阻塞/故障", "意图类型：发车计划",
		"意图类型：要车/派车", "意图类型：天气/道路应急", "意图类型：客服公告",
	} {
		if !strings.Contains(menu2, want) {
			t.Errorf("任务类型下拉缺 %q\n%s", want, menu2)
		}
	}
	if err := tt.Click("意图类型：异常/阻塞/故障"); err != nil {
		t.Fatalf("choose task_type: %v", err)
	}
	tt.Frame()
	// 改字段：负责人替换、验收标准替换、补缺失车架号。
	replaceInput := func(label, text string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click input %q: %v", label, err)
		}
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(text)
		tt.Frame()
	}
	replaceInput("编辑字段 负责人", "李运营")
	replaceInput("编辑字段 验收标准", "照片+签字")
	replaceInput("编辑字段 车架号", "LSV1234567890123")
	// 选一个纠正原因（字段错），并保存。
	if err := tt.Click("字段错"); err != nil {
		t.Fatalf("click 字段错 reason: %v", err)
	}
	tt.Frame()
	if err := tt.Click("纠正并保存"); err != nil {
		t.Fatalf("click 纠正并保存: %v", err)
	}
	cosWaitFor(t, "PATCH 完成", func() bool {
		st := cosChatImportGet()
		return st.receipts["cand_edit_123456"] != "" && !st.actBusy["cand_edit_123456"]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已记录纠正，用于后续优化") {
		t.Errorf("纠正后应提示已记录纠正\n%s", texts)
	}
	for _, want := range []string{"意图：异常/阻塞/故障", "决策", "决策类：只记录，不生成待办", "李运营", "照片+签字", "LSV1234567890123"} {
		if !strings.Contains(texts, want) {
			t.Errorf("PATCH 后卡片未更新 %q\n%s", want, texts)
		}
	}
	call, ok := srv.last(http.MethodPatch, "/candidates/cand_edit_123456")
	if !ok {
		t.Fatalf("未发 PATCH：%+v", srv.snapshot())
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(call.Body), &body); err != nil {
		t.Fatalf("PATCH body 不是 JSON: %q", call.Body)
	}
	if body["candidate_kind"] != "decision" || body["task_type"] != "uvd.incident" {
		t.Errorf("PATCH body 应含 candidate_kind/task_type: %+v", body)
	}
	fm, _ := body["fields"].(map[string]any)
	if fm["owner_name"] != "李运营" || fm["acceptance_criteria"] != "照片+签字" || fm["vin"] != "LSV1234567890123" {
		t.Errorf("PATCH fields 不对: %+v", fm)
	}
	// 只回传变更字段（未改的 plate/due_at/owner_user_id 不应进 PATCH fields，避免严校验 422）。
	for _, unchanged := range []string{"plate", "due_at", "owner_user_id"} {
		if _, sent := fm[unchanged]; sent {
			t.Errorf("未修改字段 %q 不应随 PATCH 发送: %+v", unchanged, fm)
		}
	}
	if srv.count(http.MethodPatch, "/candidates/") != 1 {
		t.Errorf("PATCH 应恰好 1 次，got %d", srv.count(http.MethodPatch, "/candidates/"))
	}
	fb := cosChatImportFeedbackSnapshot()
	if len(fb) == 0 || len(hookEntries) == 0 {
		t.Fatalf("应记录纠正反馈：snapshot=%+v hook=%+v", fb, hookEntries)
	}
	last := fb[len(fb)-1]
	if last.Action != "edit" || last.CandidateCode != cosChatImportShortCode("cand_edit_123456") {
		t.Errorf("反馈条不对: %+v", last)
	}
	reasonSet := map[string]bool{}
	for _, r := range last.Reasons {
		reasonSet[r] = true
	}
	for _, want := range []string{"intent_wrong", "fields_wrong", "missing_fields"} {
		if !reasonSet[want] {
			t.Errorf("反馈原因缺 %q: %+v", want, last.Reasons)
		}
	}
	rawFB, _ := json.Marshal(fb)
	for _, secret := range []string{"李运营", "照片+签字", "LSV1234567890123", "确认卸货 鲁B30054T", "鲁B30054T"} {
		if strings.Contains(string(rawFB), secret) {
			t.Errorf("反馈记录不应包含敏感原文 %q: %s", secret, string(rawFB))
		}
	}
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "已记录纠正 1 条") {
		t.Errorf("界面应显示已记录纠正数（不含原文）\n%s", got)
	}

	// 「标记需补充」：PATCH status needs_info + 默认缺字段原因；卡片出现需要澄清提示。
	cosChatImportFeedbackReset()
	cosChatImportFeedbackHook = func(e cosChatImportFeedback) { hookEntries = append(hookEntries, e) }
	cosChatImportSt = nil
	needs := cosChatImportTestCandidate("cand_needs_222222", "task", "shengbao", "order_followup", "跟单 客户缺名", "pending")
	srv.patch = func(id string, body map[string]any) (int, string) {
		if body["status"] != "needs_info" {
			t.Errorf("标记需补充 body = %+v", body)
		}
		return cosChatImportTestPatchResp(needs, body)
	}
	panel2 := cosChatImportTestPanel(srv.srv, "TEN-E", "ops", "运营经理")
	cosChatImportSeed(cosChatImportGet(), "TEN-E", []cosChatImportCandidate{needs})
	tt2 := cosChatImportRender(t, a, panel2, 1400, 2000)
	if err := tt2.Click("补充/编辑"); err != nil {
		t.Fatalf("click 补充/编辑 2: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("标记需补充"); err != nil {
		t.Fatalf("click 标记需补充: %v", err)
	}
	cosWaitFor(t, "needs_info PATCH", func() bool {
		st := cosChatImportGet()
		return st.receipts["cand_needs_222222"] != "" && !st.actBusy["cand_needs_222222"]
	})
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts2, "已标记需补充") || !strings.Contains(texts2, "需要澄清：请补充缺失字段或备注") {
		t.Errorf("needs_info 回执/提示缺失\n%s", texts2)
	}
	fb = cosChatImportFeedbackSnapshot()
	if len(fb) == 0 || fb[len(fb)-1].Action != "needs_info" || len(fb[len(fb)-1].Reasons) == 0 || fb[len(fb)-1].Reasons[0] != "missing_fields" {
		t.Errorf("needs_info 反馈不对: %+v", fb)
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 6) 忽略原因 / 合并 / accept null（待生成 M1）
// =========================================================================

func cosChatImportClickNth(t *testing.T, tt *ui.Tester, label string, idx int) {
	t.Helper()
	type pc struct{ x, y float32 }
	var pts []pc
	for _, r := range tt.FindAll(label) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		dup := false
		for _, p := range pts {
			if absF32(p.x-cx) < 3 && absF32(p.y-cy) < 3 {
				dup = true
				break
			}
		}
		if !dup {
			pts = append(pts, pc{cx, cy})
		}
	}
	for i := 0; i < len(pts); i++ {
		for j := i + 1; j < len(pts); j++ {
			if pts[j].y < pts[i].y-1 || (absF32(pts[j].y-pts[i].y) <= 1 && pts[j].x < pts[i].x) {
				pts[i], pts[j] = pts[j], pts[i]
			}
		}
	}
	if idx < 0 || idx >= len(pts) {
		t.Fatalf("找不到第 %d 个 %q（共 %d 个）\n%s", idx, label, len(pts), strings.Join(tt.Texts(), "\n"))
	}
	tt.ClickAt(pts[idx].x, pts[idx].y)
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestCosChatImportIgnoreReasonMergeAndAcceptNull(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	c1 := cosChatImportTestCandidate("cand_one_111111", "task", "uvd", "unload_confirm", "候选一 确认卸货", "pending")
	c2 := cosChatImportTestCandidate("cand_two_222222", "task", "uvd", "task_delay", "候选二 任务延误", "pending")
	c3 := cosChatImportTestCandidate("cand_three_333333", "task", "shengbao", "shengbao.order", "候选三 订单跟进", "pending")
	code3 := cosChatImportShortCode(c3.ID)
	srv.patch = func(id string, body map[string]any) (int, string) {
		base := c1
		switch id {
		case c2.ID:
			base = c2
		case c3.ID:
			base = c3
		}
		return cosChatImportTestPatchResp(base, body)
	}
	srv.accept = func(id string, body map[string]any) (int, string) {
		return 200, `{"candidate":{"id":"cand_three_333333","batch_id":"batch-internal-1","domain":"shengbao","candidate_kind":"task","task_type":"order_followup","title":"候选三 订单跟进","fields":{},"missing_fields":[],"priority":"normal","confidence":0.8,"risk_level":"read_only","suggested_action":{"kind":"create_todo","label":"确认"},"evidence":[],"status":"accepted","extraction_mode":"rule","created_at":"","updated_at":""},"work_item_id":null,"message":"待 M1 生成任务"}`
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-M", "ops", "运营经理")
	a := &App{}
	cosChatImportSeed(cosChatImportGet(), "TEN-M", []cosChatImportCandidate{c1, c2, c3})
	tt := cosChatImportRender(t, a, panel, 1440, 2800)

	// 忽略 c1：选原因「不是任务」+ 填原因文本。
	cosChatImportClickNth(t, tt, "忽略", 0)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"忽略候选", "不是任务", "重复", "意图错", "字段错", "缺信息", "忽略原因输入框", "确认忽略"} {
		if !strings.Contains(texts, want) {
			t.Errorf("忽略面板缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("不是任务"); err != nil {
		t.Fatalf("click reason 不是任务: %v", err)
	}
	tt.Frame()
	if err := tt.Click("忽略原因输入框"); err != nil {
		t.Fatalf("click 忽略原因输入框: %v", err)
	}
	tt.Frame()
	tt.Type("与运营无关")
	tt.Frame()
	if err := tt.Click("确认忽略"); err != nil {
		t.Fatalf("click 确认忽略: %v", err)
	}
	cosWaitFor(t, "忽略完成", func() bool {
		st := cosChatImportGet()
		return st.receipts[c1.ID] != "" && !st.actBusy[c1.ID]
	})
	tt.Frame()
	call, _ := srv.last(http.MethodPatch, "/candidates/"+c1.ID)
	var body map[string]any
	_ = json.Unmarshal([]byte(call.Body), &body)
	if body["status"] != "ignored" || body["note"] != "与运营无关" {
		t.Errorf("忽略 PATCH body = %+v", body)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已忽略") {
		t.Errorf("忽略回执缺失\n%s", texts)
	}
	fb := cosChatImportFeedbackSnapshot()
	if len(fb) == 0 || fb[len(fb)-1].Action != "ignore" || len(fb[len(fb)-1].Reasons) != 1 || fb[len(fb)-1].Reasons[0] != "not_task" {
		t.Errorf("忽略反馈不对: %+v", fb)
	}

	// 合并 c2 到 c3：选候选 chip 或输入目标。
	cosChatImportClickNth(t, tt, "合并", 0)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"合并到已有事项", "#" + code3, "合并目标短码", "确认合并"} {
		if !strings.Contains(texts, want) {
			t.Errorf("合并面板缺 %q\n%s", want, texts)
		}
	}
	// 合并面板不得回显完整内部候选 ID（只显示短码）。
	cosChatImportAssertNoRawIDs(t, texts, c1.ID, c2.ID, c3.ID)
	if err := tt.Click("#" + code3); err != nil {
		t.Fatalf("click merge pick short code: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认合并"); err != nil {
		t.Fatalf("click 确认合并: %v", err)
	}
	cosWaitFor(t, "合并完成", func() bool {
		st := cosChatImportGet()
		return st.receipts[c2.ID] != "" && !st.actBusy[c2.ID]
	})
	tt.Frame()
	call, _ = srv.last(http.MethodPatch, "/candidates/"+c2.ID)
	body = map[string]any{}
	_ = json.Unmarshal([]byte(call.Body), &body)
	if body["status"] != "merged" || body["merged_into"] != c3.ID {
		t.Errorf("合并 PATCH body = %+v", body)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已合并到 #"+code3) || !strings.Contains(texts, "已合并") {
		t.Errorf("合并回执/状态缺失\n%s", texts)
	}
	fb = cosChatImportFeedbackSnapshot()
	if len(fb) == 0 || fb[len(fb)-1].Action != "merge" || len(fb[len(fb)-1].Reasons) != 1 || fb[len(fb)-1].Reasons[0] != "duplicate" {
		t.Errorf("合并反馈不对: %+v", fb)
	}

	// accept c3 返回 work_item_id null → 诚实「已接受，待生成任务（M1）」+ 待生成 pill，不显示已生成任务。
	if err := tt.Click("确认并生成待办"); err != nil {
		t.Fatalf("click 确认并生成待办: %v", err)
	}
	tt.Frame()
	if srv.count(http.MethodPost, "/accept") != 0 {
		t.Fatalf("第一次点击不应发 accept")
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认接受") {
		t.Errorf("应展开确认条\n%s", texts)
	}
	if err := tt.Click("确认接受"); err != nil {
		t.Fatalf("click 确认接受: %v", err)
	}
	cosWaitFor(t, "accept null 完成", func() bool {
		st := cosChatImportGet()
		return st.receipts[c3.ID] != "" && !st.actBusy[c3.ID]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已接受，待生成任务（M1）") {
		t.Errorf("work_item_id=null 应显示诚实待生成文案\n%s", texts)
	}
	if !strings.Contains(texts, "待生成") {
		t.Errorf("列表应有待生成状态\n%s", texts)
	}
	if strings.Contains(texts, "已生成任务") || strings.Contains(texts, "已生成待办 #") {
		t.Errorf("null work_item_id 不得假称已生成任务\n%s", texts)
	}
	fb = cosChatImportFeedbackSnapshot()
	if len(fb) == 0 || fb[len(fb)-1].Action != "accept" {
		t.Errorf("accept 应记反馈: %+v", fb)
	}
	if srv.count(http.MethodPost, "/accept") != 1 {
		t.Errorf("accept 应 1 次，got %d", srv.count(http.MethodPost, "/accept"))
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 7) accept 失败不自动重试；重复点击不重复写；手动重试才成功
// =========================================================================

func TestCosChatImportAcceptErrorNoRetryAndDuplicateClick(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	cand := cosChatImportTestCandidate("cand_retry_444444", "task", "uvd", "unload_confirm", "重试候选 确认卸货", "pending")
	srv.accept = func(id string, body map[string]any) (int, string) {
		return 500, `{"detail":"生成待办失败，请稍后重试"}`
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-R", "ops", "运营经理")
	a := &App{}
	cosChatImportSeed(cosChatImportGet(), "TEN-R", []cosChatImportCandidate{cand})
	tt := cosChatImportRender(t, a, panel, 1200, 1600)
	if err := tt.Click("确认并生成待办"); err != nil {
		t.Fatalf("click accept: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认接受"); err != nil {
		t.Fatalf("click confirm: %v", err)
	}
	cosWaitFor(t, "accept 失败", func() bool {
		st := cosChatImportGet()
		return !st.actBusy[cand.ID] && st.panelErr != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "生成待办失败，请稍后重试") {
		t.Errorf("accept 失败中文错误缺失\n%s", texts)
	}
	if strings.Contains(texts, "已生成待办") || strings.Contains(texts, "已接受，") {
		t.Errorf("失败不得假成功\n%s", texts)
	}
	if srv.count(http.MethodPost, "/accept") != 1 {
		t.Errorf("失败不得自动重试写：got %d", srv.count(http.MethodPost, "/accept"))
	}
	if st := cosChatImportGet(); st.candidates[0].Status != "pending" {
		t.Errorf("失败后候选应仍待确认，got %q", st.candidates[0].Status)
	}
	// 手动重试失败（用户第二次点击才再发一次）。
	if err := tt.Click("确认接受"); err != nil {
		t.Fatalf("click confirm retry: %v", err)
	}
	cosWaitFor(t, "accept 第二次失败", func() bool {
		st := cosChatImportGet()
		return !st.actBusy[cand.ID] && st.panelErr != ""
	})
	if srv.count(http.MethodPost, "/accept") != 2 {
		t.Errorf("手动重试应发第 2 次，got %d", srv.count(http.MethodPost, "/accept"))
	}
	// 模拟慢成功：同一帧内连点两次只应发 1 次（幂等/重复点击禁用）。
	srv.accept = func(id string, body map[string]any) (int, string) {
		time.Sleep(120 * time.Millisecond)
		return 200, `{"candidate":{"id":"cand_retry_444444","batch_id":"batch-internal-1","domain":"uvd","candidate_kind":"task","task_type":"unload_confirm","title":"重试候选 确认卸货","fields":{},"missing_fields":[],"priority":"normal","confidence":0.8,"risk_level":"read_only","suggested_action":{"kind":"create_todo","label":"确认"},"evidence":[],"status":"accepted","extraction_mode":"rule","created_at":"","updated_at":""},"work_item_id":"wi-internal-444444","message":""}`
	}
	before := srv.count(http.MethodPost, "/accept")
	tt.Frame()
	if err := tt.Click("确认接受"); err != nil {
		t.Fatalf("click confirm slow: %v", err)
	}
	// 同帧再点一次（按钮尚未重建为 Disabled；handler 内 actBusy 应拦住）。
	_ = tt.Click("确认接受")
	cosWaitFor(t, "慢 accept 完成", func() bool {
		st := cosChatImportGet()
		return st.receipts[cand.ID] != "" && !st.actBusy[cand.ID]
	})
	if got := srv.count(http.MethodPost, "/accept") - before; got != 1 {
		t.Errorf("重复点击只应发 1 次，got %d", got)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已生成待办 #"+cosChatImportShortCode("wi-internal-444444")) {
		t.Errorf("手动重试成功后应显示回执\n%s", texts)
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 8) viewer 只读（隐藏写按钮；handler 也拒绝）
// =========================================================================

func TestCosChatImportViewerReadOnly(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	cand := cosChatImportTestCandidate("cand_view_555555", "task", "uvd", "unload_confirm", "只读可见候选", "pending")
	items, _ := json.Marshal(map[string]any{"items": []cosChatImportCandidate{cand}})
	srv.list = func(q url.Values) (int, string) { return 200, string(items) }
	panel := cosChatImportTestPanel(srv.srv, "TEN-V", "viewer", "销售经理")
	a := &App{}
	tt := cosChatImportRender(t, a, panel, 1200, 1400)
	cosWaitFor(t, "viewer 候选加载", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "只读可见候选") || !strings.Contains(texts, "只读：仅所有者/运营可导入和审核") {
		t.Errorf("viewer 应看到只读提示与候选\n%s", texts)
	}
	for _, forbidden := range []string{
		"解析并提取", "上传文件", "选择导出包", "解析导出包", "导入所选会话",
		"确认并生成待办", "补充/编辑", "合并", "忽略", "移除", "移除导出包",
	} {
		if _, ok := tt.Find(forbidden); ok {
			t.Errorf("viewer 不应出现写入口 %q\n%s", forbidden, texts)
		}
	}
	nCalls := len(srv.snapshot())
	a.cosChatImportSubmitImport(panel)
	a.cosChatImportSubmitPackage(panel)
	a.cosChatImportOpenPanel(panel, cand, "edit")
	a.cosChatImportSendAccept(panel, cand)
	if len(srv.snapshot()) != nCalls {
		t.Errorf("viewer handler 不应发请求：%+v", srv.snapshot())
	}
	st := cosChatImportGet()
	if st.panelID != "" || st.receipts[cand.ID] != "" || st.busy {
		t.Errorf("viewer handler 不应改状态: panel=%q receipt=%q busy=%v", st.panelID, st.receipts[cand.ID], st.busy)
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 9) 导出包导入：上传/多会话选择/单会话自动/超限/重复/大文件引导
// =========================================================================

func TestCosChatImportExportPackageUploadMultiSessionGuides(t *testing.T) {
	cosChatImportTestReset(t)
	for _, name := range []string{"导出.zip", "聊天.html", "a.htm", "a.csv", "a.json", "a.jsonl", "a.txt", "a.md", "a.docx", "a.xlsx"} {
		if !cosChatImportPackageExtAllowed(name) {
			t.Errorf("%s 应允许作为导出包", name)
		}
	}
	if err := cosChatImportAcceptPackageFile(cosChatImportGet(), "a.pdf", []byte("x")); err == nil || !strings.Contains(err.Error(), "不支持该导出包格式") {
		t.Errorf("pdf 导出包应拒绝: %v", err)
	}
	if err := cosChatImportAcceptPackageFile(cosChatImportGet(), "empty.zip", nil); err == nil || !strings.Contains(err.Error(), "导出包为空") {
		t.Errorf("空导出包应拒绝: %v", err)
	}
	if err := cosChatImportValidatePackageFile("huge.zip", cosChatImportMaxPackageBytes+1); err == nil ||
		!strings.Contains(err.Error(), "50MB") || !strings.Contains(err.Error(), "桌面/CLI 导入助手") {
		t.Errorf("超限导出包应提示 50MB 与桌面/CLI 助手: %v", err)
	}

	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	var pkgCalls []cosChatImportTestCall
	srv.exportPackage = func(form map[string]string, filename string, data []byte) (int, string) {
		if filename != "wechat-export.zip" || string(data) != "PK\x03\x04zipdata" {
			t.Errorf("exportPackage file=%q data=%q", filename, string(data))
		}
		// 记录时补上 form（call 里已记录 Form，handler 捕获的是同一份）——使用本地计数。
		pkgCalls = append(pkgCalls, cosChatImportTestCall{Method: "POST", Path: "/export-package", Form: form, Filename: filename, FileData: data})
		if form["dry_run"] == "true" {
			return 201, `{"source_format":"zip","source_tool":"wechat-export-tool","adapter":"wechat","file_name":"wechat-export.zip","file_sha256":"sha-1","chats":[{"index":0,"chat_key":"chat_a","chat_name":"测试会话甲","file_name":"a.txt","source_format":"txt","message_count":120,"date_min":"2026-01-01","date_max":"2027-01-02","selected":false},{"index":1,"chat_key":"chat_b","chat_name":"测试会话乙","file_name":"b.txt","source_format":"txt","message_count":50,"date_min":"2027-01-01","date_max":"2027-01-02","selected":false}],"selected":null,"duplicate":false,"dry_run":true,"batch":null,"messages":[]}`
		}
		switch form["chat_selector"] {
		case "chat_a":
			return 201, `{"import_id":"batch_pkg_777777","batch_id":"batch_pkg_777777","source_format":"txt","source_tool":"wechat-export-tool","adapter":"wechat","file_name":"wechat-export.zip","file_sha256":"sha-1","chats":[{"index":0,"chat_key":"chat_a","chat_name":"测试会话甲","file_name":"a.txt","source_format":"txt","message_count":120,"date_min":"2026-01-01","date_max":"2027-01-02","selected":true}],"selected":0,"duplicate":false,"dry_run":false,"batch":{"id":"batch_pkg_777777","status":"parsed","source":"wechat","chat_name":"测试会话甲","source_format":"txt","source_tool":"wechat-export-tool","date_min":"2026-01-01","date_max":"2027-01-02","message_count":120,"parsed_count":110,"unparsed_count":10,"created_at":"2027-01-02T11:00:00+08:00"},"messages":[{"id":"pm-1","seq":1,"sender":"测试甲","sent_at":"2027-01-02T09:00:00+08:00","text":"测试车辆A1 到站"}]}`
		case "chat_b":
			return 200, `{"import_id":"batch_pkg_888888","batch_id":"batch_pkg_888888","source_format":"txt","source_tool":"wechat-export-tool","adapter":"wechat","file_name":"wechat-export.zip","file_sha256":"sha-1","chats":[{"index":1,"chat_key":"chat_b","chat_name":"测试会话乙","file_name":"b.txt","source_format":"txt","message_count":50,"date_min":"2027-01-01","date_max":"2027-01-02","selected":true}],"selected":1,"duplicate":true,"dry_run":false,"batch":{"id":"batch_pkg_888888","status":"parsed","source":"wechat","chat_name":"测试会话乙","message_count":50,"parsed_count":50,"unparsed_count":0,"created_at":"2027-01-02T11:05:00+08:00"},"messages":[{"id":"pm-2","seq":1,"sender":"测试乙","sent_at":"2027-01-02T09:30:00+08:00","text":"测试会话乙消息"}]}`
		}
		return 422, `{"detail":"会话选择无效"}`
	}
	srv.extract = func(batchID string, body map[string]any) (int, string) {
		title := "导出包候选 跟进订单"
		id := "cand_pkg_888888"
		if batchID == "batch_pkg_777777" {
			id = "cand_pkg_777777"
		} else if batchID != "batch_pkg_888888" && batchID != "batch_one_777777" {
			t.Errorf("extract batch = %q", batchID)
		}
		if batchID == "batch_one_777777" {
			title = "单会话候选"
			id = "cand_one_999999"
		} else if batchID == "batch_pkg_888888" {
			title = "第二会话候选"
		}
		return 200, `{"batch_id":"` + batchID + `","status":"extracted","candidate_count":1,"extraction_mode":"rules","candidates":[{"id":"` + id + `","batch_id":"` + batchID + `","domain":"shengbao","candidate_kind":"task","task_type":"shengbao.order","title":"` + title + `","summary":"来自导出包会话","fields":{"owner_name":"测试甲"},"missing_fields":["due_at"],"priority":"normal","confidence":0.78,"risk_level":"needs_review","suggested_action":{"kind":"create_todo","label":"确认后生成待办"},"evidence":[],"status":"pending","extraction_mode":"rules","created_at":"","updated_at":""}]}`
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-P", "ops", "运营经理")
	a := &App{}
	st := cosChatImportGet()
	st.tenant = "TEN-P"
	if err := cosChatImportAcceptPackageFile(st, "wechat-export.zip", []byte("PK\x03\x04zipdata")); err != nil {
		t.Fatalf("attach zip: %v", err)
	}
	tt := cosChatImportRender(t, a, panel, 1400, 2200)
	cosWaitFor(t, "init pkg", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"导入导出包", "wechat-export.zip", "11 B", "移除导出包", "解析导出包",
		"zip ≤50MB", "更大的导出包（GB 级）请用桌面/CLI 导入助手",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("导出包入口缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "支持 3GB") || strings.Contains(texts, "支持3GB") {
		t.Errorf("不得假称支持 3GB 浏览上传\n%s", texts)
	}
	// 第一次：dry_run=true 列会话（不导入）。
	if err := tt.Click("解析导出包"); err != nil {
		t.Fatalf("click 解析导出包: %v", err)
	}
	cosWaitFor(t, "导出包 dry_run 列出会话", func() bool {
		s := cosChatImportGet()
		return s.pkg != nil && len(s.pkgChats) == 2 && !s.busy
	})
	tt.Frame()
	if len(pkgCalls) != 1 || pkgCalls[0].Form["dry_run"] != "true" || pkgCalls[0].Form["chat_selector"] != "" {
		t.Errorf("dry_run form 不对: %+v", pkgCalls)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"上传完成", "解析完成", "会话已列出", "选定", "提取候选",
		"导出包信息", "来源工具", "wechat-export-tool", "格式", "zip", "日期范围", "2026-01-01 ~ 2027-01-02",
		"会话（2）", "测试会话甲", "消息 120 · txt · 2026-01-01 ~ 2027-01-02",
		"测试会话乙", "消息 50 · txt · 2027-01-01 ~ 2027-01-02",
		"未选", "导入所选会话",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("导出包会话列表缺 %q\n%s", want, texts)
		}
	}
	cosChatImportAssertNoRawIDs(t, texts, "chat_a", "chat_b")
	// 勾选「测试会话甲」并导入：正式导入需再次上传同文件 + chat_selector。
	if err := tt.Click("会话 测试会话甲"); err != nil {
		t.Fatalf("click session row: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已选") {
		t.Fatalf("勾选会话后应显示已选\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if err := tt.Click("导入所选会话"); err != nil {
		t.Fatalf("click 导入所选会话: %v", err)
	}
	cosWaitFor(t, "导出包导入+提取完成", func() bool {
		s := cosChatImportGet()
		return !s.busy && s.stepExtract == "ok" && len(s.candidates) == 1
	})
	tt.Frame()
	if len(pkgCalls) != 2 || pkgCalls[1].Form["chat_selector"] != "chat_a" || pkgCalls[1].Form["dry_run"] != "" {
		t.Errorf("正式导入 form 不对: %+v", pkgCalls)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已选定", "提取完成", "导出包候选 跟进订单", "来自导出包会话", "消息 120 · 已解析 110 · 未解析 10", "已导入"} {
		if !strings.Contains(texts, want) {
			t.Errorf("导出包提取结果缺 %q\n%s", want, texts)
		}
	}
	// 成功后保留导出包，可继续勾选导入其余会话（200 duplicate:true 当提示不报错）。
	if err := tt.Click("会话 测试会话乙"); err != nil {
		t.Fatalf("click second session: %v", err)
	}
	tt.Frame()
	if err := tt.Click("导入所选会话"); err != nil {
		t.Fatalf("click import second session: %v", err)
	}
	cosWaitFor(t, "第二会话导入+提取完成", func() bool {
		s := cosChatImportGet()
		return !s.busy && s.stepExtract == "ok" && len(s.candidates) == 2
	})
	tt.Frame()
	if len(pkgCalls) != 3 || pkgCalls[2].Form["chat_selector"] != "chat_b" {
		t.Errorf("第二会话 form 不对: %+v", pkgCalls)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"该会话已导入过，已载入原批次", "第二会话候选", "消息 50 · 已解析 50 · 未解析 0"} {
		if !strings.Contains(texts, want) {
			t.Errorf("重复导入应提示并继续显示候选 %q\n%s", want, texts)
		}
	}
	if cosChatImportGet().stepPick == "err" || cosChatImportGet().err != "" {
		t.Errorf("200 duplicate:true 不应报错: stepPick=%q err=%q", cosChatImportGet().stepPick, cosChatImportGet().err)
	}
	for _, c := range srv.snapshot() {
		if strings.Contains(c.Path, "/export-packages") {
			t.Errorf("不应再调用复数 /export-packages: %+v", c)
		}
	}

	// 超限：拖入 >50MB 文件（稀疏文件，不读内容）中文引导，不假装支持。
	bigPath := t.TempDir() + "/huge-3gb-export.zip"
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatalf("create big: %v", err)
	}
	if err := f.Truncate(cosChatImportMaxPackageBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate: %v", err)
	}
	_ = f.Close()
	a.cosChatImportDropPackage(panel, []string{bigPath})
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "导出包超过 50MB：请改用桌面/CLI 导入助手") {
		t.Errorf("超限导出包提示缺失\n%s", texts)
	}

	// 单会话导出包（jsonl）：dry_run 列 1 个会话 → 自动 chat_selector 正式导入 → 提取。
	cosChatImportTestReset(t)
	srvOne := newCosChatImportTestSrv(t)
	srvOne.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	var oneForms []map[string]string
	srvOne.exportPackage = func(form map[string]string, filename string, data []byte) (int, string) {
		oneForms = append(oneForms, form)
		if form["dry_run"] == "true" {
			return 201, `{"source_format":"jsonl","source_tool":"wx-jsonl","adapter":"generic","file_name":"chat.jsonl","file_sha256":"sha-one","chats":[{"index":0,"chat_key":"chat_single","chat_name":"单会话群","file_name":"chat.jsonl","source_format":"jsonl","message_count":12,"date_min":"2027-01-01","date_max":"2027-01-02"}],"selected":null,"duplicate":false,"dry_run":true,"batch":null,"messages":[]}`
		}
		if form["chat_selector"] != "chat_single" {
			t.Errorf("single formal form=%v", form)
		}
		return 201, `{"import_id":"batch_one_777777","batch_id":"batch_one_777777","source_format":"jsonl","source_tool":"wx-jsonl","adapter":"generic","file_name":"chat.jsonl","file_sha256":"sha-one","chats":[],"selected":0,"duplicate":false,"dry_run":false,"batch":{"id":"batch_one_777777","status":"parsed","source":"wechat","chat_name":"单会话群","message_count":12,"parsed_count":12,"unparsed_count":0,"created_at":"2027-01-02T12:00:00+08:00"},"messages":[{"id":"om1","seq":1,"sender":"测试甲","sent_at":"2027-01-02T10:00:00+08:00","text":"单会话消息"}]}`
	}
	srvOne.extract = func(batchID string, body map[string]any) (int, string) {
		return 200, `{"batch_id":"batch_one_777777","status":"extracted","candidate_count":1,"extraction_mode":"rules","candidates":[{"id":"cand_one_999999","batch_id":"batch_one_777777","domain":"uvd","candidate_kind":"task","task_type":"uvd.task_status","title":"单会话候选","summary":"","fields":{},"missing_fields":[],"priority":"normal","confidence":0.8,"risk_level":"read_only","suggested_action":{"kind":"create_todo","label":"确认"},"evidence":[],"status":"pending","extraction_mode":"rules","created_at":"","updated_at":""}]}`
	}
	panelOne := cosChatImportTestPanel(srvOne.srv, "TEN-O", "ops", "运营经理")
	stOne := cosChatImportGet()
	stOne.tenant = "TEN-O"
	if err := cosChatImportAcceptPackageFile(stOne, "chat.jsonl", []byte("jsonldata")); err != nil {
		t.Fatalf("attach jsonl: %v", err)
	}
	ttOne := cosChatImportRender(t, a, panelOne, 1400, 2000)
	cosWaitFor(t, "init one", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	if err := ttOne.Click("解析导出包"); err != nil {
		t.Fatalf("click 解析导出包 one: %v", err)
	}
	cosWaitFor(t, "单会话自动导入提取", func() bool {
		s := cosChatImportGet()
		return !s.busy && s.stepExtract == "ok" && len(s.candidates) == 1
	})
	ttOne.Frame()
	textsOne := strings.Join(ttOne.Texts(), "\n")
	for _, want := range []string{"上传完成", "解析完成", "会话已列出", "已选定", "提取完成", "单会话候选", "来源工具", "wx-jsonl"} {
		if !strings.Contains(textsOne, want) {
			t.Errorf("单会话导出包缺 %q\n%s", want, textsOne)
		}
	}
	if len(oneForms) != 2 || oneForms[0]["dry_run"] != "true" || oneForms[1]["chat_selector"] != "chat_single" {
		t.Errorf("单会话应 dry_run + chat_selector 两次上传: %+v", oneForms)
	}
	srv.assertOnlyChatImports(t)
	srvOne.assertOnlyChatImports(t)
}

// =========================================================================
// 10) 守卫：图标唯一 / 无硬编码 hex / 无旧按钮胶囊 / 侧栏入口 + 能力裁剪 / 响应式 + 触控 + 截图
// =========================================================================

func TestCosChatImportGuardsNavCapabilityResponsive(t *testing.T) {
	cosChatImportTestReset(t)
	all := []string{
		cosSecWorkbench, cosSecWork, cosSecFollow, cosSecAI, cosSecBrief, cosSecPatrol, cosSecAlerts,
		cosSecOpsAlerts, cosSecNotify, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecKPI,
		cosSecAnalysis, cosSecBoard, cosSecMentions, cosSecWorkspaceFiles, cosSecSettings, cosSecRules,
		cosSecApprovalCenter, cosSecOnboarding, cosSecWorkflows, cosSecAutomations, cosSecNotices,
		cosSecSources, cosSecConnectors, cosSecCapabilities, cosSecPluginTools, cosSecApps,
		cosSecConfigCenter, cosSecSystem, cosSecSysExtra, cosSecSsoGroups, cosSecOpsIntel,
		cosSecLlmGateway, cosSecMembers, cosSecMy2FA, cosSecReconcile, cosSecVehicles, cosSecPlan,
		cosSecBilling, cosSecVehicleOps, cosSecWorkLedger, cosSecKanban, cosSecPlatformAdmin,
		cosSecInbox, cosSecTodo, cosSecApprovals, cosSecOrderMonitor, cosSecLearning, cosSecLedger,
		cosSecProprietary, cosSecChatImport,
	}
	seen := map[string]string{}
	ic := cosSectionIcon(cosSecChatImport)
	if ic == nil || ic == cosIShield {
		t.Fatalf("cosSecChatImport 图标为空/默认盾牌")
	}
	for _, sec := range all {
		got := cosSectionIcon(sec)
		if got == nil {
			t.Errorf("cosSectionIcon(%s)=nil", sec)
			continue
		}
		sig := cosIconSig(t, got)
		if prev, ok := seen[sig]; ok {
			t.Errorf("图标几何重复：%s 与 %s", sec, prev)
		}
		seen[sig] = sec
	}
	for name, svg := range map[string]*ui.SVG{
		"chat_import": cosIconChatImport, "decision": cosIconChatDecision, "question": cosIconChatQuestion,
		"risk": cosIconChatRisk, "meeting_minutes": cosIconChatMeetingMinutes, "meeting_transcript": luMic,
		"wechat": cosIconChatWechat, "wecom": cosIconChatWecom, "feishu": cosIconChatFeishu,
	} {
		if svg == nil {
			t.Errorf("%s icon nil", name)
		}
	}
	// 全量图标几何守卫：新增图标不得与同包任何既有 lucide 定义路径重复（含 luMic 等）。
	lucideDeclRe := regexp.MustCompile("(?m)([A-Za-z0-9_]+)\\s*=\\s*lucide\\(`([^`]*)`\\)")
	bodyVars := map[string][]string{}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range lucideDeclRe.FindAllStringSubmatch(string(b), -1) {
			bodyVars[m[2]] = append(bodyVars[m[2]], m[1])
		}
	}
	newIconVars := []string{
		"cosIconChatImport", "cosIconChatUpload", "cosIconChatFileText", "cosIconChatWechat",
		"cosIconChatWecom", "cosIconChatFeishu", "cosIconChatManual", "cosIconChatMeetingMinutes",
		"cosIconChatDecision", "cosIconChatQuestion", "cosIconChatRisk",
	}
	for body, names := range bodyVars {
		for _, n := range names {
			isNew := false
			for _, nv := range newIconVars {
				if nv == n {
					isNew = true
					break
				}
			}
			if isNew && len(names) > 1 {
				t.Errorf("新增图标 %s 与既有图标几何重复：%v", n, names)
				_ = body
			}
		}
	}
	for _, file := range []string{"cos_chat_import.go", "cos_chat_import_ui.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		src := string(b)
		for _, needle := range []string{"ui.Hex(", "ui.Button(", "ui.PrimaryButton(", "Radius(999)", "\"/platform"} {
			if strings.Contains(src, needle) {
				t.Errorf("%s 不应包含 %q", file, needle)
			}
		}
	}

	// 侧栏入口：盛包工作台侧栏 + 无人车侧栏都出现「对话转任务」并可点击进入；能力关闭时隐藏。
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	a := &App{}
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	panelSB := cosChatImportTestPanel(srv.srv, "TEN-WI", "ops", "运营经理")
	panelSB.prefix = "ci-sb-"
	cosMainSt = panelSB
	cosWBTestGlobals(t, panelSB, cosWBTestData(3))
	ttSB := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(320).Height(1100).Children(func() {
			a.cosWorkbenchSidebarHeader(c, themeLightForTest())
			a.cosWorkbenchSidebarNav(c, themeLightForTest())
		})
	}, 340, 1120)
	ttSB.Frame()
	textsSB := strings.Join(ttSB.Texts(), "\n")
	for _, want := range []string{"工具", "对话转任务", "聊天/会议记录转候选待办"} {
		if !strings.Contains(textsSB, want) {
			t.Errorf("盛包工作台侧栏缺 %q\n%s", want, textsSB)
		}
	}
	stSB := cosChatImportGet()
	stSB.tenant = "TEN-WI"
	stSB.loaded = true
	if err := ttSB.Click("对话转任务"); err != nil {
		t.Fatalf("click sidebar 对话转任务: %v", err)
	}
	if panelSB.section != cosSecChatImport {
		t.Errorf("点击侧栏入口后 section=%q，want %q", panelSB.section, cosSecChatImport)
	}
	// 无人车
	cosChatImportSt = nil
	panelUV := cosChatImportTestPanel(srv.srv, "TEN-UVD2", "owner", "所有者")
	panelUV.client.tenantName = "无人车运营台账"
	panelUV.prefix = "ci-uv-"
	panelUV.section = cosSecBrief
	cosMainSt = panelUV
	ttUV := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(320).Height(1300).Children(func() {
			a.cosWorkbenchSidebarHeader(c, themeLightForTest())
			a.cosWorkbenchSidebarNav(c, themeLightForTest())
		})
	}, 340, 1320)
	ttUV.Frame()
	textsUV := strings.Join(ttUV.Texts(), "\n")
	for _, want := range []string{"工具", "对话转任务"} {
		if !strings.Contains(textsUV, want) {
			t.Errorf("无人车工作台侧栏缺 %q\n%s", want, textsUV)
		}
	}
	stUV := cosChatImportGet()
	stUV.tenant = "TEN-UVD2"
	stUV.loaded = true
	if err := ttUV.Click("对话转任务"); err != nil {
		t.Fatalf("click UVD sidebar 对话转任务: %v", err)
	}
	if panelUV.section != cosSecChatImport {
		t.Errorf("UVD 点击入口后 section=%q", panelUV.section)
	}
	// 能力裁剪：chat_imports=false 隐藏入口。
	cosChatImportTestReset(t)
	cosTenantCapReset()
	cosTenantCapMu.Lock()
	cosTenantCapByTenant["TEN-CAP-X"] = &cosTenantCapEntry{ok: true, at: time.Now(), caps: map[string]bool{cosCapKeyChatImport: false}}
	cosTenantCapMu.Unlock()
	panelOff := cosChatImportTestPanel(srv.srv, "TEN-CAP-X", "ops", "运营经理")
	if cosChatImportNavVisible(panelOff) {
		t.Errorf("chat_imports=false 时应隐藏入口")
	}
	cosTenantCapMu.Lock()
	cosTenantCapByTenant["TEN-CAP-X"] = &cosTenantCapEntry{ok: true, at: time.Now(), caps: map[string]bool{cosCapKeyChatImport: true}}
	cosTenantCapMu.Unlock()
	if !cosChatImportNavVisible(panelOff) {
		t.Errorf("chat_imports=true 时应显示入口")
	}

	// 响应式 + 触控 + 截图。
	cosChatImportTestReset(t)
	srvR := newCosChatImportTestSrv(t)
	srvR.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	panelR := cosChatImportTestPanel(srvR.srv, "TEN-R2", "ops", "运营经理")
	aR := &App{}
	stR := cosChatImportGet()
	stR.tenant = "TEN-R2"
	stR.chatName = "盛包订单群"
	stR.rawText = "张三 09:15\n鲁B30054T 到站了，谁去确认卸货"
	stR.batch = &cosChatImportBatch{ID: "batch_resp_123", Status: "extracted", Source: "wechat", ChatName: "盛包订单群", MessageCount: 2, ParsedCount: 2, UnparsedCount: 0, CreatedAt: "2027-01-02T09:20:00+08:00"}
	stR.messages = []cosChatImportMessage{
		{ID: "m1", Seq: 1, Sender: "张三", SentAt: "2027-01-02T09:15:00+08:00", Text: "鲁B30054T 到站了，谁去确认卸货", QuotedText: "昨天的排布"},
		{ID: "m2", Seq: 2, Sender: "李四", SentAt: "2027-01-02T09:16:00+08:00", Text: "收到，我先核对照片"},
	}
	stR.stepImport, stR.stepParse, stR.stepExtract = "ok", "ok", "ok"
	stR.previewOpen = true
	candR := cosChatImportTestCandidate("cand_resp_777777", "task", "uvd", "unload_confirm", "确认卸货 鲁B30054T", "pending")
	candR.Evidence = append(candR.Evidence, cosChatImportEvidence{MessageID: "m2", Seq: 2, Sender: "李四", SentAt: "2027-01-02T09:16:00+08:00", Quote: "收到，我先核对照片"})
	stR.candidates = []cosChatImportCandidate{candR}
	stR.loaded = true
	stR.expanded = map[string]bool{candR.ID: true}
	if err := cosChatImportAcceptPackageFile(stR, "wechat-export.zip", []byte("PKzip")); err != nil {
		t.Fatalf("attach resp pkg: %v", err)
	}
	for _, width := range []int{1440, 1024, 768, 390} {
		h := 2600
		if width == 390 {
			h = 3600
		}
		tt := cosChatImportRender(t, aR, panelR, width, h)
		tt.Frame()
		if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
			t.Errorf("width %d 横向溢出：%v", width, over)
		}
		cosP0MaybeShot(t, tt, fmt.Sprintf("chat-import-%d.png", width))
		if width == 1440 {
			txt := strings.Join(tt.Texts(), "\n")
			if !strings.Contains(txt, "待确认 1") || strings.Contains(txt, "切换页签") {
				t.Errorf("1440 应显示完整状态页签\n%s", txt)
			}
		}
		if width < 900 {
			if r, ok := tt.Find("切换页签"); !ok || r.H < 44 {
				t.Errorf("width %d 标题带页签应折叠为 44 高的切换菜单，got ok=%v r=%+v", width, ok, r)
			}
			for _, label := range []string{
				"格式说明", "解析并提取", "上传文件", "选择导出包", "解析导出包",
				"确认并生成待办", "补充/编辑", "合并", "忽略",
				"收起预览", "证据 2", "复制短码", "任务类型：全部",
			} {
				r, ok := cosChatImportFindMaxRect(tt, label)
				if !ok {
					t.Errorf("width %d 找不到触控目标 %q", width, label)
					continue
				}
				if r.H < 44 || r.W < 44 {
					t.Errorf("width %d 触控目标 %q 命中 %.1fx%.1f < 44x44", width, label, r.W, r.H)
				}
			}
		}
	}
}
