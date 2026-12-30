package app

// cos_chat_stream.go 的 httptest 测试：
// 正常五个 SSE 事件（status/tool/delta/done/error）、args 容错、未知事件忽略、
// 半截流（EOF/中断有 delta 保留正文 + ErrorMessage；无 delta 报错）、
// 未登录、非 2xx（403/429/409/500/401）以及超长 done payload（>64K buffer）。
// 全部本机 httptest，不依赖真实网络。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func cosStreamTestWriteEvent(w http.ResponseWriter, payload string) {
	_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

type cosStreamRequestCapture struct {
	method      string
	path        string
	cookie      string
	accept      string
	contentType string
	body        map[string]any
}

func cosStreamTestClient(t *testing.T, tenant string, h http.HandlerFunc) (*cosClient, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	c := &cosClient{base: srv.URL, hc: srv.Client(), cookie: "cos_session=abc", tenant: tenant}
	return c, srv
}

func TestCosChatStreamNormalFlow(t *testing.T) {
	reqCh := make(chan cosStreamRequestCapture, 1)
	c, srv := cosStreamTestClient(t, "TEN-STREAM", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		reqCh <- cosStreamRequestCapture{
			method:      r.Method,
			path:        r.URL.Path,
			cookie:      r.Header.Get("Cookie"),
			accept:      r.Header.Get("Accept"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// 非 data 行 / 空行 / 未知事件都不应产生回调
		_, _ = fmt.Fprint(w, ": keep-alive\n\n")
		_, _ = fmt.Fprint(w, "event: message\n\n")
		cosStreamTestWriteEvent(w, `{"type":"future_card","title":"忽略我"}`)
		cosStreamTestWriteEvent(w, `{"type":"status","text":"正在查台账…"}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"query_orders","args":{"order_no":"2223726526325834","limit":5},"chars":321,"result":"{\"orders\":[{\"order_no\":\"2223726526325834\"}]}"}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"ping","args":null,"chars":0}`)
		cosStreamTestWriteEvent(w, `{"type":"delta","text":"流式片段A"}`)
		cosStreamTestWriteEvent(w, `{"type":"delta","text":"片段B"}`)
		// done.response 才是权威返回（故意与累积 delta 不同，验证「以 done.response 为准」）
		cosStreamTestWriteEvent(w, `{"type":"done","response":{"answer":"done 权威答案：流式片段A片段B","model":"deepseek-chat","trace_id":"tr-stream-1","tool_trace":[{"tool":"query_orders","result_chars":321,"turn":1,"result":"{\"orders\":[{\"order_no\":\"2223726526325834\"}]}"}],"suggestions":["下一步查什么"],"domain":"运维"}}`)
		// done 之后的内容不应再读/回调
		cosStreamTestWriteEvent(w, `{"type":"delta","text":"done 之后不应出现"}`)
	})
	defer srv.Close()

	history := []map[string]string{
		{"role": "user", "content": "上一问"},
		{"role": "assistant", "content": "上一答"},
	}
	ctx := map[string]any{"screen": "workbench", "screen_name": "统一工作台"}
	var events []cosChatStreamEvent
	resp, err := c.aiChatStreamContext("ops-agent", "运维", "今天有哪些待处理？", history, ctx, func(ev cosChatStreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}

	// 请求契约：方法/路径/鉴权/租户/请求体与 aiChatContext 一致
	req := <-reqCh
	if req.method != http.MethodPost {
		t.Fatalf("method=%q want POST", req.method)
	}
	if req.path != "/v1/tenants/TEN-STREAM/chat/stream" {
		t.Fatalf("path=%q", req.path)
	}
	if req.cookie != "cos_session=abc" {
		t.Fatalf("cookie=%q", req.cookie)
	}
	if req.accept != "text/event-stream" {
		t.Fatalf("Accept=%q", req.accept)
	}
	if !strings.HasPrefix(req.contentType, "application/json") {
		t.Fatalf("Content-Type=%q", req.contentType)
	}
	if req.body["question"] != "今天有哪些待处理？" || req.body["agent_id"] != "ops-agent" ||
		req.body["mode"] != "ledger" || req.body["domain"] != "运维" {
		t.Fatalf("body 字段不符: %#v", req.body)
	}
	if h, ok := req.body["history"].([]any); !ok || len(h) != 2 {
		t.Fatalf("history 未透传: %#v", req.body["history"])
	}
	if m, ok := req.body["context"].(map[string]any); !ok || m["screen"] != "workbench" {
		t.Fatalf("context 未透传: %#v", req.body["context"])
	}

	// 回调顺序/内容
	wantTypes := []string{"status", "tool", "tool", "delta", "delta", "done"}
	if len(events) != len(wantTypes) {
		t.Fatalf("events=%d want %d: %#v", len(events), len(wantTypes), events)
	}
	for i, want := range wantTypes {
		if events[i].Type != want {
			t.Fatalf("events[%d].Type=%q want %q", i, events[i].Type, want)
		}
	}
	if events[0].Text != "正在查台账…" {
		t.Fatalf("status text=%q", events[0].Text)
	}
	tool := events[1]
	if tool.Tool != "query_orders" || tool.Chars != 321 || tool.Args == nil {
		t.Fatalf("tool event=%#v", tool)
	}
	if !strings.Contains(tool.Result, "2223726526325834") {
		t.Fatalf("tool result 未解析: %#v", tool)
	}
	if tool.Args["order_no"] != "2223726526325834" || tool.Args["limit"] != float64(5) {
		t.Fatalf("tool args=%#v", tool.Args)
	}
	if events[2].Tool != "ping" || events[2].Args != nil || events[2].Chars != 0 {
		t.Fatalf("null args tool event=%#v", events[2])
	}
	var acc strings.Builder
	for _, ev := range events {
		if ev.Type == "delta" {
			acc.WriteString(ev.Text)
		}
	}
	if acc.String() != "流式片段A片段B" {
		t.Fatalf("累积 delta=%q", acc.String())
	}

	// 返回值来自 done.response
	if resp == nil {
		t.Fatal("resp=nil")
	}
	if resp.Answer != "done 权威答案：流式片段A片段B" {
		t.Fatalf("resp.Answer=%q", resp.Answer)
	}
	if resp.Model != "deepseek-chat" || resp.TraceID != "tr-stream-1" || resp.Domain != "运维" {
		t.Fatalf("resp=%#v", resp)
	}
	if len(resp.ToolTrace) != 1 || resp.ToolTrace[0].Tool != "query_orders" || resp.ToolTrace[0].ResultChars != 321 ||
		!strings.Contains(resp.ToolTrace[0].Result, "2223726526325834") {
		t.Fatalf("tool_trace=%#v", resp.ToolTrace)
	}
	if len(resp.Suggestions) != 1 || resp.Suggestions[0] != "下一步查什么" {
		t.Fatalf("suggestions=%#v", resp.Suggestions)
	}
	last := events[len(events)-1]
	if last.Response != resp || last.Response == nil || last.Response.Answer != resp.Answer {
		t.Fatalf("done 回调应带 done.response: %#v", last.Response)
	}
}

func TestCosChatStreamRequestDefaults(t *testing.T) {
	reqCh := make(chan cosStreamRequestCapture, 1)
	c, srv := cosStreamTestClient(t, "TEN-DEF", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		reqCh <- cosStreamRequestCapture{method: r.Method, path: r.URL.Path, body: body}
		w.Header().Set("Content-Type", "text/event-stream")
		cosStreamTestWriteEvent(w, `{"type":"delta","text":"ok"}`)
		cosStreamTestWriteEvent(w, `{"type":"done","response":{"answer":"ok"}}`)
	})
	defer srv.Close()

	resp, err := c.aiChatStreamContext("agent-1", "", "问题", nil, nil, nil)
	if err != nil || resp == nil || resp.Answer != "ok" {
		t.Fatalf("resp=%#v err=%v", resp, err)
	}
	req := <-reqCh
	if req.path != "/v1/tenants/TEN-DEF/chat/stream" {
		t.Fatalf("path=%q", req.path)
	}
	if req.body["domain"] != "通用" {
		t.Fatalf("domain 默认应为 通用: %#v", req.body["domain"])
	}
	m, ok := req.body["context"].(map[string]any)
	if !ok {
		t.Fatalf("context=%#v", req.body["context"])
	}
	if m["screen"] != "ai_assistant" || m["screen_name"] != "小诺 AI 助手" || m["agent_id"] != "agent-1" {
		t.Fatalf("默认 context=%#v", m)
	}
	if req.body["history"] != nil {
		t.Fatalf("history 应保持 nil/null: %#v", req.body["history"])
	}
}

func TestCosChatStreamErrorEvent(t *testing.T) {
	cases := []struct {
		name     string
		code     string
		title    string
		detail   string
		wantSubs []string
	}{
		{
			name:   "MODEL_NOT_CONFIGURED",
			code:   "MODEL_NOT_CONFIGURED",
			title:  "No model",
			detail: "还没填 key，先去设置里填",
			wantSubs: []string{
				"本租户还没配置模型 key", "MODEL_NOT_CONFIGURED", "No model", "还没填 key，先去设置里填",
			},
		},
		{
			name:   "AI_DISABLED",
			code:   "AI_DISABLED",
			title:  "AI 功能已关闭",
			detail: "工作区设置已关闭 AI 功能；请负责人到「工作区设置」重新开启。",
			wantSubs: []string{
				"AI 功能已关闭", "AI_DISABLED", "工作区设置已关闭 AI 功能",
			},
		},
		{
			name:   "通用未知 code",
			code:   "SCOPE_NOT_AVAILABLE",
			title:  "无权访问",
			detail: "当前账号没有订单范围权限",
			wantSubs: []string{
				"AI 回答失败", "SCOPE_NOT_AVAILABLE", "无权访问", "当前账号没有订单范围权限",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, srv := cosStreamTestClient(t, "TEN-ERR", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				cosStreamTestWriteEvent(w, `{"type":"status","text":"已连接"}`)
				ev, _ := json.Marshal(map[string]any{
					"type": "error", "code": tc.code, "title": tc.title, "detail": tc.detail,
				})
				cosStreamTestWriteEvent(w, string(ev))
				// error 之后应停止读取
				cosStreamTestWriteEvent(w, `{"type":"delta","text":"不应到达"}`)
			})
			defer srv.Close()

			var events []cosChatStreamEvent
			resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
				events = append(events, ev)
			})
			if err == nil {
				t.Fatal("error 事件应返回 error")
			}
			if resp != nil {
				t.Fatalf("error 事件 resp 应为 nil: %#v", resp)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("err=%q 应包含 %q", err.Error(), sub)
				}
			}
			if len(events) != 2 {
				t.Fatalf("events=%#v", events)
			}
			if events[0].Type != "status" || events[1].Type != "error" {
				t.Fatalf("事件顺序=%#v", events)
			}
			if events[1].Code != tc.code || events[1].Title != tc.title || events[1].Detail != tc.detail {
				t.Fatalf("error 事件字段=%#v", events[1])
			}
		})
	}
}

func TestCosChatStreamPartialWithoutDone(t *testing.T) {
	t.Run("EOF 有 delta 保留半截正文", func(t *testing.T) {
		c, srv := cosStreamTestClient(t, "TEN-PART", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			cosStreamTestWriteEvent(w, `{"type":"status","text":"生成中"}`)
			cosStreamTestWriteEvent(w, `{"type":"delta","text":"半截"}`)
			cosStreamTestWriteEvent(w, `{"type":"delta","text":"回答"}`)
			// 不发 done，直接结束流
		})
		defer srv.Close()

		var events []cosChatStreamEvent
		resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
			events = append(events, ev)
		})
		if err != nil {
			t.Fatalf("有半截正文时应正常返回回答，err=%v", err)
		}
		if resp == nil || resp.Answer != "半截回答" {
			t.Fatalf("resp=%#v", resp)
		}
		if !strings.Contains(resp.ErrorMessage, "SSE 流提前结束") || !strings.Contains(resp.ErrorMessage, "未收到 done") {
			t.Fatalf("ErrorMessage 应说明流未完成: %q", resp.ErrorMessage)
		}
		if len(events) != 3 || events[0].Type != "status" || events[1].Type != "delta" || events[2].Type != "delta" {
			t.Fatalf("events=%#v", events)
		}
	})

	t.Run("连接中断有 delta 保留半截正文", func(t *testing.T) {
		c, srv := cosStreamTestClient(t, "TEN-ABORT", func(w http.ResponseWriter, r *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Errorf("ResponseWriter 不支持 Hijack")
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				t.Errorf("Hijack: %v", err)
				return
			}
			payload := "data: {\"type\":\"delta\",\"text\":\"中断前的半截\"}\n\n"
			_, _ = fmt.Fprint(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
			_, _ = fmt.Fprintf(buf, "%x\r\n%s\r\n", len(payload), payload)
			_ = buf.Flush()
			// 不写 chunked 结束块直接断开：客户端读 body 会中断而不是正常 EOF
			_ = conn.Close()
		})
		defer srv.Close()

		var events []cosChatStreamEvent
		resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
			events = append(events, ev)
		})
		if err != nil {
			t.Fatalf("连接中断但有半截正文时不应丢正文，err=%v", err)
		}
		if resp == nil || resp.Answer != "中断前的半截" {
			t.Fatalf("resp=%#v", resp)
		}
		if !strings.Contains(resp.ErrorMessage, "SSE 流提前结束") || !strings.Contains(resp.ErrorMessage, "未收到 done") {
			t.Fatalf("ErrorMessage=%q", resp.ErrorMessage)
		}
		if len(events) != 1 || events[0].Type != "delta" || events[0].Text != "中断前的半截" {
			t.Fatalf("events=%#v", events)
		}
	})

	t.Run("EOF 无 delta 返回错误且 nil 回调不 panic", func(t *testing.T) {
		c, srv := cosStreamTestClient(t, "TEN-EMPTY", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			cosStreamTestWriteEvent(w, `{"type":"status","text":"已连接，没有正文"}`)
		})
		defer srv.Close()

		resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, nil)
		if err == nil {
			t.Fatal("无 done 且无正文应返回 error")
		}
		if resp != nil {
			t.Fatalf("resp 应为 nil: %#v", resp)
		}
		if err.Error() != "SSE 流提前结束，未收到 done" {
			t.Fatalf("err=%q", err.Error())
		}
	})
}

func TestCosChatStreamNotLoggedIn(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client()}
	called := false
	resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
		called = true
	})
	if err == nil || err.Error() != "未登录" {
		t.Fatalf("err=%v want 未登录", err)
	}
	if resp != nil {
		t.Fatalf("resp=%#v", resp)
	}
	if called {
		t.Fatal("未登录不应触发 onEvent")
	}
	if hits.Load() != 0 {
		t.Fatalf("未登录不应发请求，hits=%d", hits.Load())
	}
}

func TestCosChatStreamHTTPError(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantSubs   []string
	}{
		{
			name:       "403 租户无权",
			status:     http.StatusForbidden,
			body:       `{"code":"TENANT_FORBIDDEN","detail":"当前账号不属于该工作区。"}`,
			wantStatus: 403,
			wantSubs:   []string{"HTTP 403", "没有权限", "TENANT_FORBIDDEN", "当前账号不属于该工作区"},
		},
		{
			name:       "429 额度用完",
			status:     http.StatusTooManyRequests,
			body:       `{"code":"BUDGET_EXCEEDED","title":"额度已用完","detail":"本月模型预算已耗尽"}`,
			wantStatus: 429,
			wantSubs:   []string{"HTTP 429", "模型预算/额度已用完", "BUDGET_EXCEEDED", "额度已用完", "本月模型预算已耗尽"},
		},
		{
			name:       "409 模型未配置",
			status:     http.StatusConflict,
			body:       `{"code":"MODEL_NOT_CONFIGURED","title":"No model","detail":"还没填 key，先去设置里填"}`,
			wantStatus: 409,
			wantSubs:   []string{"MODEL_NOT_CONFIGURED", "还没配置模型 key", "No model", "还没填 key"},
		},
		{
			name:       "403 AI 关闭",
			status:     http.StatusForbidden,
			body:       `{"code":"AI_DISABLED","title":"AI 功能已关闭","detail":"工作区设置已关闭 AI 功能；请负责人到「工作区设置」重新开启。"}`,
			wantStatus: 403,
			wantSubs:   []string{"AI_DISABLED", "AI 功能已关闭", "工作区设置"},
		},
		{
			name:       "500 纯文本",
			status:     http.StatusInternalServerError,
			body:       `upstream boom`,
			wantStatus: 500,
			wantSubs:   []string{"HTTP 500", "AI 回答失败", "upstream boom"},
		},
		{
			name:       "401 空 body",
			status:     http.StatusUnauthorized,
			body:       ``,
			wantStatus: 401,
			wantSubs:   []string{"HTTP 401", "登录已失效"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, srv := cosStreamTestClient(t, "TEN-HTTP", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			defer srv.Close()

			called := false
			resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
				called = true
			})
			if err == nil {
				t.Fatal("非 2xx 应返回 error")
			}
			if resp != nil {
				t.Fatalf("resp=%#v", resp)
			}
			if called {
				t.Fatal("非 2xx 不应触发 onEvent")
			}
			var he *cosHTTPError
			if !errors.As(err, &he) || he.Status != tc.wantStatus {
				t.Fatalf("err=%v 应为类型化 %d", err, tc.wantStatus)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("err=%q 应包含 %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestCosChatStreamArgsToleranceAndIgnore(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// 非 data 行、坏 JSON、未知事件都应被忽略
		_, _ = fmt.Fprint(w, ": comment\n\n")
		_, _ = fmt.Fprint(w, "event: ping\n\n")
		cosStreamTestWriteEvent(w, `not-json`)
		cosStreamTestWriteEvent(w, `{"type":"future_event","foo":1}`)
		cosStreamTestWriteEvent(w, `{"type":"status","text":"no-space"}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"t_array","args":["x",1],"chars":null}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"t_string","args":"{\"k\":\"v\"}","chars":"12"}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"t_num","args":42,"chars":3.5}`)
		cosStreamTestWriteEvent(w, `{"type":"tool","tool":"t_missing"}`)
		// 无空格 data: 也应该被接受
		_, _ = fmt.Fprint(w, `data:{"type":"delta","text":"ok"}`+"\n\n")
		cosStreamTestWriteEvent(w, `{"type":"done","response":{"answer":"ok"}}`)
	})

	t.Run("args 容错与未知事件忽略", func(t *testing.T) {
		c, srv := cosStreamTestClient(t, "TEN-ARGS", handler)
		defer srv.Close()

		var events []cosChatStreamEvent
		resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
			events = append(events, ev)
		})
		if err != nil || resp == nil || resp.Answer != "ok" {
			t.Fatalf("resp=%#v err=%v", resp, err)
		}
		byTool := map[string]cosChatStreamEvent{}
		types := make([]string, 0, len(events))
		for _, ev := range events {
			types = append(types, ev.Type)
			if ev.Type == "tool" {
				byTool[ev.Tool] = ev
			}
		}
		wantTypes := []string{"status", "tool", "tool", "tool", "tool", "delta", "done"}
		if strings.Join(types, ",") != strings.Join(wantTypes, ",") {
			t.Fatalf("types=%v want %v", types, wantTypes)
		}
		if events[0].Text != "no-space" {
			t.Fatalf("status=%#v", events[0])
		}
		arr := byTool["t_array"]
		if arr.Args == nil {
			t.Fatalf("t_array args 不应为 nil")
		}
		if v, ok := arr.Args["value"].([]any); !ok || len(v) != 2 || arr.Chars != 0 {
			t.Fatalf("t_array=%#v", arr)
		}
		str := byTool["t_string"]
		if str.Args["k"] != "v" || str.Chars != 12 {
			t.Fatalf("t_string=%#v", str)
		}
		num := byTool["t_num"]
		if num.Args["value"] != float64(42) || num.Chars != 3 {
			t.Fatalf("t_num=%#v", num)
		}
		miss := byTool["t_missing"]
		if miss.Args != nil || miss.Chars != 0 {
			t.Fatalf("t_missing=%#v", miss)
		}
	})

	t.Run("nil 回调不 panic", func(t *testing.T) {
		c, srv := cosStreamTestClient(t, "TEN-NIL", handler)
		defer srv.Close()
		resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, nil)
		if err != nil || resp == nil || resp.Answer != "ok" {
			t.Fatalf("resp=%#v err=%v", resp, err)
		}
	})
}

func TestCosChatStreamLargeDonePayload(t *testing.T) {
	// 单条 done 超过默认 Scanner 64K 上限，验证大 buffer 不截断。
	big := strings.Repeat("长答案-", 30000) // ~270KB
	c, srv := cosStreamTestClient(t, "TEN-BIG", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		ev, _ := json.Marshal(map[string]any{
			"type": "done",
			"response": map[string]any{
				"answer":   big,
				"model":    "deepseek-chat",
				"trace_id": "tr-big",
				"tool_trace": []map[string]any{
					{"tool": "query_orders", "result_chars": 12345, "turn": 2},
				},
			},
		})
		cosStreamTestWriteEvent(w, string(ev))
	})
	defer srv.Close()

	var events []cosChatStreamEvent
	resp, err := c.aiChatStreamContext("a", "d", "q", nil, nil, func(ev cosChatStreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if resp == nil || resp.Answer != big {
		t.Fatalf("大 done payload 被截断或解析失败: len=%d want %d", len(resp.Answer), len(big))
	}
	if len(events) != 1 || events[0].Type != "done" || events[0].Response == nil || events[0].Response.Answer != big {
		t.Fatalf("events=%d", len(events))
	}
}
