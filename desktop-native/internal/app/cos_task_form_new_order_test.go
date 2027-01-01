package app

// 每次点「建单」都是新的一单：上一单关闭后，输入、预览、确认态、批次号和提交结果都不能带过来。
// 目录缓存（同租户）可以复用，但正在提交时不允许关闭，避免旧单的进度和失败重试丢失。
import (
	"strings"
	"testing"
)

func TestCosTaskFormCloseThenOpenStartsFreshOrder(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{{Site: "316FN", Quantity: 2}, {Site: "316Z036", Quantity: 1}})
	st.text = "FN4 辆 Z036 3 辆"
	a.cosTaskFormPlanRun(panel)
	cosTaskFormWait(t, "测算完成", func() bool { return st.plan != nil && !st.planLoading })
	if st.batchID == "" || len(st.plan.Units) != 3 {
		t.Fatalf("准备旧单失败：batch=%q units=%d", st.batchID, len(st.plan.Units))
	}
	cosTaskFormSelectVehicle(st, 1, "X6T0001")
	st.showPlanDetails = true
	st.showBlockedVehicles = true
	st.confirming = true
	st.submittedBatch = st.batchID
	st.submission = []cosTaskFormSubmitUnit{{UnitNo: 1, OrderNo: "TMP-OLD-1"}}
	st.results = map[string]*cosTaskFormUnitResult{
		"TMP-OLD-1": {UnitNo: 1, OrderNo: "TMP-OLD-1", DestCode: "316FN", Status: cosTaskFormStatusFailed, Err: "旧单失败"},
	}
	st.resultOrder = []string{"TMP-OLD-1"}
	tt := cosTaskFormTestTester(t, a, panel, 1200, 900)
	tt.Frame()
	if old := strings.Join(tt.Texts(), "\n"); !strings.Contains(old, "建单完成") {
		t.Fatalf("旧单应显示完成汇总\n%s", old)
	}
	catalogCalls := f.countCalls("GET", "/transport/task-form/catalog")
	if catalogCalls == 0 {
		t.Fatal("准备阶段应已加载过目录")
	}

	// 关闭后再次点「建单」：必须从空白新单开始，而不是带回上一单。
	cosTaskFormClose(st)
	if st.open {
		t.Fatal("关闭后 st.open 应为 false")
	}
	a.cosTaskFormOpen(panel)
	if !st.open {
		t.Fatal("点建单后应打开")
	}
	if st.text != "" {
		t.Errorf("新单不应带上一单群消息：text=%q", st.text)
	}
	if len(st.rows) != 1 || st.rows[0].Site != "" || st.rows[0].Quantity != 1 {
		t.Errorf("新单应回到一个空的默认终点行：rows=%+v", st.rows)
	}
	if st.origin != cosTaskFormDefaultOriginCode {
		t.Errorf("新单起点应回默认 %q：%q", cosTaskFormDefaultOriginCode, st.origin)
	}
	if st.vehicleModel != "X6" {
		t.Errorf("新单应使用目录里的默认可报价车型 X6：%q", st.vehicleModel)
	}
	if st.plan != nil || st.batchID != "" || st.selected != nil || st.confirming || st.vehiclePicker != 0 ||
		st.showPlanDetails || st.showBlockedVehicles || st.submittedBatch != "" || st.submission != nil ||
		len(st.results) != 0 || len(st.resultOrder) != 0 || st.submitting || st.progressTotal != 0 {
		t.Errorf("新单不应残留上单的预览/选择/确认/结果状态：plan=%v batch=%q selected=%v confirming=%v picker=%d details=%v blocked=%v submitted=%q submission=%d results=%d order=%d submitting=%v progress=%d",
			st.plan != nil, st.batchID, st.selected, st.confirming, st.vehiclePicker, st.showPlanDetails, st.showBlockedVehicles,
			st.submittedBatch, len(st.submission), len(st.results), len(st.resultOrder), st.submitting, st.progressTotal)
	}
	if got := f.countCalls("GET", "/transport/task-form/catalog"); got != catalogCalls {
		t.Errorf("同租户新单不应重复拉目录：calls=%d，之前 %d", got, catalogCalls)
	}
	tt.Frame()
	newTexts := strings.Join(tt.Texts(), "\n")
	for _, gone := range []string{"建单完成", "建单结果", "查看结果", "FN4 辆 Z036 3 辆", "旧单失败"} {
		if strings.Contains(newTexts, gone) {
			t.Errorf("新单界面仍残留旧单内容 %q\n%s", gone, newTexts)
		}
	}
	if !strings.Contains(newTexts, "任务生成单") {
		t.Errorf("新单界面未渲染\n%s", newTexts)
	}
}

func TestCosTaskFormCannotCloseWhileSubmitting(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, []cosTaskFormRow{{Site: "316FN", Quantity: 1}})
	st.text = "FN4 辆"
	st.submitting = true
	st.progressTotal = 2
	st.progressCur = 1

	cosTaskFormClose(st)
	if !st.open || !st.submitting || st.text != "FN4 辆" || st.progressTotal != 2 {
		t.Fatalf("提交中直接关闭应被忽略：open=%v submitting=%v text=%q progress=%d/%d",
			st.open, st.submitting, st.text, st.progressCur, st.progressTotal)
	}

	tt := cosTaskFormTestTester(t, a, panel, 1200, 900)
	tt.Frame()
	// 顶部「关闭」按钮在提交中禁用；点遮罩也不应关掉提交进度。
	_ = tt.Click("关闭")
	tt.Frame()
	if !st.open {
		t.Fatal("提交中点关闭按钮不应关闭")
	}
	tt.ClickAt(8, 8)
	tt.Frame()
	tt.Frame()
	if !st.open {
		t.Fatal("提交中点遮罩不应关闭")
	}
	if _, ok := tt.Find("任务生成单"); !ok {
		t.Error("提交中忽略关闭后弹窗应继续显示")
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "正在建单 1/2…") {
		t.Errorf("提交中进度文案不应消失\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

// 预筛自动弹出后解析失败会自动收起（没走用户关闭）：原文留着供手动识别；
// 用户明确关闭这张单之后，再点「建单」才从空白新单开始。
func TestCosTaskFormFailedParseTextKeptUntilUserCloses(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormGet()
	st.tenant = "TEN-TF-UVD"
	st.open = false
	st.text = "DA来三个无人车"
	st.parseErr = "识别失败：解析服务暂不可用"

	a.cosTaskFormOpen(panel)
	if !st.open || st.text != "DA来三个无人车" {
		t.Fatalf("解析失败自动收起后点建单，应保留原文供手动识别：open=%v text=%q", st.open, st.text)
	}
	cosTaskFormWait(t, "站点目录加载", func() bool { return !st.catalogLoading })

	cosTaskFormClose(st)
	a.cosTaskFormOpen(panel)
	if st.text != "" || len(st.rows) != 1 || st.rows[0].Site != "" {
		t.Fatalf("用户关闭后再点建单应是空白新单：text=%q rows=%+v", st.text, st.rows)
	}
}
