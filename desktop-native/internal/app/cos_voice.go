package app

// 浏览器内本地语音输入（TinyASR，2026-12-30 / 创始人要求）。
//
// 「问 COS 助手」/ 工作台输入框的麦克风按钮：点击开始录音，再点停止 → 浏览器内用
// TinyASR（WebAssembly）把语音转成文字，回填到输入框供用户编辑确认。音频与转写全程
// 在浏览器内完成，不上传任何音频；模型从可配置 base URL（默认 hf-mirror 镜像）加载，
// 首次下载后进浏览器缓存。单线程 WASM 路径，不依赖 SharedArrayBuffer / COOP-COEP。
//
// 本文件是平台无关的控制器（状态机 + 麦克风按钮 + 状态行 + 回填）；
// 真实 JS 桥在 cos_voice_js.go（GOOS=js），桌面端 cos_voice_native.go 为空实现（隐藏按钮）。

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosVoicePhase 录音状态机。
type cosVoicePhase int

const (
	cosVoiceIdle        cosVoicePhase = iota
	cosVoiceStarting                  // 请求麦克风 / 加载本地模型（仅首次下载）
	cosVoiceRecording                 // 正在录音
	cosVoiceRecognizing               // 已停止，识别中
	cosVoiceError                     // 出错（err 保留中文文案）
)

// cosVoiceTarget 回填哪个输入框。
type cosVoiceTarget int

const (
	cosVoiceTargetWB        cosVoiceTarget = iota // 统一工作台 composer（wb.input）
	cosVoiceTargetAskBar                          // 底部「问 COS 助手」单行（st.input）
	cosVoiceTargetAskDrawer                       // COS 助手抽屉输入（st.input）
)

type cosVoiceState struct {
	phase    cosVoicePhase
	err      string
	target   cosVoiceTarget
	download string // 模型下载进度文案（仅首次）
}

var cosVoiceSt *cosVoiceState

func cosVoiceGet() *cosVoiceState {
	if cosVoiceSt == nil {
		cosVoiceSt = &cosVoiceState{}
	}
	return cosVoiceSt
}

// —— 平台桥（js 构建注入真实实现；桌面端空实现；测试可替换）——
var (
	// cosVoiceSupported 是否显示麦克风按钮（仅网页版浏览器内本地识别可用）。
	cosVoiceSupported = func() bool { return false }
	// cosVoiceStartBridge 开始录音；lang 目前固定 "auto"（自动语种检测，中文/英文均支持）。
	cosVoiceStartBridge = func(lang, modelBase string) {}
	// cosVoiceStopBridge 停止并转写。
	cosVoiceStopBridge = func() {}
	// cosVoiceCancelBridge 取消并释放麦克风。
	cosVoiceCancelBridge = func() {}
	// cosVoicePost 把 JS 回发的事件回到 UI 线程；start 时由调用方（有 a/s）设置。
	cosVoicePost = func(fn func()) { fn() }
)

// lucide mic（生成文件 lucide_gen.go 不直接改，这里补一个）。
var luMic = lucide(`<path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2"/><line x1="12" x2="12" y1="19" y2="22"/>`)

// cosVoiceLang 识别语种：固定自动检测（可选中文/英文；tinylid 自动判别）。
func cosVoiceLang() string { return "auto" }

// cosVoiceModelBase 模型 base URL（可配置，默认 hf-mirror 镜像，避免直连 huggingface 超时）。
// 可指向本地镜像 / 内网 / CDN，如 "/alma-voice/models/" 或 "https://内网/.../models/"。
// 见 scripts/tinyasr-mirror.sh 与 docs/plans/2026-12-30-本地语音输入-TinyASR接入-设计与实测.md。
func cosVoiceModelBase() string {
	if u := strings.TrimSpace(os.Getenv("COS_VOICE_MODEL_BASE")); u != "" {
		return strings.TrimRight(u, "/") + "/"
	}
	return "https://hf-mirror.com/TelegramMessenger/TinyASR/resolve/7a22af6ecb5b28aab96afb92be6b528b079a4d7d/models/"
}

// cosVoiceStart 开始录音。
func (a *App) cosVoiceStart(s *cosPanel, target cosVoiceTarget) {
	st := cosVoiceGet()
	st.phase = cosVoiceStarting
	st.err = ""
	st.download = ""
	st.target = target
	// 事件回到 UI 线程：Web 主栏走 a.update（等价 cosMutateState 的主栏分支）。
	cosVoicePost = func(fn func()) { a.update(fn) }
	cosVoiceStartBridge(cosVoiceLang(), cosVoiceModelBase())
}

// cosVoiceStop 停止录音并触发识别。
func (a *App) cosVoiceStop(s *cosPanel, target cosVoiceTarget) {
	st := cosVoiceGet()
	if st.target != target {
		return
	}
	switch st.phase {
	case cosVoiceStarting, cosVoiceRecording:
		st.phase = cosVoiceRecognizing
		st.err = ""
		cosVoiceStopBridge()
	}
}

// cosVoiceCancel 取消并释放麦克风（切租户/关面板/退出时调用）。
func cosVoiceCancel() {
	st := cosVoiceGet()
	st.phase = cosVoiceIdle
	st.err = ""
	st.download = ""
	cosVoiceCancelBridge()
}

// cosVoiceToggle 麦克风按钮点击：空闲/出错 → 开始；进行中 → 停止。
func (a *App) cosVoiceToggle(s *cosPanel, target cosVoiceTarget) {
	st := cosVoiceGet()
	switch st.phase {
	case cosVoiceIdle, cosVoiceError:
		a.cosVoiceStart(s, target)
	case cosVoiceStarting, cosVoiceRecording, cosVoiceRecognizing:
		a.cosVoiceStop(s, target)
	}
}

// cosVoiceOnEvent 是 JS 桥（或测试）回发事件的唯一入口：统一回 UI 线程再应用。
func cosVoiceOnEvent(kind, data string) {
	cosVoicePost(func() { cosVoiceApplyEvent(kind, data) })
}

type cosVoiceFinal struct {
	Text string `json:"text"`
	Lang string `json:"lang"`
}

type cosVoiceDownload struct {
	Pack   string `json:"pack"`
	Loaded int    `json:"loaded"`
	Total  int    `json:"total"`
	Name   string `json:"name"`
}

// cosVoiceApplyEvent 在 UI 线程应用一条事件。
func cosVoiceApplyEvent(kind, data string) {
	st := cosVoiceGet()
	switch kind {
	case "status":
		switch data {
		case "starting":
			st.phase, st.err = cosVoiceStarting, ""
		case "recording":
			st.phase, st.err = cosVoiceRecording, ""
		case "transcribe", "detect":
			st.phase, st.err = cosVoiceRecognizing, ""
		case "idle":
			st.phase = cosVoiceIdle
		}
	case "download":
		var d cosVoiceDownload
		if json.Unmarshal([]byte(data), &d) == nil && d.Total > 0 {
			name := d.Name
			if name == "" {
				name = d.Pack
			}
			st.download = "正在下载「" + name + "」语音模型 " + formatMB(d.Loaded) + " / " + formatMB(d.Total) + " MB（仅首次，之后走浏览器缓存）"
		}
	case "final":
		var f cosVoiceFinal
		if json.Unmarshal([]byte(data), &f) == nil && strings.TrimSpace(f.Text) != "" {
			cosVoiceFillInput(st.target, f.Text)
		}
		st.phase, st.err, st.download = cosVoiceIdle, "", ""
	case "error":
		st.phase, st.err = cosVoiceError, data
		st.download = ""
	}
}

// cosVoiceFillInput 把识别文本回填到对应输入框（追加到已有内容后，供编辑确认）。
func cosVoiceFillInput(target cosVoiceTarget, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	switch target {
	case cosVoiceTargetWB:
		wb := cosWBGet()
		wb.input = cosVoiceMergeText(wb.input, text)
	case cosVoiceTargetAskBar, cosVoiceTargetAskDrawer:
		st := cosAskGet()
		st.input = cosVoiceMergeText(st.input, text)
	}
}

func cosVoiceMergeText(prev, add string) string {
	prev, add = strings.TrimSpace(prev), strings.TrimSpace(add)
	switch {
	case prev == "":
		return add
	case add == "":
		return prev
	default:
		return prev + " " + add
	}
}

// cosVoiceActive 当前是否有进行中的录音（切租户/关面板前要取消）。
func cosVoiceActive() bool {
	st := cosVoiceGet()
	return st.phase == cosVoiceStarting || st.phase == cosVoiceRecording || st.phase == cosVoiceRecognizing
}

// cosVoiceMicButton 麦克风按钮（只在 cosVoiceSupported() 时渲染）。
// 空闲：麦克风图标 +「语音输入」；录音/识别中：红色停止态「停止录音」。
func (a *App) cosVoiceMicButton(c *ui.Context, s *cosPanel, p *theme.Palette, target cosVoiceTarget, size float32) {
	if !cosVoiceSupported() {
		return
	}
	if v, ok := cosTenantCapEnabled(s, cosCapKeyVoice); ok && !v {
		return
	}
	st := cosVoiceGet()
	recording := st.target == target && (st.phase == cosVoiceStarting || st.phase == cosVoiceRecording || st.phase == cosVoiceRecognizing)
	label := "语音输入"
	fg := p.MutedForeground
	if recording {
		label = "停止录音"
		fg = p.Destructive
	}
	btn := (ghostIcon{w: size, radius: size / 2, icon: size * 0.55, fg: fg, hoverBg: p.Muted.Alpha(0.5)}).build(c, p, luMic, label)
	if btn.Clicked() {
		a.cosVoiceToggle(s, target)
	}
}

// cosVoiceStatusLine 录音状态 / 错误 / 下载进度（只在当前目标有内容时渲染）。
func (a *App) cosVoiceStatusLine(c *ui.Context, p *theme.Palette, target cosVoiceTarget) {
	st := cosVoiceGet()
	if st.target != target || (st.phase == cosVoiceIdle && st.download == "") {
		return
	}
	switch st.phase {
	case cosVoiceStarting:
		ui.Text(c, "正在启动语音输入（浏览器内本地识别，音频不上传）…").FontSize(textXs).LineHeight(lhXs).
			TextColor(p.MutedForeground).Wrap()
	case cosVoiceRecording:
		ui.Text(c, "正在录音…（浏览器内本地识别，音频不上传）点麦克风结束").FontSize(textXs).LineHeight(lhXs).
			TextColor(p.MutedForeground).Wrap()
	case cosVoiceRecognizing:
		ui.Text(c, "正在识别…").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
	case cosVoiceError:
		ui.Text(c, st.err).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive).Wrap()
	}
	if st.download != "" {
		ui.Text(c, st.download).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
	}
}

// formatMB 字节 → MB 文本（保留 1 位小数，供下载进度显示）。
func formatMB(n int) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", float64(n)/1e6), "0"), ".")
}
