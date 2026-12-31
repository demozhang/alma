package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Orca 对齐：助手消息小头像 + 真实耗时「工作了 …」，不再显示「Agent / 台账问答」工程头；
// 输入框底部显示真实模型名（来自响应），不是假模型选择器。
func jsonMarshalForTest(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func TestCosWBChatOrcaMessageLayout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在读取当前页面上下文并分析问题…\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"最急的是 SO-10720，\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"正在等改期确认。\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"最急的是 SO-10720，正在等改期确认。\",\"model\":\"DeepSeek V4.1 Flash\",\"trace_id\":\"TRACE-ORCA\"}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "orcat-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	a.cosWBSend(panel, "今天最急的几单？")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 || msgs[1].WorkedSeconds <= 0 || msgs[1].StartedAt <= 0 {
		t.Fatalf("应记录真实耗时：%+v", msgs)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"今天最急的几单？", "最急的是 SO-10720，正在等改期确认。",
		fmt.Sprintf("工作了 %s", cosWBDurationText(msgs[1].WorkedSeconds)),
		"DeepSeek V4.1 Flash",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("Orca 会话排版缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"台账问答", "模型 ·", "追踪"} {
		if strings.Contains(texts, bad) {
			t.Errorf("助手消息不应再显示旧工程口吻 meta %q\n%s", bad, texts)
		}
	}
}

func TestCosWBRightWidthClampsLikeOrca(t *testing.T) {
	if got := (&App{}).cosWBRightWidth(nil, nil); got != 342 {
		t.Errorf("default right width = %v, want 342", got)
	}
	if got := (&App{}).cosWBRightWidth(nil, &cosWBState{rightWidth: 100}); got != 220 {
		t.Errorf("narrow clamp = %v, want 220", got)
	}
	if got := (&App{}).cosWBRightWidth(nil, &cosWBState{rightWidth: 900}); got != 640 {
		t.Errorf("wide clamp = %v, want 640", got)
	}
}

// 助手正文走既有 Markdown 渲染：表格变成真表格、代码块保留内容，不再把原始 |---|---| 直接显示。
func TestCosWBChatMarkdownRendering(t *testing.T) {
	answer := "| 单号 | 客户 |\n|---|---|\n| SO-1 | 石器时代 |\n\n```go\nfmt.Println(\"hi\")\n```"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"```\\n```\"}\n\n")
		done, _ := jsonMarshalForTest(map[string]any{
			"type": "done", "response": map[string]any{"answer": answer, "model": "test-md"},
		})
		_, _ = io.WriteString(w, "data: "+done+"\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "md-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	a.cosWBSend(panel, "给我表格和代码")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"单号", "客户", "SO-1", "石器时代", "fmt.Println", "hi"} {
		if !strings.Contains(texts, want) {
			t.Errorf("Markdown 渲染缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "|---|---|") {
		t.Errorf("不应把 Markdown 表格原始分隔行直接显示\n%s", texts)
	}
}

func TestCosWBRightWidthPersistsInUIState(t *testing.T) {
	old := cosWBSt
	cosWBSt = &cosWBState{}
	t.Cleanup(func() { cosWBSt = old })
	a := &App{settingsTree: map[string]any{"ui": map[string]any{}}}
	cosWBLoadRightWidthFromUI(map[string]any{"ui": map[string]any{"cosWorkbenchRightWidth": float64(380)}})
	if got := cosWBGet().rightWidth; got != 380 {
		t.Fatalf("load right width = %v, want 380", got)
	}
	wb := cosWBGet()
	wb.rightWidth = 420
	cosWBSaveRightWidthUI(a, wb)
	u, _ := a.settingsTree["ui"].(map[string]any)
	if got, _ := u["cosWorkbenchRightWidth"].(float64); got != 420 {
		t.Fatalf("saved right width = %v, want 420 (ui=%v)", u["cosWorkbenchRightWidth"], u)
	}
	cosWBLoadRightWidthFromUI(map[string]any{"ui": map[string]any{"cosWorkbenchRightWidth": float64(900)}})
	if got := cosWBGet().rightWidth; got != 900 {
		t.Fatalf("oversize clamp = %v, want 900（模块右栏可到 900）", got)
	}
	cosWBLoadRightWidthFromUI(map[string]any{"ui": map[string]any{"cosWorkbenchRightWidth": float64(100)}})
	if got := cosWBGet().rightWidth; got != 220 {
		t.Fatalf("undersize clamp = %v, want 220", got)
	}
}

// Orca composer 对齐：多行输入 + 底部操作条（左 + 附件、右 真实模型名 + 圆形发送）。
// + 只做真实能力：选图 → ChatIn.images（上限 3 张、image_purpose=other）；headless 无窗口时如实提示，
// 不做假附件按钮；模型名只展示响应真实值。
func TestCosWBComposerOrcaLayoutAndImages(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 同一面板还会拉 /work-inbox 等只读接口（假面板共用 base）；只把 /chat/stream 当发送断言。
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case got <- body:
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"看到图片了\",\"model\":\"deepseek-flash\"}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbc-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	// 底部操作条：左 +（添加图片）与右圆形发送都在；模型只显示真实值（这里还没回答 → 岗位 Agent）。
	texts := strings.Join(tt.Texts(), "\n")
	for _, label := range []string{"添加图片", "发送", "运营经理 Agent"} {
		if !strings.Contains(texts, label) {
			t.Fatalf("composer 缺 %q：\n%s", label, texts)
		}
	}
	// + 是真实附件入口：headless 没有窗口，点它应如实提示不可用，而不是静默或假动作。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("找不到 + 添加图片按钮: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "文件选择不可用：窗口未就绪") {
		t.Fatalf("+ 按钮没有接到真实选图入口（应提示窗口未就绪）\n%s", strings.Join(tt.Texts(), "\n"))
	}
	wb.attachErr = ""
	// 4 张图只应发前 3 张（ChatIn 上限 3），用途走既有字段 image_purpose=other。
	wb.input = "看这几张图"
	for i := 0; i < 4; i++ {
		wb.images = append(wb.images, fmt.Sprintf("data:image/png;base64,AAAA%d", i))
	}
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("找不到圆形发送按钮: %v", err)
	}
	cosWBChatWait(t, "带图 SSE 完成", func() bool {
		return !wb.busy && len(wb.chat[roleKeyForChat(wi.role)]) >= 2
	})
	var body map[string]any
	select {
	case body = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 /chat/stream 请求")
	}
	imgs, _ := body["images"].([]any)
	if len(imgs) != 3 {
		t.Fatalf("images 应截到 3 张，got %v", body["images"])
	}
	if body["image_purpose"] != "other" {
		t.Fatalf("image_purpose = %v，want other", body["image_purpose"])
	}
	if body["question"] != "看这几张图" {
		t.Fatalf("question = %v", body["question"])
	}
	if len(wb.images) != 0 {
		t.Fatalf("发送后待发图片应清空，got %d", len(wb.images))
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"看到图片了", "deepseek-flash"} {
		if !strings.Contains(after, want) {
			t.Errorf("发送后缺 %q\n%s", want, after)
		}
	}
}
