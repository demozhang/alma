package app

// COS → Alma 看板/军团 融合（2026-12-28 创始人「你来实现」）：
//   - 把某件事交给 Agent 长期跟踪：放看板（POST /api/boards/:id/cards，卡片进「待办」列，
//     正文带 COS 上下文 + alma://cos/... 深链 + 只读纪律；不代批/不写企业库）；
//   - 项目里多 Agent 并行：侧栏直达「军团」/agents/legion / 「看板」/agents/boards。
// 只用 Alma 原生 Boards REST（bdCall/bdBackend），失败如实写 s.note，不静默。

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosBoardName = "承诺 OS 跟进"
)

func (a *App) cosOpenBoardPage() {
	s := cosMainSt
	a.update(func() {
		a.updRestoreMarkExplicit()
		if s == nil || s.client == nil {
			a.navigate(bdRoute)
			return
		}
		tenant, tname := s.client.tenantInfo()
		if tenant == "" {
			a.navigate(bdRoute)
			return
		}
		bd := a.bdSt()
		if bd.be == nil {
			bd.be = a.bdBackend(bd)
		}
		a.navigate(bdRoute)
		if bd.be == nil {
			s.note = "看板服务未连接（Herdr 未就绪）"
			return
		}
		// 按租户选板：盛包沿用改名后的旧板；无人车/其他租户各自独立的看板，不串盛包数据。
		go func() {
			board, err := a.cosBoardEnsureTenantBoard(bd, tenant, tname)
			a.update(func() {
				if err != nil || board == nil || board.ID == "" {
					if s != nil {
						msg := "打开看板失败"
						if err != nil {
							msg += "：" + err.Error()
						}
						s.note = msg
					}
					return
				}
				a.bdSelectOf(bd, board.ID)
				a.bdRefreshListOf(bd)
				a.cosBoardSyncEnsure(s, true)
			})
		}()
	})
}

func (a *App) cosOpenLegionPage() {
	a.update(func() {
		a.updRestoreMarkExplicit()
		a.navigate(lgRoute)
	})
}

// cosBoardCardText 生成看板卡片正文（纯函数，测试靶）：带租户/当前账号/角色/详情/深链与只读纪律。
func cosBoardCardText(tname, who, role, detail, link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "来自承诺 OS · %s · %s（%s）\n\n", tname, who, role)
	if strings.TrimSpace(detail) != "" {
		b.WriteString(strings.TrimSpace(detail))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(link) != "" {
		b.WriteString("入口：" + strings.TrimSpace(link) + "\n\n")
	}
	b.WriteString("请长期跟踪并在有进展时汇总建议；只读，不代替人审批/不写企业库；需要人拍板时提醒回承诺 OS。")
	return b.String()
}

// cosSendToBoard 把一条 COS 事项落到 Alma 看板「承诺 OS 跟进」的待办列：
// 没有该看板就新建（parallel=0，避免自动乱跑）；有就复用第一条同名看板。
// 只建卡、不自动启动；人可在看板里指派/运行/验收。
func (a *App) cosSendToBoard(s *cosPanel, title, detail, link string) {
	if s == nil {
		return
	}
	st := a.bdSt()
	if st.be == nil {
		st.be = a.bdBackend(st)
	}
	if st.be == nil {
		a.cosMutateState(s, func() { s.note = "看板服务未连接（Herdr 未就绪）" })
		return
	}
	tenant, tname := "", ""
	if s.client != nil {
		tenant, tname = s.client.tenantInfo()
	}
	who, role := "", ""
	if s.client != nil {
		who, _, _ = s.client.cosWhoAmI()
		role = s.client.cosRoleDisplay()
	}
	title = strings.TrimSpace(title)
	if len([]rune(title)) > 80 {
		title = string([]rune(title)[:80]) + "…"
	}
	body := cosBoardCardText(tname, who, role, detail, link)
	go func() {
		board, err := a.cosBoardEnsureTenantBoard(st, tenant, tname)
		if err != nil {
			a.cosMutateState(s, func() { s.note = "交看板失败：" + err.Error() })
			return
		}
		if board == nil || board.ID == "" {
			a.cosMutateState(s, func() { s.note = "交看板失败：未找到/创建租户看板" })
			return
		}
		var out struct {
			Card  *bdCard `json:"card"`
			Error any     `json:"error"`
		}
		if err := a.bdCall(st, http.MethodPost, bdPath(board.ID, "cards"), map[string]any{
			"title": title, "body": body, "column": "todo",
		}, &out); err != nil {
			a.cosMutateState(s, func() { s.note = "加卡片失败：" + err.Error() })
			return
		}
		if out.Error != nil {
			a.cosMutateState(s, func() { s.note = fmt.Sprintf("加卡片失败：%v", out.Error) })
			return
		}
		a.update(func() {
			a.bdFetchBoardOf(st)
			a.bdRefreshListOf(st)
			s.note = "已放到看板「" + board.Name + "」待办：" + title
		})
	}()
}

// cosFocusOrderRow 「今日工作」重点订单一行 + 交看板按钮。
func (a *App) cosFocusOrderRow(c *ui.Context, s *cosPanel, p *theme.Palette, o cosWorkFocusOrder) {
	status := strings.TrimSpace(o.Status)
	if status != "" {
		status = cosFSLabel(status)
		if status == "—" {
			status = ""
		}
	}
	params := cosIssueParamsOf(o.Rule, o.Reason, o.Status)
	if o.Overdue > 0 {
		params = append(params, cosIssueParam{Label: "超期", Value: itoa(o.Overdue) + " 天", Tone: "danger"})
	}
	fullParts := make([]string, 0, 6)
	for _, v := range []string{o.OrderNo, o.Customer, o.Rule, o.Reason, status, o.Stage} {
		if s := strings.TrimSpace(v); s != "" {
			fullParts = append(fullParts, s)
		}
	}
	fullLine := strings.Join(fullParts, " · ")
	// 有可解析的关键参数时，行内不再铺整句原因（原因放看板/详情）；没有参数才回退显示原因。
	parts := make([]string, 0, 5)
	for _, v := range []string{o.OrderNo, o.Customer, o.Rule, status, o.Stage} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	if len(params) == 0 {
		if r := strings.TrimSpace(o.Reason); r != "" {
			parts = append(parts, r)
		}
	}
	line := strings.Join(parts, " · ")
	ref := cosBoardRef{Kind: "order", RefID: o.OrderNo}
	ui.Column(c).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(1, 0, 0, 0).Children(func() {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			fb := ui.ButtonBase(c.Key(s.key("mywork-follow-" + o.OrderNo + "-" + o.Rule))).Shrink(0).Label("跟单")
			fb.Children(func() { ui.Text(c, "跟单").FontSize(textXs).TextColor(p.Primary) })
			if fb.Clicked() {
				step := strings.TrimSpace("跟进 " + o.Rule + " " + o.Reason)
				a.cosFollowStart(s, o.OrderNo, o.Customer, o.Goods, step)
			}
			if _, linked := cosBoardSyncGet(ref); linked {
				a.cosBoardStatusBadge(c, p, ref)
				ob := ui.ButtonBase(c.Key(s.key("mywork-board-open-" + o.OrderNo + "-" + o.Rule))).Shrink(0).Label("打开看板")
				ob.Children(func() { ui.Text(c, "打开看板").FontSize(textXs).TextColor(p.MutedForeground) })
				if ob.Clicked() {
					a.cosOpenBoardPage()
				}
				return
			}
			b := ui.ButtonBase(c.Key(s.key("mywork-board-" + o.OrderNo + "-" + o.Rule))).Shrink(0).Label("交看板")
			b.Children(func() { ui.Text(c, "交看板").FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				detail := fullLine
				title := "跟进订单 " + o.OrderNo
				if o.Customer != "" {
					title += " · " + o.Customer
				}
				a.cosSendToBoardRef(s, title, detail, "alma://cos/orders", ref, "重点订单")
			}
		})
		cosIssueParamChips(c, p, params)
		if hint := cosWorkRuleHint(o.Rule); hint != "" {
			ui.Text(c, "下一步："+hint).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosWorkFocusOrderRefs 重点订单对应的看板关联 refs。
func cosWorkFocusOrderRefs(orders []cosWorkFocusOrder) []cosBoardRef {
	out := make([]cosBoardRef, 0, len(orders))
	for _, o := range orders {
		if strings.TrimSpace(o.OrderNo) != "" {
			out = append(out, cosBoardRef{Kind: "order", RefID: o.OrderNo})
		}
	}
	return out
}
