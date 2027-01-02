package app

// 工作台聊天线程本地持久化（D9：Bot Home Chat 是持久线程，重启/切租户/切岗位可恢复）。
//
// 只落本地 JSON：~/.alma-cos-workbench-threads.json（0600），不存 cookie/token/密钥。
// 文件结构：{version, threads: {"租户|账号|岗位|home": {updated_at, messages: [...]}}}
// 说明：
//   - 账号优先取 client.userID（/auth/me user.id），拿不到时用 email 兜底，再拿不到用 "anon"；
//     兜底场景仍按「租户+岗位」隔离，但同租户同岗位的不同匿名账号无法互相区分（见限制）。
//   - 运行时 wb.chat 仍保持 map[岗位 key][]消息；加载时按当前 tenant+user 把该身份下所有岗位线程
//     填回去，切租户/切账号会先按旧身份存盘再清空，绝不把 A 租户/账号的消息写给 B。
//   - 每线程最多保留最近 cosWBThreadsMaxMessages 条；线程总数上限 cosWBThreadsMaxThreads；
//     文件总大小上限 cosWBThreadsMaxFileBytes；写入前裁剪，超出淘汰最久未更新的线程/最旧消息。
//   - 仅持久化可渲染字段（role_key/role/text/model/trace_id/tools/items/cards）；
//     显式剥离 SSE view 瞬时载荷、流式空占位、错误提示等临时状态。
//   - 坏文件/权限失败不崩溃：接口返回空结果或错误并记录包级 lastErr，由调用方忽略。
//   - 并发安全：所有读写经包级 mutex；写入用「临时文件+rename」原子替换，权限 0600。
//   - go test 默认禁用落盘（检测 test.v flag），现有测试即使用临时租户/账号也不会写真实 home；
//     新测试通过 cosWBThreadsPathOverride 或 cosWBThreadsHomeDir 注入临时目录。

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// cosWBThreadsStoreVersion 当前文件格式版本；版本不匹配按损坏处理（不崩溃、不误读）。
	cosWBThreadsStoreVersion = 1
	// cosWBThreadsHomeThread 工作台首页线程的线程 key（预留以后多线程）。
	cosWBThreadsHomeThread = "home"
	// cosWBThreadsMaxMessages 单线程最多保留的最近消息条数（更早的淘汰）。
	cosWBThreadsMaxMessages = 100
	// cosWBThreadsMaxThreads 文件最多保留的线程数（超出按 updated_at 淘汰最旧）。
	cosWBThreadsMaxThreads = 50
	// cosWBThreadsMaxFileBytes 线程文件总大小上限（1 MiB）；写入前裁剪消息/淘汰旧线程。
	cosWBThreadsMaxFileBytes = 1 << 20
	// cosWBThreadsMaxMsgTextBytes 单条消息正文上限（64 KiB）；超出截断并标注，避免单条大报文撑爆文件。
	cosWBThreadsMaxMsgTextBytes = 64 << 10
	// 单条工具返回入库上限：后端已截到 8000 字并带截断标记，这里再兜底 8200 字。
	cosWBThreadsMaxToolResultRunes = 8200
	// cosWBThreadsFileName 本地线程文件名（位于用户 home 下；不存 cookie/token）。
	cosWBThreadsFileName = ".alma-cos-workbench-threads.json"
	// Web（WASM）没有可写的 $HOME：同一份线程 JSON 改存 localStorage 的这个前缀键下。
	cosWBThreadsWebPref = "cos-workbench-threads.json"
)

var (
	// cosWBThreadsPathOverride 测试注入的完整文件路径；非空时优先于默认 home 路径。
	cosWBThreadsPathOverride string
	// cosWBThreadsHomeDir 可注入的 home 解析（测试不依赖真实 home）；默认 os.UserHomeDir。
	cosWBThreadsHomeDir = os.UserHomeDir
	// cosWBThreadsNow 可注入时钟（测试线程淘汰顺序）；默认 time.Now。
	cosWBThreadsNow = time.Now
	// cosWBThreadsMu 保护文件读写与 lastErr（运行时消息 map 仍由 UI 线程访问）。
	cosWBThreadsMu sync.Mutex
	// cosWBThreadsLastErr 最近一次读写错误（坏文件/权限失败只记这里，不崩溃）。
	cosWBThreadsLastErr error

	// Web 版（wasm）线程存储：默认走 webPrefRead/Write（localStorage）；桌面保持文件。
	// 变量可在测试里替换为内存读写，覆盖 Web 分支（go test 本身不是 wasm 构建）。
	cosWBThreadsWebMode  = webBuild
	cosWBThreadsWebRead  = func() ([]byte, bool) { return webPrefRead(cosWBThreadsWebPref) }
	cosWBThreadsWebWrite = func(b []byte) bool { return webPrefWrite(cosWBThreadsWebPref, b) }
)

// cosWBStoredMsg 持久化消息结构：只存可渲染/可恢复字段，带显式 JSON 字段名。
// 不包含 cosWorkChatMsg.View（SSE 瞬时协议载荷，可能较大）及任何临时状态。
type cosWBStoredMsg struct {
	RoleKey       string                  `json:"role_key,omitempty"`
	Role          string                  `json:"role"`
	Text          string                  `json:"text,omitempty"`
	Model         string                  `json:"model,omitempty"`
	TraceID       string                  `json:"trace_id,omitempty"`
	Tools         []cosAIToolTrace        `json:"tools,omitempty"`
	ToolCalls     []cosWBToolCall         `json:"tool_calls,omitempty"`
	Items         []cosWorkStructuredItem `json:"items,omitempty"`
	Cards         []cosWorkStructuredCard `json:"cards,omitempty"`
	Choices       []cosAIChoice           `json:"choices,omitempty"`
	Usage         *cosAIUsage             `json:"usage,omitempty"`
	Deep          bool                    `json:"deep,omitempty"`
	Approvals     []cosAIApproval         `json:"approvals,omitempty"`
	Mentions      *cosChatMentions        `json:"mentions,omitempty"`
	StartedAt     int64                   `json:"started_at,omitempty"`
	WorkedSeconds int                     `json:"worked_seconds,omitempty"`
	Failed        bool                    `json:"failed,omitempty"`
	Cancelled     bool                    `json:"cancelled,omitempty"`
	Retried       bool                    `json:"retried,omitempty"`
	Quote         *cosWBChatQuote         `json:"quote,omitempty"`
	SentAt        int64                   `json:"sent_at,omitempty"`
	Images        []cosWBChatImage        `json:"images,omitempty"`      // 已发送图片的小预览（≤3；原图不落盘）
	Attachments   []cosWBChatAttachment   `json:"attachments,omitempty"` // PDF/Excel 元数据（不存正文/base64）
	// 贴图卸货确认：用户消息图片分类 + 助手消息确认状态/回执（全部是真实分类/结果，不含密钥）。
	ImagePurpose string              `json:"image_purpose,omitempty"`
	Unload       *cosWBUnloadConfirm `json:"unload,omitempty"`
}

// cosWBStoredThread 单个岗位线程（键已包含租户+账号+岗位+线程 key）。
type cosWBStoredThread struct {
	UpdatedAt int64            `json:"updated_at"` // UTC 毫秒时间戳，淘汰最旧线程用
	Messages  []cosWBStoredMsg `json:"messages"`
}

// cosWBThreadsFile 线程文件根结构。
type cosWBThreadsFile struct {
	Version int                          `json:"version"`
	Threads map[string]cosWBStoredThread `json:"threads"`
}

// ---- 路径与开关 ----

// cosWBThreadsDefaultFilePath 默认文件路径（不检测测试环境；测试可直接验证 home 注入）。
func cosWBThreadsDefaultFilePath() string {
	home, err := cosWBThreadsHomeDir()
	if err != nil {
		return ""
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return ""
	}
	return filepath.Join(home, cosWBThreadsFileName)
}

// cosWBThreadsFilePath 实际使用的文件路径；返回空串表示禁用落盘：
//   - 显式注入 cosWBThreadsPathOverride 优先；
//   - go test 进程（注册了 test.v flag）默认禁用，避免现有测试污染用户真实 home；
//     新测试需显式注入临时路径或 home；
//   - 桌面应用运行时（无 test.v flag）走 ~/.alma-cos-workbench-threads.json。
func cosWBThreadsFilePath() string {
	if p := strings.TrimSpace(cosWBThreadsPathOverride); p != "" {
		return p
	}
	if flag.Lookup("test.v") != nil {
		return ""
	}
	return cosWBThreadsDefaultFilePath()
}

// cosWBThreadsUsesWebStore Web 版且未注入文件路径时，线程 JSON 存 localStorage。
func cosWBThreadsUsesWebStore() bool {
	return cosWBThreadsWebMode && strings.TrimSpace(cosWBThreadsPathOverride) == ""
}

// ---- 键与上下文 ----

// cosWBThreadKeyPart 转义键片段里的分隔符/转义符，中文保持可读；trim 去首尾空白。
func cosWBThreadKeyPart(v string) string {
	v = strings.TrimSpace(v)
	v = strings.ReplaceAll(v, "%", "%25")
	v = strings.ReplaceAll(v, "|", "%7C")
	return v
}

// cosWBThreadKey 生成线程键：租户ID|账号ID|岗位 key|线程 key（默认 home）。
func cosWBThreadKey(tenant, user, role, thread string) string {
	return cosWBThreadKeyPart(tenant) + "|" + cosWBThreadKeyPart(user) + "|" +
		cosWBThreadKeyPart(role) + "|" + cosWBThreadKeyPart(thread)
}

// cosWBThreadKeySplit 拆回键片段（与 cosWBThreadKeyPart 的转义逆序：先 %7C 再 %25）。
func cosWBThreadKeySplit(key string) (tenant, user, role, thread string, ok bool) {
	parts := strings.Split(key, "|")
	if len(parts) != 4 {
		return "", "", "", "", false
	}
	unescape := func(s string) string {
		s = strings.ReplaceAll(s, "%7C", "|")
		s = strings.ReplaceAll(s, "%25", "%")
		return s
	}
	return unescape(parts[0]), unescape(parts[1]), unescape(parts[2]), unescape(parts[3]), true
}

// cosWBThreadsAccount 账号标识：优先 /auth/me user.id，其次 email，最后 "anon"。
// 没有稳定 userID 时仍保留租户+岗位隔离，但同租户同岗位的匿名账号无法区分（限制如实记录）。
func cosWBThreadsAccount(userID, email string) string {
	if v := strings.TrimSpace(userID); v != "" {
		return v
	}
	if v := strings.TrimSpace(email); v != "" {
		return v
	}
	return "anon"
}

// cosWBThreadsThreadKeyForSession 存储层的线程 key：空 = 既有 home；非空 = 来源会话
// （加 session: 前缀，避免和岗位主会话 "home" 冲突；ID 内的 | % 由 cosWBThreadKeyPart 转义）。
func cosWBThreadsThreadKeyForSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return cosWBThreadsHomeThread
	}
	return "session:" + sessionID
}

// cosWBThreadsEnsure 在首次知道/变化租户+账号+会话时同步运行时线程：
//   - 身份变化（切租户/切账号）：旧身份线程先按旧身份存盘，清空 wb.chat，再加载新身份线程；
//   - 会话变化（主会话 ↔ 来源会话，或来源会话之间）：旧会话先按旧 threadSession 存盘，
//     清空 wb.chat，再加载目标会话（会话之间消息、历史、引用互不串）；
//   - 首次绑定且 wb.chat 已有内存消息（测试/历史行为）时不清空，只补空岗位线程；
//     但直接进入非空来源会话时不沿用旧内存消息，避免把主会话内容混进来源会话。
func cosWBThreadsEnsure(s *cosPanel, wb *cosWBState) {
	if s == nil || s.client == nil || wb == nil {
		return
	}
	tenant, _ := s.client.tenantInfo()
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return
	}
	uid, email, _, _, _ := s.client.myIdentity()
	user := cosWBThreadsAccount(uid, email)
	sess := strings.TrimSpace(wb.sessionID)
	if wb.threadTenant == tenant && wb.threadUser == user && wb.threadSession == sess {
		return
	}
	oldTenant, oldUser, oldSession := wb.threadTenant, wb.threadUser, wb.threadSession
	identityChanged := (oldTenant != "" || oldUser != "") && (oldTenant != tenant || oldUser != user)
	if oldTenant != "" || oldUser != "" {
		// 切租户/账号/会话：旧消息只能写回旧身份+旧会话，绝不写到新身份/新会话下。
		cosWBThreadsSaveForSession(wb, oldTenant, oldUser, oldSession)
		if identityChanged {
			// 换账号/租户时待发草稿不能跟着走：先按旧身份写回本机草稿文件，再清空内存池，
			// 随后按新身份从本机草稿文件载入（切回旧身份还能恢复文字/引用/@）。
			cosWBDraftStore(wb, cosWBChatRoleKey(s), oldSession)
			cosWBDraftsSaveAllFor(wb, oldTenant, oldUser)
			wb.drafts = map[string]cosWBDraft{}
			wb.input = ""
			wb.pendingMentions = nil
			wb.notice = nil
			wb.draftLostAttach, wb.draftUnsaved = false, false
			wb.stopThenSend, wb.stopThenSendRole = false, ""
		}
		wb.chat = map[string][]cosWorkChatMsg{}
		// 待发图片/附件同样属于旧身份旧会话，切走即清空，避免下一轮误发到新身份。
		wb.images, wb.imageNames, wb.imageThumbs = nil, nil, nil
		wb.imagePurpose = ""
		wb.attachments = nil
		wb.attachErr = ""
		wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	} else if sess != "" && oldSession != sess {
		wb.chat = map[string][]cosWorkChatMsg{}
		wb.images, wb.imageNames, wb.imageThumbs = nil, nil, nil
		wb.imagePurpose = ""
		wb.attachments = nil
		wb.attachErr = ""
		wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
		wb.stopThenSend, wb.stopThenSendRole = false, ""
	}
	wb.threadTenant, wb.threadUser, wb.threadSession = tenant, user, sess
	// 首次绑定身份或切身份时，把本机草稿文件里该身份的草稿槽载入内存池；
	// 内存已有同槽草稿则保留内存值（不覆盖刚输入的内容）。
	if identityChanged || (oldTenant == "" && oldUser == "") {
		if loaded := cosWBDraftLoadIdentity(tenant, user); len(loaded) > 0 {
			if wb.drafts == nil {
				wb.drafts = map[string]cosWBDraft{}
			}
			for k, v := range loaded {
				if _, exists := wb.drafts[k]; !exists {
					wb.drafts[k] = v
				}
			}
		}
	}
	cosWBThreadsLoadIntoSession(wb, tenant, user, sess)
}

// cosWBThreadsLoadInto 把某身份下的所有岗位首页线程加载进运行时 map（只填空岗位，不覆盖已有内存）。
func cosWBThreadsLoadInto(wb *cosWBState, tenant, user string) {
	cosWBThreadsLoadIntoSession(wb, tenant, user, "")
}

// cosWBThreadsLoadIntoSession 把某身份下指定会话（空=岗位主会话）的所有岗位线程加载进
// 运行时 map（只填空岗位，不覆盖已有内存）。
func cosWBThreadsLoadIntoSession(wb *cosWBState, tenant, user, sessionID string) {
	if wb == nil {
		return
	}
	if wb.chat == nil {
		wb.chat = map[string][]cosWorkChatMsg{}
	}
	loaded := cosWBThreadsStoreLoadSession(tenant, user, sessionID)
	for role, msgs := range loaded {
		if len(wb.chat[role]) == 0 {
			wb.chat[role] = msgs
		}
	}
}

// cosWBThreadsSavePanel 按当前 client 的租户+账号保存运行时所有岗位线程。
func cosWBThreadsSavePanel(s *cosPanel, wb *cosWBState) {
	if s == nil || s.client == nil || wb == nil {
		return
	}
	tenant, _ := s.client.tenantInfo()
	uid, email, _, _, _ := s.client.myIdentity()
	cosWBThreadsSaveFor(wb, tenant, cosWBThreadsAccount(uid, email))
}

// cosWBThreadsSaveFor 按指定身份保存运行时所有岗位线程（旧身份存盘时用，避免误写新租户）。
func cosWBThreadsSaveFor(wb *cosWBState, tenant, user string) {
	sessionID := ""
	if wb != nil {
		sessionID = wb.sessionID
	}
	cosWBThreadsSaveForSession(wb, tenant, user, sessionID)
}

// cosWBThreadsSaveForSession 按指定身份+会话保存运行时所有岗位线程。切会话/切身份前
// 必须显式传旧的 threadSession，避免把旧会话消息写进刚切到的新会话。
func cosWBThreadsSaveForSession(wb *cosWBState, tenant, user, sessionID string) {
	if wb == nil {
		return
	}
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return
	}
	byRole := make(map[string][]cosWorkChatMsg, len(wb.chat))
	for role, msgs := range wb.chat {
		if strings.TrimSpace(role) == "" {
			continue
		}
		byRole[role] = msgs
	}
	if len(byRole) == 0 {
		return
	}
	_ = cosWBThreadsStoreSaveManySession(tenant, user, sessionID, byRole)
}

// ---- 消息转换：白名单字段 + 裁剪瞬时/大 payload ----

// cosWBTruncateUTF8 按字节上限截断字符串，保证不切坏 UTF-8 字符，并追加截断标记。
func cosWBTruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…（已截断）"
}

// cosWBMsgToStored 运行时消息 → 持久化消息；返回 false 表示瞬时/无效消息不落盘。
func cosWBMsgToStored(m cosWorkChatMsg) (cosWBStoredMsg, bool) {
	role := strings.TrimSpace(m.Role)
	if role != "user" && role != "assistant" {
		return cosWBStoredMsg{}, false
	}
	text := m.Text
	if len(text) > cosWBThreadsMaxMsgTextBytes {
		text = cosWBTruncateUTF8(text, cosWBThreadsMaxMsgTextBytes)
	}
	// 助手流式空占位（无正文、无结构化内容）是瞬时状态，不落盘。
	if role == "assistant" && strings.TrimSpace(text) == "" && len(m.Items) == 0 && len(m.Cards) == 0 &&
		len(m.Tools) == 0 && len(m.ToolCalls) == 0 && len(m.Choices) == 0 && len(m.Approvals) == 0 && !m.Cancelled && m.Unload == nil {
		return cosWBStoredMsg{}, false
	}
	if role == "user" && strings.TrimSpace(text) == "" && len(m.Images) == 0 && len(m.Attachments) == 0 {
		return cosWBStoredMsg{}, false
	}
	out := cosWBStoredMsg{
		RoleKey:       m.RoleKey,
		Role:          role,
		Text:          text,
		Model:         m.Model,
		TraceID:       m.TraceID,
		StartedAt:     m.StartedAt,
		WorkedSeconds: m.WorkedSeconds,
		Failed:        m.Failed,
		Cancelled:     m.Cancelled,
		Retried:       m.Retried,
		Mentions:      cosWBCloneChatMentions(m.Mentions),
		SentAt:        m.SentAt,
		ImagePurpose:  cosWBNormalizeImageChoice(m.ImagePurpose),
	}
	if m.Quote != nil {
		q := *m.Quote
		out.Quote = &q // 深拷贝：线程数据不与运行时共用指针
	}
	// 深拷贝切片，避免持久化数据与运行时状态共享底层数组。
	if len(m.Tools) > 0 {
		out.Tools = append([]cosAIToolTrace(nil), m.Tools...)
	}
	if len(m.ToolCalls) > 0 {
		calls := make([]cosWBToolCall, len(m.ToolCalls))
		for i, c := range m.ToolCalls {
			calls[i] = c
			if c.Result != "" {
				calls[i].Result = cosChatStreamClip(c.Result, cosWBThreadsMaxToolResultRunes)
			}
		}
		out.ToolCalls = calls
	}
	if len(m.Items) > 0 {
		out.Items = append([]cosWorkStructuredItem(nil), m.Items...)
	}
	if len(m.Cards) > 0 {
		out.Cards = append([]cosWorkStructuredCard(nil), m.Cards...)
	}
	if len(m.Choices) > 0 {
		out.Choices = append([]cosAIChoice(nil), m.Choices...)
	}
	if m.Usage != nil {
		u := *m.Usage
		out.Usage = &u
	}
	out.Deep = m.Deep
	if len(m.Approvals) > 0 {
		aps := make([]cosAIApproval, len(m.Approvals))
		for i, ap := range m.Approvals {
			aps[i] = ap
			if ap.Payload != nil {
				payload := make(map[string]any, len(ap.Payload))
				for k, v := range ap.Payload {
					payload[k] = v
				}
				aps[i].Payload = payload
			}
		}
		out.Approvals = aps
	}
	if len(m.Images) > 0 {
		imgs := make([]cosWBChatImage, 0, min(len(m.Images), cosWBMaxImages))
		for _, im := range m.Images {
			if len(imgs) >= cosWBMaxImages {
				break
			}
			// 防御坏/超长预览：单条预览上限 256 KiB，超过不落盘（原图仍已发给后端）。
			if len(im.Preview) > 256<<10 {
				continue
			}
			imgs = append(imgs, im)
		}
		out.Images = imgs
	}
	if len(m.Attachments) > 0 {
		out.Attachments = append([]cosWBChatAttachment(nil), m.Attachments...)
	}
	if m.Unload != nil {
		un := *m.Unload
		if len(m.Unload.Candidates) > 0 {
			un.Candidates = append([]cosWBUnloadCandidate(nil), m.Unload.Candidates...)
		}
		if len(m.Unload.TaskNos) > 0 {
			un.TaskNos = append([]string(nil), m.Unload.TaskNos...)
		}
		out.Unload = &un
	}
	// m.View 为 SSE 瞬时协议载荷，显式丢弃不落盘。
	return out, true
}

// cosWBRuntimeToStored 转换一批消息，并只保留最近 N 条。
func cosWBRuntimeToStored(msgs []cosWorkChatMsg) []cosWBStoredMsg {
	out := make([]cosWBStoredMsg, 0, len(msgs))
	for _, m := range msgs {
		if sm, ok := cosWBMsgToStored(m); ok {
			out = append(out, sm)
		}
	}
	if len(out) > cosWBThreadsMaxMessages {
		out = out[len(out)-cosWBThreadsMaxMessages:]
	}
	return out
}

// cosWBStoredToRuntime 持久化消息 → 运行时消息（View 不持久化，恢复后为空）。
func cosWBStoredToRuntime(msgs []cosWBStoredMsg) []cosWorkChatMsg {
	out := make([]cosWorkChatMsg, 0, len(msgs))
	for _, m := range msgs {
		role := strings.TrimSpace(m.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		cm := cosWorkChatMsg{
			RoleKey:       m.RoleKey,
			Role:          role,
			Text:          m.Text,
			Model:         m.Model,
			TraceID:       m.TraceID,
			StartedAt:     m.StartedAt,
			WorkedSeconds: m.WorkedSeconds,
			Failed:        m.Failed,
			Cancelled:     m.Cancelled,
			Retried:       m.Retried,
			Mentions:      cosWBCloneChatMentions(m.Mentions),
			SentAt:        m.SentAt,
			ImagePurpose:  cosWBNormalizeImageChoice(m.ImagePurpose),
		}
		if m.Quote != nil {
			q := *m.Quote
			cm.Quote = &q
		}
		if len(m.Tools) > 0 {
			cm.Tools = append([]cosAIToolTrace(nil), m.Tools...)
		}
		if len(m.ToolCalls) > 0 {
			cm.ToolCalls = append([]cosWBToolCall(nil), m.ToolCalls...)
		}
		if len(m.Items) > 0 {
			cm.Items = append([]cosWorkStructuredItem(nil), m.Items...)
		}
		if len(m.Cards) > 0 {
			cm.Cards = append([]cosWorkStructuredCard(nil), m.Cards...)
		}
		if len(m.Choices) > 0 {
			cm.Choices = append([]cosAIChoice(nil), m.Choices...)
		}
		if m.Usage != nil {
			u := *m.Usage
			cm.Usage = &u
		}
		cm.Deep = m.Deep
		if len(m.Approvals) > 0 {
			cm.Approvals = append([]cosAIApproval(nil), m.Approvals...)
		}
		if len(m.Images) > 0 {
			cm.Images = append([]cosWBChatImage(nil), m.Images...)
			cm.imageViews = cosWBChatImageViews(cm.Images)
		}
		if len(m.Attachments) > 0 {
			cm.Attachments = append([]cosWBChatAttachment(nil), m.Attachments...)
		}
		if m.Unload != nil {
			un := *m.Unload
			if len(m.Unload.Candidates) > 0 {
				un.Candidates = append([]cosWBUnloadCandidate(nil), m.Unload.Candidates...)
			}
			if len(m.Unload.TaskNos) > 0 {
				un.TaskNos = append([]string(nil), m.Unload.TaskNos...)
			}
			cm.Unload = &un
		}
		out = append(out, cm)
	}
	if len(out) > cosWBThreadsMaxMessages {
		out = out[len(out)-cosWBThreadsMaxMessages:]
	}
	return out
}

// ---- 文件读写（内部，调用方需持有 cosWBThreadsMu） ----

func cosWBThreadsEmptyFile() *cosWBThreadsFile {
	return &cosWBThreadsFile{
		Version: cosWBThreadsStoreVersion,
		Threads: map[string]cosWBStoredThread{},
	}
}

// cosWBThreadsReadLocked 读文件；不存在视为空；坏 JSON/版本不支持/读取失败返回错误。
func cosWBThreadsReadLocked() (*cosWBThreadsFile, error) {
	var b []byte
	if cosWBThreadsUsesWebStore() {
		b, _ = cosWBThreadsWebRead()
		if len(strings.TrimSpace(string(b))) == 0 {
			return cosWBThreadsEmptyFile(), nil
		}
	} else {
		p := cosWBThreadsFilePath()
		if p == "" {
			return cosWBThreadsEmptyFile(), nil
		}
		var err error
		b, err = os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				return cosWBThreadsEmptyFile(), nil
			}
			return nil, err
		}
	}
	if strings.TrimSpace(string(b)) == "" {
		return nil, errCosWBThreads("线程文件为空")
	}
	var f cosWBThreadsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Version != cosWBThreadsStoreVersion {
		return nil, errCosWBThreads("不支持的线程文件版本")
	}
	if f.Threads == nil {
		f.Threads = map[string]cosWBStoredThread{}
	}
	return &f, nil
}

// errCosWBThreads 简单错误包装（仅用于 lastErr 诊断，不暴露给 UI）。
type cosWBThreadsError struct{ msg string }

func (e *cosWBThreadsError) Error() string { return e.msg }

func errCosWBThreads(msg string) error { return &cosWBThreadsError{msg: msg} }

// ---- 对外存储 API（测试直接调用；工作台 hook 经过上方 Ensure/Save 包装） ----

// cosWBThreadsStoreLoad 读取某租户+账号+岗位+线程的最近消息；坏文件/不存在返回 nil。
func cosWBThreadsStoreLoad(tenant, user, role, thread string) []cosWorkChatMsg {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	f, err := cosWBThreadsReadLocked()
	if err != nil {
		cosWBThreadsLastErr = err
		return nil
	}
	cosWBThreadsLastErr = nil
	st, ok := f.Threads[cosWBThreadKey(tenant, user, role, thread)]
	if !ok {
		return nil
	}
	msgs := cosWBStoredToRuntime(st.Messages)
	if len(msgs) == 0 {
		return nil
	}
	return msgs
}

// cosWBThreadsStoreLoadThread 读取某租户+账号下某线程键的所有岗位消息（按岗位 key 返回）。
func cosWBThreadsStoreLoadThread(tenant, user, thread string) map[string][]cosWorkChatMsg {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	f, err := cosWBThreadsReadLocked()
	if err != nil {
		cosWBThreadsLastErr = err
		return nil
	}
	cosWBThreadsLastErr = nil
	tenant, user = strings.TrimSpace(tenant), strings.TrimSpace(user)
	out := map[string][]cosWorkChatMsg{}
	for key, st := range f.Threads {
		t, u, role, th, ok := cosWBThreadKeySplit(key)
		if !ok || role == "" || th != thread {
			continue
		}
		if strings.TrimSpace(t) != tenant || strings.TrimSpace(u) != user {
			continue
		}
		msgs := cosWBStoredToRuntime(st.Messages)
		if len(msgs) > 0 {
			out[role] = msgs
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cosWBThreadsStoreLoadHome 读取某租户+账号下所有岗位的首页线程（按岗位 key 返回）。
func cosWBThreadsStoreLoadHome(tenant, user string) map[string][]cosWorkChatMsg {
	return cosWBThreadsStoreLoadThread(tenant, user, cosWBThreadsHomeThread)
}

// cosWBThreadsStoreLoadSession 读取指定来源会话（空=岗位主会话）的所有岗位线程。
func cosWBThreadsStoreLoadSession(tenant, user, sessionID string) map[string][]cosWorkChatMsg {
	return cosWBThreadsStoreLoadThread(tenant, user, cosWBThreadsThreadKeyForSession(sessionID))
}

// cosWBLocalThreadInfo 本地自建会话（session:local:*）的列表项；标题取首条用户消息，不另存元数据。
type cosWBLocalThreadInfo struct {
	SessionID string
	Title     string
	UpdatedAt int64
	Messages  int
}

// cosWBThreadsListLocal 列出某租户+账号+岗位下的本地会话（仅 session:local:*；不含主会话与真实来源会话）。
// 按 UpdatedAt 倒序；只读当前文件，不写盘；坏文件/无文件返回空。
func cosWBThreadsListLocal(tenant, user, role string) []cosWBLocalThreadInfo {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	f, err := cosWBThreadsReadLocked()
	if err != nil || f == nil {
		return nil
	}
	tenant, user, role = strings.TrimSpace(tenant), strings.TrimSpace(user), strings.TrimSpace(role)
	out := make([]cosWBLocalThreadInfo, 0, 4)
	for key, th := range f.Threads {
		t, u, r, thread, ok := cosWBThreadKeySplit(key)
		if !ok || t != tenant || u != user || r != role {
			continue
		}
		if !strings.HasPrefix(thread, "session:local:") {
			continue
		}
		sid := strings.TrimPrefix(thread, "session:")
		title := "新会话"
		for _, m := range th.Messages {
			if m.Role == "user" && strings.TrimSpace(m.Text) != "" {
				title = cosChatStreamClip(strings.TrimSpace(strings.ReplaceAll(m.Text, "\n", " ")), 32)
				break
			}
		}
		out = append(out, cosWBLocalThreadInfo{
			SessionID: sid, Title: title, UpdatedAt: th.UpdatedAt, Messages: len(th.Messages),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// cosWBThreadSearchHit 一条本机已保存会话（岗位主会话或本地会话）的搜索命中。
type cosWBThreadSearchHit struct {
	Role      string
	SessionID string // "" = 岗位主会话；"local:..." = 本地会话
	Title     string
	Snippet   string
	UpdatedAt int64
	Messages  int
	hay       string // 小写全文（全部消息正文），只在内存匹配用，不落盘
}

// cosWBThreadsSearchSnapshot 读取某租户+账号本机已保存的会话快照（岗位主会话 + 本地会话）。
// 严格按租户+账号隔离；不读取其他账号/租户/设备，不访问服务端，也不纳入通知来源线程。
// 线程存储上限 50 个会话 / 每会话最近 100 条消息 / 1MiB，旧内容可能已被淘汰（UI 如实标注）。
func cosWBThreadsSearchSnapshot(tenant, user string) []cosWBThreadSearchHit {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	f, err := cosWBThreadsReadLocked()
	if err != nil || f == nil {
		return nil
	}
	tenant, user = strings.TrimSpace(tenant), strings.TrimSpace(user)
	if tenant == "" || user == "" {
		return nil
	}
	out := make([]cosWBThreadSearchHit, 0, 8)
	for key, th := range f.Threads {
		t, u, role, thread, ok := cosWBThreadKeySplit(key)
		if !ok || t != tenant || u != user {
			continue
		}
		sid := ""
		switch {
		case thread == cosWBThreadsHomeThread:
			sid = ""
		case strings.HasPrefix(thread, "session:local:"):
			sid = strings.TrimPrefix(thread, "session:")
		default:
			continue // 通知来源会话等真实来源线程只在对应通知里打开，不混进「本机会话」搜索
		}
		title := ""
		var b strings.Builder
		for _, m := range th.Messages {
			text := strings.TrimSpace(m.Text)
			if text == "" {
				continue
			}
			if title == "" && m.Role == "user" {
				title = cosChatStreamClip(strings.TrimSpace(strings.ReplaceAll(text, "\n", " ")), 32)
			}
			b.WriteString(strings.ToLower(text))
			b.WriteByte('\n')
		}
		hay := b.String()
		if hay == "" {
			continue
		}
		if title == "" {
			if sid == "" {
				title = "岗位主会话"
			} else {
				title = "新会话"
			}
		}
		out = append(out, cosWBThreadSearchHit{
			Role: role, SessionID: sid, Title: title, UpdatedAt: th.UpdatedAt,
			Messages: len(th.Messages), hay: hay,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// cosWBThreadSearchHits 在会话快照里按关键词过滤（多词 AND、大小写不敏感，匹配标题与消息正文）。
// query 为空 → 返回最近的 limit 条（limit<=0 不限）；非空 → 最多 limit 条并生成命中片段。
func cosWBThreadSearchHits(hits []cosWBThreadSearchHit, query string, limit int) []cosWBThreadSearchHit {
	q := strings.TrimSpace(query)
	if q == "" {
		if limit > 0 && len(hits) > limit {
			return hits[:limit]
		}
		return hits
	}
	term := strings.ToLower(strings.Fields(q)[0])
	out := make([]cosWBThreadSearchHit, 0, 4)
	for _, h := range hits {
		if !cosMatchText(q, h.hay) {
			continue
		}
		hh := h
		hh.Snippet = cosWBSnippetAround(h.hay, term, 44)
		out = append(out, hh)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// cosWBSnippetAround 取命中片段：找含关键词的一行，围绕命中位置截 maxRunes 个字符（前后加省略号）。
func cosWBSnippetAround(text, term string, maxRunes int) string {
	line := ""
	for _, ln := range strings.Split(text, "\n") {
		if term != "" && strings.Contains(ln, term) {
			line = strings.TrimSpace(ln)
			break
		}
	}
	if line == "" {
		line = strings.TrimSpace(text)
	}
	if maxRunes <= 0 {
		return strings.Join(strings.Fields(line), " ")
	}
	rs := []rune(line)
	if len(rs) <= maxRunes {
		return strings.Join(strings.Fields(line), " ")
	}
	start := 0
	if term != "" {
		if bi := strings.Index(line, term); bi >= 0 {
			start = len([]rune(line[:bi])) - maxRunes/3
		}
	}
	if start < 0 {
		start = 0
	}
	if start+maxRunes > len(rs) {
		start = len(rs) - maxRunes
	}
	out := strings.Join(strings.Fields(string(rs[start:start+maxRunes])), " ")
	if start > 0 {
		out = "…" + out
	}
	if start+maxRunes < len(rs) {
		out += "…"
	}
	return out
}

// cosWBThreadsStoreSaveMany 合并保存某租户+账号下多个岗位线程（读-改-写，其他身份线程保留）。
// 返回错误时调用方一般忽略（lastErr 已记录）；坏文件按空表重建。
func cosWBThreadsStoreSaveMany(tenant, user string, byRole map[string][]cosWorkChatMsg) error {
	return cosWBThreadsStoreSaveManySession(tenant, user, "", byRole)
}

// cosWBThreadsStoreSaveManySession 合并保存指定身份+来源会话的多个岗位线程；其它会话、
// 其它身份的线程保留不动。空 sessionID = 既有岗位主会话（home）。
func cosWBThreadsStoreSaveManySession(tenant, user, sessionID string, byRole map[string][]cosWorkChatMsg) error {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	p := cosWBThreadsFilePath()
	if !cosWBThreadsUsesWebStore() && p == "" {
		return nil
	}
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil
	}
	// 先转换，全部为空/纯瞬时占位时不动旧文件（避免把已有历史线程清掉）。
	storedByRole := make(map[string][]cosWBStoredMsg, len(byRole))
	for role, msgs := range byRole {
		if strings.TrimSpace(role) == "" {
			continue
		}
		stored := cosWBRuntimeToStored(msgs)
		if len(stored) == 0 {
			continue
		}
		storedByRole[role] = stored
	}
	if len(storedByRole) == 0 {
		return nil
	}
	f, err := cosWBThreadsReadLocked()
	if err != nil {
		// 坏文件/不可读：不崩溃，按空表重建（本地缓存可重建，旧内容丢失可接受）。
		cosWBThreadsLastErr = err
		f = cosWBThreadsEmptyFile()
	}
	now := cosWBThreadsNow().UTC().UnixMilli()
	thread := cosWBThreadsThreadKeyForSession(sessionID)
	for role, msgs := range storedByRole {
		key := cosWBThreadKey(tenant, user, role, thread)
		f.Threads[key] = cosWBStoredThread{UpdatedAt: now, Messages: msgs}
	}
	if err := cosWBThreadsWriteBudgetLocked(f, p); err != nil {
		cosWBThreadsLastErr = err
		return err
	}
	cosWBThreadsLastErr = nil
	return nil
}

// cosWBThreadsLastError 返回最近一次存储读写错误（测试/诊断用；成功读写后清空）。
func cosWBThreadsLastError() error {
	cosWBThreadsMu.Lock()
	defer cosWBThreadsMu.Unlock()
	return cosWBThreadsLastErr
}

// cosWBThreadsSortedKeys 按 updated_at 升序（最旧在前）返回线程键，时间相同用键字典序保证确定性。
func cosWBThreadsSortedKeys(f *cosWBThreadsFile) []string {
	keys := make([]string, 0, len(f.Threads))
	for k := range f.Threads {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := f.Threads[keys[i]], f.Threads[keys[j]]
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt < b.UpdatedAt
		}
		return keys[i] < keys[j]
	})
	return keys
}

// cosWBThreadsEvictToCount 线程数超过上限时淘汰最旧线程。
func cosWBThreadsEvictToCount(f *cosWBThreadsFile, max int) {
	if max <= 0 {
		return
	}
	for len(f.Threads) > max {
		keys := cosWBThreadsSortedKeys(f)
		if len(keys) == 0 {
			return
		}
		delete(f.Threads, keys[0])
	}
}

// cosWBThreadsTrimAndSortLocked 写入前先做每线程条数裁剪并淘汰空线程。
func cosWBThreadsTrimAndSortLocked(f *cosWBThreadsFile) {
	for key, st := range f.Threads {
		if len(st.Messages) > cosWBThreadsMaxMessages {
			st.Messages = st.Messages[len(st.Messages)-cosWBThreadsMaxMessages:]
		}
		if len(st.Messages) == 0 {
			delete(f.Threads, key)
			continue
		}
		f.Threads[key] = st
	}
}

// cosWBThreadsShrinkOnce 文件超总大小时做一次裁剪：先淘汰最旧线程（多线程时），
// 只剩一个线程时从最旧消息开始删，最后才裁剪单条消息的结构化字段/正文。
// 返回 false 表示无可再删。
func cosWBThreadsShrinkOnce(f *cosWBThreadsFile) bool {
	keys := cosWBThreadsSortedKeys(f)
	if len(keys) == 0 {
		return false
	}
	if len(keys) > 1 {
		delete(f.Threads, keys[0])
		return true
	}
	key := keys[0]
	st := f.Threads[key]
	if len(st.Messages) > 1 {
		st.Messages = st.Messages[1:]
		f.Threads[key] = st
		return true
	}
	if len(st.Messages) == 1 {
		m := st.Messages[0]
		switch {
		case len(m.Cards) > 0:
			m.Cards = m.Cards[1:]
		case len(m.Items) > 0:
			m.Items = m.Items[1:]
		case len(m.Tools) > 0:
			m.Tools = m.Tools[1:]
		case m.Text != "":
			r := []rune(m.Text)
			keep := len(r) / 2
			if keep <= 0 {
				m.Text = ""
			} else {
				m.Text = string(r[:keep]) + "…"
			}
		default:
			delete(f.Threads, key)
			return true
		}
		st.Messages[0] = m
		f.Threads[key] = st
		return true
	}
	delete(f.Threads, key)
	return true
}

// cosWBThreadsWriteBudgetLocked 裁剪到限额内并原子写入（临时文件+rename，0600）。
func cosWBThreadsWriteBudgetLocked(f *cosWBThreadsFile, path string) error {
	cosWBThreadsTrimAndSortLocked(f)
	cosWBThreadsEvictToCount(f, cosWBThreadsMaxThreads)
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	// 总大小上限：超出继续淘汰最旧线程/最旧消息直至满足（每步数据严格减少，不会死循环）。
	for len(data) > cosWBThreadsMaxFileBytes {
		if !cosWBThreadsShrinkOnce(f) {
			break
		}
		data, err = json.Marshal(f)
		if err != nil {
			return err
		}
	}
	if cosWBThreadsUsesWebStore() {
		if !cosWBThreadsWebWrite(data) {
			return errCosWBThreads("Web 本地存储写入失败")
		}
		return nil
	}
	return cosWBThreadsWriteFileAtomic(path, data)
}

// cosWBThreadsWriteFileAtomic 同目录写临时文件→chmod 0600→fsync→rename 原子替换。
func cosWBThreadsWriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".alma-cos-workbench-threads-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
