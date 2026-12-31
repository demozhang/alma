package app

// COS「提及我」分区（盘点切片 2'3，2026-12-28）：只读列表，日常组（审批/待办之后）。
//
// 真值（值班实测 + 本会话 curl 复核，2026-12-27/28，钉死别猜）：
//   GET /v1/tenants/{t}/slack/mentions?limit=（1..200，默认 100）
//   → {items:[{id, channel, sender, text, created_at, mentions[]}], count}
//   实现出处 commitment-os core/app/api/slack_mentions.py：只回「@了当前登录者、
//   且不是本人发的」消息，hdm-* 频道排除。
//   权限坑（实测 body {"code":"TENANT_FORBIDDEN","detail":"当前账号不属于该工作区。"}）：
//   平台管理员（tenant_id=null 的 admin）对该端点 403——只认租户成员；客户端如实
//   显示「仅对租户成员可见」，不当网络错误、不同租户不自动重试（等换租户/手动刷新）。
//
// 红线：只读；不新造写操作；403/空态如实不编数。
// 留后续切片：已读回写与未读角标、L2 门控推送（bot 被 @ 直达 Alma，守护侧的活）。

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecMentions = "mentions"

// cosMention 是一条 @ 提及（slack_mentions.py 的行形）。
type cosMention struct {
	ID        string   `json:"id"`
	Channel   string   `json:"channel"`
	Sender    string   `json:"sender"`
	Text      string   `json:"text"`
	CreatedAt string   `json:"created_at"`
	Mentions  []string `json:"mentions"`
	// SessionID 来源会话标识（后端 slack_mentions.py）：优先消息 links.session_id
	// （真实 COS 会话），否则 Slack 来源线程 slack:<channel>:<线程根ID>。用于「对话」
	// 打开对应的来源会话，不再一律占用当前岗位主会话。
	SessionID string `json:"session_id"`
	// Digest 可选顶层字段（2026-12-30 财务日报契约）：财务对账助手每日应收底稿。
	// 缺省=普通提及（工作台照旧按消息长文折叠显示）；结构见 cos_finance_digest.go。
	Digest *cosFinanceDigest `json:"digest"`
}

type cosMentionsResp struct {
	Items []cosMention `json:"items"`
	Count int          `json:"count"`
}

// mentions 拉提及列表（服务端已过滤：@ 当前登录者且非本人发、hdm-* 排除）。
func (c *cosClient) mentions(limit int) (*cosMentionsResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit < 1 || limit > 200 {
		limit = 100
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/slack/mentions?limit=%d", tenant, limit), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		// 实测 403 body：{"code":"TENANT_FORBIDDEN","detail":"当前账号不属于该工作区。"}
		return nil, cosErrf(403, "当前账号不是该租户成员，「提及我」仅对租户成员可见")
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "提及拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosMentionsResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 分区状态（本文件包级单例；不动 cosPanel 结构体）----

type cosmentionsState struct {
	tenant   string // 数据/错误属于哪个租户（换租户据此重拉；同租户错误不自动重试）
	loading  bool
	fetching bool // 渲染线程同步置位，防重复起 goroutine
	err      string
	data     *cosMentionsResp
}

var cosmentionsSt *cosmentionsState

func cosmentionsGetState() *cosmentionsState {
	if cosmentionsSt == nil {
		cosmentionsSt = &cosmentionsState{}
	}
	return cosmentionsSt
}

// cosmentionsEnsure 进入分区/发现租户变了就拉一次（幂等）；
// 同租户已报过错（含 403）不自动重试——等换租户或手动刷新，不重试轰炸。
func (a *App) cosmentionsEnsure(s *cosPanel) {
	st := cosmentionsGetState()
	if st.fetching || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	if st.err != "" && st.tenant == cur {
		return
	}
	a.cosmentionsFetch(s)
}

// cosmentionsFetch 拉一次（顶栏刷新也走这；风格同学习闭环分区）。
func (a *App) cosmentionsFetch(s *cosPanel) {
	st := cosmentionsGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	// fetching 在渲染线程同步置位（content 渲染中调用本函数），清除走 cosMutateState。
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		out, err := cosFetchRetry2(func() (*cosMentionsResp, error) { return s.client.mentions(100) })
		if err != nil && a.cosAuthGone(s, err) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading, st.tenant = false, false, cur
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = out, ""
		})
	}()
}

// ---- 视图 ----

// cosmentionsContent 提及我分区：403/错误如实 / 加载 / 空态 / 提及卡 + 问 Agent。
func (a *App) cosmentionsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosmentionsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosmentionsFetch(s)
	}
	if st.err != "" {
		cosErrLine(c, p, st.err) // 403 的租户成员提示也走这，如实显示不当网络错误
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	// 打开分区 = 已读：当前列表全部记进本地已读记忆（角标清零）。
	// 已读回写端点后端没有（真值：slack_mentions.py 只读），等后端；本地记忆
	// 只影响角标显示，不碰任何业务数据。
	if st.tenant == cur && st.data != nil {
		ids := make([]string, 0, len(st.data.Items))
		for _, it := range st.data.Items {
			ids = append(ids, it.ID)
		}
		if cosUnreadCount(cosReadsGet().readsFor(cur), ids) > 0 {
			cosReadsGet().markRead(cur, ids)
			// 本帧侧栏先于内容渲染，角标还是旧的未读数；记完已读再排一帧重画，
			// 否则要等到下一次交互才清零（2026-12-30 真机：打开通知归档后角标仍显示 6）。
			go a.update(func() {})
		}
	}
	items := st.data.Items
	a.cosMessageTodosBlock(c, s, p)
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "通知 / @ 你的消息（打开本区即算已读，角标清零）").
			FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 0, 4, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("拉到 %d 条 @ 你的提及", len(items))).
			FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
	if len(items) == 0 {
		cosEmptyLine(c, p, "没有 @ 你的消息 ✓")
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Padding(12).Children(func() {
			for _, it := range items {
				// 财务日报归档：有结构化 digest 时用紧凑日报卡（与工作台同源），不再铺整篇底稿。
				if it.Digest != nil {
					a.cosFinanceDigestCard(c, s, p, "mention-"+it.ID, it.Digest, &it)
					continue
				}
				a.cosMentionCard(c, s, p, it)
			}
		})
	})
}

// cosMentionCard 一条提及（运营 IA 紧凑）：发送人 + 频道·时间一行 / 正文 2 行
// 折叠 + 「展开全文」就地（全文即全部可得上下文，API 无频道历史端点，不编 surround）。
func (a *App) cosMentionCard(c *ui.Context, s *cosPanel, p *theme.Palette, it cosMention) {
	key := "mention-full-" + it.ID
	digestKey := "mention-digest-" + it.ID
	full := cosapprUI().expanded[key]
	ui.Column(c.Key("mention-"+it.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(it.Sender)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			ui.Text(c, orDash(it.Channel)+" · "+cosalertsTime(it.CreatedAt)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		// Orca 的 BotItemHeader/BotItemChatLink：动作放头图下，先给「对话」入口；
		// 只有可执行的机器人值班通知才给「处理」，普通 @ 不伪装成待办。
		// 先动作后正文，长催办不用滚到底才能点。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if cosMentionIsAgentDigest(it) {
				if mgBtn(c.Key(s.key("mention-treat-"+it.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "处理"}).Shrink(0).Clicked() {
					a.cosTreatOpenMention(s, it)
				}
			}
			chatBtn := mgBtn(c.Key(s.key("mention-chat-"+it.ID)), p,
				btnOpt{V: btnGhost, Sm: true, Icon: luMessageSquare, Label: "对话"}).Shrink(0)
			chatTip := "带着这条通知去和当前岗位 Agent 对话"
			if strings.TrimSpace(it.SessionID) != "" {
				chatTip = "打开这条通知的来源会话，并引用这条通知"
			}
			if chatBtn.Tooltip(chatTip).Clicked() {
				a.cosWBNotifyOpenChat(s, it)
			}
			if cosMentionIsAgentDigest(it) {
				if mgBtn(c.Key(s.key("mention-go-tasks-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "去全部任务看单"}).Shrink(0).Clicked() {
					a.cosEnterSection(s, cosSecBoard)
				}
			}
		})
		// 值班 Agent 长摘要（待办催办 / R4 日报）：按 Orca 卡片结构化为标题/KPI/分区/行；
		// 解析失败回退下面的旧长文折叠渲染（正常提及/普通 @ 完全不受影响）。
		if cosMentionIsAgentDigest(it) {
			if d := cosParseAgentDigest(it.Text); d != nil {
				a.cosAgentDigestMentionBody(c, s, p, it, d, digestKey)
				return
			}
		}
		if full {
			ui.Text(c, it.Text).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, it.Text).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		}
		if len([]rune(it.Text)) > 60 {
			tb := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Margin(2, 0, 0, 0)
			tb.Children(func() {
				ui.Text(c, map[bool]string{true: "收起", false: "展开全文"}[full]).
					FontSize(textXs).TextColor(p.MutedForeground)
			})
			if tb.Clicked() {
				ast := cosapprUI()
				if ast.expanded[key] {
					delete(ast.expanded, key)
				} else {
					ast.expanded[key] = true
				}
			}
		}
		// 2026-12-30：每条单号可点 → 订单中心带 q=单号（服务端按 order_no/external_id 匹配）
		// 定位并自动选中该单；不限于机器人摘要，任何含「单号 X」的通知都可查；只做页内跳转，不写数据。
		if nos := cosMentionOrderNumbers(it.Text); len(nos) > 0 {
			if len(nos) > 12 {
				nos = nos[:12]
			}
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				for i, no := range nos {
					no := no
					ui.Button(c.Key(s.key("mention-order-"+it.ID+"-"+itoa(i))), "查订单 "+no).
						Shrink(0).OnClick(func() { a.cosOpenOrderByNo(s, no) })
				}
			})
		}
	})
}

// cosMentionOrderNumbers 从通知正文提取可深链的订单号：只认「单号 <订单号>」，
// 订单号由字母/数字/下划线/连字符组成且至少 8 位（盛包真实单号 19–21 位，
// 形如 2614982635727426-01、2608056473470387-01_A）；「单号 缺」和短行号回退不算。
func cosMentionOrderNumbers(text string) []string {
	re := regexp.MustCompile(`单号\s+([0-9A-Za-z][0-9A-Za-z_-]{7,})`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		no := strings.TrimRight(m[1], "-_")
		if no == "" || seen[no] {
			continue
		}
		seen[no] = true
		out = append(out, no)
	}
	return out
}

// cosMentionApplyOrderLink 把订单中心状态切到「按该单号搜索」：回订单中心 tab、
// 清掉状态/日期/规则筛选、写 q；保留列表实例避免丢分页配置。选中清空由调用方做。
func cosMentionApplyOrderLink(st *cosOrderCenterState, orderNo string) {
	if st == nil || strings.TrimSpace(orderNo) == "" {
		return
	}
	st.tab = cosOCTabCenter
	if st.list == nil {
		st.list = &cosOrderListState{limit: 20}
	}
	st.list.q = strings.TrimSpace(orderNo)
	st.list.status = ""
	st.list.dateFrom, st.list.dateTo = "", ""
	st.list.rule = ""
}

// cosOpenOrderByNo 从通知卡片点单号 → 订单中心按单号定位（只读跳转，进入分区会刷新列表，
// 列表就绪后自动选中第一条命中；单号不存在时列表如实显示「没有找到订单」）。
func (a *App) cosOpenOrderByNo(s *cosPanel, orderNo string) {
	orderNo = strings.TrimSpace(orderNo)
	if s == nil || orderNo == "" {
		return
	}
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	cosMentionApplyOrderLink(st, orderNo)
	a.cosOrderCenterClearSelection(st)
	a.cosEnterSection(s, cosSecOrders)
}

// cosMentionIsAgentDigest 是否机器人值班催办/日报（含待办清单的通知）。
func cosMentionIsAgentDigest(it cosMention) bool {
	t := it.Text
	return strings.Contains(t, "履约值班 Agent · 待办催办") || strings.Contains(t, "履约值班员 · R4 签收催办日报")
}
