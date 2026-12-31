package app

// 工作台 PDF / Excel 附件（2026-12-31）：待发校验、拖入/粘贴分流、流式请求 attachments、
// 完成回写元数据、线程只存元数据与渲染。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCosWBAddAttachmentBytesLimitsAndFormats(t *testing.T) {
	wb := &cosWBState{}
	raw := []byte("%PDF-1.4 test")
	if !cosWBAddAttachmentBytes(wb, "报价单.pdf", raw) {
		t.Fatalf("合法 PDF 应加入: %q", wb.attachErr)
	}
	if len(wb.attachments) != 1 || wb.attachments[0].Name != "报价单.pdf" ||
		wb.attachments[0].Bytes != len(raw) || wb.attachments[0].Base64 != base64.StdEncoding.EncodeToString(raw) {
		t.Fatalf("附件形态不对: %+v", wb.attachments)
	}
	if !cosWBAddAttachmentBytes(wb, "明细.xlsx", []byte("xlsx")) ||
		!cosWBAddAttachmentBytes(wb, "宏.xlsm", []byte("xlsm")) {
		t.Fatalf("xlsx/xlsm 应加入: %q", wb.attachErr)
	}
	if cosWBAddAttachmentBytes(wb, "a-4.pdf", []byte("x")) {
		t.Fatal("超过 3 个不应加入")
	}
	if !strings.Contains(wb.attachErr, "最多 3 个附件") {
		t.Fatalf("超数量提示不对: %q", wb.attachErr)
	}

	bad := &cosWBState{}
	if cosWBAddAttachmentBytes(bad, "big.pdf", make([]byte, cosWBMaxAttachmentBytes+1)) {
		t.Fatal("超过 8MB 不应加入")
	}
	if !strings.Contains(bad.attachErr, "超过 8MB") {
		t.Fatalf("超限提示不对: %q", bad.attachErr)
	}
	if cosWBAddAttachmentBytes(bad, "empty.pdf", nil) {
		t.Fatal("空文件不应加入")
	}
	if cosWBAddAttachmentBytes(bad, "readme.txt", []byte("x")) {
		t.Fatal("非 PDF/Excel 不应加入")
	}
	if !strings.Contains(bad.attachErr, "不是支持的文件格式") {
		t.Fatalf("格式提示不对: %q", bad.attachErr)
	}
	if len(bad.attachments) != 0 {
		t.Fatalf("失败的添加不应塞入任何附件: %+v", bad.attachments)
	}
}

func TestCosWBAppendFilesRoutesImagesAndDocuments(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "图.png")
	pdf := filepath.Join(dir, "报价单.pdf")
	xlsx := filepath.Join(dir, "明细.xlsx")
	txt := filepath.Join(dir, "说明.txt")
	for name, data := range map[string][]byte{
		img: {1, 2, 3}, pdf: []byte("%PDF"), xlsx: []byte("xlsx"), txt: []byte("text"),
	} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbatt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	a.cosWBDropFiles(panel, []string{img, pdf, xlsx, txt})
	if len(wb.images) != 1 || len(wb.attachments) != 2 {
		t.Fatalf("拖入分流不对: images=%d attachments=%d err=%q", len(wb.images), len(wb.attachments), wb.attachErr)
	}
	if wb.attachments[0].Name != "报价单.pdf" || wb.attachments[1].Name != "明细.xlsx" {
		t.Fatalf("附件顺序/名称不对: %+v", wb.attachments)
	}
	if !strings.Contains(wb.attachErr, "只支持图片") || !strings.Contains(wb.attachErr, "PDF / Excel") {
		t.Fatalf("不支持类型应如实提示: %q", wb.attachErr)
	}
	// 图片与附件可并存，各自不超过 3。
	for len(wb.attachments) < cosWBMaxAttachments {
		if !cosWBAddAttachmentBytes(wb, "更多.pdf", []byte("x")) {
			t.Fatalf("第 %d 个附件应加入: %q", len(wb.attachments)+1, wb.attachErr)
		}
	}
	if cosWBAddAttachmentBytes(wb, "第4个.pdf", []byte("x")) {
		t.Fatal("附件超过 3 个应被拒绝")
	}
}

func TestCosWBChatStreamAttachmentsRequestAndResponse(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		gotBody = body
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"已读附件\"}\n\n"+
			"data: {\"type\":\"done\",\"response\":{\"answer\":\"已读附件\",\"attachments\":[{\"filename\":\"报价单.pdf\",\"type\":\"pdf\",\"extension\":\"pdf\",\"bytes\":123,\"chars\":20,\"truncated\":true,\"page_count\":2,\"pages_read\":1}]}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops"}
	var gotMeta []cosWBChatAttachment
	resp, err := c.aiChatStreamContextWithAttachments(context.Background(), "", "", "总结附件", nil,
		map[string]any{"screen": "work_inbox"}, nil, "", "", false, nil,
		[]cosChatAttachmentIn{{Filename: "报价单.pdf", ContentBase64: "JVBERi0="}},
		func(ev cosChatStreamEvent) {
			if ev.Response != nil {
				gotMeta = ev.Response.Attachments
			}
		})
	if err != nil {
		t.Fatalf("stream err: %v", err)
	}
	mu.Lock()
	atts, ok := gotBody["attachments"].([]any)
	mu.Unlock()
	if !ok || len(atts) != 1 {
		t.Fatalf("request attachments = %#v", gotBody["attachments"])
	}
	one, _ := atts[0].(map[string]any)
	if one["filename"] != "报价单.pdf" || one["content_base64"] != "JVBERi0=" {
		t.Fatalf("request attachment = %#v", one)
	}
	if len(resp.Attachments) != 1 || resp.Attachments[0].Truncated != true ||
		resp.Attachments[0].PageCount != 2 || resp.Attachments[0].PagesRead != 1 {
		t.Fatalf("resp attachments = %+v", resp.Attachments)
	}
	if len(gotMeta) != 1 || gotMeta[0].Filename != "报价单.pdf" {
		t.Fatalf("event attachments = %+v", gotMeta)
	}

	// 无附件时不发送字段（旧请求形态不变）。
	_, err = c.aiChatStreamContextFull(context.Background(), "", "", "普通问题", nil,
		map[string]any{"screen": "work_inbox"}, nil, "", "", false, nil, func(cosChatStreamEvent) {})
	if err != nil {
		t.Fatalf("second stream err: %v", err)
	}
	mu.Lock()
	_, exists := gotBody["attachments"]
	mu.Unlock()
	if exists {
		t.Fatalf("no attachments should omit field: %#v", gotBody["attachments"])
	}
}

func TestCosWBSendAttachmentsFlowPersistenceAndRendering(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		gotBody = body
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在读附件…\"}\n\n"+
			"data: {\"type\":\"delta\",\"text\":\"已读附件\"}\n\n"+
			"data: {\"type\":\"done\",\"response\":{\"answer\":\"已读附件\",\"model\":\"m\",\"attachments\":[{\"filename\":\"invoice.pdf\",\"type\":\"pdf\",\"extension\":\"pdf\",\"bytes\":5,\"chars\":5,\"truncated\":true,\"page_count\":2,\"pages_read\":1}]}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbats-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	wb.attachments = []cosWBPendingAttachment{{Name: "invoice.pdf", Bytes: 5, Base64: base64.StdEncoding.EncodeToString([]byte("hello"))}}
	a := &App{}
	a.cosWBSend(panel, "总结附件")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 {
		t.Fatalf("messages = %+v", msgs)
	}
	mu.Lock()
	atts, _ := gotBody["attachments"].([]any)
	mu.Unlock()
	if len(atts) != 1 {
		t.Fatalf("request attachments = %#v", gotBody["attachments"])
	}
	one := atts[0].(map[string]any)
	if one["filename"] != "invoice.pdf" || one["content_base64"] != "aGVsbG8=" {
		t.Fatalf("request attachment = %#v", one)
	}
	if len(wb.attachments) != 0 {
		t.Fatalf("发送后待发附件应清空: %+v", wb.attachments)
	}
	if len(msgs[0].Attachments) != 1 || !msgs[0].Attachments[0].Truncated ||
		msgs[0].Attachments[0].PageCount != 2 {
		t.Fatalf("用户消息附件元数据未按后端返回回写: %+v", msgs[0].Attachments)
	}
	// 线程持久化只留元数据：不出现 base64 原文；重新载入仍能渲染文件名/截断标记。
	sm, ok := cosWBMsgToStored(msgs[0])
	if !ok || len(sm.Attachments) != 1 || sm.Attachments[0].Filename != "invoice.pdf" {
		t.Fatalf("stored attachments = %+v ok=%v", sm.Attachments, ok)
	}
	blob, _ := json.Marshal(sm)
	if strings.Contains(string(blob), "aGVsbG8=") || strings.Contains(string(blob), "content_base64") {
		t.Fatalf("线程不应保存附件 base64: %s", blob)
	}
	back := cosWBStoredToRuntime([]cosWBStoredMsg{sm})
	if len(back) != 1 || len(back[0].Attachments) != 1 || back[0].Attachments[0].Filename != "invoice.pdf" {
		t.Fatalf("roundtrip attachments = %+v", back)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "invoice.pdf") || !strings.Contains(texts, "已截断") || !strings.Contains(texts, "已读附件") {
		t.Fatalf("附件/回答未渲染\n%s", texts)
	}
}

func TestCosWBPendingAttachmentsClearOnIdentitySwitch(t *testing.T) {
	cosWBThreadTestReset(t)
	wb := cosWBGet()
	wb.threadTenant, wb.threadUser, wb.threadSession = "TEN-A", "USR-1", ""
	wb.attachments = []cosWBPendingAttachment{{Name: "old.pdf", Bytes: 3, Base64: "b2xk"}}
	wb.images = []string{"data:image/png;base64,AA=="}
	client := &cosClient{tenant: "TEN-B", userID: "USR-2"}
	cosWBThreadsEnsure(&cosPanel{client: client}, wb)
	if len(wb.attachments) != 0 || len(wb.images) != 0 {
		t.Fatalf("切身份后待发图片/附件应清空: attachments=%+v images=%v", wb.attachments, wb.images)
	}
}
