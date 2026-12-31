package app

// COS /chat/stream SSE 客户端（2026-12-30）：
// 后端 POST /v1/tenants/{tenant}/chat/stream 以 SSE 推送 status / tool / delta / done / error。
// 本文件只做可复用的协议函数（不改 UI/路由/后端），供统一工作台会话接入：
// - 请求体/鉴权/租户/超时与 aiChatContext 一致（POST /v1/tenants/{tenant}/chat/stream，
//   180s 超时，带会话 Cookie 与 Content-Type，额外带 Accept: text/event-stream）；
// - 逐行解析 `data:` JSON 事件，非 data 行与空行忽略；未知事件忽略（向前兼容 card/item/view）；
// - done 以 done.response 为准返回；error 生成中文可读错误并停止读取；
// - 半截流约定：EOF/连接中断但未收到 done 时，如果已累积非空 delta 正文，不丢半截回答：
//   返回 &cosAIChatResp{Answer: 累积文本, ErrorMessage: "SSE 流提前结束，未收到 done..."}（err 为 nil），
//   调用方可用 ErrorMessage 非空判断「未确认 done / 来源不完整」；没有正文则返回 error
//   「SSE 流提前结束，未收到 done」。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type cosChatStreamEvent struct {
	Type     string
	Text     string
	Tool     string
	Args     map[string]any
	Chars    int
	Result   string // 工具真实返回（Orca ToolLineDetail 第二层展示）
	Response *cosAIChatResp
	Code     string
	Title    string
	Detail   string
	// 通用工作台协议的结构化事件（真实收件箱派生）：view/item/card。
	View map[string]any
	Item map[string]any
	Card map[string]any
	// 真流式/停止协议（2026-12-31）：turn 事件下发 turn_id；cancelled 事件表示已停止。
	TurnID string
	Status string
}

// errCosChatCancelled 流被停止（本地取消或服务端 cancelled 事件）；不是错误消息，不弹报错。
var errCosChatCancelled = errors.New("对话已停止生成")

const (
	cosChatStreamTimeout     = 180 * time.Second
	cosChatStreamScanInitial = 64 << 10
	// 单条 done 的 response 可能含长答案/工具轨迹，默认 64K 会截断；放宽到 8MB。
	cosChatStreamScanMax = 8 << 20
	cosChatStreamErrBody = 256 << 10
)

// doChatStream 发 /chat/stream POST：与 doLong 相同的鉴权（Cookie）与超时，
// 额外声明 Accept: text/event-stream（doLong 不支持自定义头）。
func (c *cosClient) doChatStream(path string, body []byte) (*http.Response, error) {
	return c.doChatStreamContext(context.Background(), path, body)
}

// doChatStreamContext 同上，支持 context 取消（停止生成时立即断开本地读流）。
func (c *cosClient) doChatStreamContext(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	hc := &http.Client{Timeout: cosChatStreamTimeout}
	if c.hc != nil && c.hc.Transport != nil {
		hc.Transport = c.hc.Transport
	}
	return hc.Do(req)
}

// cosChatStreamEnvelope 是一条 SSE data JSON 的原始形态。
// Response/Args/Chars 先用 RawMessage 接住：args 可能是对象或 null，chars 偶发为字符串/小数，
// 不能让一个字段的类型异常把整条事件（尤其是 done）解坏。
type cosChatStreamEnvelope struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args"`
	Chars    json.RawMessage `json:"chars"`
	Result   json.RawMessage `json:"result"`
	Response json.RawMessage `json:"response"`
	Code     string          `json:"code"`
	Title    string          `json:"title"`
	Detail   string          `json:"detail"`
	View     json.RawMessage `json:"view"`
	Item     json.RawMessage `json:"item"`
	Card     json.RawMessage `json:"card"`
	TurnID   string          `json:"turn_id"`
	Status   string          `json:"status"`
}

// aiChatStreamContext 走 COS 流式对话端点，逐个事件回调，返回 done.response。
// 见文件头对半截流的约定。
func (c *cosClient) aiChatStreamContext(agentID, domain, question string, history []map[string]string, context map[string]any, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	return c.aiChatStreamContextImages(agentID, domain, question, history, context, nil, "", "", false, onEvent)
}

// aiChatStreamContextImages 同 aiChatStreamContext，额外携带本轮图片与用途
// （ChatIn.images 最多 3 张 base64 data URL；image_purpose 走既有字段，空则兜底 other）。
// 历史消息里的图片不会重发；后端在有图片时也不把 history 拼进模型上下文。
// deep=true 时发送 ChatIn.deep（后端 chat_deep 路由、更多工具轮次）；默认不发送，保持旧行为。
func (c *cosClient) aiChatStreamContextImages(agentID, domain, question string, history []map[string]string, context map[string]any, images []string, imagePurpose, model string, deep bool, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	return c.aiChatStreamContextImagesWithContext(contextpkgBackground(), agentID, domain, question, history, context, images, imagePurpose, model, deep, onEvent)
}

// contextpkgBackground 独立小函数避免参数名 context 遮蔽标准库 context 包。
func contextpkgBackground() context.Context { return context.Background() }

// aiChatStreamContextImagesWithContext 同 aiChatStreamContextImages，支持取消 context 与 turn 协议。
func (c *cosClient) aiChatStreamContextImagesWithContext(ctx context.Context, agentID, domain, question string, history []map[string]string, context map[string]any, images []string, imagePurpose, model string, deep bool, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	return c.aiChatStreamContextFull(ctx, agentID, domain, question, history, context, images, imagePurpose, model, deep, nil, onEvent)
}

// cosChatAttachmentIn 是 ChatIn.attachments 单项：原始 base64 只随本轮请求发出，前端不解析内容。
type cosChatAttachmentIn struct {
	Filename      string `json:"filename"`
	ContentBase64 string `json:"content_base64"`
}

// aiChatStreamContextFull 在 aiChatStreamContextImagesWithContext 基础上带 ChatIn.mentions（@ 成员通知/指派）。
// 兼容旧调用；带 PDF/Excel 附件用 aiChatStreamContextWithAttachments。
func (c *cosClient) aiChatStreamContextFull(ctx context.Context, agentID, domain, question string, history []map[string]string, context map[string]any, images []string, imagePurpose, model string, deep bool, mentions []string, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	return c.aiChatStreamContextWithAttachments(ctx, agentID, domain, question, history, context, images, imagePurpose, model, deep, mentions, nil, onEvent)
}

// aiChatStreamContextWithAttachments 同 aiChatStreamContextFull，额外带 ChatIn.attachments（PDF/Excel）。
func (c *cosClient) aiChatStreamContextWithAttachments(ctx context.Context, agentID, domain, question string, history []map[string]string, context map[string]any, images []string, imagePurpose, model string, deep bool, mentions []string, attachments []cosChatAttachmentIn, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	return c.aiChatStreamContextWithImageChoice(ctx, agentID, domain, question, history, context, images, imagePurpose, "", model, deep, mentions, attachments, onEvent)
}

// aiChatStreamContextWithImageChoice 在 aiChatStreamContextWithAttachments 基础上带 ChatIn.image_purpose_note
// （工作台图片三选一：卸货确认/异常/其他；异常/其他以 image_purpose=other + note 标明，便于后端口径判断）。
func (c *cosClient) aiChatStreamContextWithImageChoice(ctx context.Context, agentID, domain, question string, history []map[string]string, context map[string]any, images []string, imagePurpose, imagePurposeNote, model string, deep bool, mentions []string, attachments []cosChatAttachmentIn, onEvent func(cosChatStreamEvent)) (*cosAIChatResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if domain == "" {
		domain = "通用"
	}
	if context == nil {
		context = map[string]any{"screen": "ai_assistant", "screen_name": "小诺 AI 助手", "agent_id": agentID}
	}
	body := map[string]any{
		"question": question,
		"agent_id": agentID,
		"mode":     "ledger",
		"domain":   domain,
		"history":  history,
		"context":  context,
	}
	if len(images) > 0 {
		if len(images) > 3 {
			images = images[:3]
		}
		if strings.TrimSpace(imagePurpose) == "" {
			imagePurpose = "other"
		}
		body["images"] = images
		body["image_purpose"] = imagePurpose
		if note := strings.TrimSpace(imagePurposeNote); note != "" {
			body["image_purpose_note"] = note
		}
	}
	if len(mentions) > 0 {
		seen := map[string]bool{}
		clean := make([]string, 0, len(mentions))
		for _, id := range mentions {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] || len(clean) >= 10 {
				continue
			}
			seen[id] = true
			clean = append(clean, id)
		}
		if len(clean) > 0 {
			body["mentions"] = clean
		}
	}
	if len(attachments) > 0 {
		clean := make([]cosChatAttachmentIn, 0, len(attachments))
		for _, at := range attachments {
			name := strings.TrimSpace(at.Filename)
			b64 := strings.TrimSpace(at.ContentBase64)
			if name == "" || b64 == "" {
				continue
			}
			clean = append(clean, cosChatAttachmentIn{Filename: name, ContentBase64: b64})
			if len(clean) >= 3 {
				break
			}
		}
		if len(clean) > 0 {
			body["attachments"] = clean
		}
	}
	if s := strings.TrimSpace(model); s != "" {
		body["model"] = s
	}
	if deep {
		body["deep"] = true
	}
	raw, _ := json.Marshal(body)
	if ctx == nil {
		ctx = contextpkgBackground()
	}
	resp, err := c.doChatStreamContext(ctx, fmt.Sprintf("/v1/tenants/%s/chat/stream", tenant), raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, cosChatStreamHTTPError(resp)
	}

	emit := func(ev cosChatStreamEvent) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	var acc strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, cosChatStreamScanInitial), cosChatStreamScanMax)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue // 注释/心跳/event: 行与空行都不是 data 事件
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var env cosChatStreamEnvelope
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			continue // 坏 JSON 行忽略，不打断整条流
		}
		switch env.Type {
		case "status":
			emit(cosChatStreamEvent{Type: "status", Text: env.Text})
		case "turn":
			emit(cosChatStreamEvent{Type: "turn", TurnID: env.TurnID, Status: env.Status})
		case "tool":
			emit(cosChatStreamEvent{
				Type:   "tool",
				Tool:   env.Tool,
				Args:   cosChatStreamArgs(env.Args),
				Chars:  cosChatStreamInt(env.Chars),
				Result: cosChatStreamString(env.Result),
			})
		case "delta":
			acc.WriteString(env.Text)
			emit(cosChatStreamEvent{Type: "delta", Text: env.Text})
		case "view":
			emit(cosChatStreamEvent{Type: "view", View: cosChatStreamObject(env.View)})
		case "item":
			emit(cosChatStreamEvent{Type: "item", Item: cosChatStreamObject(env.Item)})
		case "card":
			emit(cosChatStreamEvent{Type: "card", Card: cosChatStreamObject(env.Card)})
		case "done":
			out, err := cosChatStreamDone(env.Response)
			if err != nil {
				return nil, err
			}
			emit(cosChatStreamEvent{Type: "done", Response: out})
			return out, nil
		case "cancelled":
			emit(cosChatStreamEvent{Type: "cancelled", TurnID: env.TurnID, Status: env.Status})
			return nil, errCosChatCancelled
		case "error":
			emit(cosChatStreamEvent{Type: "error", Code: env.Code, Title: env.Title, Detail: env.Detail})
			return nil, errors.New(cosChatStreamErrText(env.Code, env.Title, env.Detail))
		default:
			// 未知事件忽略（向前兼容）。
		}
	}

	if ctx.Err() != nil {
		return nil, errCosChatCancelled
	}
	scanErr := scanner.Err()
	if ctx.Err() != nil {
		return nil, errCosChatCancelled
	}
	partial := acc.String()
	if strings.TrimSpace(partial) != "" {
		// 有半截正文：保留回答，用 ErrorMessage 标明流未确认完成（err 返回 nil，便于调用方先渲染正文）。
		msg := "SSE 流提前结束，未收到 done（回答可能不完整）"
		if scanErr != nil {
			msg = fmt.Sprintf("SSE 流提前结束，未收到 done：%v（回答可能不完整）", scanErr)
		}
		return &cosAIChatResp{Answer: partial, ErrorMessage: msg}, nil
	}
	if scanErr != nil {
		return nil, fmt.Errorf("SSE 流提前结束，未收到 done：%w", scanErr)
	}
	return nil, errors.New("SSE 流提前结束，未收到 done")
}

// chatCancelTurn 调后端取消接口（幂等）：只停止自己发起的 turn；服务端会中止模型流并审计。
func (c *cosClient) chatCancelTurn(tenant, turnID string) (string, error) {
	if strings.TrimSpace(tenant) == "" || strings.TrimSpace(turnID) == "" {
		return "", fmt.Errorf("缺少租户或 turn")
	}
	resp, err := c.do("POST", fmt.Sprintf("/v1/tenants/%s/chat/stream/%s/cancel", tenant, turnID), []byte("{}"))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", cosErrf(resp.StatusCode, "停止失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil
	}
	return out.Status, nil
}

// cosChatStreamDone 解析 done.response；缺失或坏结构时明确报错而不是返回空回答。
func cosChatStreamDone(raw json.RawMessage) (*cosAIChatResp, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil, errors.New("SSE done 事件缺少 response")
	}
	var out cosAIChatResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("SSE done 事件 response 解析失败：%w", err)
	}
	return &out, nil
}

// cosChatStreamArgs 容错解析 tool.args：对象→map，null/缺省→nil，
// 其他 JSON 值（数组/字符串/数字）尽量放进 map（{"value": ...}；若字符串本身是 JSON 对象则解开）。
func cosChatStreamArgs(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		return m
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		var m2 map[string]any
		if json.Unmarshal([]byte(s), &m2) == nil {
			return m2
		}
	}
	return map[string]any{"value": v}
}

// cosChatStreamObject 解析 view/item/card 的 payload；坏对象返回 nil，不影响整条流。
func cosChatStreamObject(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

// cosChatStreamInt 解析 chars（正常是整数，偶发字符串/小数时尽量取值）。
func cosChatStreamInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return int(f)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v
		}
	}
	return 0
}

// cosChatStreamString 接字符串字段：null/缺省/非字符串都退化为空串，避免整条事件解坏。
func cosChatStreamString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return trimmed
}

// cosChatStreamErrText 把 error 事件的 code/title/detail 转成清晰中文：
// 已知 code 给人话，同时尽量保留三者（不吞关键信息）。
func cosChatStreamErrText(code, title, detail string) string {
	code = strings.TrimSpace(code)
	title = strings.TrimSpace(title)
	detail = strings.TrimSpace(detail)
	var base string
	switch code {
	case "MODEL_NOT_CONFIGURED":
		base = "本租户还没配置模型 key（MODEL_NOT_CONFIGURED），暂时不能问 AI"
	case "AI_DISABLED":
		base = "AI 功能已关闭（AI_DISABLED），请负责人到「工作区设置」重新开启"
	case "CHAT_STREAM_ERROR":
		base = "AI 回答过程中出错（CHAT_STREAM_ERROR）"
	default:
		base = "AI 回答失败"
		if code != "" {
			base += "（" + code + "）"
		}
	}
	extras := make([]string, 0, 3)
	if title != "" && !strings.Contains(base, title) {
		extras = append(extras, title)
	}
	if detail != "" && !strings.Contains(base, detail) {
		extras = append(extras, detail)
	}
	if code != "" && !strings.Contains(base, code) {
		extras = append(extras, code)
	}
	if len(extras) > 0 {
		base += "：" + strings.Join(extras, "；")
	}
	return base
}

// cosChatStreamHTTPError 读取有限错误 body 并给中文可读错误（带 HTTP 状态码，走 cosErrf）。
func cosChatStreamHTTPError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, cosChatStreamErrBody))
	raw := strings.TrimSpace(string(b))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	code := cosChatStreamAnyString(m["code"])
	title := cosChatStreamAnyString(m["title"])
	detail := ""
	if d, ok := m["detail"]; ok {
		switch v := d.(type) {
		case string:
			detail = strings.TrimSpace(v)
		case map[string]any:
			if x, ok := v["detail"]; ok {
				detail = cosChatStreamAnyString(x)
			}
			if x, ok := v["code"]; ok && code == "" {
				code = cosChatStreamAnyString(x)
			}
			if x, ok := v["title"]; ok && title == "" {
				title = cosChatStreamAnyString(x)
			}
		default:
			if v != nil {
				detail = cosChatStreamAnyString(v)
			}
		}
	}
	if title == "" {
		title = cosChatStreamAnyString(m["title"])
	}
	if code == "" {
		switch {
		case strings.Contains(raw, "MODEL_NOT_CONFIGURED"):
			code = "MODEL_NOT_CONFIGURED"
		case strings.Contains(raw, "AI_DISABLED"):
			code = "AI_DISABLED"
		}
	}
	if code == "" && title == "" && detail == "" && raw != "" {
		detail = cosChatStreamClip(raw, 600)
	}
	// 汇总关键信息（code/title/detail），避免 403/429/409 只显示「失败」。
	parts := make([]string, 0, 3)
	if code != "" {
		parts = append(parts, code)
	}
	if title != "" && !strings.Contains(detail, title) {
		parts = append(parts, title)
	}
	if detail != "" {
		parts = append(parts, detail)
	}
	if len(parts) == 0 {
		parts = append(parts, "响应为空")
	}
	desc := strings.Join(parts, " · ")

	if code == "MODEL_NOT_CONFIGURED" || code == "AI_DISABLED" {
		return cosErrf(resp.StatusCode, "%s", cosChatStreamErrText(code, title, detail))
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return cosErrf(resp.StatusCode, "模型预算/额度已用完（HTTP 429）：%s", desc)
	case http.StatusForbidden:
		return cosErrf(resp.StatusCode, "没有权限使用 AI 助手（HTTP 403）：%s", desc)
	case http.StatusUnauthorized:
		return cosErrf(resp.StatusCode, "登录已失效（HTTP 401），请重新登录 COS：%s", desc)
	case http.StatusConflict:
		return cosErrf(resp.StatusCode, "AI 助手当前不可用（HTTP 409）：%s", desc)
	default:
		return cosErrf(resp.StatusCode, "AI 回答失败（HTTP %d）：%s", resp.StatusCode, desc)
	}
}

func cosChatStreamAnyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", x))
	}
}

func cosChatStreamClip(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
