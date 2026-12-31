package app

// COS「问 Agent」页内对话抽屉（阶段二第 9 项；单 E 2026-12-28 从「跳首页预填」
// 改为页内抽屉——用户原话「直接跳转到首页了 不合理，应该在当前页面对话才对」，
// navigate("") 跳首页路径已删）。
//
// 真值（读码摸的，2026-12-27/28，别猜）：
//   - 会话绑定：服务端按 thread metadata.botDm 解析发言 bot
//     （server-go internal/server/bots.go resolveTurnBot/botAuthorForThread）；
//     POST /api/bots/:id/dm/new（client.NewBotDM）建绑 bot 的 DM 线程
//     （标题=bot 名、模型=bot 的模型），UpdateThread 可改标题；
//     botDm 线程免自动归档（threadshttp/autoarchive.go），旧线程仍可 GET。
//     所以每个分区各调一次 dm/new = 一条独立线程 = 一个分区一个对话。
//   - 发送：共享 socket（a.socket）发 generate_response，
//     帧体 {threadId, model?, userMessage:{role:"user",parts}}
//     （bin/tui/api/websocket.ts:14 注释钉死；model 可省，线程自带模型；
//     用户在底部模型菜单选过则帧内带 model 兑底，见 cos_agent_model.go）。
//     与主界面 composer 同一帧型（composer_state.go cmpPayload）。
//   - 回复：不做流式；轮询 GET /api/threads/:id（client.Thread）拿完整消息，
//     助手回复落库后出现在 Messages 里。抽屉开着才轮询，关/切即停（gen 计数）。
//
// 红线：分区摘要只拼内存数据（各分区包级单例 / cosPanel），除会话本身零新网络
// 请求；只动 COS 自己的文件；审批永远是人在客户端亲手操作，bot 只答不动手。
//
// 跟单 H（2026-12-28）：输入区/消息区对齐首页 composer 与 message() 的视觉基线。
// 为什么不能直接复用 composer() 栈（读码真值，不是猜）：
//  1. composer() 绑死 a.current/a.cmp 状态机：submit→cmpSubmit(key)→cmpSend 用
//     a.socket + a.state(key) 台账 + a.generating[key]，还会渲染附件条/slash 菜单/
//     @ 引用/语音/stash 队列等一整套首页件（派单明确不搬）；
//  2. 抽屉活在 /cos 页，与主视图的 a.current 并存，同一份 a.draft[key]/cmp 状态
//     会串；
//  3. 仓内先例也是这么做的：侧问（ux34）没复用主 composer，另有自己的提交路。
// 所以按派单清单复制视觉与按键行为（取数处均有注释指向真源）。
//
// 对等切片（2026-12-28，创始人「对话框全功能对等优先」）逐件处置结论：
//   搬：① 逐条消息复制按钮（首页 message() 同款 ghostIcon+WriteClipboard）；
//       ② 添加文件（轻量路径版：同一 mygo.Dialog.Open 选文件，非图片附件
//       同首页 cmpParts 真值分支——路径作为 text part 随消息发出，bot 自读；
//       图片 dataURL 上传管线不搬，耦合 cmpAtt 读取/限额/预览状态机）；
//       ③ 优化提示词（直接复用首页 poAction，slot 按线程 id，Alma 侧能力不涉 COS 边界）。
//   不搬（具体理由见回报）：选项目（线程工作区属 bot，换=写操作越红线）、
//       slash/@ 补全（composer key 状态机强绑）、语音（a.sp 录音状态机属 composer）、
//       队列面板（生成中是「不重发+停止」语义，创始人已确认）、消息完整菜单
//       （编辑/重发/删除/版本强绑主线程台账，抽屉是纯轮询快照无台账）。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// COS 助手 bot 不再写死某个全局 id：切流后每个租户实例独立，
// 统一按 slug=cos 动态解析（cosAlmaBotIDBySlug）；缺失时抽屉/侧栏明确提示
// 「当前租户尚未配置 COS 助手」，不再静默失败或误指别的实例 bot。

const (
	cosAskPollInterval = 1500 * time.Millisecond // 抽屉开着才轮询
	cosAskPageSize     = 20                      // 分页页大小（ThreadWindow tail/before，真值见 api/client.go:174）
	cosAskHTTPTimeout  = 15 * time.Second
)

// cosAskPage 一个分区的已加载消息页（分页模型，替掉旧的 30 条截断）：
// msgs 累积已加载（新→旧在前为路径序），total=路径总长，oldest=最旧已加载
// id（""=已到路径头），lolder=正在拉上一页。
type cosAskPage struct {
	msgs   []api.Message
	total  *int
	oldest string
	lolder bool
}

// cosAskState 抽屉状态（包级单例；不动 cosPanel 结构体）。
// 一个分区一条线程（thr），切分区切对话；msgs 是轮询回来的服务端消息。
type cosAskState struct {
	open    bool
	section string
	// mode: ""/"alma" = Alma 机器人线程（教练模式等）；"data" = COS 台账数据助手
	// （POST /v1/tenants/{tid}/chat，只读真值）。底部常驻输入默认走 data。
	mode            string
	dataReqGen      int  // data 请求代号：只被新请求/重置推进；收起/切分区不丢在途回答
	dataScrollToEnd bool // 下一帧数据抽屉滚到末尾（新消息/打开）
	focusPending    bool // 数据抽屉输入框首次出现时 AutoFocus
	thr             map[string]string
	pages           map[string]*cosAskPage     // 每分区已加载消息页（分页）
	dataMsgs        map[string][]cosDataAskMsg // data 模式：每分区本地对话（/chat 无服务端线程）
	dataScroll      map[string]*ui.ScrollState // data 模式：每分区滚动位置（跟随最新）
	atts            map[string][]string        // 每分区待发送的文件路径（对等切片：首页附件条的轻量路径版）
	// rebuilt 每分区是否已自动重建过线程（404/409 自愈只试一次，防死循环）；
	// 开关抽屉/切分区即重置。
	rebuilt       map[string]bool
	pending       string // 最近发出、尚未落库的用户消息（乐观气泡）
	input         string
	model         string            // 轮询回来的线程模型真值（显示优先 modelSel，见 cos_agent_model.go）
	modelSel      map[string]string // 每分区用户所选模型 Key（""=跟随机器人默认；显示/发送/切换都以它优先）
	modelOrig     map[string]string // 每分区机器人默认模型（首次轮询捕获；选「默认」时 PATCH 还原用）
	modelSeq      map[string]int    // 每分区选择计数：PATCH 回调按它丢弃旧选择结果
	models        []api.Model       // /api/models 缓存（底部模型菜单列表，首次打开拉一次）
	modelsAsking  bool              // 模型列表拉取中（防每帧/每次打开重复请求）
	modelsErr     string            // 模型列表拉取失败信息（菜单里中文报错+重试）
	modelMenuOpen bool              // 底部模型菜单开/关
	// 引用（cos_agent_quote.go）：每分区待发送引用列表（发送成功/关抽屉清空）
	// 与最近一次引用操作的提示（去重/超上限替换，渲染在引用卡下方）。
	quotes    map[string][]cosAskQuote
	quoteNote string
	busy      bool // 线程创建/首条发送中
	// generating 是轮询回来的线程 isGenerating（api.Thread 真值字段，2026-12-27）：
	// COS 助手跑 tool-Bash 查真值时没有 text 部分，没这行指示抽屉会全空白像卡死。
	generating bool
	err        string
	gen        int // 开/关/切分区 +1；旧轮询循环见到就走
}

var cosAskSt *cosAskState

// cosAskGet 懒建单例（只在主线程路径调用：视图与开关抽屉）。
func cosAskGet() *cosAskState {
	if cosAskSt == nil {
		cosAskSt = &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}, atts: map[string][]string{}, rebuilt: map[string]bool{},
			dataMsgs: map[string][]cosDataAskMsg{}, modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{},
			quotes: map[string][]cosAskQuote{}}
	}
	if cosAskSt.dataMsgs == nil {
		cosAskSt.dataMsgs = map[string][]cosDataAskMsg{}
	}
	return cosAskSt
}

// cosAskReset 退出/换账号/换租户时清空 COS 助手对话状态（含 dataMsgs、在途回答代号、滚动）。
// 2026-12-30 审阅 P0：原先是包级单例且切租户不清理，会把上一账号的对话/历史带给下一个账号。
func cosAskReset() {
	cosVoiceCancel() // 换租户/换账号先停掉录音并释放麦克风
	nextGen := 1
	if cosAskSt != nil {
		nextGen = cosAskSt.gen + 1
	}
	cosAskSt = &cosAskState{
		gen: nextGen, thr: map[string]string{}, pages: map[string]*cosAskPage{},
		dataMsgs: map[string][]cosDataAskMsg{}, dataScroll: map[string]*ui.ScrollState{},
		atts: map[string][]string{}, rebuilt: map[string]bool{},
		modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{},
		quotes: map[string][]cosAskQuote{},
	}
}

// cosAskOpenFor 展开本分区抽屉（入口唯一：底部常驻对话框——创始人 2026-12-28
// 「不要：问agent，直接下面有对话框就行」，头部全局按钮已全删）。
// firstMessage 非空时作为首条消息自动发出（逐卡「问助手」预填）；空=只建线程
// 不发消息（点输入框/发送用户自己文本的场景）。
func (a *App) cosAskOpenFor(s *cosPanel, section, firstMessage string) {
	st := cosAskGet()
	if st.open && st.section == section && st.mode != "data" {
		if st.busy {
			return // 线程创建中：不重复起
		}
		if st.thr[section] != "" && strings.TrimSpace(firstMessage) != "" {
			gen := st.gen
			st.pending, st.err = firstMessage, ""
			a.cosAskSend(s, section, st.thr[section], firstMessage, nil, nil, gen, false)
		}
		return
	}
	st.gen++
	gen := st.gen
	st.open, st.section, st.err, st.pending, st.generating, st.model, st.modelMenuOpen = true, section, "", "", false, "", false
	st.mode, st.busy = "alma", false
	st.rebuilt = map[string]bool{} // 线程自愈重建配额：每次开抽屉/切分区重置
	// 引用：每次新开/切分区从空列表开始（关抽屉时已清，这里兜底切分区路径）。
	st.quotes[section], st.quoteNote = nil, ""
	if st.thr[section] != "" {
		st.input = ""
		if strings.TrimSpace(firstMessage) != "" {
			st.pending, st.err = firstMessage, ""
			a.cosAskSend(s, section, st.thr[section], firstMessage, nil, nil, gen, false)
		}
		a.cosAskPollLoop(s, section, gen)
		return
	}
	st.busy = true
	go a.cosAskEnsureThread(s, section, firstMessage, gen)
}

// cosAskClose 收起回单行。
func (a *App) cosAskClose() {
	cosVoiceCancel() // 关抽屉先停掉录音并释放麦克风
	st := cosAskGet()
	st.gen++
	st.open = false
	// 取消/关抽屉清空该分区引用（创始人 2026-12-30 口径：引用不跨开关存活）。
	if st.quotes != nil {
		st.quotes[st.section] = nil
	}
	st.quoteNote = ""
}

// cosAskEnsureThread 建本分区的 COS 助手线程（dm/new + 改标题）；
// firstMessage 非空则建好后自动发出（乐观气泡先显示；发出是交互的一部分，
// 页内对话没有「去确认」的机会）。空=只建线程。
func (a *App) cosAskEnsureThread(s *cosPanel, section, prompt string, gen int) {
	a.cosAskEnsureThreadEx(s, section, prompt, gen, true)
}

// cosAskThreadGone 线程已不在：404（被删/换租户）或 409（路径被清，
// window_anchor_gone）。抽屉轮询遇这两种错误自愈重建而不是永远报通用错。
// 纯函数，测试靶。
func cosAskThreadGone(err error) bool {
	var he *api.Error
	if errors.As(err, &he) {
		return he.Status == 404 || he.Status == 409
	}
	return false
}

// cosAskEnsureThreadEx 与 cosAskEnsureThread 相同；startPoll=false 供轮询循环
// 自愈重建复用（旧循环会自己跟到新线程，再起一个循环会双循环并发合并）。
func (a *App) cosAskEnsureThreadEx(s *cosPanel, section, prompt string, gen int, startPoll bool) {
	st := cosAskGet()
	c := a.client
	if c == nil {
		a.cosMutateState(s, func() {
			if st.gen != gen {
				return
			}
			st.busy, st.err = false, "Orvia 服务未就绪，稍后再试"
		})
		return
	}
	go func() {
		// 按 slug=cos 动态解析当前租户实例的 COS 助手 bot（不写死全局 id）。
		botID, err := a.cosAlmaBotIDBySlug("cos")
		var tid string
		if err == nil {
			ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
			tid, err = c.NewBotDM(ctx, botID)
			if err == nil {
				// 标题按设计：COS 助手 · <分区>（dm/new 只给 bot 名，改一下）。
				if _, err2 := c.UpdateThread(ctx, tid, map[string]any{
					"title": "COS 助手 · " + cosAskSectionLabel(section),
				}); err2 != nil {
					err = err2
				}
			}
			cancel()
		}
		a.cosMutateState(s, func() {
			if st.gen != gen {
				return // 已关/已切：线程不记不发
			}
			st.busy = false
			if err != nil {
				st.err = "会话创建失败：" + err.Error()
				return
			}
			st.thr[section], st.err = tid, ""
			if strings.TrimSpace(prompt) != "" {
				st.pending = prompt
			}
		})
		if err != nil {
			return
		}
		// 用户在建线程前就选过模型：线程级 PATCH 应用（发送帧还会带 model 兑底）。
		if cosAskGet().modelSel[section] != "" {
			a.cosAskApplyModel(s, section)
		}
		if strings.TrimSpace(prompt) != "" {
			a.cosAskSend(s, section, tid, prompt, nil, nil, gen, true)
		}
		// 首开路径也要起轮询（2026-12-27 创始人真机报「对话无结果」的根因：
		// 之前只有重开抽屉才起 poll，首开后 bot 回复永远不进抽屉）。
		// tid 直传：thr 写入还在异步队列，从状态读会拿到空。
		if startPoll {
			a.cosAskPollLoop(s, section, gen, tid)
		}
	}()
}

// cosAskSendPayload 组装 generate_response 帧体：用户选了模型则帧内带 model
// （服务端优先帧体，线程级 PATCH 未落库也生效）。纯函数，测试靶。
func cosAskSendPayload(threadID string, parts []api.Part, selModel string) map[string]any {
	payload := map[string]any{
		"threadId": threadID,
		"userMessage": map[string]any{
			"role":  "user",
			"parts": parts,
		},
	}
	if selModel != "" {
		payload["model"] = selModel
	}
	return payload
}

// cosAskSend 经共享 socket 发一轮 generate_response（与主界面 composer 同帧型）。
// first=true 是自动发出的首条（失败要清乐观气泡并如实报错）。
// cosAskPasteHandler 粘贴进 COS 助手输入框：图片→临时文件、文件列表→路径，
// 都进 st.atts（现有附件机制：随消息作 text part 发出，COS 助手 bot 本机自读，
// 同「添加文件」路径）；纯文本返回 false 走输入框默认粘贴。
// 剪贴板 API 真值同首页 composer（composer_attach.go cmpPaste：
// svc.ReadClipboardData(transfer.PNG / FileList+URIList)）。
func (a *App) cosAskPasteHandler(c *ui.Context, s *cosPanel) func(string) bool {
	return func(text string) bool {
		st := cosAskGet()
		svc := c.Services()
		if files, err := svc.ReadClipboardData(transfer.FileList, transfer.URIList).Files(); err == nil && len(files) > 0 {
			a.cosMutateState(s, func() { st.atts[st.section] = append(st.atts[st.section], files...) })
			return true
		}
		if data, err := svc.ReadClipboardData(transfer.PNG).Read(transfer.PNG); err == nil && len(data) > 0 {
			f := filepath.Join(os.TempDir(), fmt.Sprintf("cos-ask-%d.png", time.Now().UnixNano()))
			if os.WriteFile(f, data, 0o600) == nil {
				a.cosMutateState(s, func() { st.atts[st.section] = append(st.atts[st.section], f) })
				return true
			}
		}
		return false
	}
}

// quotes 是本次发送消费的引用列表：发送成功才从状态里清掉（只清本次消费的
// id，发送完成前新加的引用保留）；失败保留引用，用户可原样重发。
func (a *App) cosAskSend(s *cosPanel, section, threadID, text string, atts []string, quotes []cosAskQuote, gen int, first bool) {
	sock, c := a.socket, a.client
	if sock == nil || c == nil {
		a.cosMutateState(s, func() {
			if st := cosAskGet(); st.gen == gen {
				st.pending, st.err = "", "Orvia 服务未连接，发送失败"
			}
		})
		return
	}
	// parts：文本 + 每个附件路径一条 text part（同首页 cmpParts 非图片分支真值，
	// composer_state.go:913；路径型附件由 bot 在本机自读，不走 dataURL 上传管线）。
	parts := []api.Part{}
	if strings.TrimSpace(text) != "" {
		parts = append(parts, api.Part{Type: "text", Text: text})
	}
	for _, pth := range atts {
		parts = append(parts, api.Part{Type: "text", Text: pth})
	}
	payload := cosAskSendPayload(threadID, parts, cosAskGet().modelSel[section])
	go func() {
		err := sock.Send(a.ctxOrBg(), "generate_response", payload)
		a.cosMutateState(s, func() {
			st := cosAskGet()
			if st.gen != gen {
				return
			}
			if err != nil {
				if first {
					st.pending = ""
				}
				st.err = "发送失败：" + err.Error()
				return // 引用保留：用户可原样重发
			}
			if len(quotes) > 0 && st.quotes != nil {
				st.quotes[section] = cosAskQuoteDrop(st.quotes[section], quotes)
				st.quoteNote = ""
			}
		})
	}()
}

// cosAskSubmit 输入区「发送」/Enter：把文本（可带附件路径）发进当前分区线程；
// 收了返回 true（调用方据此清空输入框，同首页 composer 的 submit→SetText("") 路数）。
// 附件：同首页 cmpParts 的非图片分支真值——路径作为 text part 随消息发出
// （composer_state.go:913 case !img && at.filePath != ""），COS 助手 bot 在本机自读。
// 引用：有引用时空输入也允许发送（自动带「请解释/处理以上引用内容」），
// 引用块注入在用户输入之前（cos_agent_quote.go cosAskQuotePrompt）。
func (a *App) cosAskSubmit(s *cosPanel, text string) bool {
	st := cosAskGet()
	text = strings.TrimSpace(text)
	atts := st.atts[st.section]
	quotes := st.quotes[st.section]
	if (text == "" && len(atts) == 0 && len(quotes) == 0) || st.busy || st.generating {
		return false // 生成中不可再发；空消息不发（首页 cmpCanSubmit：有文本/附件/引用才发）
	}
	tid := st.thr[st.section]
	if tid == "" {
		return false // 线程还没建好（开着抽屉等创建），建好后首条会自动发
	}
	gen := st.gen
	send := a.cosCoachDecorate(s, st.section, text)
	if len(quotes) > 0 {
		if text == "" {
			send = cosAskQuotePrompt(quotes, "") // 空输入：引用块+自动处理提示（无用户输入可教练，不装饰）
		} else {
			send = cosAskQuotePrompt(quotes, send) // 引用块在前，用户输入在后
		}
	}
	st.input, st.pending, st.err = "", send, ""
	st.atts[st.section] = nil
	a.cosAskSend(s, st.section, tid, send, atts, quotes, gen, false)
	return true
}

// cosAskPickFiles 「添加文件」：同一 mygo.Dialog.Open 选文件（真值：首页
// cmpPickFiles 同款，composer_attach.go:84）；目录同首页行为——不当附件，
// 路径进输入框（composer_attach.go:113 文件夹分支）。文件只 stat 验在，
// 不进首页 cmpAtt 状态机（读取/限额/预览/上传管线强绑 composer key）。
func (a *App) cosAskPickFiles(s *cosPanel) {
	if a.win == nil {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Multiple: true})
		if err != nil || len(paths) == 0 {
			return // 取消/打不开：静默（取消同首页；真错不弹窗，抽屉轻问答只在抽屉内如实报错都不必）
		}
		a.cosMutateState(s, func() {
			st := cosAskGet()
			for _, pth := range paths {
				if stt, serr := os.Stat(pth); serr == nil && stt.IsDir() {
					st.input = strings.TrimSpace(st.input + " " + pth) // 目录：路径进输入框（同首页文件夹行为）
					continue
				}
				st.atts[st.section] = append(st.atts[st.section], pth)
			}
		})
	}()
}

// cosAskStop 停止生成。真值（读码钉死，2026-12-28）：共享 socket 发
// stop_generation {threadId}（bin/tui/api/websocket.ts:15 注释 + events.go:797
// 既有路同帧型）；服务端停当前轮，轮询见 isGenerating=false 后「正在想…」
// 与停止态自然退去。找不到更合适的 HTTP 端点，就用这条 socket 路。
func (a *App) cosAskStop(s *cosPanel, threadID string) {
	sock := a.socket
	if sock == nil {
		a.cosMutateState(s, func() { cosAskGet().err = "Orvia 服务未连接，无法停止" })
		return
	}
	gen := cosAskGet().gen
	go func() {
		err := sock.Send(a.ctxOrBg(), "stop_generation", map[string]any{"threadId": threadID})
		a.cosMutateState(s, func() {
			if st := cosAskGet(); st.gen == gen && err != nil {
				st.err = "停止失败：" + err.Error()
			}
		})
	}()
}

// cosAskPollLoop 抽屉开着才轮询：1.5s 一次拿线程完整消息整体覆盖；
// 关抽屉/切分区（gen 变）即停。流式不做，完整消息即可。
// knownTid：调用方已知的线程 id（首开路径里 thr 的写入还在异步队列里，
// 从状态读会拿到空串直接退出——2026-12-27 创始人真机报「对话无结果」
// 的第二层根因）；空则回落到状态。
// 自愈（2026-12-29 创始人截图「消息拉取失败」根因链）：线程 404/409
// （被删/换租户/路径被清）时自动重建一次 DM 线程，本循环跟上新 id，
// 不再永远轮询一个死线程刷通用错误。
func (a *App) cosAskPollLoop(s *cosPanel, section string, gen int, knownTid ...string) {
	c := a.client
	if c == nil {
		return
	}
	tid := ""
	if len(knownTid) > 0 {
		tid = knownTid[0]
	}
	if tid == "" {
		tid = cosAskGet().thr[section]
	}
	if tid == "" {
		return
	}
	go func() {
		for {
			time.Sleep(cosAskPollInterval)
			if st := cosAskGet(); st.gen != gen || !st.open || st.section != section {
				return
			}
			// 自愈重建后 thr 会被换成新线程 id：跟上它，而不是继续拉旧 id。
			if cur := cosAskGet().thr[section]; cur != tid {
				if cur == "" {
					// 重建中（thr 已清、新线程还没建好）：停拉旧线程。
					continue
				}
				tid = cur
			}
			ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
			// 分页轮询：只拉最近一页（tail），不再全量读（旧服务器忽略窗口参数
			// 仍回全量，MessagesTotal 为 nil 时兼容退化，真值 api/client.go:174）。
			twm, err := c.ThreadWindow(ctx, tid, cosAskPageSize, "", 0)
			cancel()
			a.cosMutateState(s, func() {
				st := cosAskGet()
				if st.gen != gen {
					return
				}
				if err != nil {
					st.err = "消息拉取失败：" + err.Error()
					// 线程没了：自愈重建一次（防死循环；开关抽屉重置配额）。
					// 重建写入新 thr 后，本循环下轮自动跟上。
					if cosAskThreadGone(err) && !st.rebuilt[section] {
						st.rebuilt[section] = true
						delete(st.thr, section)
						delete(st.pages, section)
						tid = "" // 重建完成前本循环停拉旧线程
						a.cosAskEnsureThreadEx(s, section, "", gen, false)
					}
					return
				}
				st.err = ""
				pg := st.pages[section]
				if pg == nil {
					pg = &cosAskPage{}
					st.pages[section] = pg
				}
				// 合并新尾页（2026-12-28 真机「抽屉只显示 user 气泡」根因修复）：
				// 旧逻辑「total 与尾 id 都没变 → 认为无新消息、跳过合并」——但流式
				// 生成时助手消息早已存在（同 id、同 total），只是 text 分片陆续到齐；
				// 一跳过，抽屉就永远停在 [user, 助手空壳]（空壳 text 被过滤 → 只剩
				// user 气泡），而 cosDiagWatch 走 c.Thread 每轮看最新 text 所以卡片
				// 诊断结论反而有。现在一律经 cosAskMergePage 合并（边界拼接已保更早页）。
				cosAskMergePage(pg, twm.Messages, twm.MessagesTotal)
				st.generating = twm.IsGenerating
				st.model = twm.Model
				// 首次轮询捕获机器人默认模型（选「默认」时 PATCH 还原用）；
				// 用户已选过则不再覆盖（modelOrig 保持最初的机器人默认）。
				if st.modelSel[section] == "" && st.modelOrig[section] == "" && twm.Model != "" {
					st.modelOrig[section] = twm.Model
				}
				// 服务端已落库那条用户消息 → 乐观气泡退役（按文本对账）。
				if st.pending != "" {
					for _, m := range pg.msgs {
						if m.Message.Role == "user" && cosAskTextOf(m) == st.pending {
							st.pending = ""
							break
						}
					}
				}
			})
		}
	}()
}

// cosAskDockVisible 底部常驻 COS 助手对话框是否显示。
// AI 助手分区正在与某个小诺助手对话时，该页已有自己的输入条，再显示底部
// 全局「COS 助手」对话框会变成两个输入框（2026-12-30 创始人截图报障）。
// AI 助手目录页（未选助手）和其它分区照常显示。
func cosAskDockVisible(sec string, ai *cosAIState) bool {
	if sec == cosSecAI && ai != nil && ai.activeAssistant() != nil {
		return false
	}
	// 统一工作台自带 Agent 会话输入区；底部再挂一个「问 COS 助手」会出现两个输入框
	// （2026-12-30 真机截图验收）。工作台的输入已带岗位/页面上下文并走 /chat/stream。
	if sec == cosSecInbox {
		return false
	}
	return true
}

// cosAskBarView 底部常驻对话框单行（入口唯一）：每个分区内容区底部固定一条
// 「问 COS 助手…」输入行（+发送），始终可见；点输入框/发消息即展开消息流，
// 收起钮回单行（创始人 2026-12-28：「不要：问agent，直接下面有对话框就行」
// 「整体的功能区都要这样」）。
func (a *App) cosAskBarView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAskGet()
	submitKey := "Enter"
	if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
		submitKey = sk
	}
	var ta ui.Element
	a.cosVoiceStatusLine(c, p, cosVoiceTargetAskBar)
	ui.Row(c).FillWidth().Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
		Padding(8, 12, 10, 12).AlignItems(ui.Center).Children(func() {
		box := ui.Box(c.Key("cos-ask-bar")).Grow(1).MinWidth(0)
		box.Children(func() { ta = ui.TextInput(c.Key("cos-ask-bar-in"), &st.input) })
		barHint := "问 COS 助手…"
		if cosCoachTenantOK(s) {
			barHint = "问教练：这一步我该怎么做？"
		}
		ta.Grow(1).MinWidth(0).Placeholder(barHint).
			OnPaste(a.cosAskPasteHandler(c, s)).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if kbSFormat(k.Mods, k.Key) != submitKey {
					return false
				}
				if text := strings.TrimSpace(k.Text()); text != "" || len(st.quotes[st.section]) > 0 {
					// 有引用时空输入也允许发送（自动带处理提示，cosAskSubmit 口径）
					a.cosAskBarSend(s, text)
					k.SetText("")
					st.input = ""
				}
				return true
			})
		a.cosVoiceMicButton(c, s, p, cosVoiceTargetAskBar, 28)
		ui.Button(c.Key("cos-ask-bar-send"), "发送").Shrink(0).Margin(6, 0, 0, 0).
			OnClick(func() {
				if text := strings.TrimSpace(st.input); text != "" || len(st.quotes[st.section]) > 0 {
					a.cosAskBarSend(s, text)
					st.input = ""
				}
			})
	})
	// 点输入框即展开消息流（创始人：「点输入框/发消息即展开消息流」）。
	// section 取页面当前分区 s.section，不是抽屉自己的 st.section——后者首开时
	// 为空串，导致标题「COS 助手 ·」截断+线程串错（创始人 2026-12-27 真机报）。
	if ta.Valid() && ta.Focused() && !st.open {
		if cosCoachTenantOK(s) {
			a.cosAskOpenFor(s, s.section, "")
		} else {
			a.cosAskOpenData(s, s.section, "")
		}
	}
}

// cosAskBarSend 底部单行发送：普通 COS 助手走 COS 台账数据助手（/chat，只读真值）；
// 教练模式仍走 Alma 教练机器人线程（保留教练课程上下文）。
func (a *App) cosAskBarSend(s *cosPanel, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if cosCoachTenantOK(s) {
		a.cosAskOpenFor(s, s.section, a.cosCoachDecorate(s, s.section, text))
		return
	}
	a.cosAskOpenData(s, s.section, text)
}

// cosAskCardBtn 逐卡「问助手」小按钮（预填该卡关键数字，只拼内存数据）；
// 创始人删的是分区头部的全局按钮，逐卡小按钮明确保留。
func (a *App) cosAskCardBtn(c *ui.Context, s *cosPanel, key, section, prompt string) ui.Element {
	return ui.Button(c.Key(key), "问助手").Shrink(0).OnClick(func() {
		a.cosAskOpenData(s, section, prompt)
	})
}

// cosAskRuleJump 规则→分区跳转映射。2026-12-28 创始人「点击处理的位置不对」→
// 改成带规则过滤进流程看板：那才有这一规则实例的步骤/断点/推进（人点+回读）。
// 有流程模板的规则 = R1/R2/R3/R4/R5/R7/R8/R9/R10/R11（R6 同步中断无模板 → 不跳）。
func cosAskRuleJump(rule string) string {
	switch strings.TrimSpace(rule) {
	case "R1", "R2", "R3", "R4", "R5", "R7", "R8", "R9", "R10", "R11":
		return cosSecBoard
	}
	return ""
}

// cosAskPromptAlertRule 单张报警规则卡的预填：规则/标题/命中数/负责人。
func cosAskPromptAlertRule(r cosAlertRule) string {
	return cosAskJoin(
		"【承诺 OS · 报警】规则 "+r.Rule+" "+r.Title,
		fmt.Sprintf("%d 条命中 · 负责人 %s", r.Count, orDash(r.Owner)),
		"这条报警我需要怎么处理？",
	)
}

// cosAskPromptAlertNote 单张通知卡的预填：标题/状态/时间/摘要。
func cosAskPromptAlertNote(n cosWfNote) string {
	lines := []string{
		"【承诺 OS · 报警通知】" + orDash(n.Title),
		"状态 " + orDash(n.Status) + " · " + cosalertsTime(n.At),
	}
	if s := strings.TrimSpace(n.Summary); s != "" {
		lines = append(lines, s)
	}
	lines = append(lines, "这条通知我需要怎么处理？")
	return cosAskJoin(lines...)
}

// cosAskMergePage 把新拉的尾页合进已加载页（旧「noNew 短路」已删，见调用点注释）：
// 内容变了（流式 text 到齐）但 total/尾 id 未变时也要用新页覆盖尾部；重算 oldest。
// 纯逻辑，测试靶。
func cosAskMergePage(pg *cosAskPage, page []api.Message, total *int) {
	pg.msgs = cosMergeLoaded(pg.msgs, page)
	if total != nil && len(pg.msgs) >= *total {
		pg.oldest = "" // 已加载覆盖全路径=到头
	} else if len(pg.msgs) > 0 {
		pg.oldest = pg.msgs[0].ID
	}
	if total != nil {
		pg.total = total
	}
}

// cosMergeLoaded 新尾页与已加载列表在边界 id 处拼接（已加载更早页保留）；
// 找不到边界就整体替换（如实不编）。纯函数，测试靶。
func cosMergeLoaded(loaded, page []api.Message) []api.Message {
	if len(page) == 0 {
		return loaded
	}
	first := page[0].ID
	for i, m := range loaded {
		if m.ID == first {
			out := make([]api.Message, 0, i+len(page))
			out = append(out, loaded[:i]...)
			return append(out, page...)
		}
	}
	return page
}

// cosAskLoadOlder 「加载更早的消息」：before=最旧已加载 id 拉上一页前插。
func (a *App) cosAskLoadOlder(s *cosPanel, section string) {
	st := cosAskGet()
	pg := st.pages[section]
	c := a.client
	if pg == nil || pg.lolder || pg.oldest == "" || c == nil {
		return
	}
	tid := st.thr[section]
	if tid == "" {
		return
	}
	gen := st.gen
	pg.lolder = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
		twm, err := c.ThreadWindow(ctx, tid, 0, pg.oldest, cosAskPageSize)
		cancel()
		a.cosMutateState(s, func() {
			st := cosAskGet()
			if st.gen != gen {
				return
			}
			pg := st.pages[section]
			if pg == nil {
				return
			}
			pg.lolder = false
			if err != nil {
				if cosAskThreadGone(err) {
					// 锚点/线程没了（被删/换租户/路径被清）：丢页让轮询用新尾页重建，
					// 不把可恢复错误挂成死错误行；轮询 404 时另有线程级自愈。
					delete(st.pages, section)
					return
				}
				st.err = "加载更早消息失败：" + err.Error()
				return
			}
			if len(twm.Messages) == 0 || (len(pg.msgs) > 0 && pg.msgs[0].ID == twm.Messages[0].ID) {
				// 空页/重复页：到头了，如实标记，不重复前插。
				pg.oldest = ""
				return
			}
			pg.msgs = append(append([]api.Message{}, twm.Messages...), pg.msgs...)
			if twm.MessagesOffset != nil && *twm.MessagesOffset == 0 {
				pg.oldest = "" // 服务端告知已到路径头
			} else if len(pg.msgs) > 0 {
				pg.oldest = pg.msgs[0].ID
			}
		})
	}()
}

// cosAskDrawerView 内容区底部的对话抽屉：占 40%，分区内容压缩到上方继续可见。
func (a *App) cosAskDrawerView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAskGet()
	if !st.open {
		return
	}
	if st.mode == "data" {
		a.cosAskDataDrawerView(c, s, p)
		return
	}
	ui.Column(c.Key("cos-ask-drawer")).FillWidth().Shrink(0).HeightPercent(40).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		// 头：COS 助手 · <分区> + 收起
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "COS 助手 · "+cosAskSectionLabel(st.section)).
				FontSize(textSm).LineHeight(lhSm).FontWeight(500).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if mgBtn(c.Key(s.key("cos-coach-drawer-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: cosCoachToggleLabel()}).Shrink(0).Clicked() {
				a.cosCoachToggle(s)
			}
			if tid := st.thr[st.section]; tid != "" {
				ui.Button(c.Key("cos-ask-open-alma"), "在小诺打开").Shrink(0).Margin(0, 6, 0, 0).OnClick(func() {
					a.navigate(tid) // 提升为 Alma 完整线程视图（文件/变更/终端等）
				})
			}
			ui.Button(c.Key("cos-ask-close"), "收起").Shrink(0).Margin(0, 6, 0, 0).OnClick(func() {
				a.cosAskClose()
			})
		})
		if cs := cosCoachGet(); s.client != nil && ((cs.enabled && cs.tenant == s.client.tenant) || (s.client.platform && cs.err != "")) {
			coachLine := "教练模式已开启：顶部教练条可点「去这一步」或「问教练」。"
			coachColor := p.Primary
			switch {
			case s.client.platform && cs.err != "":
				// 平台管理员没有租户岗位课程：明确说明原因，不再静默无反应。
				coachLine = cs.err
				coachColor = p.Destructive
			case cs.loading:
				coachLine = "教练模式：正在加载你的课程…"
			case cs.err != "":
				coachLine = "教练模式：" + cs.err
			default:
				if ti, si, ok := cosCoachPick(cs.tasks, cs.progress); ok {
					task, step := cs.tasks[ti], cs.tasks[ti].Steps[si]
					coachLine = "教练模式已开启：" + task.Title + " · 第 " + itoa(si+1) + " 步「" + step.Title + "」。顶部教练条可点「去这一步」或「问教练」。"
				} else if len(cs.tasks) > 0 {
					coachLine = "教练模式：当前角色的 P0 课程已完成。"
				}
			}
			ui.Text(c, coachLine).FontSize(textXs).LineHeight(lhXs).TextColor(coachColor).Margin(0, 12, 2, 12).Wrap()
		}
		if st.err != "" {
			cosErrLine(c, p, st.err)
		}
		if st.busy {
			cosLoadingLine(c, p)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Padding(4, 12, 8, 12).Children(func() {
				// 分页列表（替掉旧的 30 条截断）：未加载完就给「加载更早」。
				pg := st.pages[st.section]
				var msgs []api.Message
				if pg != nil {
					msgs = pg.msgs
				}
				if pg != nil && pg.oldest != "" && pg.total != nil && len(msgs) < *pg.total {
					if pg.lolder {
						ui.Text(c, "加载更早消息中…").FontSize(textXs).LineHeight(lhXs).
							TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
					} else {
						ui.Button(c.Key("cos-ask-older"), "加载更早的消息").Shrink(0).
							Margin(2, 0, 4, 0).OnClick(func() { a.cosAskLoadOlder(s, st.section) })
					}
				}
				all := msgs
				for _, m := range msgs {
					if txt := cosAskTextOf(m); strings.TrimSpace(txt) != "" {
						user := m.Message.Role == "user"
						a.cosAskBubble(c, p, user, txt)
						// 逐条「引用/复制」按钮（引用是 cos_agent_quote.go 新功能；
						// 复制同首页 message() 真值——ghostIcon luCopy + WriteClipboard
						// mainpane.go:353，另加 ux21Copy 轻提示：图标短暂变对勾）。
						row := ui.Row(c).FillWidth().Margin(1, 0, 0, 0)
						if user {
							row.Justify(ui.End)
						}
						row.Children(func() {
							qfg := p.MutedForeground
							if cosAskQuoteHas(st.quotes[st.section], m.ID) {
								qfg = p.Primary // 已在引用中：常亮提示
							}
							if (ghostIcon{w: 19.5, radius: radiusMd, icon: 11.4, fg: qfg, hoverBg: p.Muted.Alpha(.5)}).build(c, p, tkQuoteIcon, "引用").Clicked() {
								a.cosAskQuotePick(s, st.section, m, txt)
							}
							cpic := luCopy
							if a.ux21Copied(c, "cos-ask-copy-"+m.ID) {
								cpic = luCheck
							}
							if (ghostIcon{w: 19.5, radius: radiusMd, icon: 11.4, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, cpic, "复制").Clicked() {
								a.ux21Copy(c, "cos-ask-copy-"+m.ID, txt)
							}
						})
					}
				}
				if st.pending != "" {
					a.cosAskBubble(c, p, true, st.pending)
				}
				// 正在想…：生成中且还没有新的助手 text 消息才显示（已有回复不叠）；
				// 生成结束 isGenerating 落下，轮询下一拍自动消失。
				// 生成中但助手消息只有 reasoning / tool-* 分片、还没有正文时，
				// 也必须显示「正在查数据/思考…」；否则用户只看到自己的气泡，
				// 以为对话没反应（2026-12-30 真机报障）。
				genHint := st.generating && !cosAskHasAssistantTextAfterLastUser(all)
				if genHint {
					ui.Text(c, "COS 助手正在查数据/思考…").FontSize(textXs).LineHeight(lhXs).
						TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
				}
				// 空态提示：既没消息也没在生成/待发，给一行引导——创始人 2026-12-27
				// 真机报「大片空白」：展开后没内容不能只是一片白。
				if len(all) == 0 && st.pending == "" && !genHint && !st.busy && st.err == "" {
					emptyHint := "问这个分区的数据：直接输入，或点上面卡片的「问助手」带上上下文。"
					if cosCoachTenantOK(s) {
						emptyHint = "教练模式已开启：按上方教练条走当前步骤，也可以直接问「这一步我该怎么做？」"
					}
					ui.Text(c, emptyHint).
						FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
				}
			})
		})
		// 输入区：对齐首页 composer 视觉与按键（取数见各处注释）：同款圆角容器
		// （Border+Radius+n1ConcentricRadius，同 composer.go form）、ComposerBg 底、
		// TextAreaBase Lines(2,10)/textSm/lhSm/Padding(9.75,…)/透明底（同 composer.go
		// 的 ta）、Enter 发送 Shift+Enter 换行（同 composer.go 的 kbSFormat==submitKey
		// 路数，按键绑定设置同款）、发送按钮同款（cmpSubmitButton：26×26 圆盘
		// Primary/白 luSend，禁用 Muted）；附件/更多选项/项目/优化提示词不搬。
		submitKey := "Enter"
		if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
			submitKey = sk
		}
		tid := st.thr[st.section]
		disabled := st.busy || st.generating || tid == ""
		stopping := st.generating && tid != "" // 生成中发送钮变停止（同首页 cmpSubmitButton 的 streaming 态）
		atts := st.atts[st.section]
		// 同首页 cmpCanSubmit 真值：有文本或附件才发（composer_state.go:927）。
		sendDisabled := (disabled || strings.TrimSpace(st.input) == "") && len(atts) == 0 && !stopping
		form := ui.Column(c).Shrink(0).Margin(12, 12, 12, 12).Border(1, p.Border).
			Radius(n1ConcentricRadius(c, ui.Rect{}, 18.875)).Background(p.ComposerBg)
		var ta ui.Element
		form.Children(func() {
			// mygo 的 Children 是隐式挂载：回调里创建的元素归 form（同 composer.go 的 taBox）。
			// 引用卡（cos_agent_quote.go）：输入框上方、不遮输入框；无引用不占位。
			a.cosAskQuoteCards(c, p, s)
			// 附件条（对等切片②的展示件）：待发文件 chip + ✕ 移除；无附件不占位。
			if len(atts) > 0 {
				ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(4.875).Padding(8, 9.8, 0, 9.8).Children(func() {
					for _, pth := range atts {
						chip := ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(3.25).Radius(radiusMd).
							Padding(3.25, 6.5).Background(p.Muted.Alpha(.5))
						chip.Children(func() {
							ui.Text(c, filepath.Base(pth)).FontSize(textXs).LineHeight(lhXs).
								TextColor(p.MutedForeground).MaxLines(1)
							if (ghostIcon{w: 16, radius: radiusXs, icon: 9, fg: p.MutedForeground}).build(c, p, luX, "移除").Clicked() {
								st.atts[st.section] = removeAttPath(atts, pth)
							}
						})
					}
				})
			}
			taBox := ui.Box(c.Key("cos-ask-ta")).FillWidth()
			taBox.Children(func() { ta = ui.TextAreaBase(c, &st.input) })
			taHint := "问 COS 助手…"
			if cosCoachTenantOK(s) {
				taHint = "问教练：这一步我该怎么做？"
			}
			ta.Lines(2, 10).Placeholder(taHint).Label("COS 助手输入").TextColor(p.Foreground).
				Margin(4.875, 0, 0, 0).Padding(9.75, 9.8, 9.75, 9.8).FontSize(textSm).LineHeight(lhSm).
				Background(ui.Transparent).BorderWidth(0).Disabled(disabled).
				OnPaste(a.cosAskPasteHandler(c, s)).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Composing() {
						return false
					}
					if kbSFormat(k.Mods, k.Key) == submitKey {
						if a.cosAskSubmit(s, k.Text()) {
							k.SetText("")
							st.input = ""
						}
						return true
					}
					return false // 其余键（含 Shift+Enter 换行）交给输入框默认行为
				})
			a.cosVoiceStatusLine(c, p, cosVoiceTargetAskDrawer)
			ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Padding(0, 8, 8, 9.8).Children(func() {
				// 模型选择器（可点击切换 + 友好显示，真值 cos_agent_model.go）：
				// 用户选了显示所选（轮询旧值不覆盖），没选显示轮询回来的机器人默认。
				ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
					a.cosAskModelPicker(c, s, p)
				})
				if tid != "" {
					// 优化提示词（对等切片③）：直接复用首页 poAction（slot 按线程 id，
					// 优化是 Alma 侧能力不涉 COS 边界；真值 prompt_optimize.go:172）。
					// 模型传生效值（用户选了新模型，优化也要用新模型优化）。
					a.poAction(c, p, tid, cosAskModelShown(st, st.section), &st.input, st.busy || st.generating)
				}
				a.cosVoiceMicButton(c, s, p, cosVoiceTargetAskDrawer, 26)
				// 添加文件（对等切片②）：同一文件选择对话框（真值 composer_attach.go:84）。
				if (ghostIcon{w: 26, radius: 13, icon: 13, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luPaperclip, "添加文件").Clicked() {
					a.cosAskPickFiles(s)
				}
				if mgBtn(c.Key(s.key("cos-coach-bar-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: cosCoachToggleLabel()}).Shrink(0).Clicked() {
					a.cosCoachToggle(s)
				}
				sendLabel := "发送消息"
				if stopping {
					sendLabel = "停止生成"
				}
				sb := ui.ButtonBase(c.Key("cos-ask-send")).Size(26, 26).Radius(13).
					Justify(ui.Center).AlignItems(ui.Center).
					Label(sendLabel).Disabled(sendDisabled)
				sb.M3DisabledUndimmed()
				hov := sb.Hovered()
				bg, fg := p.Primary, colorWhite
				switch {
				case stopping: // 同首页 streaming 态：Destructive 淡底 + 方块停止图标
					bg, fg = p.Destructive.Alpha(0.1), p.Destructive
					if hov {
						bg = p.Destructive.Alpha(0.2)
					}
				case sendDisabled:
					bg, fg = p.Muted, p.MutedForeground.Alpha(0.6)
				case hov:
					bg = p.Primary.Alpha(0.85)
				}
				sb.Background(bg).Children(func() {
					if stopping {
						ui.Icon(c, cmpSquareFill).Size(11.4, 11.4).TextColor(fg)
					} else {
						ui.Icon(c, luSend).Size(iconSize, iconSize).TextColor(fg)
					}
				})
				if sb.Clicked() {
					if stopping {
						a.cosAskStop(s, tid)
					} else if !sendDisabled {
						if a.cosAskSubmit(s, st.input) {
							st.input = ""
						}
					}
				}
			})
		})
	})
}

// cosAskBubble 一条消息，对齐首页 message()（mainpane.go）的视觉基线：
// 用户=首页气泡（ChatUserBg/ChatUserFg、Radius(24,4,24,24)、Padding(9.7,13)、
// textBody、右对齐最宽 80%）；助手=首页基线是无气泡正文，同字号/行高左对齐。
// Selectable：消息文本可选中复制（创始人 2026-12-28 反馈「要能选择复制粘贴」；
// 首页 message() 同用 .Selectable()，mainpane.go:344）。
func (a *App) cosAskBubble(c *ui.Context, p *theme.Palette, user bool, text string) {
	if !user {
		ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
			ui.Text(c, text).Selectable().FontSize(textBody).LineHeight(czDenLH()).TextColor(p.Foreground).Wrap()
		})
		return
	}
	ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Justify(ui.End).Children(func() {
		ui.Text(c, text).Selectable().FontSize(textBody).LineHeight(czDenLH()).Padding(9.7, 13).
			Radius(24, 4, 24, 24).Background(p.ChatUserBg).TextColor(p.ChatUserFg).
			MaxWidthPercent(80).Wrap()
	})
}

// removeAttPath 从待发附件里移除一个路径（chip 的 ✕）。
func removeAttPath(atts []string, path string) []string {
	kept := make([]string, 0, len(atts))
	for _, pth := range atts {
		if pth != path {
			kept = append(kept, pth)
		}
	}
	return kept
}

// cosAskTextOf 取一条消息的正文（只拼 text 部分；工具/推理部分不展示）。
func cosAskTextOf(m api.Message) string {
	var out []string
	for _, pt := range m.Message.Parts {
		if pt.Type == "text" && strings.TrimSpace(pt.Text) != "" {
			out = append(out, pt.Text)
		}
	}
	return strings.Join(out, "\n")
}

// cosAskHasAssistantTextAfterLastUser 最后一条用户消息之后是否已有助手正文。
// 只带 reasoning / tool-* 分片的助手消息不算「已有回复」，生成提示不能因此被藏掉。
func cosAskHasAssistantTextAfterLastUser(msgs []api.Message) bool {
	for i := len(msgs) - 1; i >= 0; i-- {
		switch msgs[i].Message.Role {
		case "user":
			return false
		case "assistant":
			if strings.TrimSpace(cosAskTextOf(msgs[i])) != "" {
				return true
			}
		}
	}
	return false
}

// cosAskSectionLabel 分区显示名（抽屉标题与线程标题用）。
func cosAskSectionLabel(section string) string {
	switch section {
	case cosSecWorkbench, cosSecWork:
		return "我的工作"
	case cosSecFollow:
		return "跟单"
	case cosSecRules:
		return "资料与规则"
	case cosSecOrderMonitor:
		return "订单监控"
	case cosSecAI:
		return "AI 助手"
	case cosSecApprovals:
		return "审批"
	case cosSecTodo:
		return "待办"
	case cosSecBrief:
		return "总览"
	case cosSecKPI:
		return "运营 KPI"
	case cosSecOrders:
		return "订单"
	case cosSecCustomers:
		return "客户"
	case cosSecInventory:
		return "库存"
	case cosSecWorkLedger:
		return "工作账本"
	case cosSecReconcile:
		return "对账"
	case cosSecSettings:
		return "设置"
	case cosSecMembers:
		return "成员"
	case cosSecSources:
		return "数据源"
	case cosSecConnectors:
		return "连接器"
	case cosSecCapabilities:
		return "能力"
	case cosSecVehicles:
		return "车辆"
	case cosSecPlan:
		return "计划"
	case cosSecBilling:
		return "计费"
	case cosSecWorkflows:
		return "工作流"
	case cosSecApps:
		return "应用"
	case cosSecNotices:
		return "通知"
	case cosSecConfigCenter:
		return "配置中心"
	case cosSecSystem:
		return "系统与安全"
	case cosSecPlatformAdmin:
		return "系统管理"
	case cosSecOpsAlerts:
		return "报警"
	case cosSecNotify:
		return "通知"
	case cosSecOpsIntel:
		return "运维与智能"
	case cosSecMy2FA:
		return "我的 2FA"
	case cosSecSsoGroups:
		return "SSO 与用户组"
	case cosSecSysExtra:
		return "系统扩展"
	case cosSecVehicleOps:
		return "车辆运营"
	case cosSecApprovalCenter:
		return "审批中心"
	case cosSecPluginTools:
		return "插件工具"
	case cosSecProprietary:
		return "专有智能账"
	case cosSecOnboarding:
		return "开通向导"
	case cosSecAutomations:
		return "自动化"
	case cosSecAlerts:
		return "全部任务 · 按规则"
	case cosSecMentions:
		return "通知归档"
	case cosSecBoard:
		return "全部任务"
	case cosSecInbox:
		return "工作台"
	case cosSecAnalysis:
		return "分析"
	case cosSecWorkspaceFiles:
		return "资料与规则"
	case cosSecLearning:
		return "学习闭环"
	case cosSecLedger:
		return "决策账"
	}
	return section
}

// cosAskTenant 取当前租户名（没名字退回租户 id，再没有如实说未知——不编）。
func cosAskTenant(s *cosPanel) string {
	id, name := s.client.tenantInfo()
	if name != "" {
		return name
	}
	if id != "" {
		return id
	}
	return "未知租户"
}

// cosAskJoin 拼行。
func cosAskJoin(lines ...string) string {
	return strings.Join(lines, "\n")
}

// ---- 各分区上下文摘要（只拼内存数据；明细最多列 3 条，多了说剩余条数）----

// cosAskPromptApprovals 审批：逐张列出可读摘要（车辆/日期/趟数/任务/风险/触发原因），
// 让 COS 助手能按编号逐张给建议；不只是原始 action 名（2026-12-27 用户截图：
// 8 张 platform.group_swap 在上下文里全是同一行，助手无法区分）。
func (a *App) cosAskPromptApprovals(s *cosPanel) string {
	lines := []string{
		"【承诺 OS · 审批】租户：" + cosAskTenant(s),
		fmt.Sprintf("待批 %d 张：", len(s.approvals)),
	}
	const maxList = 12
	for i, ap := range s.approvals {
		if i == maxList {
			lines = append(lines, fmt.Sprintf("……另有 %d 张（未列出）", len(s.approvals)-maxList))
			break
		}
		lines = append(lines, fmt.Sprintf("%d) %s", i+1, ap.promptLine()))
	}
	lines = append(lines, "这些待批审批我该怎么处理？请逐张按编号给建议（批准/驳回/先核实），批准或驳回我会在客户端亲手操作。")
	return cosAskJoin(lines...)
}

// cosAskPromptBrief 今日运营：总体结论 + 今日新单/存量/流程各一行。
func (a *App) cosAskPromptBrief(s *cosPanel) string {
	bf := s.brief
	return cosAskJoin(
		"【承诺 OS · 今日运营】租户："+cosAskTenant(s),
		"总体："+bf.Overall.VerdictLabel+" — "+bf.Overall.Headline,
		fmt.Sprintf("今日新单 %d（昨日 %d）· 金额 ¥%.2f · 存量 %d 单 · 流程人工待办 %d 条",
			bf.TodayOrders.Count, bf.TodayOrders.PreviousDayCount, bf.TodayOrders.AmountTotal,
			bf.Execution.ActiveOrders, bf.Workflow.ManualPending),
		"请基于以上给出今日运营建议。",
	)
}

// cosAskPromptKPI 运营 KPI：总体 + 指标口径计数 + 命中最多的规则。
func (a *App) cosAskPromptKPI(s *cosPanel) string {
	st := coskpiGet()
	k := st.data
	lines := []string{
		"【承诺 OS · 运营 KPI】租户：" + cosAskTenant(s),
		"总体：" + coskpiStateLabel(k.Overall.State) + " — " + k.Overall.Headline,
		fmt.Sprintf("指标 %d 项：可算 %d · 代理 %d · 缺 %d",
			k.Summary.MetricTotal, k.Summary.Measured, k.Summary.Proxy, k.Summary.Unavailable),
	}
	top, n := "", 0
	for _, h := range k.RuleHits {
		if h.Count > n {
			top, n = h.Rule+" "+h.Title, h.Count
		}
	}
	if top != "" {
		lines = append(lines, fmt.Sprintf("规则命中最多：%s（%d 单）", top, n))
	}
	lines = append(lines, "请针对以上 KPI 给出改善建议。")
	return cosAskJoin(lines...)
}

// cosAskPromptOrders 订单监控：业务日 + 今日新单/金额 + 存量。
func (a *App) cosAskPromptOrders(s *cosPanel) string {
	bd := cosordersSt.board
	return cosAskJoin(
		"【承诺 OS · 订单监控】租户："+cosAskTenant(s),
		fmt.Sprintf("业务日 %s：今日新单 %d · 金额 ¥%.2f（%d 单有金额）",
			bd.BusinessDay, bd.Today.OrderCount,
			float64(bd.Today.AmountTotalCents)/100, bd.Today.AmountCovered),
		fmt.Sprintf("存量 %d 单", bd.Stock.Total),
		"请就以上订单数据给出跟进建议。",
	)
}

// cosAskPromptLearning 学习闭环：场景/案例数 + 一致率主行（无能力时如实说尚无）。
func (a *App) cosAskPromptLearning(s *cosPanel) string {
	ov := coslearningGetState().data
	return cosAskJoin(
		"【承诺 OS · 学习闭环】租户："+cosAskTenant(s),
		fmt.Sprintf("学习场景 %d 个 · 案例 %d 条", len(ov.Scopes), ov.Summary.CasesTotal),
		cosLearningAgreementHead(ov),
		"请基于学习闭环数据给出改进建议。",
	)
}

// cosAskPromptLedger 决策账：窗口/有效决策数/缺口数。
func (a *App) cosAskPromptLedger(s *cosPanel) string {
	ov := cosledgerGetState().data
	return cosAskJoin(
		"【承诺 OS · 决策账】租户："+cosAskTenant(s),
		fmt.Sprintf("近 %d 天有效决策 %d 条 · 数据缺口 %d 条", ov.WindowDays, ov.DecisionCases.Total, len(ov.Gaps)),
		"请基于决策账数据给出改进建议。",
	)
}
