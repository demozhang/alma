package app

// 统一工作台（2026-12-30 / 创始人：旧岗位收件箱退回重做、取消个人/企业分区、参考 Orca UI）。
//
// 这一版把「岗位收件箱」从一个静态三栏大列表改成：
//   - 左侧栏（复用原生 COS 侧栏）变成岗位 Agent 列表 + 所有功能区入口，不再区分个人/企业；
//   - 主区 = 当前岗位 Agent 会话（真实 work-inbox 摘要 + 紧凑 Needs you 行 + 可真实提问的输入框）；
//   - 右区 = 待办（默认只露 5 条，可展开；等待中/今日完成折叠）+ 当前事项详情与既有动作。
//
// 数据与动作仍走既有接口：GET /work-inbox、POST /chat；动作走 cosWIDo（确认卡/流程/委托）。
// 没有新写口、不代批 L2、不改源端；R5 不进收件箱。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosWBListLimit = 5

type cosWorkChatMsg struct {
	RoleKey string
	Role    string // user / assistant
	Text    string
	Model   string
	TraceID string
	Tools   []cosAIToolTrace
	// SSE tool 事件的原始调用（tool/args/chars）：done 的 tool_trace 没有 args，
	// 单独保留一份用于折叠展开显示参数与字符数。
	ToolCalls []cosWBToolCall
	// 通用工作台协议（SSE view/item/card）：真实收件箱派生，结构化呈现，不再让模型编。
	View  map[string]any
	Items []cosWorkStructuredItem
	Cards []cosWorkStructuredCard
	// 第1增量：后端 /chat 已返回、工作台此前未消费的下一问卡片 / 本轮真实 usage / 是否深度分析。
	// 旧线程没有这些字段，渲染时缺省即不显示，不补 0、不猜能力。
	Choices []cosAIChoice
	Usage   *cosAIUsage
	Deep    bool
	// 第2批：/chat 在问句涉及审批/待办时返回的真实 pending_approvals（Approval，不是确认卡）。
	// 审批卡放在对话流里；批准/驳回走既有 /approvals/{id}/approve|reject，不新增写口。
	Approvals []cosAIApproval
	// 真实耗时：发送时记 StartedAt（UTC 毫秒），完成/报错时记 WorkedSeconds（秒）。
	// 仅用于会话里「工作了 X 分 Y 秒」状态行；旧线程没有这两个字段时显示「已回答」。
	StartedAt     int64
	WorkedSeconds int
	// 失败终态（Orca NativeChatWorkingStatus verdict=failure →「X 后失败」）。
	// 只在流已报错且仍保留半截正文时置 true；空失败占位会被移除，不画假状态。
	Failed bool
	// 用户点了停止生成：保留已生成半截内容，状态行显示「已停止生成」，不冒充失败或完成。
	Cancelled bool
	// Retried 这条失败/停止的半截已被重试：旧半截继续留在会话里并标注「已重试」，不静默删除。
	Retried bool
	// @ 通知/指派结果（后端在回答完成后创建站内通知 + 工作台待办；旧线程/未 @ 为 nil）。
	Mentions *cosChatMentions
	// 用户消息引用的通知上下文（从通知点「对话」时带上；Orca reply quote 的最小落地）。
	// 只随用户消息保存，用于下一次提问/历史带上来源，不把整篇催办粘进气泡。
	Quote *cosWBChatQuote
	// 用户消息发送时刻（UTC 毫秒）；助手消息用 StartedAt 当时间。旧线程没有该字段时省略。
	SentAt int64
	// 已发送图片的缩略预览（真实选图生成；随线程落盘；原图只随本轮请求发后端）。
	Images []cosWBChatImage
	// 预览解码缓存（不落盘；由 Images 在发送/载入时一次性解码）。
	imageViews []ui.ImageSource
	// 用户消息的 PDF/Excel 附件元数据（后端真实抽取结果；不保存正文/base64）。
	Attachments []cosWBChatAttachment
	// 贴图卸货确认：用户消息选的图片分类（unload/exception/other；""=未选不自动确认）。
	ImagePurpose string
	// 助手消息上的卸货确认状态/回执（仅选「1 卸货确认」且带图时产生；旧消息为 nil）。
	Unload *cosWBUnloadConfirm
}

type cosWBChatImage struct {
	Name    string `json:"name,omitempty"`
	Preview string `json:"preview,omitempty"` // data:image/...;base64,（小尺寸预览）
}

// cosWBChatQuote 通知→对话的上下文：来源/时间/节选，角色只在当前待发态有效（不落盘）。
type cosWBChatQuote struct {
	Kind      string `json:"kind,omitempty"`
	ID        string `json:"id,omitempty"`
	Sender    string `json:"sender,omitempty"`
	Channel   string `json:"channel,omitempty"`
	At        string `json:"at,omitempty"`
	Text      string `json:"text,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	RoleKey   string `json:"-"`
}

// cosWBToolCall 是 SSE tool 事件的最小落盘形态（args 来自协议，不补造）。
type cosWBToolCall struct {
	Tool   string         `json:"tool"`
	Args   map[string]any `json:"args,omitempty"`
	Chars  int            `json:"chars,omitempty"`
	Result string         `json:"result,omitempty"` // 工具真实返回（后端截断到 8000 字，供第二层详情）
}

type cosWorkStructuredObject struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	OrderNo  string `json:"order_no"`
	Customer string `json:"customer"`
}

type cosWorkStructuredItem struct {
	ID            string                  `json:"id"`
	Type          string                  `json:"type"`
	State         string                  `json:"state"`
	RoleKey       string                  `json:"role_key"`
	Title         string                  `json:"title"`
	RuleID        string                  `json:"rule_id"`
	Actions       []string                `json:"actions"`
	Object        cosWorkStructuredObject `json:"object"`
	WaitedMinutes int                     `json:"waited_minutes"`
}

type cosWorkStructuredCard struct {
	ID            string                  `json:"id"`
	WorkItemID    string                  `json:"work_item_id"`
	Title         string                  `json:"title"`
	State         string                  `json:"state"`
	RoleKey       string                  `json:"role_key"`
	RuleID        string                  `json:"rule_id"`
	Actions       []string                `json:"actions"`
	Object        cosWorkStructuredObject `json:"object"`
	WaitedMinutes int                     `json:"waited_minutes"`
}

type cosWBState struct {
	tenant      string
	roleTenant  string
	rolePinned  bool
	selectedID  string
	showMore    bool
	showWaiting bool
	showPlanned bool
	showClosed  bool
	// showAuto 右栏「自动运行」分组默认折叠（Orca 次要分组默认收起），点组头展开。
	showAuto bool
	chat     map[string][]cosWorkChatMsg
	input    string
	// 待发草稿按「岗位 + 会话」隔离（见 cos_wb_draft.go / cos_wb_draft_store.go）：
	// 内存池保存完整待发态，落盘只保存文字/通知引用/待发 @；写盘失败如实显示未保存提示。
	drafts map[string]cosWBDraft
	// draftUnsaved 最近一次草稿写盘失败（仅本次运行保留，不冒充已保存）。
	draftUnsaved bool
	// draftLostAttach 从落盘草稿恢复时发现原草稿含图片/附件（未落盘），提示重新添加。
	draftLostAttach bool
	// draftInitKey 记录首次按岗位/会话恢复草稿时的 scope；同一 scope 不重复恢复，
	// 避免用户刚清掉引用条/提示后被草稿池又还原回来。
	draftInitKey string
	// 聊天模型：租户可用模型（GET /model 的 available_models）+ 用户选择的下一轮模型。
	// 空 choice = 用租户默认；实际本轮模型仍以响应 model 展示（不把选择器当已生效）。
	modelOptions    []string
	modelChoice     string
	modelFetchedFor string
	modelLoading    bool
	modelErr        string
	// deep 下一轮是否走深度分析（ChatIn.deep：后端 chat_deep 路由、更多工具轮次）。
	// 默认关；带图时强制关（带图只走租户默认模型，避免把图交给未验证视觉能力的路由）。
	deep bool
	// @ 通知/指派：成员目录（每租户一次）+ 本次待发成员选择 + 菜单状态。
	mentionMembers        []cosWBMentionMember
	mentionMembersFor     string
	mentionMembersLoading bool
	mentionMembersErr     string
	pendingMentions       []cosWBMentionMember
	// sessionID / sessionTitle：当前对话所在的来源会话（空 = 岗位主会话）。
	// 通知「对话」按来源会话 session_id 切到对应本地线程；sessionTitle 只作顶部来源条展示。
	sessionID    string
	sessionTitle string
	// focusComposer 「常见咨询」里含占位符的问法填入输入框后，下一帧把焦点交给输入框
	// （一次性；渲染时消费后清掉，不写进持久化线程）。
	focusComposer bool
	// 选中回答片段引用：当前帧助手正文 Selectable 容器 ID → 消息信息；划词浮层状态（见 cos_wb_sel_quote.go）。
	selScopes map[uint64]cosWBQuoteScope
	selQuote  cosWBSelQuoteState
	// composer 待发图片（Orca 对齐：+ 选图，发送走 ChatIn.images；≤3 张、≤5MB）。
	images      []string
	imageNames  []string
	imageThumbs []ui.ImageSource
	// 待发图片三选一：unload/exception/other；""=未选（默认不选，不自动确认卸货）。
	imagePurpose string
	// composer 待发 PDF/Excel 附件（发送走 ChatIn.attachments；≤3 个、单文件≤8MB；不随线程落盘）。
	attachments []cosWBPendingAttachment
	attachErr   string
	busy        bool
	status      string
	chatErr     string
	// 真流式/停止协议：turnID 来自 turn 事件；cancel 用于中止本地读流；cancelRequested 标记用户已点停止。
	turnID          string
	streamCancel    context.CancelFunc
	cancelRequested bool
	// 第5项：用户点「停止并发送下一条」后置位；只在本轮真正结束（busy=false）后发当前岗位队首。
	// 普通「停止」不置位、不自动发；stopThenSendRole 防止切岗位/会话后串发。仅本机内存，不落盘。
	stopThenSend     bool
	stopThenSendRole string
	gen              int
	scroll           *ui.ScrollState
	scrollToEnd      bool
	lastRoleSent     string
	// 线程持久化：当前 wb.chat 所属的租户/账号（空=尚未绑定身份）。
	// 切租户/切账号时先按旧身份存盘再清空，避免把旧线程写给新身份。
	threadTenant     string
	threadUser       string
	threadSession    string // 已加载进 wb.chat 的会话（""=岗位主会话；非空=来源会话）
	rightTab         string // 右栏单例 tab（仅 rules 摘要；其余模块 tab 由 section 派生，见 cosWBRightActiveTab）
	rightCollapsed   bool   // 右栏收起态（中列保留，标题带给「展开右栏」）
	rightMenuOpen    bool   // 右栏顶部 … 功能模块菜单是否展开
	rightDrawerOpen  bool   // 窄屏（<780 可用宽）右栏抽屉是否展开（C-01）
	rightDrawerSec   string // 上一帧 section：窄屏从侧栏点模块时自动打开抽屉
	chatFontSize     int    // 会话字号 px（0=默认 14；12..28）
	chatWidth        string // 会话宽度：comfortable(736) / wide(960) / full
	chatSettingsOpen bool   // 会话外观设置菜单是否展开
	// 右栏宽度（Orca 三栏可拖：左=原生侧栏，右=本栏；默认 342，范围 260..640，随窗口收窄）。
	rightWidth     float32
	rightResizing  bool
	rightDragFrom  float32
	rightDragMoved float32
	// 会话内卡片：本会话真实成功过的批准/驳回（用于立即变灰，不靠猜）；
	// 驳回备注只随 reject 走既有接口；工具折叠按消息 key 记展开状态。
	cardDecisions map[string]string
	cardNotes     map[string]*string
	toolOpen      map[string]bool
	toolItemOpen  map[string]bool // 工具运行展开后，单条工具的参数详情是否展开（Orca 两层展开）
	// 对话内审批卡（Approval 体系）：进行中/失败按审批 id 记；决定后直接回写消息里的审批 status 并落盘。
	approvalBusy   map[string]bool
	approvalErrors map[string]string
	// 第2批：忙碌时本地待发队列（按岗位会话 key 存文本；本轮成功后自动发下一条）。
	// 仅文本、不含图片/附件；本机内存，不落盘；后端没有并发/Steer 协议，绝不冒充「立即发送」。
	queue map[string][]string
	// 第2批：会话内查找（只在当前岗位已加载的消息里找文本；不搜工具结果、不搜未加载历史）。
	findOpen      bool
	findQuery     string
	findLastQuery string
	findIdx       int
	findJumpKey   string
	// 第2批：本地回退（只回退当前本地线程对话，不回滚审批/委托/订单）；需二次确认。
	rewindPending bool
	rewindAt      int
	rewindRole    string
	// 长回答默认收起为精简预览；按消息 key 记展开状态。
	answerOpen map[string]bool
	// 会话流是否跟随末尾：用户上滚后停止跟随，回到底部再恢复。
	followEnd bool
	summaryH  float32
	// 每条助手消息在会话内容坐标里的顶部（上一帧量得）；用于 Orca
	// NativeChatAgentControls「将此消息滚动到顶部」。只记运行时，不落盘。
	msgY map[string]float32
	// 从通知点「对话」后，待发送提问引用的通知；发送/取消后清空。
	notice *cosWBChatQuote
	// 右栏「自动化」→「管理」：工作台内管理抽屉；不再跳到旧的设置/自动化规则页。
	autoManageOpen bool
}

var cosWBSt *cosWBState

func cosWBGet() *cosWBState {
	if cosWBSt == nil {
		cosWBSt = &cosWBState{chat: map[string][]cosWorkChatMsg{}}
	}
	if cosWBSt.chat == nil {
		cosWBSt.chat = map[string][]cosWorkChatMsg{}
	}
	if cosWBSt.cardDecisions == nil {
		cosWBSt.cardDecisions = map[string]string{}
	}
	if cosWBSt.cardNotes == nil {
		cosWBSt.cardNotes = map[string]*string{}
	}
	if cosWBSt.approvalBusy == nil {
		cosWBSt.approvalBusy = map[string]bool{}
	}
	if cosWBSt.approvalErrors == nil {
		cosWBSt.approvalErrors = map[string]string{}
	}
	if cosWBSt.queue == nil {
		cosWBSt.queue = map[string][]string{}
	}
	if cosWBSt.drafts == nil {
		cosWBSt.drafts = map[string]cosWBDraft{}
	}
	if cosWBSt.toolOpen == nil {
		cosWBSt.toolOpen = map[string]bool{}
	}
	if cosWBSt.toolItemOpen == nil {
		cosWBSt.toolItemOpen = map[string]bool{}
	}
	if cosWBSt.answerOpen == nil {
		cosWBSt.answerOpen = map[string]bool{}
	}
	if cosWBSt.msgY == nil {
		cosWBSt.msgY = map[string]float32{}
	}
	return cosWBSt
}

// cosWBOrangeInk / cosWBOrangeBg 读统一语义 token（C-02）。
func cosWBOrangeInk(p *theme.Palette) ui.Color { return cosSemantic(p).OrangeInk }

func cosWBOrangeBg(p *theme.Palette) ui.Color { return cosSemantic(p).OrangeBg }

// cosWorkbenchSidebarActive 当前是否处于统一工作台（用于让左侧栏切换成岗位 Agent / 隐藏个人·企业切换）。
func cosWorkbenchSidebarActive() bool {
	if cosMainSt == nil {
		return false
	}
	if cosConsoleMode(cosMainSt) {
		return false
	}
	if cosTenantIsUnmanned(cosMainSt) {
		// 无人车不出盛包的 6 岗位/自动调度（没有真实收件箱，显示全是 0 会误导）；
		// 用真实功能列作统一侧栏：设置首页与设置成员页也留在统一壳里（左栏仍是真实功能），
		// 不再切回旧「分区导航/小诺助理」侧栏。
		sec := cosMainSt.section
		if sec == cosSecSettings || cosSettingsContains(sec) || sec == cosSecKanban {
			return true
		}
		return cosUVDWorkbenchSidebarActive(sec)
	}
	if cosMainSt.section == cosSecInbox {
		return true
	}
	// 六个领域视图也留在统一工作台壳内：左侧仍是岗位 Agent + 全部功能，
	// 不再一跳去看板/订单就切回旧「分区导航」。设置等工具页仍走原壳。
	switch cosMainSt.section {
	case cosSecBrief, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecWorkspaceFiles,
		cosSecBoard, cosSecMentions, cosSecKanban, cosSecOpsIntel: // 「全部任务」/通知/运维与智能/跟进看板等从右栏模块或入口可达：也留在统一壳内
		return true
	}
	return false
}

func (a *App) cosWBSyncTenant(s *cosPanel) string {
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	wb := cosWBGet()
	if wb.tenant != cur {
		cosVoiceCancel() // 切租户先停掉录音并释放麦克风
		cosTreatClose()
		cosWBExecInvalidate()
		// 切租户前先把旧租户线程按旧身份存盘（此时 client 可能已是新租户，不能按新身份写旧消息）。
		if wb.threadTenant != "" || wb.threadUser != "" {
			cosWBThreadsSaveFor(wb, wb.threadTenant, wb.threadUser)
			// 旧租户的草稿池与当前输入区也先写回旧身份，切回时还能恢复（文字/引用/@）。
			cosWBDraftStore(wb, cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID))
			cosWBDraftsSaveAllFor(wb, wb.threadTenant, wb.threadUser)
		}
		wb.tenant = cur
		wb.roleTenant = ""
		wb.rolePinned = false
		wb.selectedID = ""
		wb.showMore = false
		wb.showWaiting = false
		wb.showPlanned = false
		wb.showClosed = false
		wb.showAuto = false
		wb.chat = map[string][]cosWorkChatMsg{}
		wb.threadTenant, wb.threadUser = "", ""
		wb.threadSession = ""
		wb.sessionID, wb.sessionTitle = "", ""
		wb.input = ""
		wb.drafts = map[string]cosWBDraft{}
		wb.draftUnsaved = false
		wb.draftLostAttach = false
		wb.draftInitKey = ""
		wb.modelChoice, wb.modelOptions, wb.modelFetchedFor, wb.modelErr, wb.modelLoading = "", nil, "", "", false
		wb.deep = false
		wb.images, wb.imageNames, wb.imageThumbs = nil, nil, nil
		wb.imagePurpose = ""
		wb.attachments = nil
		wb.mentionMembers, wb.mentionMembersFor, wb.mentionMembersLoading, wb.mentionMembersErr = nil, "", false, ""
		wb.pendingMentions = nil
		wb.attachErr = ""
		wb.busy = false
		wb.status = ""
		wb.chatErr = ""
		wb.notice = nil
		wb.autoManageOpen = false
		wb.gen++
		wb.scroll = nil
		wb.scrollToEnd = false
		wb.rightTab = ""
		wb.rightCollapsed = false
		wb.rightMenuOpen = false
		wb.rightDrawerOpen = false
		wb.rightDrawerSec = ""
		wb.cardDecisions = map[string]string{}
		wb.cardNotes = map[string]*string{}
		wb.approvalBusy = map[string]bool{}
		wb.approvalErrors = map[string]string{}
		wb.queue = map[string][]string{}
		wb.stopThenSend, wb.stopThenSendRole = false, ""
		wb.findOpen, wb.findQuery, wb.findLastQuery, wb.findJumpKey, wb.findIdx = false, "", "", "", 0
		wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
		wb.toolOpen = map[string]bool{}
		wb.toolItemOpen = map[string]bool{}
		wb.answerOpen = map[string]bool{}
		wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
		wb.summaryH = 0
	}
	// 切租户/首次拿到租户+账号时加载对应线程（同租户账号变化时由 ensure 内部处理存旧/清空/加载）。
	cosWBThreadsEnsure(s, wb)
	return cur
}

func cosWBRoleKey(wi *cosWorkInboxState) string {
	if wi != nil {
		return strings.TrimSpace(wi.role)
	}
	return ""
}

func cosWBRoleLabel(s *cosPanel, wi *cosWorkInboxState) string {
	if k := cosWBRoleKey(wi); k != "" {
		return k
	}
	if s != nil && s.client != nil {
		if rl := strings.TrimSpace(s.client.cosRoleDisplay()); rl != "" {
			return rl
		}
	}
	return "全部岗位"
}

// cosUVDChatRoleKey 无人车聊天线程的角色键（固定单一身份：无人车运营 Agent）。
const cosUVDChatRoleKey = "无人车运营"

// cosWBChatRoleKey 当前租户的聊天线程角色键：无人车=无人车运营；盛包=当前岗位（空岗位=全部）。
// 与 cosWBSend / cosWBQueueSendNext / cosWBRetryLast / cosWorkbenchThread 共用同一口径，
// 避免无人车聊天线程键散成「全部」与「无人车运营」两个。
func cosWBChatRoleKey(s *cosPanel) string {
	if s != nil && cosTenantIsUnmanned(s) {
		return cosUVDChatRoleKey
	}
	return roleKeyForChat(cosWBRoleKey(cosWIGet()))
}

// cosWBChatRoleLabel 当前租户的聊天角色显示名：无人车=无人车运营；盛包=当前岗位显示名。
func cosWBChatRoleLabel(s *cosPanel) string {
	if s != nil && cosTenantIsUnmanned(s) {
		return cosUVDChatRoleKey
	}
	return cosWBRoleLabel(s, cosWIGet())
}

// cosWBInitRole 每个租户第一次拉到数据时，默认落在登录人的岗位；没该岗位或该岗位为空时回全部岗位。
func cosWBInitRole(s *cosPanel, d *cosWorkInboxResp) {
	if d == nil {
		return
	}
	wb := cosWBGet()
	wi := cosWIGet()
	if wb.rolePinned || wb.roleTenant == wb.tenant || strings.TrimSpace(wi.role) != "" {
		return
	}
	wb.roleTenant = wb.tenant
	want := ""
	if s != nil && s.client != nil {
		want = strings.TrimSpace(s.client.cosRoleDisplay())
	}
	restoreOnce := func() {
		roleKey, sessionID := cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID)
		scope := cosWBDraftScopeKey(roleKey, sessionID)
		if wb.draftInitKey == scope {
			return
		}
		wb.draftInitKey = scope
		cosWBDraftRestore(wb, roleKey, sessionID)
	}
	for _, r := range d.Roles {
		if r.Key == want && r.Todo+r.Waiting+r.DoneToday > 0 {
			wi.role = r.Key
			if strings.TrimSpace(wb.input) == "" && wb.notice == nil && len(wb.images) == 0 && len(wb.attachments) == 0 {
				restoreOnce()
			}
			return
		}
	}
	wi.role = ""
	if strings.TrimSpace(wb.input) == "" && wb.notice == nil && len(wb.images) == 0 && len(wb.attachments) == 0 {
		restoreOnce()
	}
}

func cosWBSelectRole(s *cosPanel, key string) {
	wi := cosWIGet()
	wb := cosWBGet()
	// 正在回答时不切岗位/会话：流式回调仍写当前 wb.chat，切岗位会清空/换载线程，
	// 导致本轮回答丢失或串到别的会话。回答结束再切即可。
	if wb.busy {
		return
	}
	oldRoleKey := cosWBChatRoleKey(s)
	oldSession := strings.TrimSpace(wb.sessionID)
	// 待发草稿归旧「岗位 + 会话」；切换后载入目标草稿（没有就清空），不把 A 岗位的草稿/图片/@ 带到 B 岗位。
	cosWBDraftStorePersistFree(s, wb, oldRoleKey, oldSession)
	// 切岗位前保存当前会话（运行时按岗位分 key，各岗位线程互不覆盖）。
	cosWBThreadsSavePanel(s, wb)
	// 切岗位回到该岗位主会话（来源会话仍留在存储里，从对应通知再打开）。
	wb.sessionID, wb.sessionTitle = "", ""
	wi.role = key
	wi.todoQuery = ""
	wb.rolePinned = true
	wb.selectedID = ""
	wb.showMore = false
	wb.showWaiting = false
	wb.showPlanned = false
	wb.showClosed = false
	wb.showAuto = false
	wb.chatErr = ""
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	cosWBDraftRestore(wb, cosWBChatRoleKey(s), wb.sessionID)
}

func cosWBFilteredItems(d *cosWorkInboxResp, role, state string) []cosWorkInboxItem {
	if d == nil {
		return nil
	}
	out := make([]cosWorkInboxItem, 0, len(d.Items))
	for _, it := range d.Items {
		if role != "" && it.RoleKey != role {
			continue
		}
		if state != "" && it.State != state {
			continue
		}
		out = append(out, it)
	}
	return out
}

// cosWBSearchItems 在当前已加载的待办里做多词 AND 本地过滤（cosMatchText）：
// 匹配标题/摘要/对象/单号/客户/规则/岗位/类型/ID 等接口已返回字段；掩码后的值不绕过、不发请求。
// 仅用于右栏「待办」事项（需要你选择/进行中/等待中/已关闭），已计划与自动化不在此函数范围。
func cosWBSearchItems(items []cosWorkInboxItem, query string) []cosWorkInboxItem {
	q := strings.TrimSpace(query)
	if q == "" {
		return items
	}
	out := make([]cosWorkInboxItem, 0, len(items))
	for _, it := range items {
		if cosMatchText(q, it.Title, it.Summary, it.Subject, it.OrderNo, it.Customer, it.RuleID,
			it.ObjectID, it.RoleKey, it.RoleLabel, it.Kind, it.ID, it.ActionKind) {
			out = append(out, it)
		}
	}
	return out
}

// cosWBRightLoadedLabel 右栏待办头部计数：搜索时同时给出「已加载范围 / 后端总数 / 过滤后命中」，
// 不用过滤数冒充后端总数；无搜索且已全部加载时返回空串（不占地方）。
func cosWBRightLoadedLabel(total, loaded, matched int, query string) string {
	if strings.TrimSpace(query) == "" {
		if total > loaded {
			return fmt.Sprintf("已加载 %d / 共 %d", loaded, total)
		}
		return ""
	}
	if total > loaded {
		return fmt.Sprintf("已加载 %d / 共 %d · 匹配 %d", loaded, total, matched)
	}
	return fmt.Sprintf("已加载 %d 项 · 匹配 %d 项", loaded, matched)
}

func cosWBTotals(s *cosPanel, d *cosWorkInboxResp) (todo, waiting, done int) {
	if d == nil {
		return
	}
	role := cosWBRoleKey(cosWIGet())
	if role == "" {
		return d.Counts.Todo, d.Counts.Waiting, d.Counts.DoneToday
	}
	for _, r := range d.Roles {
		if r.Key == role {
			return r.Todo, r.Waiting, r.DoneToday
		}
	}
	return d.Counts.Todo, d.Counts.Waiting, d.Counts.DoneToday
}

func cosWBPickSelected(todo, waiting []cosWorkInboxItem, id string) (cosWorkInboxItem, bool) {
	if id != "" {
		for _, it := range todo {
			if it.ID == id {
				return it, true
			}
		}
		for _, it := range waiting {
			if it.ID == id {
				return it, true
			}
		}
	}
	if len(todo) > 0 {
		return todo[0], true
	}
	if len(waiting) > 0 {
		return waiting[0], true
	}
	return cosWorkInboxItem{}, false
}

// 岗位图标对齐 Orca Bot 侧栏：不用 emoji，统一 Lucide 线条图标 + 轻底头像块。
// 路径与 Orca 使用的 lucide 图标一致；全部岗位/自动调度复用共享图标。
var (
	cosWBIconOps     = lucide(`<rect width="8" height="8" x="3" y="3" rx="2"/><path d="M7 11v4a2 2 0 0 0 2 2h4"/><rect width="8" height="8" x="13" y="13" rx="2"/>`)
	cosWBIconSupply  = lucide(`<path d="M14 18V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v11a1 1 0 0 0 1 1h2"/><path d="M15 18H9"/><path d="M19 18h2a1 1 0 0 0 1-1v-3.65a1 1 0 0 0-.22-.624l-3.48-4.35A1 1 0 0 0 17.52 8H14"/><circle cx="17" cy="18" r="2"/><circle cx="7" cy="18" r="2"/>`)
	cosWBIconFinance = lucide(`<path d="M19 7V4a1 1 0 0 0-1-1H5a2 2 0 0 0 0 4h15a1 1 0 0 1 1 1v4h-3a2 2 0 0 0 0 4h3a1 1 0 0 0 1-1v-2a1 1 0 0 0-1-1"/><path d="M3 5v14a2 2 0 0 0 2 2h15a1 1 0 0 0 1-1v-4"/>`)
	cosWBIconSales   = lucide(`<polyline points="22 7 13.5 15.5 8.5 10.5 2 17"/><polyline points="16 7 22 7 22 13"/>`)
	cosWBIconOwner   = lucide(`<circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>`)
	// 无人车运营 Agent（Lucide car：车头/车身/双轮，与盛包岗位图标同族线条）。
	cosWBIconUVD = lucide(`<path d="M19 17h2c.6 0 1-.4 1-1v-3c0-.9-.7-1.7-1.5-1.9C18.7 10.6 16 10 16 10s-1.3-1.4-2.2-2.3c-.5-.4-1.1-.7-1.8-.7H5c-.6 0-1.1.4-1.4.9l-1.4 2.9A3.7 3.7 0 0 0 2 12v4c0 .6.4 1 1 1h2"/><circle cx="7" cy="17" r="2"/><path d="M9 17h6"/><circle cx="17" cy="17" r="2"/>`)
)

func cosWBRoleIcon(role string) *ui.SVG {
	switch role {
	case "运营经理":
		return cosWBIconOps
	case "供应经理":
		return cosWBIconSupply
	case "财务经理":
		return cosWBIconFinance
	case "销售经理":
		return cosWBIconSales
	case "数据运维":
		return luWrench
	case "所有者":
		return cosWBIconOwner
	case cosUVDChatRoleKey:
		return cosWBIconUVD
	}
	return luUsers
}

// cosWBRolePurpose 侧栏第二行的兜底文案（对齐 Orca：没有动态时显示 Bot purpose，不堆 0）。
// 像 Orca 的短 purpose 一样控制在 4 字，给右端数字胶囊让位，避免 3 位数待办时被省略号截断。
func cosWBRolePurpose(role string) string {
	switch role {
	case "运营经理":
		return "值班 · 订单跟进"
	case "供应经理":
		return "供应 · 采购核对"
	case "财务经理":
		return "财务 · 对账核验"
	case "销售经理":
		return "销售 · 客户交付"
	case "数据运维":
		return "数据 · 同步巡检"
	case "所有者":
		return "总览 · 等决定和提醒"
	}
	return "岗位助手"
}

// cosWBNeedsYouText 对齐 Orca BotNeedsYouBadge：超过三位数显示 999+，避免胶囊撑宽挤掉文案；
// 行内说明/无障碍语义仍保留完整数量。
func cosWBNeedsYouText(n int) string {
	if n > 999 {
		return "999+"
	}
	return fmt.Sprintf("%d", n)
}

// cosWorkbenchSidebarHeader 工作台侧栏头：租户 · 工作台 + 当前角色；不再出现个人/工作区切换。
func (a *App) cosWorkbenchSidebarHeader(c *ui.Context, p *theme.Palette) {
	if cosMainSt != nil && cosTenantIsUnmanned(cosMainSt) {
		ui.Column(c).FillWidth().Shrink(0).Padding(2, 10, 8, 10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Width(24).Height(24).Radius(7).AlignItems(ui.Center).Justify(ui.Center).
					Background(p.Foreground).Shrink(0).Children(func() {
					ui.Text(c, "车").FontSize(textXs).FontWeight(600).TextColor(p.Background)
				})
				ui.Text(c, "无人车运营").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
		})
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(2, 10, 8, 10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Width(24).Height(24).Radius(7).AlignItems(ui.Center).Justify(ui.Center).
				Background(p.Foreground).Shrink(0).Children(func() {
				ui.Text(c, "盛").FontSize(textXs).FontWeight(600).TextColor(p.Background)
			})
			ui.Text(c, "工作台").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
	})
}

// cosWorkbenchSidebarNav 工作台侧栏：只留岗位 Agent 列表 + 自动调度 + 全部岗位。
// 全局功能模块已全部收进右栏顶部（cos_workbench_right_tabs.go）；左最外 rail 已删除，设置入口在顶栏。
// cosWBSidebarNavFn 默认渲染左栏岗位导航；测试可替换以验证左栏渲染边界。
var cosWBSidebarNavFn = (*App).cosWorkbenchSidebarNav

// cosWorkbenchLeftBoundary 包住左栏岗位导航：渲染 panic 时只兜底左栏（不拖垮主区/右栏），
// 左栏没有可切换的模块，所以不传切换按钮。
func (a *App) cosWorkbenchLeftBoundary(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosSectionBoundary(c, s, p, "left", "岗位列表", 0, "", "", func() {
		cosWBSidebarNavFn(a, c, p)
	})
}

func (a *App) cosWorkbenchSidebarNav(c *ui.Context, p *theme.Palette) {
	s := cosMainSt
	if s == nil || s.client == nil {
		return
	}
	if cosTenantIsUnmanned(s) {
		a.cosUVDWorkbenchSidebarNav(c, s, p)
		return
	}
	a.cosWIEnsure(s)
	wi := cosWIGet()
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 8, 10, 8).Children(func() {
			if wi.err != "" {
				ui.Text(c, "工作台读取失败："+wi.err).FontSize(textXs).TextColor(p.Destructive).Wrap()
				if mgBtn(c.Key(s.key("wbs-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
					a.cosWIFetch(s)
				}
				return
			}
			if wi.data == nil {
				// 加载骨架：与真实岗位行同形（头像方块 + 两行条），避免静态一行字。
				for i := 0; i < 3; i++ {
					ui.Row(c).FillWidth().Height(52).Padding(4, 8).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Width(30).Height(30).Radius(8).Background(p.Muted.Alpha(0.7)).Shrink(0)
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							ui.Box(c).Width(84).Height(10).Radius(5).Background(p.Muted).Margin(0, 0, 6, 0)
							ui.Box(c).Width(126).Height(8).Radius(4).Background(p.Muted.Alpha(0.6))
						})
					})
				}
				return
			}
			cosWBInitRole(s, wi.data)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(2, 6, 4, 6).Children(func() {
				ui.Text(c, "岗位助手").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1)
				ui.Text(c, fmt.Sprintf("%d 个岗位", len(wi.data.Roles))).FontSize(cosTextMeta).
					TextColor(p.MutedForeground).Shrink(0)
			})
			for _, r := range wi.data.Roles {
				a.cosWorkbenchAgentRow(c, s, p, wi, r)
			}
			a.cosWorkbenchAutoRow(c, s, p, wi)
			// 全部岗位：与岗位行同形（52px、左对齐头像/名称/计数），选中时高亮；不再居中幽灵按钮。
			allActive := strings.TrimSpace(wi.role) == ""
			allRow := ui.ButtonBase(c.Key(s.key("wbs-role-all"))).FillWidth().Shrink(0).Height(52).Radius(8).
				Padding(4, 8).AlignItems(ui.Center).Gap(8).Margin(0, 0, 2, 0).Label("全部岗位")
			if allActive {
				allRow.Background(p.SidebarAccent).Border(1, cosNavActiveBorder(p))
			} else {
				allRow.Border(1, p.Border.Alpha(0))
				if allRow.Hovered() {
					allRow.Background(rowHover(p))
				}
			}
			allRow.Children(func() {
				cosNavIconTile(c, p, luUsers, allActive)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					allInk, allWeight := cosNavTitleStyle(p, allActive)
					ui.Text(c, "全部岗位").FontSize(cosTextRow).FontWeight(allWeight).TextColor(allInk).MaxLines(1)
					sub := "当前没有需要你处理的事"
					if wi.data.Counts.Todo > 0 {
						sub = fmt.Sprintf("共 %d 件需要你", wi.data.Counts.Todo)
					}
					ui.Text(c, sub).FontSize(cosTextMeta).
						TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				})
				if wi.data.Counts.Todo > 0 {
					ui.Text(c, cosWBNeedsYouText(wi.data.Counts.Todo)).FontSize(cosTextMeta).FontWeight(600).
						TextColor(cosWBOrangeInk(p)).Padding(2, 6).Radius(6).Background(cosWBOrangeBg(p)).Shrink(0)
				}
			})
			if allRow.Clicked() {
				cosWBSelectRole(s, "")
				if s.section != cosSecInbox {
					a.cosEnterSection(s, cosSecInbox)
				}
			}
			// 对话转任务：最小工具入口（聊天/会议记录 → 候选任务）。
			a.cosChatImportWorkbenchToolRows(c, s, p)
		})
	})
}

func (a *App) cosWorkbenchAgentRow(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, r cosWorkInboxRole) {
	active := strings.TrimSpace(wi.role) == r.Key
	b := ui.ButtonBase(c.Key(s.key("wbs-role-"+r.Key))).FillWidth().Shrink(0).Height(52).Radius(8).
		Padding(4, 8).AlignItems(ui.Center).Gap(8).Margin(0, 0, 2, 0)
	if active {
		b.Background(p.SidebarAccent).Border(1, cosNavActiveBorder(p))
	} else {
		b.Border(1, p.Border.Alpha(0))
		if b.Hovered() {
			b.Background(rowHover(p))
		}
	}
	b.Children(func() {
		cosNavIconTile(c, p, cosWBRoleIcon(r.Key), active)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ink, weight := cosNavTitleStyle(p, active)
			ui.Text(c, r.Label).FontSize(cosTextRow).FontWeight(weight).TextColor(ink).
				MaxLines(1).Ellipsis("…")
			// Orca：只有有动态时才显示 activity 行；没有等待/完成就显示岗位 purpose，不堆 0。
			sub := cosWBRolePurpose(r.Key)
			if r.Waiting > 0 && r.DoneToday > 0 {
				sub = fmt.Sprintf("等待 %d · 今日完成 %d", r.Waiting, r.DoneToday)
			} else if r.Waiting > 0 {
				sub = fmt.Sprintf("等待 %d", r.Waiting)
			} else if r.DoneToday > 0 {
				sub = fmt.Sprintf("今日完成 %d", r.DoneToday)
			}
			ui.Text(c, sub).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		})
		if r.Todo > 0 {
			// 对齐 Orca BotNeedsYouBadge：有需要人处理才画数字胶囊；0 不画（不显示“0”噪音）。
			ui.Text(c, cosWBNeedsYouText(r.Todo)).FontSize(cosTextMeta).FontWeight(600).
				TextColor(cosWBOrangeInk(p)).Padding(2, 6).Radius(6).
				Background(cosWBOrangeBg(p)).Shrink(0)
		}
	})
	if b.Clicked() {
		if active {
			// 选中岗位再点：直达下一件（待确认卡优先，其次 waiting）。
			wb := cosWBGet()
			next := ""
			if wi.data != nil {
				cards := make([]cosWorkInboxItem, 0, 4)
				rest := make([]cosWorkInboxItem, 0, 4)
				for _, it := range cosWBFilteredItems(wi.data, r.Key, "todo") {
					if it.Kind == "card" {
						cards = append(cards, it)
					} else {
						rest = append(rest, it)
					}
				}
				items := append(cards, rest...)
				if len(items) == 0 {
					items = cosWBFilteredItems(wi.data, r.Key, "waiting")
				}
				if len(items) > 0 {
					next = items[0].ID
				}
			}
			wb.selectedID = next
			wb.showMore = false
		} else {
			cosWBSelectRole(s, r.Key)
		}
		if s.section != cosSecInbox {
			a.cosEnterSection(s, cosSecInbox)
		}
	}
}

func (a *App) cosWorkbenchAutoRow(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState) {
	// 第1增量：这行不再只是装饰。点开工作台内「自动化管理」抽屉：真实自动调度状态、
	// 订单巡检 Bot 摘要与规则；不在这里改业务数据，也不新增写口。
	row := ui.ButtonBase(c.Key(s.key("wbs-auto"))).FillWidth().Shrink(0).Height(52).Radius(8).
		Padding(4, 8).AlignItems(ui.Center).Gap(8).Label("打开自动化管理").
		Tooltip("打开自动化管理：自动安排状态、订单巡检助手与规则")
	row.Border(1, p.Border.Alpha(0))
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Children(func() {
		cosNavIconTile(c, p, luCog, false)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			autoInk, autoWeight := cosNavTitleStyle(p, false)
			ui.Text(c, "自动调度").FontSize(cosTextRow).FontWeight(autoWeight).TextColor(autoInk)
			ui.Text(c, "系统 · 派单、催办、核对结果").FontSize(cosTextMeta).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
		})
		ui.Text(c, "›").FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
	})
	if row.Clicked() {
		a.cosWBAutoManageOpen(s)
	}
}

// cosWorkbenchContent：主工作台（会话 + 右侧待办）。旧的静态三栏页不再从这里渲染。
func (a *App) cosUnifiedWorkbenchContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	// 无人车：主区同样走统一工作台 AI 会话（无人车运营 Agent），右栏=无人车真实模块；
	// 不拉盛包 work-inbox、不渲染盛包岗位 Agent 0/0/流程/404。
	if cosTenantIsUnmanned(s) {
		a.cosUVDChatWorkbench(c, s, p)
		return
	}
	a.cosWBSyncTenant(s)
	a.cosWIEnsure(s)
	// 通知未读角标/右侧「通知」tab：与旧工作台一致，进入工作台就幂等拉一次提及（失败不连累收件箱）。
	if s.client.hc != nil {
		a.cosmentionsEnsure(s)
		a.cosWBExecEnsure(s)
	}
	wi := cosWIGet()
	wb := cosWBGet()
	if wi.err != "" {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, "工作台读取失败："+wi.err)
			if mgBtn(c.Key(s.key("wb-retry")), p, btnOpt{V: btnPrimary, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
				a.cosWIFetch(s)
			}
		})
		return
	}
	if wi.data == nil || wi.tenant != wb.tenant {
		cosLoadingLine(c, p)
		return
	}
	d := wi.data
	cosWBInitRole(s, d)
	a.cosWBMentionMembersEnsure(s)
	// C-01：窄屏（可用宽 < 480+300）右栏不再并排挤压会话列，改标题带按钮 + 抽屉；
	// 宽屏三栏并排保持不变。断点与无人车共用 cosWBRightLayoutFor。
	drawer := a.cosWBRightLayoutNow(c) == cosWBRightLayoutDrawer
	if drawer {
		// 从侧栏点进具体模块（订单/看板/…)时自动打开抽屉；主会话区不自动弹。
		if s.section != wb.rightDrawerSec && s.section != "" && s.section != cosSecInbox &&
			cosWBRightSectionTab(s.section) != "" {
			wb.rightDrawerOpen = true
		}
		wb.rightDrawerSec = s.section
	}
	ui.Row(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
		a.cosWorkbenchThread(c, s, p, wi, wb, d)
		if !drawer && !cosWBRightCollapsed(s, wb) {
			tab := cosWBRightActiveTab(s, wb)
			switchLabel := ""
			if s.section != cosSecInbox {
				switchLabel = "切到待办"
			}
			a.cosSectionBoundary(c, s, p, "right:"+tab, "右侧模块", a.cosWBRightEffectiveWidth(c, s, wb),
				switchLabel, cosSecInbox, func() {
					a.cosWorkbenchRight(c, s, p, wi, wb, d)
				})
		}
	})
	if drawer && wb.rightDrawerOpen {
		a.cosWBDrawerOverlay(c, s, p, wi, wb, d)
	}
	a.cosWBAutoManageOverlay(c, s, p, wb)
}

func (a *App) cosWorkbenchThread(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, wb *cosWBState, d *cosWorkInboxResp) {
	if wb != nil {
		// 每帧重建助手正文的选区 scope 表；不在当前线程里的旧消息不会命中划词引用。
		wb.selScopes = map[uint64]cosWBQuoteScope{}
	}
	isUVD := cosTenantIsUnmanned(s)
	role := cosWBRoleKey(wi)
	roleLabel := cosWBRoleLabel(s, wi)
	if isUVD {
		// 无人车：单一「无人车运营 Agent」身份，聊天线程键与显示名一致；不套盛包岗位。
		role = cosUVDChatRoleKey
		roleLabel = cosUVDChatRoleKey
	}
	todo, waiting, done := cosWBTotals(s, d)
	roleTodos := cosWBFilteredItems(d, role, "todo")
	roleWaiting := cosWBFilteredItems(d, role, "waiting")
	cards := cosWBCountCards(roleTodos)
	active := todo - cards
	if active < 0 {
		active = 0
	}
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
		// 一条标题带（不再有第二条“岗位收件箱”大标题 + 重复刷新）
		ui.Row(c).FillWidth().Shrink(0).Padding(10, 14, 8, 14).AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			ui.Text(c, roleLabel).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
				ui.Text(c, cosWBThreadAsOf(s, d)).FontSize(cosTextMeta).TextColor(p.MutedForeground)
			})
			ui.Text(c, cosWBThreadSubtitle(s, cards, active, waiting, done)).
				FontSize(cosTextMeta).TextColor(p.MutedForeground).Padding(0, 0, 0, 0).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…")
			// 第2批：本地会话列表/新建（仅本机对话；主会话与真实来源会话仍走原线程键）。
			tb := mgBtn(c.Key(s.key("wb-thread-menu")), p, btnOpt{V: btnGhost, Sm: true, Label: "会话"})
			tb.Shrink(0)
			tb.Tooltip("会话：主会话 / 本地会话切换、新建本地会话")
			tb.PopoverMenuButton(a.cosWBThreadMenu(s, wb, roleKeyForChat(role)))
			// 第2批：会话内查找（本地已加载消息；不搜工具结果/服务端未加载历史）。
			fb := mgBtn(c.Key(s.key("wb-find-toggle")), p, btnOpt{V: btnGhost, Sm: true, Icon: luSearch, Label: "查找"})
			fb.Shrink(0)
			if fb.Clicked() {
				wb.findOpen = !wb.findOpen
				if !wb.findOpen {
					wb.findQuery, wb.findLastQuery, wb.findJumpKey, wb.findIdx = "", "", "", 0
				}
			}
			a.cosWBChatSettingsButton(c, s, p, wb)
			if isUVD {
				rs := cosUVDRightGet()
				if rs.drawer {
					// 窄屏：右栏=抽屉，标题带保留「模块」入口（显示当前模块名），点开/收起抽屉。
					label := "模块"
					if def := cosUVDRightTabBySec(cosUVDRightActiveTab(s)); def != nil {
						label = def.label
					}
					if rs.drawerOpen {
						label += " · 收起"
					}
					tb := mgBtn(c.Key(s.key("wb-uvd-right-drawer")), p, btnOpt{V: btnGhost, Sm: true, Label: label})
					tb.Shrink(0)
					tb.Tooltip("打开/收起右栏模块（窄屏为抽屉）")
					if tb.Clicked() {
						rs.drawerOpen = !rs.drawerOpen
						rs.menuOpen = false
					}
				} else if rs.collapsed {
					// 宽屏右栏收起后保留「展开右栏」入口（此前无人车缺少该入口）。
					if mgBtn(c.Key(s.key("wb-uvd-right-expand")), p, btnOpt{V: btnGhost, Sm: true, Label: "展开右栏"}).Shrink(0).Clicked() {
						rs.collapsed = false
					}
				}
			} else if a.cosWBRightLayoutNow(c) == cosWBRightLayoutDrawer {
				// 窄屏：右栏改抽屉；标题带按钮显示当前 tab 名（如「待办」），打开/收起抽屉。
				label := "待办"
				if def := cosWBRightTabByID(cosWBRightActiveTab(s, wb)); def != nil {
					label = def.label
				}
				if wb.rightDrawerOpen {
					label += " · 收起"
				}
				tb := mgBtn(c.Key(s.key("wb-right-drawer")), p, btnOpt{V: btnGhost, Sm: true, Label: label})
				tb.Shrink(0).Height(44)
				tb.Tooltip("打开/收起右栏（窄屏为抽屉）")
				if tb.Clicked() {
					wb.rightDrawerOpen = !wb.rightDrawerOpen
					wb.rightMenuOpen = false
				}
			} else if cosWBRightCollapsed(s, wb) {
				if mgBtn(c.Key(s.key("wb-right-expand")), p, btnOpt{V: btnGhost, Sm: true, Label: "展开右栏"}).Shrink(0).Clicked() {
					wb.rightCollapsed = false
				}
			}
		})
		// 第2批：会话内查找条（在消息滚动区外，输入/上一个/下一个/关闭）。
		a.cosWBFindBar(c, s, p, wb, roleKeyForChat(role))
		// 来源会话条：通知「对话」进入来源会话后，固定显示来源并给「返回主会话」；
		// 会话历史/引用与岗位主会话分开存储，切回主会话后互不丢失。
		if sid := strings.TrimSpace(wb.sessionID); sid != "" && !strings.HasPrefix(sid, "local:") {
			ui.Row(c).FillWidth().Shrink(0).Padding(0, 14, 6, 14).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, luMessageSquare).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
				title := "来源会话"
				if st := strings.TrimSpace(wb.sessionTitle); st != "" {
					title += " · " + st
				}
				ui.Text(c, title).FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key("wb-session-home")), p, btnOpt{V: btnGhost, Sm: true, Label: "返回主会话"}).Shrink(0).Clicked() {
					a.cosWBSessionGoHome(s)
				}
			})
		}
		if sid := strings.TrimSpace(wb.sessionID); strings.HasPrefix(sid, "local:") {
			ui.Row(c).FillWidth().Shrink(0).Padding(0, 14, 6, 14).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, luMessageSquare).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
				title := "本地会话"
				if st := cosWBThreadTitle(wb, roleKeyForChat(role)); st != "" {
					title += " · " + st
				}
				ui.Text(c, title+"（仅本机，不回滚业务）").FontSize(cosTextMeta).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key("wb-thread-home")), p, btnOpt{V: btnGhost, Sm: true, Label: "返回主会话"}).Shrink(0).Clicked() {
					a.cosWBThreadSwitchLocal(s, "")
				}
			})
		}
		// 会话流：摘要 + 消息
		if wb.scroll == nil {
			wb.scroll = &ui.ScrollState{}
		}
		// Orca 跟随策略：用户上滚即脱离自动跟随；回到底部再恢复。只有跟随中才在流式时滚到底。
		wheelingUp := wb.scroll.WheelingUp(c)
		if wheelingUp {
			wb.followEnd = false
		}
		if !wheelingUp && wb.scroll.MaxY > 0 && wb.scroll.Y >= wb.scroll.MaxY-24 {
			wb.followEnd = true
		}
		if wb.scrollToEnd {
			wb.scroll.Y = math.MaxFloat32
			wb.scrollToEnd = false
		}
		// C7：会话真的滚过值班摘要区域后，在中列顶部浮出橙色胶囊（真实 todo 计数）。
		scrolledAway := wb.scroll.MaxY > 0 && wb.summaryH > 0 && wb.scroll.Y > wb.summaryH
		if scrolledAway {
			ui.Row(c).FillWidth().Shrink(0).Justify(ui.Center).Padding(2, 14, 6, 14).Children(func() {
				label := fmt.Sprintf("需要你 %d 件 · 查看", todo)
				pill := mgBtn(c.Key(s.key("wb-scroll-pill")), p, btnOpt{V: btnGhost, Sm: true, Label: label})
				pill.Shrink(0).Background(cosWBOrangeBg(p)).Border(1, cosWBOrangeInk(p).Alpha(0.35)).Radius(999)
				if pill.Clicked() {
					wb.scroll.Y = 0
					wb.scrollToEnd = false
				}
			})
		}
		ui.Scroll(c).Grow(1).FillWidth().TrackScroll(wb.scroll).Children(func() {
			// Orca nativeChatTranscriptOuterClass / TRANSCRIPT_COLUMN_CLASS：
			// 外层 pt-10 pb-8、左右 16px gutter；列 max-w 46rem（宽 60rem/全宽），列内 px-[5px]，
			// 行与行 gap-4（16px，见各消息底部 16px 间距）。
			ui.Column(c).FillWidth().Padding(40, 16, 32, 16).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(cosWBChatMaxWidth(wb)).AlignSelf(ui.Center).
					Padding(0, 5, 0, 5).Children(func() {
					sumEl := ui.Column(c).FillWidth().Children(func() {
						if isUVD {
							a.cosUVDWorkbenchSummary(c, s, p, wb)
						} else {
							a.cosWorkbenchSummary(c, s, p, wi, wb, roleLabel, todo, waiting, done, roleTodos, roleWaiting)
						}
					})
					if b := sumEl.Bounds(); b.H > 0 {
						wb.summaryH = b.H
					}
					chatRole := roleKeyForChat(role)
					msgs := wb.chat[chatRole]
					activeCardKey := cosWBThreadActiveCard(wb, d, msgs)
					for i := range msgs {
						if msgs[i].Role == "assistant" && !cosWBMsgRenderable(msgs[i]) {
							continue
						}
						a.cosWorkbenchMsg(c, s, p, wb, wi, d, msgs[i], chatRole, i, activeCardKey)
					}
					// 等本轮消息都画完（msgY 已量到）再跳到查找目标；与「滚动到顶部」同一算法。
					cosWBFindJump(wb, chatRole)
					if wb.chatErr != "" {
						cosErrLine(c, p, "查询失败："+wb.chatErr)
						// 占位被移除（空回答）时最后一条是 user：提供重试，重发同一文本问题（不带图）。
						if curMsgs := wb.chat[chatRole]; len(curMsgs) > 0 && curMsgs[len(curMsgs)-1].Role == "user" {
							if _, ok := cosWBRetryTarget(wb, chatRole); ok {
								if mgBtn(c.Key(s.key("wb-retry-err")), p, btnOpt{
									V: btnGhost, Sm: true, Label: "重试上一条",
								}).Shrink(0).Clicked() {
									a.cosWBRetryLast(s)
								}
							}
						}
					}
				})
			})
		})
		// 滚离末尾后浮出「回到底部」（Orca Jump to latest）；点击后恢复跟随。
		if wb.scroll.MaxY > 0 && wb.scroll.Y < wb.scroll.MaxY-24 {
			ui.Row(c).FillWidth().Shrink(0).Justify(ui.Center).Padding(0, 0, 2, 0).Children(func() {
				btn := ui.ButtonBase(c.Key(s.key("wb-jump-bottom"))).Size(30, 30).Radius(15).Label("回到底部").
					Tooltip("回到底部").Justify(ui.Center).AlignItems(ui.Center).Background(p.Card).Border(1, p.Border)
				btn.Children(func() {
					ui.Icon(c, luChevronDown).Size(14, 14).TextColor(p.MutedForeground)
				})
				if btn.Clicked() {
					wb.scroll.Y = math.MaxFloat32
					wb.followEnd = true
					wb.scrollToEnd = true
				}
			})
		}
		// 唯一输入区（Orca NativeChatComposer：外框 rounded-xl + p-1.5，编辑器在框内，
		// 底部操作条左 +、右 模型 / 圆形发送；宽度与正文一致 max-w 46rem=736。
		// 模型/上下文只显示真实来源，不放假按钮。）
		chatRoleKey := roleKeyForChat(role)
		chatMsgs := wb.chat[chatRoleKey]
		// 切岗位后不把上一岗位通知的上下文带给新 Agent。
		if wb.notice != nil && wb.notice.RoleKey != "" && wb.notice.RoleKey != chatRoleKey {
			wb.notice = nil
		}
		// Orca composer gutter：pt-2 pb-4、左右 16px；卡片 p-1.5（6px）rounded-xl。
		ui.Column(c).FillWidth().Shrink(0).Padding(8, 16, 16, 16).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(cosWBChatMaxWidth(wb)).AlignSelf(ui.Center).Children(func() {
				if len(chatMsgs) == 0 {
					if isUVD {
						// 无人车：改成一张开场建议卡（自然语言问题 + 点选即发送），不再散放技术词按钮。
						a.cosUVDStarterCard(c, s, p)
					} else {
						// 盛包等客户：同一张开场建议卡，问题改用本岗位的业务说法，点一下直接发送。
						a.cosWBStarterCard(c, s, p, []cosWBStarterPrompt{
							{Q: "今天最急的几单？", Hint: "先看今天最急的几单"},
							{Q: "今天还有哪些需要我处理？", Hint: "看今天还要处理的事项"},
							{Q: "哪些订单卡住了，先处理哪一单？", Hint: "先看卡住的订单和下一步"},
						})
					}
				}
				a.cosWBRewindBar(c, s, p, wb, chatRoleKey)
				a.cosWBQueueList(c, s, p, wb, chatRoleKey)
				if wb.draftUnsaved {
					ui.Text(c, "草稿仅本次运行保留（未保存）：写本机失败，请检查磁盘权限或空间").
						FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 4, 0, 4).Wrap()
				}
				if wb.draftLostAttach {
					ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 4).Children(func() {
						ui.Text(c, "上次草稿里的图片/附件不随草稿保存，请重新添加").
							FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
						if mgBtn(c.Key(s.key("wb-draft-lost-ack")), p, btnOpt{V: btnGhost, Sm: true, Label: "知道了"}).
							Shrink(0).Clicked() {
							wb.draftLostAttach = false
							// 关掉提示也要写回草稿：否则清掉图片/附件记录后，下次载入依旧提示重新添加。
							a.cosWBDraftStorePersist(s, wb, cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID))
						}
					})
				}
				if strings.TrimSpace(wb.attachErr) != "" {
					ui.Text(c, wb.attachErr).FontSize(textXs).TextColor(p.Destructive).
						Margin(2, 4, 0, 4).Wrap()
				}
				modelLabel := roleLabel + "助手"
				if isUVD {
					modelLabel = "无人车运营助手"
				}
				modelActual := false
				for i := len(chatMsgs) - 1; i >= 0; i-- {
					if chatMsgs[i].Role == "assistant" && strings.TrimSpace(chatMsgs[i].Model) != "" {
						modelLabel = chatMsgs[i].Model
						modelActual = true
						break
					}
				}
				submitKey := "Enter"
				if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
					submitKey = sk
				}
				composerBox := ui.Column(c).FillWidth().Padding(6).Radius(12).
					Border(1, p.Border).Background(p.ComposerBg)
				// 拖入图片/PDF/Excel 按扩展名分流到同一添加口径；其它类型如实提示。
				if composerBox.FileDragOver() {
					composerBox.Border(1, p.Primary).BorderStyle(ui.BorderDashed).Background(p.Primary.Alpha(0.05))
				}
				if files := composerBox.DroppedFiles(); len(files) > 0 {
					a.cosWBDropFiles(s, files)
				}
				composerBox.Children(func() {
					a.cosWBComposerQuoteStrip(c, s, p, wb)
					a.cosWBComposerImages(c, s, p, wb)
					a.cosWBComposerImagePurpose(c, s, p, wb)
					a.cosWBComposerAttachments(c, s, p, wb)
					if !isUVD {
						a.cosWBSlashMenu(c, s, p, wb)
					}
					inputPlaceholder := "有问题尽管问，@ 或 /"
					if isUVD {
						// 无人车工作台没有 / 常见咨询菜单（那是盛包运营场景的常用问法），
						// 不提示一个不存在的快捷键；@ 引用/通知真实可用。
						inputPlaceholder = "有问题尽管问，@ 引用/通知"
					}
					ta := ui.TextAreaBase(c.Key(s.key("wb-chat-in")), &wb.input)
					ta.FillWidth().MinWidth(0).Lines(1, 8).MinHeight(48).Padding(4, 6, 2, 6).
						FontSize(float32(cosWBChatFontSize(wb))).LineHeight(cosWBChatLineHeight(wb)).TextColor(p.Foreground).
						Background(ui.Transparent).BorderWidth(0).
						Placeholder(inputPlaceholder).
						OnPaste(a.cosWBOnPaste(c, s)).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Composing() {
								return false
							}
							st, en := k.Selection()
							if next, ok := wbHistory.Step(cosWBHistoryBoxKey(s, chatRoleKey, wb.sessionID),
								k.Key, k.Mods, k.Text(), st, en); ok {
								k.SetText(next)
								wb.input = next
								return true
							}
							if kbSFormat(k.Mods, k.Key) == submitKey {
								if wb.busy {
									// 正在回答：Enter 把文本排入本地队列（仅文本，不含图片/附件）；本轮成功后自动发下一条。
									if strings.TrimSpace(k.Text()) != "" &&
										a.cosWBQueueEnqueue(s, chatRoleKey, k.Text()) {
										k.SetText("")
										wb.input = ""
									}
									return true
								}
								if (strings.TrimSpace(k.Text()) != "" || len(wb.images) > 0) && a.cosWBSend(s, k.Text()) {
									k.SetText("")
									wb.input = ""
								}
								return true
							}
							return false // 其余键（含 Shift+Enter 换行）交给输入框默认行为
						})
					if ta.Changed() {
						// 输入变化即把当前「岗位 + 会话」草稿写回本机（写盘失败由 persist 置 draftUnsaved）。
						a.cosWBDraftPersistCurrent(s, wb, chatRoleKey)
					}
					if wb.focusComposer {
						ta.Focus()
						wb.focusComposer = false
					}
					a.cosVoiceStatusLine(c, p, cosVoiceTargetWB)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Margin(2, 0, 0, 0).Children(func() {
						attachDisabled := wb.busy || len(wb.images) >= cosWBMaxImages
						if (ghostIcon{w: 28, radius: 14, icon: 15, fg: p.MutedForeground,
							disabled: attachDisabled, hoverBg: p.Muted.Alpha(0.5)}).
							build(c, p, cosICPlus, "添加图片").Clicked() && !attachDisabled {
							a.cosWBPickImages(s)
						}
						attachFilesDisabled := wb.busy || len(wb.attachments) >= cosWBMaxAttachments
						if (ghostIcon{w: 28, radius: 14, icon: 15, fg: p.MutedForeground,
							disabled: attachFilesDisabled, hoverBg: p.Muted.Alpha(0.5)}).
							build(c, p, luPaperclip, "添加 PDF / Excel 文件").Clicked() && !attachFilesDisabled {
							a.cosWBPickFiles(s)
						}
						// 无人车租户 + 可写角色：任务生成单入口（群消息识别/手选站点 → 预览 → 二次确认 → 逐台建单并系统内预排）。
						if isUVD && s.client != nil && s.client.cosCanOperate() {
							tfBtn := mgBtn(c.Key(s.key("wb-task-form")), p, btnOpt{
								V: btnGhost, Sm: true, Icon: luSquarePen, Label: "建单",
							})
							tfBtn.Shrink(0)
							tfBtn.Tooltip("任务生成单：粘贴群消息识别 → 改站点/数量 → 预览 → 二次确认 → 逐台建单并系统内预排")
							if tfBtn.Clicked() {
								a.cosTaskFormOpen(s)
							}
						}
						refBtn := mgBtn(c.Key(s.key("wb-ref-mention")), p, btnOpt{
							V: btnGhost, Sm: true, Icon: luAtSign, Label: "引用 / 通知",
						})
						refBtn.Tooltip("选择成员 @ 通知/指派（站内），或插入真实待办引用")
						refBtn.PopoverMenuButton(a.cosWBMentionMenu(s, wb))
						if !isUVD {
							consult := mgBtn(c.Key(s.key("wb-consult-menu")), p, btnOpt{
								V: btnGhost, Sm: true, Icon: luMessageSquare, Label: "常见咨询",
							})
							consult.Tooltip("客户常见咨询问法（来自运营梳理：客户咨询场景）")
							consult.PopoverMenuButton(a.cosWBConsultMenu(s, wb))
						}
						// 深度分析：真实 ChatIn.deep（后端 chat_deep 路由、更多工具轮次）；默认关，带图时不可用。
						deepDisabled := wb.busy || len(wb.images) > 0
						deepLabel := "深度分析"
						switch {
						case len(wb.images) > 0:
							deepLabel = "深度分析 · 带图不可用"
						case wb.deep:
							deepLabel = "深度分析 · 开"
						}
						db := mgBtn(c.Key(s.key("wb-deep-toggle")), p, btnOpt{
							V: btnGhost, Sm: true, Label: deepLabel, Disabled: deepDisabled,
						})
						db.Shrink(0)
						switch {
						case len(wb.images) > 0:
							db.Tooltip("带图提问走默认模型，本轮不使用深度分析")
						case wb.deep:
							db.Tooltip("下一轮已开启深度分析：更多工具轮次与交叉核对；更慢、消耗更多 token；点击关闭")
						default:
							db.Tooltip("下一轮开启深度分析：更多工具轮次与交叉核对；更慢、消耗更多 token")
						}
						if db.Clicked() && !deepDisabled {
							wb.deep = !wb.deep
						}
						ui.Box(c).Grow(1).MinWidth(0)
						// 模型名仍展示本轮真实响应值；点击打开真实可选模型菜单（下一轮生效）。
						a.cosWBModelButton(c, s, p, wb, modelLabel, modelActual)
						a.cosVoiceMicButton(c, s, p, cosVoiceTargetWB, 28)
						rawInput := strings.TrimSpace(wb.input)
						inputRunes := len([]rune(rawInput))
						inputTooLong := inputRunes > cosWBQuestionMaxRunes
						sendDisabled := wb.busy || (rawInput == "" && len(wb.images) == 0) || inputTooLong
						sendLabel := "发送"
						sendTip := sendLabel
						queueMode := false
						if wb.busy {
							if rawInput != "" {
								// 忙碌时发送键如实变成「排队」（不是停止/强插）：本轮结束后自动发下一条。
								// 队列只收纯文本：带待发图片/附件时先禁用，等移除或本轮结束再发，避免把图配错文字。
								queueMode = true
								hasPendingAttach := len(wb.images) > 0 || len(wb.attachments) > 0
								sendDisabled = wb.cancelRequested || inputTooLong || hasPendingAttach
								sendLabel = "排队"
								sendTip = "加入队列；本轮回答结束后自动发送（仅文本，不含图片/附件）"
								if hasPendingAttach {
									sendTip = "队列只收纯文本：请先移除图片/附件，或等本轮结束后再发送"
								} else if inputTooLong {
									sendTip = fmt.Sprintf("排队消息最多 %d 字，请拆短后再排队", cosWBQuestionMaxRunes)
								}
							} else {
								// 后端已有取消接口（turn_id + cancel）：忙时同键变成真「停止」。
								sendDisabled = wb.cancelRequested
								sendLabel = "停止"
								sendTip = "停止生成（保留已生成的部分）"
							}
						} else if sendDisabled && inputTooLong {
							sendTip = fmt.Sprintf("问题最多 %d 字，当前 %d 字；请拆短后再发", cosWBQuestionMaxRunes, inputRunes)
						} else if sendDisabled && (len(wb.images) > 0 || len(wb.attachments) > 0) {
							sendTip = "请先输入一句问题再发送附件"
						}
						if wb.busy && queueMode {
							st := mgBtn(c.Key(s.key("wb-chat-stop")), p, btnOpt{
								V: btnGhost, Sm: true, Label: "停止", Disabled: wb.cancelRequested,
							})
							st.Shrink(0)
							st.Tooltip("停止当前生成（保留已生成的部分；排队消息不会自动发送）")
							if st.Clicked() && !wb.cancelRequested {
								a.cosWBStop(s)
							}
						}
						if inputRunes > 0 {
							countColor := p.MutedForeground
							switch {
							case inputTooLong:
								countColor = p.Destructive
							case inputRunes >= cosWBQuestionWarnRunes:
								countColor = cvIndAmber(p)
							}
							ui.Text(c, fmt.Sprintf("%d/%d", inputRunes, cosWBQuestionMaxRunes)).
								FontSize(textXs).TextColor(countColor).Shrink(0).Margin(0, 0, 2, 0)
						}
						sb := ui.ButtonBase(c.Key(s.key("wb-chat-send"))).Size(32, 32).Radius(16).
							Justify(ui.Center).AlignItems(ui.Center).Label(sendLabel).Tooltip(sendTip).Disabled(sendDisabled)
						sb.M3DisabledUndimmed()
						bg, fg := p.Primary, p.PrimaryForeground
						switch {
						case wb.busy && !queueMode:
							bg, fg = p.Muted, p.Foreground
						case sendDisabled:
							bg, fg = p.Muted, p.MutedForeground.Alpha(0.6)
						case sb.Hovered():
							bg = p.Primary.Alpha(0.9)
						}
						sb.Background(bg).Children(func() {
							if wb.busy && !queueMode {
								// 停止键：实心小方块（Orca 停止位），不再用转圈冒充可点。
								ui.Box(c).Width(10).Height(10).Radius(2).Background(fg)
							} else {
								ui.Icon(c, cosICArrowUp).Size(16, 16).TextColor(fg)
							}
						})
						if sb.Clicked() && !sendDisabled {
							if wb.busy && !queueMode {
								a.cosWBStop(s)
							} else if queueMode {
								if a.cosWBQueueEnqueue(s, chatRoleKey, wb.input) {
									wb.input = ""
								}
							} else {
								a.cosWBSend(s, wb.input)
							}
						}
					})
				})
				a.cosWBComposerContext(c, s, p, wb, roleLabel)
			})
		})
	})
	a.cosWBSelQuoteToolbar(c, s, p, wb)
}

func roleKeyForChat(role string) string {
	if strings.TrimSpace(role) == "" {
		return "全部"
	}
	return role
}

// cosWBThreadAsOf 工作台标题带「数据截至」文案：无人车用今日运营真实数据日/来源（不拉 work-inbox），
// 盛包用收件箱 AsOfLabel；没有数据就空字符串，不编。
func cosWBThreadAsOf(s *cosPanel, d *cosWorkInboxResp) string {
	if s != nil && cosTenantIsUnmanned(s) {
		st := cosUnmannedGet()
		if st != nil && st.tasks != nil {
			return "截至 " + orDash(st.tasks.Day) + " · 来自" + cosUVDSourceLabel(st.tasks.Source)
		}
		return ""
	}
	if d != nil {
		return "截至 " + orDash(d.AsOfLabel)
	}
	return ""
}

// cosWBThreadSubtitle 工作台标题带右侧副文案：无人车显示真实任务/车辆计数（不显示盛包 0/0），
// 盛包显示真实的「需要你选择/进行中/等待中/已关闭」计数。
func cosWBThreadSubtitle(s *cosPanel, cards, active, waiting, done int) string {
	if s != nil && cosTenantIsUnmanned(s) {
		return cosUVDThreadSubtitle()
	}
	return fmt.Sprintf("待你决定 %d · 处理中 %d · 等结果 %d · 已完成 %d", cards, active, waiting, done)
}

// cosWBStarterCard 各客户工作台共用的开场建议卡：只发用户看得到的那句自然语言，
// 不暴露命令或参数；问题与提示由各岗位按自己的业务给。
func (a *App) cosWBStarterCard(c *ui.Context, s *cosPanel, p *theme.Palette, starters []cosWBStarterPrompt) {
	ui.Column(c).FillWidth().Shrink(0).Padding(10, 12).Margin(0, 0, 8, 0).Radius(10).
		Border(1, p.Border.Alpha(0.8)).Background(p.Muted.Alpha(0.16)).Children(func() {
		ui.Text(c, "不知道先问什么？可以直接点：").FontSize(textXs).TextColor(p.MutedForeground).
			Margin(0, 0, 6, 0).Wrap()
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			for _, qa := range starters {
				q := qa.Q
				b := mgBtn(c.Key(s.key("wb-sug-"+q)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: q})
				b.Shrink(0).Tooltip(qa.Hint)
				if b.Clicked() {
					a.cosWBSend(s, q)
				}
			}
		})
	})
}

// cosWBStarterPrompt 一张开场问题卡：Q 是直接发送的自然语言，Hint 是鼠标悬停的一句说明。
type cosWBStarterPrompt struct {
	Q    string
	Hint string
}

// cosWBFocusLine 工作台摘要的第一句：先说今天最需要人做什么，再补正在处理和等结果的数量。
func cosWBFocusLine(cards, active, waiting, done int) string {
	var b strings.Builder
	switch {
	case cards > 0:
		fmt.Fprintf(&b, "有 %d 件事需要你拍板", cards)
		switch {
		case active > 0 && waiting > 0:
			fmt.Fprintf(&b, "；另外 %d 件正在处理，%d 件在等结果", active, waiting)
		case active > 0:
			fmt.Fprintf(&b, "；另外 %d 件正在处理", active)
		case waiting > 0:
			fmt.Fprintf(&b, "；另外 %d 件在等结果", waiting)
		}
		b.WriteString("。")
	case active > 0:
		fmt.Fprintf(&b, "现在没有需要你拍板的事；%d 件正在处理", active)
		if waiting > 0 {
			fmt.Fprintf(&b, "，%d 件在等结果", waiting)
		}
		b.WriteString("。")
	case waiting > 0:
		fmt.Fprintf(&b, "现在没有需要你拍板的事；%d 件在等结果。", waiting)
	default:
		b.WriteString("现在没有待处理的事。")
	}
	if done > 0 {
		fmt.Fprintf(&b, "今天已关闭 %d 件。", done)
	}
	return b.String()
}

func (a *App) cosWorkbenchSummary(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, wb *cosWBState,
	roleLabel string, todo, waiting, done int, roleTodos, roleWaiting []cosWorkInboxItem) {
	ui.Column(c).FillWidth().Margin(2, 0, 16, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 3, 0).Children(func() {
			ui.Column(c).Width(26).Height(26).Radius(8).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				Background(p.Muted.Alpha(0.65)).Children(func() {
				ui.Icon(c, cosWBRoleIcon(cosWBRoleKey(wi))).Size(14, 14).TextColor(p.Foreground.Alpha(0.75))
			})
			ui.Text(c, roleLabel+"助手").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground)
			ui.Text(c, "今天先做什么").FontSize(cosTextMeta).TextColor(p.MutedForeground)
		})
		cards := cosWBCountCards(roleTodos)
		active := todo - cards
		if active < 0 {
			active = 0
		}
		body := cosWBFocusLine(cards, active, waiting, done)
		ui.Text(c, body).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Wrap()
		rightTodo := cosWBRightShowsTodo(s, wb)
		switch {
		case rightTodo && len(roleTodos) > 0:
			// 2026-12-31 创始人：「中间和右边会不会重复呢」——右栏「待办」展开且就在待办 tab 时，
			// 右栏是待办主列表；摘要只报数量并指向右栏，不再把同批事项再列一遍。
			ui.Text(c, "清单已经在右侧按进度分好；点一条就能处理。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(4, 0, 0, 6).Wrap()
		case rightTodo && len(roleWaiting) > 0 && wb != nil && wb.showWaiting:
			ui.Text(c, fmt.Sprintf("等结果的 %d 件已在右侧展开；点一条就能处理。", len(roleWaiting))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 6).Wrap()
		case len(roleTodos) > 0 || len(roleWaiting) > 0:
			items := roleTodos
			if len(items) == 0 {
				items = roleWaiting
			}
			shown := 0
			for i := range items {
				if shown >= 3 {
					break
				}
				it := items[i]
				ui.Row(c).FillWidth().Shrink(0).Margin(3, 0, 0, 0).Children(func() {
					a.cosWorkbenchNeedRow(c, s, p, wb, it, true)
				})
				shown++
			}
			rest := todo - shown
			if rest < 0 {
				rest = 0
			}
			if rest > 0 {
				ui.Text(c, fmt.Sprintf("其余 %d 件在右侧按进度列好了；点一条就能处理。", rest)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 6)
			}
		default:
			ui.Text(c, "这个岗位现在没有待处理事项 ✓").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 6)
		}
		ui.Row(c).Gap(5).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, "截至 "+orDash(wbAsOf(wi))).FontSize(textXs).TextColor(p.MutedForeground).
				Padding(2, 6).Radius(5).Background(p.Muted.Alpha(0.35))
		})
	})
}

// cosWBRightShowsTodo 右栏此刻是否真的在画「待办」列表：未收起 + 当前 tab 是待办
// （待办按 section 派生：只有 cosSecInbox/无模块映射 + 非规则摘要时才是待办）。
func cosWBRightShowsTodo(s *cosPanel, wb *cosWBState) bool {
	if s == nil || cosTenantIsUnmanned(s) {
		return false
	}
	if cosWBRightCollapsed(s, wb) {
		return false
	}
	return cosWBRightActiveTab(s, wb) == cosWBRightTabTodo
}

// cosWBRightVisibleItemSet 右栏此刻真正画出来的事项 ID（待办：全部确认卡 + 前 5 条其它事项，
// 「再显示」展开后全部；等待中仅在展开时画）。供中间去重：只藏右栏已经露出来的，不藏看不见的。
func cosWBRightVisibleItemSet(s *cosPanel, wb *cosWBState, wi *cosWorkInboxState, d *cosWorkInboxResp) map[string]bool {
	out := map[string]bool{}
	if !cosWBRightShowsTodo(s, wb) || d == nil {
		return out
	}
	role := cosWBRoleKey(wi)
	todos := cosWBFilteredItems(d, role, "todo")
	others := make([]cosWorkInboxItem, 0, len(todos))
	for _, it := range todos {
		if it.Kind == "card" {
			out[it.ID] = true
		} else {
			others = append(others, it)
		}
	}
	n := len(others)
	if (wb == nil || !wb.showMore) && n > cosWBListLimit {
		n = cosWBListLimit
	}
	for i := 0; i < n; i++ {
		out[others[i].ID] = true
	}
	if wb != nil && wb.showWaiting {
		for _, it := range cosWBFilteredItems(d, role, "waiting") {
			out[it.ID] = true
		}
	}
	return out
}

func wbAsOf(wi *cosWorkInboxState) string {
	if wi != nil && wi.data != nil {
		return wi.data.AsOfLabel
	}
	return ""
}

func (a *App) cosWorkbenchNeedRow(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, it cosWorkInboxItem, compact bool) {
	b := ui.ButtonBase(c.Key(s.key("wb-need-"+it.ID))).FillWidth().Shrink(0).Height(30).Radius(6).
		Padding(2, 6).AlignItems(ui.Center).Gap(7).Margin(0, 0, 2, 2).Tooltip("打开处理窗口")
	if wb.selectedID == it.ID {
		b.Background(p.Muted.Alpha(0.55))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		label := cosWBItemStatusLabel(it)
		ink := cosWBOrangeInk(p)
		if it.State == "waiting" {
			ink = p.MutedForeground
		}
		ui.Box(c).Width(6).Height(6).Radius(3).Background(ink).Shrink(0)
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(ink).Shrink(0)
		if strings.TrimSpace(it.RuleID) != "" {
			ui.Text(c, it.RuleID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
				Padding(1, 4).Radius(4).Border(1, p.Border).Background(p.Card)
		}
		ui.Text(c, cosPlainText(it.Title)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).
			MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
		if w := cosWIWaitedText(it.WaitedMinutes); w != "" && !compact {
			ui.Text(c, w).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		ui.Text(c, "↗").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
	})
	if b.Clicked() {
		wb.selectedID = it.ID
		// 值班摘要的建议条也直接打开统一处理窗口：看依据、按方法做、继续下一件，不再只是选中右栏。
		a.cosTreatOpen(s, it, "summary")
	}
}

func (a *App) cosWorkbenchMsg(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, wi *cosWorkInboxState, d *cosWorkInboxResp, m cosWorkChatMsg, chatRole string, idx int, activeCardKey string) {
	msgKey := fmt.Sprintf("%s#%d", chatRole, idx)
	if m.Role == "user" {
		// Orca NativeChatUserBubble：右对齐、max-w-[80%]、rounded-xl、px-3.5 py-2.5、chat-user-surface；
		// 气泡内容也走 Markdown（text-sm，正文行高），不是纯文本。
		wrap := ui.Column(c).FillWidth().AlignItems(ui.End).Margin(0, 0, 16, 0)
		// Orca NativeChatUserMessageRow：复制/引用/时刻/回退是 hover 才出现的元信息行
		// （USER_META_REVEAL），默认只留干净气泡；节点与标签仍在，键盘/测试可达。
		hovered := wrap.Hovered()
		wrap.Children(func() {
			bubble := ui.Column(c).MaxWidthPercent(80).Shrink(0).Padding(10, 14).Radius(12).Background(p.ChatUserBg)
			bubble.Children(func() {
				a.cosWBUserQuoteChip(c, p, m.Quote, cosWBChatMetaSize(wb))
				cosWBUserImagePurposeChip(c, p, m)
				if len(m.Attachments) > 0 {
					a.cosWBUserAttachments(c, p, m)
				}
				if len(m.Images) > 0 {
					a.cosWBUserImages(c, m)
				}
				a.applyMarkdownTheme(p)
				md := a.cosWBMarkdownOptionsFor(wb, false)
				if md.Theme != nil {
					th := *md.Theme
					th.Text, th.Strong = p.ChatUserFg, p.ChatUserFg // 用户气泡前景是 chat-foreground-strong
					th.Code = p.ChatUserFg                          // 行内代码继承气泡正文色（Orca code color: inherit）
					md.Theme = &th
				}
				markdown.View(c, m.Text, &md)
			})
			// Orca UserMessageMeta：复制、引用、时刻、回退；gap-1（4px 用 2 紧排），24px 热区。
			if strings.TrimSpace(m.Text) != "" || m.SentAt > 0 {
				meta := ui.Row(c.Key(s.key("wb-umeta-"+msgKey))).AlignItems(ui.Center).Gap(2).Margin(2, 0, 0, 0)
				metaOpacity := float32(0)
				if hovered || meta.FocusWithin() {
					metaOpacity = 1
				}
				meta.Opacity(metaOpacity).Children(func() {
					if strings.TrimSpace(m.Text) != "" {
						a.cosWBCopyAction(c, p, s.key("wb-ucopy-"+msgKey),
							s.prefix+"wbumsg-copy:"+msgKey, m.Text)
						a.cosWBQuoteMessageAction(c, s, p, wb, msgKey, chatRole, "我", m.SentAt, m.Text)
					}
					if m.SentAt > 0 {
						cosWBChatTime(c, p, time.UnixMilli(m.SentAt), cosWBChatMetaSize(wb), 1)
					}
					// 第2批：本地回退（需确认）；只对纯文本用户消息提供，带图消息不提供以免丢图。
					if strings.TrimSpace(m.Text) != "" && len(m.Images) == 0 && wb != nil {
						rw := ghostIcon{w: 24, radius: 6, icon: 14, fg: cosWBHintColor(p), hoverFg: p.Foreground,
							hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond, disabled: wb.busy}
						if rw.build(c.Key(s.key("wb-rewind-"+msgKey)), p, luWBHistory,
							"回退到这条消息（仅本地对话；不回滚审批/委托/订单）").Clicked() && !wb.busy {
							cosWBRewindRequest(chatRole, idx)
						}
					}
				})
			}
		})
		return
	}
	// Orca NativeChatAssistantMessageRow：无气泡、无「Agent/台账问答」标题；
	// 小头像（当前岗位/无人车运营）+ 「工作了 X 分 Y 秒」状态行（真实本地耗时），正文从消息左缘开始。
	role := cosWBChatRoleKey(s)
	entries := cosWBToolEntries(m)
	now := c.Now()
	status, liveClock := cosWBWorkStatus(wb, m, now)
	if liveClock {
		// Orca useNativeChatElapsedSeconds：每整秒换一次，不每帧重算。
		c.After(cosWBNextSecondTick(m.StartedAt, now))
	}
	// 最近一条助手回复的操作行常驻；更早的回复像 Orca NativeChatAssistantMessageRow 一样
	// 仅在该消息悬停时显现（用透明度，不改版面高度）。
	latestAssistant := true
	if wb != nil {
		for j := idx + 1; j < len(wb.chat[chatRole]); j++ {
			if wb.chat[chatRole][j].Role == "assistant" && cosWBMsgRenderable(wb.chat[chatRole][j]) {
				latestAssistant = false
				break
			}
		}
	}
	row := ui.Column(c.Key(s.key("wb-msg-"+msgKey))).FillWidth().Margin(0, 0, 16, 0)
	// 上一帧这条消息的屏幕 Y + 当前滚动量 - 视口 Y = 这条消息在滚动内容里的顶部。
	// 记下来供 footer 的「将此消息滚动到顶部」用；第一帧量不到就不猜。
	if wb != nil && wb.scroll != nil {
		if b := row.Bounds(); b.H > 0 {
			if view := wb.scroll.Bounds(c); view.H > 0 {
				if wb.msgY == nil {
					wb.msgY = map[string]float32{}
				}
				wb.msgY[msgKey] = wb.scroll.Y + b.Y - view.Y
			}
		}
	}
	rowHovered := row.Hovered()
	row.Children(func() {
		// Orca NativeChatAssistantMessageRow：回复没有头像/代理名/「Re: 主题」重复标题行；
		// 只有一条 slim 的工作状态行（头像 + 「工作了 X」+ 可选展开箭头），正文从左缘开始。
		statusFG := p.MutedForeground
		drawHead := func(fg ui.Color) {
			ui.Column(c).Width(24).Height(24).Radius(7).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				Background(p.Muted.Alpha(0.65)).Children(func() {
				ui.Icon(c, cosWBRoleIcon(role)).Size(13, 13).TextColor(p.Foreground.Alpha(0.75))
			})
			// Orca NativeChatWorkingStatus：状态行走 text-sm（正文字号），不是 text-xs。
			ui.Text(c, status).FontSize(float32(cosWBChatFontSize(wb))).TextColor(fg).Shrink(0).MaxLines(1)
			if len(entries) > 0 {
				ic := luChevronRight
				if wb != nil && wb.toolOpen[msgKey] {
					ic = luChevronDown
				}
				ui.Icon(c, ic).Size(14, 14).TextColor(fg).Shrink(0)
			}
		}
		if len(entries) > 0 {
			// Orca NativeChatWorkingStatus：耗时行本身就是展开本轮明细的入口（settled 时整行按钮，
			// hover 只把文字提到 Foreground，不加整行底色）。
			head := ui.ButtonBase(c.Key(s.key("wb-status-"+msgKey))).FillWidth().Shrink(0).
				Radius(6).Padding(0, 0).AlignItems(ui.Center).Justify(ui.Start).Gap(6).
				Label("查看本轮明细").Tooltip("查看本轮明细")
			if head.Hovered() {
				statusFG = p.Foreground
			}
			head.Children(func() { drawHead(statusFG) })
			if head.Clicked() {
				cosWBSetToolOpen(wb, msgKey, wb == nil || !wb.toolOpen[msgKey])
			}
		} else {
			ui.Row(c).AlignItems(ui.Center).Gap(6).AlignSelf(ui.Start).Children(func() { drawHead(statusFG) })
		}
		// 正文：复用 Alma 既有 Markdown 渲染（表格/代码块/列表/粗体等），流式用 Stream、终态用 View。
		// 长回答默认只显示换行边界内的精简预览，可一键展开全文（旧线程里的长回答也不会一屏字）。
		if strings.TrimSpace(m.Text) != "" {
			a.applyMarkdownTheme(p)
			md := a.cosWBMarkdownOptions(wb)
			live := m.StartedAt > 0 && m.WorkedSeconds == 0
			if !live {
				// 第2批：非流式终态才注入 Mermaid（延迟渲染）；流式期间不抢渲染。
				md = a.cosWBMarkdownOptionsPalette(wb, true, p)
			}
			preview, total, collapsible := cosWBAnswerPreview(m.Text)
			expanded := wb != nil && wb.answerOpen[msgKey]
			show := m.Text
			if collapsible && !expanded {
				show = preview
			}
			ui.Column(c).FillWidth().Margin(12, 0, 0, 0).Children(func() {
				// 助手正文用 markdown 自带的 Selectable 根（保留 Copy as Markdown 菜单）；按返回元素 ID
				// 记下该根属于哪条消息，划词浮层据此把选区定位回消息并发起引用。
				var mdEl ui.Element
				if live {
					mdEl = markdown.Stream(c, show, &md)
				} else {
					mdEl = markdown.View(c, show, &md)
				}
				if wb != nil && mdEl.ID() != 0 {
					if wb.selScopes == nil {
						wb.selScopes = map[uint64]cosWBQuoteScope{}
					}
					wb.selScopes[mdEl.ID()] = cosWBQuoteScope{
						msgKey: msgKey, chatRole: chatRole, sender: cosWBChatRoleLabel(s), atMS: m.StartedAt,
					}
				}
				if collapsible {
					label := fmt.Sprintf("展开全文（共 %d 字）", total)
					if expanded {
						label = "收起"
					}
					if mgBtn(c.Key(s.key("wb-ans-"+msgKey)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).AlignSelf(ui.Start).Clicked() && wb != nil {
						if wb.answerOpen == nil {
							wb.answerOpen = map[string]bool{}
						}
						if expanded {
							delete(wb.answerOpen, msgKey)
						} else {
							wb.answerOpen[msgKey] = true
						}
					}
				}
			})
		}
		// 贴图卸货确认：真实状态/结果/多候选选择（只有用户选了「1 卸货确认」才有）。
		if m.Unload != nil {
			a.cosWBUnloadCard(c, s, p, m.Unload, msgKey)
		}
		// D1：Orca NativeChatToolRun（真实 tool 数据才显示）。
		if len(entries) > 0 {
			a.cosWBToolTraceBlock(c, s, p, wb, msgKey, entries, !m.Failed)
		}
		viewLabel := cosWBViewLabel(m.View)
		// 「视图 · 工作台」对用户是噪音（对话本来就在工作台）；其它结构化视图标签保留。
		showView := viewLabel != "" && viewLabel != "工作台"
		if showView || len(m.Cards) > 0 || len(m.Items) > 0 {
			ui.Column(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
				// D2：view SSE 事件（真实字段才有）作为结构化行的上下文标签。
				if showView {
					ui.Row(c).FillWidth().Shrink(0).Margin(0, 0, 4, 0).Children(func() {
						ui.Text(c, "视图 · "+viewLabel).FontSize(textXs).TextColor(p.MutedForeground).
							Padding(1, 6).Radius(5).Background(p.Muted.Alpha(0.35))
					})
				}
				for _, cd := range m.Cards {
					card := cd
					key := cosWBCardKey(card)
					a.cosWBCardDecision(c, s, p, wb, wi, d, card, key != "" && key == activeCardKey)
				}
				// 与右栏去重：同一条事项右栏已露出（待办 tab 展开）时，中间不再重复画意见卡；
				// 右栏收起/切到别的模块，或该条不在右栏当前可见范围内时，中间照常画。
				rightVisible := cosWBRightVisibleItemSet(s, wb, wi, d)
				suppressed := make([]cosWorkStructuredItem, 0, len(m.Items))
				for _, it := range m.Items {
					item := it
					if item.Type == "card" && len(m.Cards) > 0 {
						continue
					}
					if rightVisible[item.ID] {
						suppressed = append(suppressed, item)
						continue
					}
					a.cosWBItemRow(c, s, p, wb, d, item)
				}
				if len(suppressed) > 0 {
					labels := make([]string, 0, len(suppressed))
					for _, it := range suppressed {
						labels = append(labels, cosWBSuppressedItemLabel(d, it))
					}
					ui.Column(c).FillWidth().Shrink(0).Margin(2, 0, 2, 4).Padding(6, 8).Radius(7).
						Background(p.Muted.Alpha(0.35)).Children(func() {
						// 不要只写「已在右侧列出 N 项」：明确这是工作台待办、逐项点名，
						// 避免被误读成 AI 查到的 N 个订单（2026-12-31 创始人截图反馈）。
						ui.Text(c, fmt.Sprintf("工作台待办已列在右侧「待办」（本批 %d 项）", len(suppressed))).
							FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Wrap()
						for _, label := range labels {
							ui.Text(c, "· "+label).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
						ui.Text(c, "点右栏条目直接处理；中间不重复显示。").
							FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					})
				}
			})
		}
		if len(m.Approvals) > 0 {
			a.cosWBApprovalCards(c, s, p, wb, m.Approvals)
		}
		if m.Mentions != nil && strings.TrimSpace(m.Mentions.Notice) != "" {
			// Orca 代理消息的「已交给/交接」行：纸飞机图标 + 单行/wrap 说明。
			// 文本仍是后端真实 mentions.notice（站内通知/待办），不改写语义。
			ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Start).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.Icon(c, luSend).Size(13, 13).TextColor(p.MutedForeground).Shrink(0).Margin(1, 0, 0, 0)
				ui.Text(c, m.Mentions.Notice).FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).Wrap()
			})
		}
		// Orca NativeChatAgentControls：回答完成后的轻量操作行（复制、置顶、时刻）。
		// 流式 frontier 不显示；Reply/Fork/Rewind 等没有协议的能力不放假按钮。
		if !(m.StartedAt > 0 && m.WorkedSeconds == 0) {
			hasCopy := strings.TrimSpace(m.Text) != ""
			if hasCopy || m.StartedAt > 0 {
				// Orca NativeChatAgentControls：正文下 mt-3.5（14px）、图标间 gap-1（4px）、
				// 色调 --chat-hint；更早的回复 hover 才显现，时刻也随 hover 淡入（不改版面高度）。
				controls := ui.Row(c.Key(s.key("wb-msgctl-"+msgKey))).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(4).Margin(14, 0, 0, 0)
				focusIn := controls.FocusWithin()
				ctrlOpacity := float32(1)
				if !latestAssistant && !rowHovered && !focusIn {
					ctrlOpacity = 0
				}
				timeOpacity := float32(0)
				if rowHovered || focusIn {
					timeOpacity = 1
				}
				controls.Opacity(ctrlOpacity).Children(func() {
					if hasCopy {
						a.cosWBCopyAction(c, p, s.key("wb-copy-"+msgKey),
							s.prefix+"wbmsg-copy:"+msgKey, m.Text)
						a.cosWBQuoteMessageAction(c, s, p, wb, msgKey, chatRole,
							cosWBChatRoleLabel(s), m.StartedAt, m.Text)
						// 回答里带表格时，在本机生成 .xlsx 下载；只导出已显示的表格，不重新查询后端。
						if len(cosWBChatTablesFromMarkdown(m.Text)) > 0 && cosWBChatTableExportAvailable() {
							tb := mgBtn(c.Key(s.key("wb-table-"+msgKey)), p, btnOpt{V: btnGhost, Sm: true, Label: "下载表格"})
							tb.Shrink(0)
							tb.Tooltip("把这条回答里的表格下载为 Excel（.xlsx）")
							if tb.Clicked() {
								if err := a.cosWBChatExportTable(m.Text); err != nil && wb != nil {
									wb.chatErr = "下载表格失败：" + err.Error()
								}
							}
						}
					}
					// 第2批：从此分叉新本地会话（复制到这条消息为止的前缀；原会话不动）。
					if wb != nil && !wb.busy {
						// Orca NativeChatForkAction：与复制/引用/置顶同一枚 24px 图标钮，
						// 悬停才出 tooltip；不再单画一个「分叉」文字按钮。
						fk := ghostIcon{w: 24, radius: 6, icon: 14, fg: cosWBHintColor(p), hoverFg: p.Foreground,
							hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond}
						if fk.build(c.Key(s.key("wb-fork-"+msgKey)), p, luWBFork,
							"从此分叉新会话（仅本地；复制到这条消息为止）").Clicked() {
							a.cosWBThreadFork(s, chatRole, idx)
						}
					}
					if wb != nil && wb.scroll != nil {
						a.cosWBScrollTopAction(c, s, p, wb, msgKey)
					}
					if m.StartedAt > 0 {
						cosWBChatTime(c, p, time.UnixMilli(m.StartedAt), cosWBChatMetaSize(wb), timeOpacity)
					}
					// 失败消息重试：只对最后一轮、纯文本可重试；移除失败交换后重发同一问题（不是平台续写）。
					if (m.Failed || m.Cancelled) && wb != nil && idx > 0 && idx == len(wb.chat[chatRole])-1 {
						if _, ok := cosWBRetryTarget(wb, chatRole); ok {
							if mgBtn(c.Key(s.key("wb-retry-"+msgKey)), p, btnOpt{
								V: btnGhost, Sm: true, Label: "重试",
							}).Shrink(0).Clicked() {
								a.cosWBRetryLast(s)
							}
						}
					}
				})
			}
			// AI 追问选择卡：后端 choices（旧后端只有 suggestions 时回退）。点一张卡发该卡的自然语言 say。
			if len(m.Choices) > 0 {
				ui.Column(c).FillWidth().Shrink(0).Padding(10, 12).Margin(8, 0, 0, 0).Radius(10).
					Border(1, p.Border.Alpha(0.8)).Background(p.Muted.Alpha(0.16)).Children(func() {
					ui.Text(c, "接下来想先看哪一项？").FontSize(textXs).TextColor(p.MutedForeground).
						Margin(0, 0, 6, 0).Wrap()
					ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
						for j, ch := range m.Choices {
							if j >= 4 {
								break
							}
							ch := ch
							disabled := wb != nil && wb.busy
							cb := mgBtn(c.Key(s.key(fmt.Sprintf("wb-choice-%s-%d", msgKey, j))), p, btnOpt{
								V: btnOutlineSm, Sm: true, Label: ch.Label, Disabled: disabled,
							})
							cb.Shrink(0)
							cb.Tooltip("点击直接发送：" + ch.Say)
							if cb.Clicked() && !disabled {
								a.cosWBSend(s, ch.Say)
							}
						}
					})
				})
			}
			// 本轮真实模型/深度分析/tokens/耗时/是否估算；旧消息没有 usage 不渲染。
			if meta := cosWBUsageMeta(m); meta != "" {
				ui.Text(c, meta).FontSize(cosWBChatMetaSize(wb)).TextColor(p.MutedForeground).
					Margin(4, 0, 0, 0).Wrap()
			}
		}
	})
}

// cosWBMsgRenderable 是否有可显示内容/正在工作占位。
// 首字前只有 StartedAt（无正文、无卡片/工具）也必须画「正在工作」，不能被当空消息跳过。
func cosWBMsgRenderable(m cosWorkChatMsg) bool {
	if strings.TrimSpace(m.Text) != "" || len(m.Cards) > 0 || len(m.Items) > 0 ||
		len(m.Tools) > 0 || len(m.ToolCalls) > 0 || len(m.Images) > 0 || len(m.Attachments) > 0 || len(m.Choices) > 0 ||
		len(m.Approvals) > 0 || m.Cancelled || m.Unload != nil || strings.TrimSpace(m.ImagePurpose) != "" {
		return true
	}
	return m.StartedAt > 0 && m.WorkedSeconds == 0
}

// cosWBDurationText 对齐 Orca formatNativeChatDuration：0 秒也如实显示，
// 满 1 小时用「X 小时 Y 分 Z 秒」，不把 61 分钟写成「61 分」。
func cosWBDurationText(sec int) string {
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%d 分 %d 秒", sec/60, sec%60)
	}
	return fmt.Sprintf("%d 小时 %d 分 %d 秒", sec/3600, (sec%3600)/60, sec%60)
}

// cosWBSendOptions 发送选项：默认发送（追加用户消息 + 助手占位，清空输入区）；
// retry 重试只复用已有用户问题并追加一次助手尝试，保留旧失败半截，也不动输入区草稿/待发附件。
type cosWBSendOptions struct {
	retry        bool
	reuseUserIdx int
	quote        *cosWBChatQuote
}

// cosWBSend 走 /chat/stream（SSE，带当前岗位与页面上下文）；status/tool/delta 实时显示，done 落正文。
// 失败如实显示；流提前结束但已有半截正文时保留正文并标明未收到 done（不假装完成）。
func (a *App) cosWBSend(s *cosPanel, text string) bool {
	return a.cosWBSendWithOptions(s, text, cosWBSendOptions{})
}

func (a *App) cosWBSendWithOptions(s *cosPanel, text string, opts cosWBSendOptions) bool {
	text = strings.TrimSpace(text)
	wb := cosWBGet()
	if wb == nil {
		return false
	}
	if opts.retry {
		if text == "" {
			return false
		}
	} else if text == "" && len(wb.images) == 0 {
		return false
	}
	if text == "" {
		// 旧 Slack 同款：只发图片不写字时用默认问句，仍按所选图片分类发送。
		text = cosWBImageDefaultQuestion
	}
	historyText := text
	// 发消息前确保当前租户+账号线程已加载/绑定身份，避免把消息写进旧身份线程。
	cosWBThreadsEnsure(s, wb)
	if wb.busy {
		return false
	}
	if s == nil || s.client == nil {
		wb.chatErr = "COS 服务未就绪，稍后再试"
		return false
	}
	// 发送前预检：原文与最终问句（含引用通知/系统补充）都不得超过后端 ChatIn.question 的 2000 字上限。
	// 超限不发送、不丢输入，只在输入区上方如实报错。
	if opts.retry {
		if msg := cosWBQuestionLimitError(s, text, opts.quote); msg != "" {
			wb.attachErr = msg
			return false
		}
	} else if msg := cosWBSendLimitError(s, wb, text); msg != "" {
		wb.attachErr = msg
		return false
	}
	if s.client.hc == nil {
		wb.chatErr = "COS 服务未就绪，稍后再试"
		return false
	}
	client := s.client
	cur, _ := client.tenantInfo()
	if cur == "" {
		wb.chatErr = "未登录"
		return false
	}
	// 无人车叫车消息：本地高精度预筛命中 → 异步解析并预填「任务生成单」，拦截本次 AI 发送；
	// 解析无结果/请求失败会恢复输入，并让同文下一次直接照常发 AI（不丢消息）。重试只重发原问题，不再拦截。
	if !opts.retry && a.cosTaskFormIntercept(s, wb, text) {
		return true
	}
	uid, _, _, _, _ := client.myIdentity()
	wi := cosWIGet()
	roleKey := cosWBChatRoleKey(s)
	roleLabel := cosWBChatRoleLabel(s)
	old := wb.chat[roleKey]
	reuseIdx := -1
	if opts.retry {
		reuseIdx = opts.reuseUserIdx
		if reuseIdx < 0 || reuseIdx >= len(old) || old[reuseIdx].Role != "user" {
			return false
		}
	}
	// 从通知点「对话」带来的上下文只发给对应岗位的这一问；切了岗位就丢弃，不串给新 Agent。
	// 重试沿用被重试那条用户消息自己的引用，不拿输入区当前通知上下文顶替。
	quote := wb.notice
	if opts.retry {
		quote = opts.quote
	}
	if quote != nil && quote.RoleKey != "" && quote.RoleKey != roleKey {
		quote = nil
	}
	// 待发图片快照（真实 data URL；后端 ChatIn.images 上限 3 张）。清空在发请求前，避免重复带图。
	// 重试只重发文本原问题，不带输入区当前待发图片/附件/@。
	var images []string
	if !opts.retry {
		images = append([]string(nil), wb.images...)
	}
	if len(images) > cosWBMaxImages {
		images = images[:cosWBMaxImages]
	}
	hasImages := len(images) > 0
	// 图片三选一（仅无人车能力 + owner/ops 生效；viewer/非无人车/旧路径一律不选=>不自动确认）。
	imageChoice := ""
	if hasImages && cosWBImageUnloadChooserVisible(s) {
		imageChoice = cosWBNormalizeImageChoice(wb.imagePurpose)
	}
	imagePurposeName, imagePurposeNote := cosWBImagePurposePayload(imageChoice)
	if hasImages && imagePurposeName == "" {
		imagePurposeName = "other"
	}
	questionText := text
	if hasImages {
		questionText = cosWBImagePurposePrefix(imageChoice) + text
	}
	if msg := cosWBQuestionLimitError(s, questionText, quote); msg != "" {
		wb.attachErr = msg
		return false
	}
	sendModel := strings.TrimSpace(wb.modelChoice)
	if len(images) > 0 {
		sendModel = "" // 带图只能走租户默认模型（后端 MODEL_VISION_UNSUPPORTED 一致）
	}
	sendDeep := wb.deep
	if len(images) > 0 {
		sendDeep = false // 带图不带 deep：不让未声明视觉能力的 chat_deep 路由接图
	}
	sentImages := make([]cosWBChatImage, 0, len(images))
	for i := range images {
		preview := cosWBImagePreview(images[i])
		if preview == "" {
			continue
		}
		name := ""
		if i < len(wb.imageNames) {
			name = wb.imageNames[i]
		}
		sentImages = append(sentImages, cosWBChatImage{Name: name, Preview: preview})
	}
	sentImageViews := cosWBChatImageViews(sentImages)
	// 待发 PDF/Excel 快照（真实 base64 只随本轮发出，不写线程）；清空在发请求前，避免重复带附件。
	var pendingAttachments []cosWBPendingAttachment
	if !opts.retry {
		pendingAttachments = append([]cosWBPendingAttachment(nil), wb.attachments...)
	}
	if len(pendingAttachments) > cosWBMaxAttachments {
		pendingAttachments = pendingAttachments[:cosWBMaxAttachments]
	}
	sentAttachments := make([]cosWBChatAttachment, 0, len(pendingAttachments))
	attachmentReqs := make([]cosChatAttachmentIn, 0, len(pendingAttachments))
	for _, at := range pendingAttachments {
		name := strings.TrimSpace(at.Name)
		if name == "" || at.Base64 == "" {
			continue
		}
		ext := strings.TrimPrefix(cosWBAttachmentExt(name), ".")
		typ := ""
		if ext == "pdf" {
			typ = "pdf"
		} else if ext != "" {
			typ = "excel"
		}
		sentAttachments = append(sentAttachments, cosWBChatAttachment{
			Filename: name, Type: typ, Extension: ext, Bytes: at.Bytes,
		})
		attachmentReqs = append(attachmentReqs, cosChatAttachmentIn{
			Filename: name, ContentBase64: at.Base64,
		})
	}
	var mentionIDs []string
	if !opts.retry {
		mentionIDs = cosWBMentionIDsForSend(wb, text)
	}
	historyOld := old
	if opts.retry {
		// 重试问题会作为本轮 question 单独发出；历史只取被重试问题之前的内容，
		// 不把同一个问题/失败半截再喂一次，避免重复上下文。
		historyOld = old[:reuseIdx]
	}
	history := make([]map[string]string, 0, 6)
	for i := len(historyOld) - 1; i >= 0 && len(history) < 6; i-- {
		m := historyOld[i]
		if strings.TrimSpace(m.Text) == "" {
			continue
		}
		r := "user"
		if m.Role == "assistant" {
			r = "assistant"
		}
		content := m.Text
		if m.Role == "user" && m.Quote != nil {
			// 让 Agent 记得此前带通知上下文的问题；展示/线程仍只显示用户原话 + 单行来源。
			content = cosWBQuestionWithQuote(content, m.Quote)
		}
		history = append([]map[string]string{{"role": r, "content": content}}, history...)
	}
	wb.chatErr = ""
	if opts.retry {
		// 重试不动输入区：正在写的草稿、图片/附件、@ 与通知引用都保留，用户随时可继续写。
		wb.attachErr = ""
	} else {
		wb.input, wb.attachErr = "", ""
		wb.images, wb.imageNames, wb.imageThumbs = nil, nil, nil
		wb.imagePurpose = ""
		wb.attachments = nil
		wb.pendingMentions = nil
		wb.notice = nil
		// 发出的提问记入本岗位会话的 ↑ 历史；当前草稿槽（内存+落盘）清空。
		wbHistory.Add(cosWBHistoryBoxKey(s, roleKey, wb.sessionID), historyText)
		a.cosWBDraftStorePersist(s, wb, roleKey, strings.TrimSpace(wb.sessionID))
	}
	wb.gen++
	gen := wb.gen
	startedAt := time.Now()
	streamCtx, streamCancel := context.WithCancel(context.Background())
	wb.turnID, wb.streamCancel, wb.cancelRequested = "", streamCancel, false
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	turnUserIdx := len(old)
	if opts.retry {
		turnUserIdx = reuseIdx
		wb.chat[roleKey] = append(old, cosWorkChatMsg{RoleKey: roleKey, Role: "assistant", StartedAt: startedAt.UnixMilli()})
	} else {
		wb.chat[roleKey] = append(old,
			cosWorkChatMsg{RoleKey: roleKey, Role: "user", Text: text, Quote: quote, SentAt: startedAt.UnixMilli(),
				Images: sentImages, imageViews: sentImageViews, Attachments: sentAttachments, ImagePurpose: imageChoice},
			cosWorkChatMsg{RoleKey: roleKey, Role: "assistant", StartedAt: startedAt.UnixMilli()},
		)
	}
	wb.busy, wb.status, wb.scrollToEnd, wb.followEnd = true, "正在连接助手…", true, true
	// 用户消息立即落盘（空助手占位在存储层剥离）；回答在完成/报错终态统一保存。
	cosWBThreadsSavePanel(s, wb)
	question := cosWBQuestionWithQuote(cosDataAskAugment(questionText), quote)
	// 岗位上下文：后端 _ui_context_note 只收白名单字段；role_label 已登记。
	ctxMap := map[string]any{
		"screen":      cosSecInbox,
		"screen_name": "工作台",
		"role_label":  roleLabel,
	}
	if cosTenantIsUnmanned(s) {
		ctxMap["screen_name"] = "无人车工作台"
	}
	// 第3批：把当前选中的真实事项作为对象上下文带给后端（entity_type/entity_id/title）。
	// 只作指代提示；不改变工具权限/审批，后端仍用只读工具核实。没有真实选中项就不带。
	if sel := cosWBSelectedContext(wi, wb); len(sel) > 0 {
		for k, v := range sel {
			ctxMap[k] = v
		}
	}
	onEvent := func(ev cosChatStreamEvent) {
		a.cosMutateState(s, func() {
			if wb.gen != gen {
				return
			}
			msgs := wb.chat[roleKey]
			if len(msgs) == 0 || msgs[len(msgs)-1].Role != "assistant" {
				return
			}
			idx := len(msgs) - 1
			switch ev.Type {
			case "status":
				if strings.TrimSpace(ev.Text) != "" {
					wb.status = ev.Text
				}
			case "turn":
				if strings.TrimSpace(ev.TurnID) != "" {
					wb.turnID = ev.TurnID
				}
			case "cancelled":
				wb.cancelRequested = true
			case "tool":
				if strings.TrimSpace(ev.Tool) != "" {
					wb.status = cosWBToolProgressStatus(ev.Tool)
					msgs[idx].Tools = append(msgs[idx].Tools, cosAIToolTrace{Tool: ev.Tool, ResultChars: ev.Chars, Result: ev.Result})
					msgs[idx].ToolCalls = append(msgs[idx].ToolCalls, cosWBToolCall{Tool: ev.Tool, Args: ev.Args, Chars: ev.Chars, Result: ev.Result})
					wb.chat[roleKey] = msgs
				}
			case "delta":
				if ev.Text != "" && !wb.cancelRequested {
					msgs[idx].Text += ev.Text
					wb.chat[roleKey] = msgs
					wb.scrollToEnd = wb.followEnd
					wb.status = "正在生成回答…"
				}
			case "view":
				if len(ev.View) > 0 {
					msgs[idx].View = ev.View
					wb.chat[roleKey] = msgs
				}
			case "item":
				// 通用协议条目：真实收件箱派生的结构化待办，跟回答一起呈现（不是模型编造）。
				if len(ev.Item) > 0 {
					b, _ := json.Marshal(ev.Item)
					var it cosWorkStructuredItem
					if json.Unmarshal(b, &it) == nil && it.ID != "" {
						msgs[idx].Items = append(msgs[idx].Items, it)
						wb.chat[roleKey] = msgs
					}
				}
			case "card":
				if len(ev.Card) > 0 {
					b, _ := json.Marshal(ev.Card)
					var cd cosWorkStructuredCard
					if json.Unmarshal(b, &cd) == nil && (cd.ID != "" || cd.WorkItemID != "") {
						msgs[idx].Cards = append(msgs[idx].Cards, cd)
						wb.chat[roleKey] = msgs
					}
				}
			case "done":
				if ev.Response != nil {
					if ans := strings.TrimSpace(ev.Response.Answer); ans != "" {
						msgs[idx].Text = cosDataAskDisplayText(ev.Response.Answer)
					}
					if ev.Response.Model != "" {
						msgs[idx].Model = ev.Response.Model
					}
					if ev.Response.TraceID != "" {
						msgs[idx].TraceID = ev.Response.TraceID
					}
					if len(ev.Response.ToolTrace) > 0 {
						msgs[idx].Tools = ev.Response.ToolTrace
					}
					if ch := cosAIChoicesFromResp(ev.Response); len(ch) > 0 {
						msgs[idx].Choices = ch
					}
					if ev.Response.Usage != nil {
						u := *ev.Response.Usage
						msgs[idx].Usage = &u
					}
					msgs[idx].Deep = ev.Response.Deep
					if aps := cosAIApprovalsFromResp(ev.Response); len(aps) > 0 {
						msgs[idx].Approvals = aps
					}
					if ev.Response.Mentions != nil {
						msgs[idx].Mentions = cosWBCloneChatMentions(ev.Response.Mentions)
					}
					// 后端真实抽取元数据（页/表/字符/是否截断）回写到本轮用户消息；不覆盖正文。
					if len(ev.Response.Attachments) > 0 && turnUserIdx >= 0 && turnUserIdx < len(msgs) &&
						turnUserIdx != idx && msgs[turnUserIdx].Role == "user" {
						msgs[turnUserIdx].Attachments = append([]cosWBChatAttachment(nil), ev.Response.Attachments...)
					}
					wb.chat[roleKey] = msgs
				}
				// 流式 done：回答已完整写入，落盘一次（避免按 delta 每帧写盘）。
				cosWBThreadsSavePanel(s, wb)
			}
		})
	}
	go func() {
		defer streamCancel()
		resp, err := client.aiChatStreamContextWithImageChoice(streamCtx, "", "", question, history, ctxMap, images, imagePurposeName, imagePurposeNote, sendModel, sendDeep, mentionIDs, attachmentReqs, onEvent)
		a.cosMutateState(s, func() {
			if c2, _ := client.tenantInfo(); c2 != cur {
				return
			}
			if u2, _, _, _, _ := client.myIdentity(); u2 != uid {
				return
			}
			if wb.gen != gen {
				return
			}
			// 流式完成/报错/空回答等所有终态：在回调退出时统一保存当前线程。
			defer cosWBThreadsSavePanel(s, wb)
			cancelled := wb.cancelRequested || err == errCosChatCancelled
			wb.turnID, wb.streamCancel, wb.cancelRequested = "", nil, false
			wb.busy, wb.status = false, ""
			msgs := wb.chat[roleKey]
			var last *cosWorkChatMsg
			if len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" {
				last = &msgs[len(msgs)-1]
				last.WorkedSeconds = int(time.Since(startedAt).Seconds())
				if last.WorkedSeconds < 1 {
					last.WorkedSeconds = 1
				}
			}
			if cancelled {
				// 真停止：保留已生成半截；状态行标明「已停止生成」，不冒充失败/完成，不自动发队列。
				if last != nil {
					last.Cancelled = true
					last.Failed = false
				}
				wb.chatErr = ""
				wb.scrollToEnd = wb.followEnd
				return
			}
			if err != nil {
				// 上游报错：没有正文就移除占位；已有半截正文则保留并显示失败（不假装完成）。
				if last != nil {
					if !cosWBMsgRenderable(*last) {
						wb.chat[roleKey] = msgs[:len(msgs)-1]
					} else {
						// Orca NativeChatWorkingStatus：失败结束显示「X 后失败」，不是「工作了 X」。
						last.Failed = true
					}
				}
				wb.chatErr = err.Error()
				wb.scrollToEnd = wb.followEnd
				return
			}
			if last == nil {
				wb.chatErr = "COS 助手没有返回正文，请重试"
				return
			}
			if resp != nil {
				if ans := strings.TrimSpace(resp.Answer); ans != "" {
					last.Text = cosDataAskDisplayText(resp.Answer)
				}
				if resp.Model != "" {
					last.Model = resp.Model
				}
				if resp.TraceID != "" {
					last.TraceID = resp.TraceID
				}
				if len(resp.ToolTrace) > 0 {
					last.Tools = resp.ToolTrace
				}
				if ch := cosAIChoicesFromResp(resp); len(ch) > 0 {
					last.Choices = ch
				}
				if resp.Usage != nil {
					u := *resp.Usage
					last.Usage = &u
				}
				last.Deep = resp.Deep
				if aps := cosAIApprovalsFromResp(resp); len(aps) > 0 {
					last.Approvals = aps
				}
				if resp.Mentions != nil {
					last.Mentions = cosWBCloneChatMentions(resp.Mentions)
				}
				if len(resp.Attachments) > 0 && turnUserIdx >= 0 && turnUserIdx < len(msgs) &&
					msgs[turnUserIdx].Role == "user" {
					msgs[turnUserIdx].Attachments = append([]cosWBChatAttachment(nil), resp.Attachments...)
					wb.chat[roleKey] = msgs
				}
				if strings.TrimSpace(resp.ErrorMessage) != "" {
					last.Failed = true
					wb.chatErr = resp.ErrorMessage
				}
			}
			if !cosWBMsgRenderable(*last) {
				wb.chat[roleKey] = msgs[:len(msgs)-1]
				if wb.chatErr == "" {
					wb.chatErr = "COS 助手没有返回正文，请重试"
				}
			} else if err == nil && !cancelled && hasImages && imageChoice == cosWBImagePurposeUnload &&
				resp != nil && strings.TrimSpace(resp.ErrorMessage) == "" {
				// 贴图卸货确认：用户明确选了「1 卸货确认」且本轮成功 → 后台按真实 unload_request/任务定位并确认。
				uc := &cosWBUnloadConfirm{State: cosWBUnloadStateLocating, Message: "正在按车牌/任务号定位今日待卸任务…"}
				if resp.UnloadRequest != nil {
					uc.ApprovalID = strings.TrimSpace(resp.UnloadRequest.ID)
				}
				last.Unload = uc
				wb.chat[roleKey] = msgs
				autoAnswer := strings.TrimSpace(resp.Answer)
				if autoAnswer == "" {
					autoAnswer = last.Text
				}
				go a.cosWBRunAutoUnload(s, cur, uc, autoAnswer, resp.UnloadRequest)
			}
			wb.scrollToEnd = wb.followEnd
		})
		// 对话结束后重拉工作台：源端回读可能核销了自动委托（订单已签收等），计数立即对齐。
		// 只在仍停留在统一工作台时拉；测试/其它分区不额外发请求。
		if s.section == cosSecInbox && cosWorkbenchSidebarActive() {
			a.cosWIFetch(s)
		}
		// 第2批/第5项：本轮真正结束后统一处理队列——普通成功才自动发下一条；
		// 点过「停止并发送下一条」则等 busy=false 后只发队首。失败/停止保留队列可重试。
		// 终态闭包经 Window.Update/a.update 是「投递到主线程后立即返回」的异步调度：
		// 若在流 goroutine 里直接调用，这里读到的 busy 仍是 true，会提前返回——
		// 真机表现：当前回答已停止，队列却不自动发下一条。再投递一次，保证排在终态之后。
		a.cosMutateState(s, func() {
			a.cosWBQueueAfterTurn(s, roleKey, gen, err)
		})
	}()
	return true
}

// cosWBAnswerPreview 长回答的精简预览：按换行边界截到约 180 字，避免截坏代码块/表格。
// 返回预览、全文字数与是否可折叠。短回答、单行长段落、含代码块或表格的回答不折叠。
func cosWBAnswerPreview(text string) (string, int, bool) {
	const limit = 180
	clean := strings.TrimRight(text, " \t\r\n")
	total := len([]rune(clean))
	if total <= limit || strings.Contains(clean, "```") ||
		strings.Contains(clean, "\n|") || strings.HasPrefix(clean, "|") {
		return "", total, false
	}
	lines := strings.Split(clean, "\n")
	var b strings.Builder
	n, last := 0, 0
	for i, line := range lines {
		lr := len([]rune(line))
		add := lr
		if b.Len() > 0 {
			add++
		}
		if b.Len() > 0 && n+add > limit {
			break
		}
		if b.Len() > 0 {
			b.WriteString("\n")
			n++
		}
		b.WriteString(line)
		n += lr
		last = i + 1
		if n >= limit {
			break
		}
	}
	if last == 0 || last >= len(lines) {
		return "", total, false
	}
	preview := strings.TrimRight(b.String(), " \t\r\n")
	if preview == "" || len([]rune(preview)) >= total {
		return "", total, false
	}
	return preview, total, true
}

// cosWorkbenchRight 右侧：待办（主页）+ 功能模块区（Orca 右栏 activity bar）。
// 非无人车：当前 tab 由 section 派生（看板/订单/客户/库存/分析/资料/全部任务）或 rules 摘要；
// 非待办 tab 由 cosWBRightTabsPanel 渲染，待办沿用原待办实现。
func (a *App) cosWorkbenchRight(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, wb *cosWBState, d *cosWorkInboxResp) {
	if !cosTenantIsUnmanned(s) {
		if tab := cosWBRightActiveTab(s, wb); tab != cosWBRightTabTodo {
			a.cosWBRightTabsPanel(c, s, p, wb, tab)
			return
		}
	}
	role := cosWBRoleKey(wi)
	todo, _, done := cosWBTotals(s, d)
	todos := cosWBFilteredItems(d, role, "todo")
	waits := cosWBFilteredItems(d, role, "waiting")
	loadedTodos := len(todos)
	q := strings.TrimSpace(wi.todoQuery)
	if q != "" {
		todos = cosWBSearchItems(todos, q)
		waits = cosWBSearchItems(waits, q)
	}
	// Orca 状态分组：需要你选择（待确认卡）/进行中（流程+委托）/等待中（等回读）。
	cards := make([]cosWorkInboxItem, 0, len(todos))
	others := make([]cosWorkInboxItem, 0, len(todos))
	for _, it := range todos {
		if it.Kind == "card" {
			cards = append(cards, it)
		} else {
			others = append(others, it)
		}
	}
	doneItems := cosWBDoneItems(d, role)
	if q != "" {
		doneItems = cosWBSearchItems(doneItems, q)
	}
	planned := cosWBPlannedEvents(d, role)
	execSt := cosWBExecSt
	autoCount := 2 + len(cosWBEnabledRules(execSt))
	ui.Column(c).Width(a.cosWBRightEffectiveWidth(c, s, wb)).Shrink(0).FillHeight().Padding(0, 10, 8, 10).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7)).Children(func() {
		a.cosWBRightHeader(c, s, p, wb)
		ui.Row(c).FillWidth().Padding(2, 6, 4, 0).Children(func() {
			ui.TextInput(c.Key(s.key("wb-todo-search")), &wi.todoQuery).FillWidth().Height(30).Radius(6).
				Placeholder("搜单号、客户、规则或标题（只查已加载的待办）")
		})
		if q != "" {
			ui.Row(c).FillWidth().Padding(0, 6, 4, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "只筛选待办；已计划和自动化不会跟着变。").
					FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("wb-todo-search-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空"}).Shrink(0).Clicked() {
					wi.todoQuery = ""
				}
			})
		}
		ui.Row(c).FillWidth().Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "截至 "+orDash(d.AsOfLabel)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1)
			if label := cosWBRightLoadedLabel(todo, loadedTodos, len(todos), q); label != "" {
				ui.Text(c, label).FontSize(cosTextMeta).
					TextColor(p.MutedForeground).Shrink(0)
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 2, 8, 2).Children(func() {
				// Orca 式分段（2027-01-02）：只有「需要你决定 / 处理中」默认展开；
				// 其余分段默认收起（组头整行可点，带计数），空分段不再铺一行「暂时没有…」占位。
				// 需要你选择：待确认卡（approve/reject），不折叠。
				a.cosWBGroupHead(c, s, p, "need", "需要你决定", len(cards), false, false, "", nil, "", nil)
				if len(cards) == 0 {
					if q != "" {
						cosWBMutedLine(c, p, "没有符合搜索条件的待决定事项（只搜了已加载的待办）")
					} else {
						cosWBMutedLine(c, p, "暂时没有等你决定的事")
					}
				} else {
					for i := range cards {
						a.cosWorkbenchRightRow(c, s, p, wb, cards[i], wb.selectedID == cards[i].ID)
					}
				}
				// 进行中：流程人工步 / 委托催办。
				a.cosWBGroupHead(c, s, p, "active", "处理中", len(others), false, false, "", nil, "", nil)
				if len(others) == 0 {
					if q != "" {
						cosWBMutedLine(c, p, "没有符合搜索条件的处理中事项（只搜了已加载的待办）")
					} else {
						cosWBMutedLine(c, p, "暂时没有正在处理的事")
					}
				} else {
					shownOthers := others
					if !wb.showMore && len(shownOthers) > cosWBListLimit {
						shownOthers = shownOthers[:cosWBListLimit]
					}
					for i := range shownOthers {
						a.cosWorkbenchRightRow(c, s, p, wb, shownOthers[i], wb.selectedID == shownOthers[i].ID)
					}
					if len(others) > cosWBListLimit {
						label := fmt.Sprintf("再显示 %d 项", len(others)-cosWBListLimit)
						if wb.showMore {
							label = "收起"
						}
						if mgBtn(c.Key(s.key("wb-more")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).
							Shrink(0).Margin(0, 8, 2, 2).Clicked() {
							wb.showMore = !wb.showMore
						}
					}
				}
				// 等待中：默认折叠；空了只留组头不铺占位行（搜索态如实说搜空）。
				a.cosWBGroupHead(c, s, p, "waiting", "等结果", len(waits), len(waits) > 0, wb.showWaiting,
					"wb-wait-fold", func() { wb.showWaiting = !wb.showWaiting }, "", nil)
				if len(waits) == 0 && q != "" {
					cosWBMutedLine(c, p, "没有符合搜索条件的等结果事项（只搜了已加载的待办）")
				} else if len(waits) > 0 && wb.showWaiting {
					for i := range waits {
						a.cosWorkbenchRightRow(c, s, p, wb, waits[i], wb.selectedID == waits[i].ID)
					}
				}
				// 已安排：未来的提醒 / 升级时间（真值，不预测）；默认只露 3 条，空了只留组头。
				a.cosWBGroupHead(c, s, p, "planned", "已安排", len(planned), false, false, "", nil, "", nil)
				if len(planned) > 0 {
					shownPlanned := planned
					if !wb.showPlanned && len(shownPlanned) > 3 {
						shownPlanned = shownPlanned[:3]
					}
					for i := range shownPlanned {
						a.cosWBPlanRow(c, s, p, shownPlanned[i], i)
					}
					if len(planned) > 3 {
						label := fmt.Sprintf("再显示 %d 项", len(planned)-3)
						if wb.showPlanned {
							label = "收起"
						}
						if mgBtn(c.Key(s.key("wb-plan-more")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).
							Shrink(0).Margin(0, 8, 2, 2).Clicked() {
							wb.showPlanned = !wb.showPlanned
						}
					}
				}
				// 已完成：今天结束的具体事项（点开可看详情），默认折叠；空了只留组头。
				closedCount := done
				if q != "" {
					closedCount = len(doneItems)
				}
				a.cosWBGroupHead(c, s, p, "closed", "已完成", closedCount, done > 0, wb.showClosed,
					"wb-closed-fold", func() { wb.showClosed = !wb.showClosed }, "", nil)
				if wb.showClosed {
					if len(doneItems) == 0 {
						if q != "" {
							cosWBMutedLine(c, p, "没有符合搜索条件的已完成事项（只搜了已加载的待办）")
						} else {
							cosWBMutedLine(c, p, "已完成的事还没有展开明细，目前只有数量")
						}
					} else {
						shownDone := doneItems
						if len(shownDone) > 10 {
							shownDone = shownDone[:10]
						}
						for i := range shownDone {
							a.cosWorkbenchRightRow(c, s, p, wb, shownDone[i], wb.selectedID == shownDone[i].ID)
						}
						if q != "" {
							cosWBMutedLine(c, p, fmt.Sprintf("搜到 %d 件（今天已完成共 %d 件）", len(doneItems), done))
						} else if done > len(shownDone) {
							cosWBMutedLine(c, p, fmt.Sprintf("今天已完成共 %d 件，这里显示最近 %d 件", done, len(shownDone)))
						}
					}
				}
				// 自动运行：自动安排的状态 + 已开启的自动规则（默认折叠，点组头展开；「管理」常驻组头）。
				a.cosWBGroupHead(c, s, p, "automation", "自动运行", autoCount, true, wb.showAuto,
					"wb-auto-fold", func() { wb.showAuto = !wb.showAuto }, "管理", func() { a.cosWBAutoManageOpen(s) })
				if wb.showAuto {
					a.cosWBAutomationRows(c, s, p, execSt)
				}
			})
		})
		a.cosWBRightResizeHandle(c, s, p, wb)
	})
}

// cosWIRowDisplay 右栏待办行的两行文案（Orca ActivityInboxRow：who/what + 小上下文）。
// 后端委托标题是「核查 <单号> 的 R10「部分发货未发齐」，给出处理建议」这类长模板，
// 142 条铺在 342px 栏里全是同一句话；行里只留「单号/对象」+「规则名 · 客户」，
// 完整标题留在上方「当前事项」和点击后的明细里，不删数据、不改动作。
// cosWBSuppressedItemLabel 把「已在右侧展示」的待办用和右栏一致的短标签点名，
// 避免只写「这 3 项」让人误以为是 AI 查到的订单；右栏列表才是这些事项的处理面。
func cosWBSuppressedItemLabel(d *cosWorkInboxResp, it cosWorkStructuredItem) string {
	if wi, ok := cosWBFindInboxItem(d, it.ID); ok {
		primary, secondary := cosWIRowDisplay(wi)
		primary = strings.TrimSpace(primary)
		if primary == "" {
			primary = strings.TrimSpace(it.Title)
		}
		switch wi.Kind {
		case "delegation":
			if id := strings.TrimSpace(wi.ObjectID); id != "" && !strings.Contains(primary, id) {
				primary = strings.TrimSpace(primary + " #" + id)
			}
			if secondary != "" {
				primary = strings.TrimSpace(primary + " " + cosChatStreamClip(secondary, 24))
			}
		case "flow":
			if secondary != "" {
				primary = strings.TrimSpace(primary + " " + cosChatStreamClip(secondary, 24))
			}
		}
		if primary != "" {
			return primary
		}
	}
	if title := strings.TrimSpace(it.Title); title != "" {
		return cosChatStreamClip(title, 36)
	}
	if rid := strings.TrimSpace(it.RuleID); rid != "" && strings.TrimSpace(it.Object.OrderNo) != "" {
		return rid + " " + strings.TrimSpace(it.Object.OrderNo)
	}
	if id := strings.TrimSpace(it.ID); id != "" {
		return id
	}
	return "未命名待办"
}

func cosWIRowDisplay(it cosWorkInboxItem) (primary, secondary string) {
	title := strings.TrimSpace(it.Title)
	ruleLabel := ""
	if i := strings.Index(title, "「"); i >= 0 {
		rest := title[i+len("「"):]
		if j := strings.Index(rest, "」"); j >= 0 {
			ruleLabel = strings.TrimSpace(rest[:j])
		}
	}
	if ruleLabel == "" {
		ruleLabel = strings.TrimSpace(it.RuleID)
	} else if rid := strings.TrimSpace(it.RuleID); rid != "" && !strings.Contains(ruleLabel, rid) {
		ruleLabel = rid + " " + ruleLabel
	}
	first := func(vals ...string) string {
		for _, v := range vals {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
		return ""
	}
	customer, obj := strings.TrimSpace(it.Customer), strings.TrimSpace(it.ObjectID)
	action := ""
	switch it.Kind {
	case "flow":
		// 流程步标题「步骤：单号」→ 主行单号，次行步骤名 + 规则。
		if a := strings.SplitN(title, "：", 2); len(a) == 2 {
			action, primary = strings.TrimSpace(a[0]), strings.TrimSpace(a[1])
		} else if a := strings.SplitN(title, ":", 2); len(a) == 2 {
			action, primary = strings.TrimSpace(a[0]), strings.TrimSpace(a[1])
		}
		if primary == "" {
			primary = first(it.OrderNo, it.Subject, obj, customer, title)
		}
	case "delegation":
		// 委托标题「核查 <单号> 的 Rxx「规则名」，给出处理建议」→ 主行单号。
		if i := strings.Index(title, " 的 "); i > 0 {
			left := strings.TrimSpace(title[:i])
			for _, v := range []string{"请核查", "核查", "请核对", "核对", "请处理", "处理", "请跟进", "跟进"} {
				if strings.HasPrefix(left, v) {
					left = strings.TrimSpace(strings.TrimPrefix(left, v))
					break
				}
			}
			primary = left
		}
		if primary == "" {
			primary = first(it.OrderNo, it.Subject, customer, obj, title)
		}
	default:
		primary = title
		if primary == "" {
			primary = first(it.OrderNo, it.Subject, customer, obj, it.ID)
		}
	}
	if primary == "" {
		primary = first(title, it.ID)
	}
	parts := make([]string, 0, 3)
	if action != "" && !strings.Contains(primary, action) {
		parts = append(parts, action)
	}
	if ruleLabel != "" && !strings.Contains(primary, ruleLabel) {
		parts = append(parts, ruleLabel)
	}
	if customer != "" && !strings.Contains(primary, customer) {
		parts = append(parts, customer)
	}
	// 规则码存在时不再把对象号塞进第二行；没有规则码时用对象号补足上下文。
	if obj != "" && obj != customer && !strings.Contains(primary, obj) && strings.TrimSpace(it.RuleID) == "" {
		parts = append(parts, "对象 "+obj)
	}
	secondary = strings.Join(parts, " · ")
	if secondary == "" {
		if s := strings.TrimSpace(it.Summary); s != "" {
			secondary = cosChatStreamClip(s, 48)
		}
	}
	return primary, secondary
}

func (a *App) cosWorkbenchRightRow(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, it cosWorkInboxItem, selected bool) {
	primary, secondary := cosWIRowDisplay(it)
	primary, secondary = cosPlainText(primary), cosPlainText(secondary)
	b := ui.ButtonBase(c.Key(s.key("wb-right-"+it.ID))).FillWidth().Shrink(0).Radius(8).Padding(6, 8).
		AlignItems(ui.Start).Gap(8).Margin(0, 0, 2, 0).Label(primary)
	b.Children(func() {
		// 16px 级别的类型块，替代裸字符列表；Orca inbox 行左侧是头像/图标。
		glyph := cosWIKindGlyph(it.Kind)
		glyphInk := p.MutedForeground
		if it.State == "done" {
			glyph = "✓"
			glyphInk = cosIndGreen(p)
		}
		ui.Column(c).Width(18).Height(18).Radius(5).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
			Margin(1, 0, 0, 0).Background(p.Muted.Alpha(0.7)).Children(func() {
			ui.Text(c, glyph).FontSize(11).TextColor(glyphInk)
		})
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, primary).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
				// 同一订单的多条委托对象不同（如 8116/8117/8118）；把对象号放主行避免看起来重复。
				if it.Kind == "delegation" && it.ObjectID != "" && !strings.Contains(primary, it.ObjectID) {
					ui.Text(c, "#"+it.ObjectID).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
				}
				if it.State == "done" {
					if ago := cosWBAgoLabel(it.ClosedAt); ago != "" {
						ui.Text(c, ago).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
					}
				} else if w := cosWIWaitedText(it.WaitedMinutes); w != "" {
					ui.Text(c, strings.TrimPrefix(w, "已等 ")).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			if secondary != "" {
				ui.Text(c, secondary).FontSize(cosTextMeta).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…").Margin(2, 0, 0, 0)
			}
		})
	})
	if b.Clicked() {
		wb.selectedID = it.ID
		// 点条目直接开统一处理窗口（Orca 式状态清单：右栏只做分组，不再顶部挂详情/动作）。
		a.cosTreatOpen(s, it, "right")
	}
	if selected {
		// Orca inbox selected：无边框、仅填充；右栏是白色画布，SidebarAccent=白会看不见，故用 Muted。
		b.Background(p.Muted.Alpha(0.9))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
}

// cosWIKindGlyph 右栏行的类型图标（Orca：审批/问题/登录/host 有各自 glyph；这里映射三类真实 WorkItem）。
func cosWIKindGlyph(kind string) string {
	switch kind {
	case "card":
		return "☑"
	case "flow":
		return "↻"
	case "delegation":
		return "→"
	case "agent_improvement":
		return "✦"
	}
	return "·"
}

func (a *App) cosWorkbenchDetail(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, wb *cosWBState, d *cosWorkInboxResp, it cosWorkInboxItem) {
	ui.Column(c).FillWidth().Margin(4, 0, 6, 0).Padding(8, 10).Radius(8).
		Background(p.Muted.Alpha(0.45)).Border(1, p.Border.Alpha(0.55)).Children(func() {
		ui.Text(c, "当前事项"+func() string {
			if it.RuleID != "" {
				return " · " + it.RuleID
			}
			return ""
		}()).FontSize(cosTextMeta).FontWeight(600).TextColor(cosWBOrangeInk(p))
		ui.Text(c, cosPlainText(it.Title)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		meta := cosWIItemMeta(it)
		if meta != "" {
			ui.Text(c, meta).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 2, 0).Wrap()
		}
		if strings.TrimSpace(it.Summary) != "" {
			ui.Text(c, cosPlainText(it.Summary)).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 4, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Wrap().Children(func() {
			if mgBtn(c.Key(s.key("wb-treat-"+it.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "处理"}).Shrink(0).Clicked() {
				a.cosTreatOpen(s, it, "right")
			}
			if s.client != nil && s.client.cosCanOperate() {
				for _, act := range it.Actions {
					label := cosWIActionLabel(act)
					if label == "" {
						continue
					}
					if wi.busy[it.ID] {
						ui.Text(c, "处理中…").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
						continue
					}
					if mgBtn(c.Key(s.key("wb-act-"+it.ID+"-"+act)), p, btnOpt{V: btnPrimary, Sm: true, Label: label}).Shrink(0).Clicked() {
						a.cosWIDo(s, it, act)
					}
				}
			} else if len(it.Actions) > 0 {
				ui.Text(c, "当前账号仅可查看：请有审批权限的人处理").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
			}
			if it.Kind == "flow" {
				if mgBtn(c.Key(s.key("wb-board-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
					a.cosboardOpenRule(s, it.RuleID)
				}
			}
			if it.ObjectID != "" {
				if mgBtn(c.Key(s.key("wb-order-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "看订单"}).Shrink(0).Clicked() {
					a.cosOpenOrderByNo(s, it.ObjectID)
				}
			}
		})
		if e := wi.actErr[it.ID]; e != "" {
			ui.Text(c, "失败："+e).FontSize(cosTextMeta).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Text(c, "处理结果以平台核对为准。").
			FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	})
}
