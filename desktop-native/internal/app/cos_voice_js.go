//go:build js

package app

import (
	_ "embed"
	"syscall/js"
)

// 浏览器内本地语音输入的真实桥（GOOS=js）：把 cos_voice.js 注入页面，
// 并把 go:embed 的 TinyASR wasm 字节交给它；事件通过 js.FuncOf 回发到 cosVoiceOnEvent。

//go:embed cos_voice/tinyasr-relaxed.wasm
var cosVoiceWasmRelaxed []byte

//go:embed cos_voice/tinyasr.wasm
var cosVoiceWasmPlain []byte

//go:embed cos_voice/cos_voice.js
var cosVoiceJS string

var (
	cosVoiceInjected bool
	cosVoiceCb       js.Func // 当前录音的事件回调（保引用防 GC；下次 start 释放）
)

func init() {
	cosVoiceSupported = func() bool { return cosVoiceBridgeReady() }
	cosVoiceStartBridge = cosVoiceJSStart
	cosVoiceStopBridge = cosVoiceJSStop
	cosVoiceCancelBridge = cosVoiceJSCancel
}

// cosVoiceInject 把 cos_voice.js 作为内联 <script> 注入页面一次（同步定义 window.cosVoice）。
func cosVoiceInject() {
	if cosVoiceInjected {
		return
	}
	cosVoiceInjected = true
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return
	}
	script := doc.Call("createElement", "script")
	script.Set("textContent", cosVoiceJS)
	head := doc.Get("head")
	if !head.Truthy() {
		return
	}
	head.Call("appendChild", script)
}

func cosVoiceBridgeReady() bool {
	cosVoiceInject()
	v := js.Global().Get("cosVoice")
	return v.Truthy() && v.Type() == js.TypeObject
}

// bytesToArrayBuffer 把内嵌字节拷成一个 JS ArrayBuffer（交给 worker 结构化克隆）。
func bytesToArrayBuffer(b []byte) js.Value {
	u := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(u, b)
	return u.Get("buffer")
}

func cosVoiceJSStart(lang, modelBase string) {
	cosVoiceInject()
	v := js.Global().Get("cosVoice")
	if !v.Truthy() {
		cosVoiceOnEvent("error", "语音组件未就绪，请刷新页面后重试。")
		return
	}
	if cosVoiceCb.Value.Truthy() {
		cosVoiceCb.Release()
		cosVoiceCb = js.Func{}
	}
	cosVoiceCb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			cosVoiceOnEvent(args[0].String(), args[1].String())
		}
		return nil
	})
	opts := js.Global().Get("Object").New()
	opts.Set("modelBase", modelBase)
	opts.Set("lang", lang)
	opts.Set("wasmRelaxed", bytesToArrayBuffer(cosVoiceWasmRelaxed))
	opts.Set("wasmPlain", bytesToArrayBuffer(cosVoiceWasmPlain))
	opts.Set("onEvent", cosVoiceCb)
	v.Call("start", opts)
}

func cosVoiceJSStop() {
	if v := js.Global().Get("cosVoice"); v.Truthy() {
		v.Call("stop")
	}
}

func cosVoiceJSCancel() {
	if v := js.Global().Get("cosVoice"); v.Truthy() {
		v.Call("cancel")
	}
}
