package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// cosVoiceBridgeRecorder 记录桥调用，供守卫测试断言。
type cosVoiceBridgeRecorder struct {
	starts  []string // lang + "\x00" + modelBase
	stops   int
	cancels int
}

func (r *cosVoiceBridgeRecorder) start(lang, modelBase string) {
	r.starts = append(r.starts, lang+"\x00"+modelBase)
}

func cosVoiceTestEnable(t *testing.T, a *App) *cosVoiceBridgeRecorder {
	t.Helper()
	oldSt, oldWB, oldAsk := cosVoiceSt, cosWBSt, cosAskSt
	t.Cleanup(func() { cosVoiceSt, cosWBSt, cosAskSt = oldSt, oldWB, oldAsk })
	cosVoiceSt = &cosVoiceState{}
	cosWBSt = &cosWBState{chat: map[string][]cosWorkChatMsg{}}
	cosAskSt = &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}, atts: map[string][]string{},
		rebuilt: map[string]bool{}, dataMsgs: map[string][]cosDataAskMsg{},
		modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{}}

	oldSupported := cosVoiceSupported
	oldStart := cosVoiceStartBridge
	oldStop := cosVoiceStopBridge
	oldCancel := cosVoiceCancelBridge
	oldPost := cosVoicePost
	t.Cleanup(func() {
		cosVoiceSupported, cosVoiceStartBridge, cosVoiceStopBridge, cosVoiceCancelBridge, cosVoicePost = oldSupported, oldStart, oldStop, oldCancel, oldPost
	})
	rec := &cosVoiceBridgeRecorder{}
	cosVoiceSupported = func() bool { return true }
	cosVoiceStartBridge = rec.start
	cosVoiceStopBridge = func() { rec.stops++ }
	cosVoiceCancelBridge = func() { rec.cancels++ }
	cosVoicePost = func(fn func()) { fn() }
	return rec
}

// cosVoiceMicTester 渲染麦克风按钮 + 状态行，供点击/文案断言。
func cosVoiceMicTester(t *testing.T, a *App, panel *cosPanel, target cosVoiceTarget) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Height(200).Children(func() {
			a.cosVoiceMicButton(c, panel, themeLightForTest(), target, 28)
			a.cosVoiceStatusLine(c, themeLightForTest(), target)
		})
	}, 620, 220)
	tt.Frame()
	return tt
}

// 麦克风按钮：支持时出现「语音输入」，点击进入录音（start 桥被调、模型地址走镜像而非 huggingface 直连）。
func TestCosVoiceMicButtonStartsRecording(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	rec := cosVoiceTestEnable(t, a)
	tt := cosVoiceMicTester(t, a, panel, cosVoiceTargetWB)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "语音输入") {
		t.Fatalf("缺麦克风按钮：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if err := tt.Click("语音输入"); err != nil {
		t.Fatalf("找不到麦克风按钮: %v", err)
	}
	if len(rec.starts) != 1 {
		t.Fatalf("start 桥未调用，got %d", len(rec.starts))
	}
	lang, base := strings.SplitN(rec.starts[0], "\x00", 2)[0], strings.SplitN(rec.starts[0], "\x00", 2)[1]
	if lang != "auto" {
		t.Fatalf("lang = %q, want auto", lang)
	}
	if !strings.Contains(base, "hf-mirror.com") || strings.Contains(base, "huggingface.co") {
		t.Fatalf("modelBase = %q，应走 hf-mirror 镜像而非 huggingface 直连", base)
	}
	if st := cosVoiceGet(); st.phase != cosVoiceStarting {
		t.Fatalf("phase = %v, want starting", st.phase)
	}
}

// 录音中再点一次 = 停止并转写。
func TestCosVoiceMicButtonStopsRecording(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	rec := cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("status", "recording")
	tt := cosVoiceMicTester(t, a, panel, cosVoiceTargetWB)
	if err := tt.Click("停止录音"); err != nil {
		t.Fatalf("找不到停止按钮: %v", err)
	}
	if rec.stops != 1 {
		t.Fatalf("stop 桥未调用，got %d", rec.stops)
	}
	if st := cosVoiceGet(); st.phase != cosVoiceRecognizing {
		t.Fatalf("phase = %v, want recognizing", st.phase)
	}
}

// 识别完成回填工作台输入框，但不自动发送（只改 wb.input，不触发 send）。
func TestCosVoiceFinalFillsWorkbenchInput(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("status", "recording")
	cosVoiceOnEvent("final", `{"text":"今天最急的几单","lang":"zh-Hans"}`)
	st := cosVoiceGet()
	if st.phase != cosVoiceIdle {
		t.Fatalf("phase = %v, want idle", st.phase)
	}
	if got := cosWBGet().input; got != "今天最急的几单" {
		t.Fatalf("wb.input = %q, want 识别文本", got)
	}
	// 不自动发送：输入只是回填，未触发任何发送动作（无 SSE 请求路径依赖，仅状态断言）。
	if cosWBGet().busy {
		t.Fatalf("识别回填不应置 busy（不自动发送）")
	}
}

// 识别文本追加到已有输入后，供编辑确认。
func TestCosVoiceFinalAppendsToExistingInput(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	cosVoiceTestEnable(t, a)
	wb := cosWBGet()
	wb.input = "帮我看看"
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("final", `{"text":"R10 为什么卡住","lang":"zh-Hans"}`)
	if got := wb.input; got != "帮我看看 R10 为什么卡住" {
		t.Fatalf("wb.input = %q, want 追加", got)
	}
}

// 回填「问 COS 助手」单行输入框。
func TestCosVoiceFinalFillsAskBarInput(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetAskBar)
	cosVoiceOnEvent("final", `{"text":"今天的待办有哪些","lang":"zh-Hans"}`)
	if got := cosAskGet().input; got != "今天的待办有哪些" {
		t.Fatalf("st.input = %q, want 识别文本", got)
	}
}

// 错误走中文人话 + 状态行显示。
func TestCosVoiceErrorShowsChinese(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("error", "麦克风权限被拒绝，请在浏览器里允许后重试。")
	st := cosVoiceGet()
	if st.phase != cosVoiceError || st.err != "麦克风权限被拒绝，请在浏览器里允许后重试。" {
		t.Fatalf("错误未落盘：phase=%v err=%q", st.phase, st.err)
	}
	tt := cosVoiceMicTester(t, a, panel, cosVoiceTargetWB)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "麦克风权限被拒绝") {
		t.Fatalf("状态行缺错误文案：\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

// 录音状态行：录音中提示「浏览器内本地识别，音频不上传」。
func TestCosVoiceRecordingStatusShowsLocalNote(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("status", "recording")
	tt := cosVoiceMicTester(t, a, panel, cosVoiceTargetWB)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "正在录音") || !strings.Contains(texts, "音频不上传") {
		t.Fatalf("状态行缺本地识别提示：\n%s", texts)
	}
}

// 取消：切租户走 cosWBSyncTenant 会先停掉录音。
func TestCosVoiceCancelOnTenantSwitch(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	rec := cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetWB)
	cosVoiceOnEvent("status", "recording")
	wb := cosWBGet()
	wb.tenant = "TEN-OLD"
	a.cosWBSyncTenant(panel) // tenant TEN-OLD → TEN-WI，触发取消
	if rec.cancels != 1 {
		t.Fatalf("切租户应取消录音，cancel 调用 %d", rec.cancels)
	}
	if st := cosVoiceGet(); st.phase != cosVoiceIdle {
		t.Fatalf("phase = %v, want idle", st.phase)
	}
}

// 关抽屉走 cosAskClose / 换租户走 cosAskReset 都停掉录音。
func TestCosVoiceCancelOnAskCloseAndReset(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	rec := cosVoiceTestEnable(t, a)
	a.cosVoiceStart(panel, cosVoiceTargetAskDrawer)
	cosVoiceOnEvent("status", "recording")
	(&App{}).cosAskClose()
	if rec.cancels != 1 {
		t.Fatalf("关抽屉应取消录音，cancel 调用 %d", rec.cancels)
	}
	a.cosVoiceStart(panel, cosVoiceTargetAskDrawer)
	cosAskReset()
	if rec.cancels != 2 {
		t.Fatalf("换租户应取消录音，cancel 调用 %d", rec.cancels)
	}
}

// 不支持时（桌面端）不渲染麦克风按钮。
func TestCosVoiceHiddenWhenUnsupported(t *testing.T) {
	old := cosVoiceSupported
	t.Cleanup(func() { cosVoiceSupported = old })
	cosVoiceSupported = func() bool { return false }
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "cv-"}
	a := &App{}
	tt := cosVoiceMicTester(t, a, panel, cosVoiceTargetWB)
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "语音输入") {
		t.Fatalf("不支持时不应渲染麦克风按钮：\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

func TestCosVoiceMergeText(t *testing.T) {
	for _, c := range []struct{ prev, add, want string }{
		{"", "你好", "你好"},
		{"你好", "", "你好"},
		{"帮我", "看看", "帮我 看看"},
		{"  a  ", "  b  ", "a b"},
	} {
		if got := cosVoiceMergeText(c.prev, c.add); got != c.want {
			t.Errorf("cosVoiceMergeText(%q, %q) = %q, want %q", c.prev, c.add, got, c.want)
		}
	}
}
