package app

import (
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
	if got := cosWBRightWidth(nil, nil); got != 342 {
		t.Errorf("default right width = %v, want 342", got)
	}
	if got := cosWBRightWidth(nil, &cosWBState{rightWidth: 100}); got != 220 {
		t.Errorf("narrow clamp = %v, want 220", got)
	}
	if got := cosWBRightWidth(nil, &cosWBState{rightWidth: 900}); got != 640 {
		t.Errorf("wide clamp = %v, want 640", got)
	}
}
