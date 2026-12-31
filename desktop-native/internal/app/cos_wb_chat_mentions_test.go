package app

// @ 通知/指派前端（2026-12-31）：成员目录、@姓名 插入与待发 mention ids、SSE 请求带 mentions、
// 响应 Mentions 解析/持久化/渲染。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosWBWorkspaceMembersAndMentionInsert(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tenants/TEN-WI/workspace/members" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[{"id":"USR-1","display_name":"张磊","email":"z@x.test","role":"ops","role_label":"运营"},{"id":"USR-2","display_name":"李四","email":"l@x.test","role":"ops","role_label":"运营"}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops"}
	ms, err := c.workspaceMentionMembers()
	if err != nil || len(ms) != 2 || ms[0].ID != "USR-1" || ms[0].DisplayName != "张磊" {
		t.Fatalf("members = %+v err=%v", ms, err)
	}
	wb := &cosWBState{chat: map[string][]cosWorkChatMsg{}}
	cosWBInsertMention(wb, ms[0])
	cosWBInsertMention(wb, ms[0])
	if wb.input != "@张磊 " || len(wb.pendingMentions) != 1 {
		t.Fatalf("after insert: input=%q pending=%+v", wb.input, wb.pendingMentions)
	}
	if ids := cosWBMentionIDsForSend(wb, wb.input+" 请核对订单"); len(ids) != 1 || ids[0] != "USR-1" {
		t.Fatalf("ids = %v", ids)
	}
	if ids := cosWBMentionIDsForSend(wb, "没有提及任何人"); ids != nil {
		t.Fatalf("token removed should not send mention: %v", ids)
	}
}

func TestCosWBChatStreamMentionsRequestAndResponse(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"turn\",\"turn_id\":\"TURN-M\"}\n\n"+
			"data: {\"type\":\"delta\",\"text\":\"已处理\"}\n\n"+
			"data: {\"type\":\"done\",\"response\":{\"answer\":\"已处理\",\"mentions\":{\"resolved\":[{\"id\":\"USR-1\",\"name\":\"张磊\",\"email\":\"z@x.test\",\"role\":\"ops\"}],\"notified\":[{\"id\":\"USR-1\",\"name\":\"张磊\"}],\"unresolved_ids\":[],\"todo\":{\"id\":\"TODO-1\",\"status\":\"open\",\"title\":\"核对订单\",\"assignee_id\":\"USR-1\",\"assignee_name\":\"张磊\"},\"notice\":\"已在站内通知 张磊；已建工作台待办 TODO-1（负责人：张磊，完成需本人确认）\"}}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops"}
	var gotMentions *cosChatMentions
	resp, err := c.aiChatStreamContextFull(context.Background(), "", "", "@张磊 请核对订单", nil,
		map[string]any{"screen": "work_inbox"}, nil, "", "", false, []string{"USR-1", "USR-1", ""},
		func(ev cosChatStreamEvent) {
			if ev.Response != nil {
				gotMentions = ev.Response.Mentions
			}
		})
	if err != nil {
		t.Fatalf("stream err: %v", err)
	}
	ids, ok := gotBody["mentions"].([]any)
	if !ok || len(ids) != 1 || ids[0] != "USR-1" {
		t.Fatalf("request mentions = %#v", gotBody["mentions"])
	}
	if resp.Mentions == nil || resp.Mentions.Todo == nil || resp.Mentions.Todo.ID != "TODO-1" ||
		!strings.Contains(resp.Mentions.Notice, "工作台待办") {
		t.Fatalf("resp mentions = %+v", resp.Mentions)
	}
	if gotMentions == nil || gotMentions.Todo == nil || gotMentions.Todo.AssigneeID != "USR-1" {
		t.Fatalf("event mentions = %+v", gotMentions)
	}
	// 未选成员时不发 mentions 字段。
	gotBody = nil
	if _, err := c.aiChatStreamContextFull(context.Background(), "", "", "普通问题", nil,
		map[string]any{"screen": "work_inbox"}, nil, "", "", false, nil, func(cosChatStreamEvent) {}); err != nil {
		t.Fatalf("second stream err: %v", err)
	}
	if _, exists := gotBody["mentions"]; exists {
		t.Fatalf("no mentions should omit field: %#v", gotBody["mentions"])
	}
}

func TestCosWBMentionNoticePersistsAndRenders(t *testing.T) {
	notice := "已在站内通知 张磊；已建工作台待办 TODO-1（负责人：张磊，完成需本人确认）"
	m := cosWorkChatMsg{Role: "assistant", Text: "已处理", StartedAt: time.Now().UnixMilli(), WorkedSeconds: 2,
		Mentions: &cosChatMentions{
			Resolved: []cosChatMentionUser{{ID: "USR-1", Name: "张磊"}},
			Notified: []cosChatMentionUser{{ID: "USR-1", Name: "张磊"}},
			Todo:     &cosChatMentionTodo{ID: "TODO-1", Status: "open", AssigneeID: "USR-1", AssigneeName: "张磊"},
			Notice:   notice,
		}}
	sm, ok := cosWBMsgToStored(m)
	if !ok || sm.Mentions == nil || sm.Mentions.Notice != notice {
		t.Fatalf("stored mentions = %+v ok=%v", sm.Mentions, ok)
	}
	back := cosWBStoredToRuntime([]cosWBStoredMsg{sm})
	if len(back) != 1 || back[0].Mentions == nil || back[0].Mentions.Todo == nil || back[0].Mentions.Todo.ID != "TODO-1" {
		t.Fatalf("roundtrip mentions = %+v", back)
	}
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbm-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	m.RoleKey = wi.role
	wb.chat[wi.role] = []cosWorkChatMsg{m}
	tt := cosWBRenderTester(t, &App{}, panel)
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, notice) {
		t.Fatalf("message should render mention notice %q\n%s", notice, texts)
	}
}
