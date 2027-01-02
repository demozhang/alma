package app

// COS 工作台内的跟进看板：把原先「交看板」产生的租户跟进卡片（阿玛旧看板 /api/boards 数据）
// 直接画在承诺 OS 工作台里，不再跳到带 Herdr/Claude 安装引导的旧看板页。
//
// - 读取沿用 cosBoardFindTenantBoard + GET /api/boards/{id}（只读，不新建板、不启动 Agent）；
// - 四列与旧看板一致：待跟进 / 进行中 / 待验收 / 完成；
// - 人工只能标记完成或重新打开（PATCH column=todo/done），不提供「进行中」，
//   避免触发旧 Alma 的 herdr 启动逻辑（Web 上没有本机 Agent 可启动）。
// 写动作仍走 Alma 原生看板 REST，仅 owner / ops 显示按钮，失败如实回显并重新回读。

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecKanban = "kanban"

type cosKanbanColumnDef struct {
	ID    string
	Label string
}

var cosKanbanColumns = []cosKanbanColumnDef{
	{ID: "todo", Label: "待跟进"},
	{ID: "doing", Label: "进行中"},
	{ID: "review", Label: "待验收"},
	{ID: "done", Label: "完成"},
}

type cosKanbanState struct {
	Tenant    string
	Loading   bool
	Loaded    bool
	Err       string
	Board     *bdBoard
	Cards     []bdCard
	At        time.Time
	Busy      map[string]bool
	ActionErr string
	OpenCard  string
}

var cosKanbanSt = &cosKanbanState{}

// cosKanbanReset 清空工作台看板状态（切换账号/测试隔离用）。
func cosKanbanReset() {
	*cosKanbanSt = cosKanbanState{}
}

func cosKanbanColumnLabel(col string) string {
	switch strings.ToLower(strings.TrimSpace(col)) {
	case "todo", "":
		return "待跟进"
	case "doing":
		return "进行中"
	case "review":
		return "待验收"
	case "done":
		return "完成"
	}
	return strings.TrimSpace(col)
}

// cosKanbanCardsIn 取某一列的卡片，按旧看板的 order 升序；同序按创建时间稳定排序。
func cosKanbanCardsIn(cards []bdCard, col string) []bdCard {
	out := make([]bdCard, 0, len(cards))
	for _, cd := range cards {
		if strings.ToLower(strings.TrimSpace(cd.Column)) == col {
			out = append(out, cd)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

// cosKanbanBodyText 把卡片正文给工作台用户看：去掉 COS 关联标记行与旧 Alma 深链入口。
func cosKanbanBodyText(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.Contains(t, "[[cos-link:") {
			continue
		}
		if strings.HasPrefix(t, "入口：alma://") || strings.HasPrefix(t, "入口: alma://") {
			continue
		}
		out = append(out, strings.TrimRight(line, " \t"))
	}
	for len(out) > 0 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func cosKanbanRefLabel(card bdCard) string {
	ref, ok := cosBoardRefFromCard(card)
	if !ok {
		return ""
	}
	switch ref.Kind {
	case "unmanned":
		return "关联无人车事项"
	case "order":
		return "关联订单 " + ref.RefID
	}
	return "关联 COS 事项"
}

// cosKanbanCardTime 显示卡片的时间（旧看板返回 RFC3339 UTC），失败返回空串。
func cosKanbanCardTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local().Format("01-02 15:04")
	}
	if t, err := time.Parse("2006-01-02T15:04:05.000Z", raw); err == nil {
		return t.Local().Format("01-02 15:04")
	}
	return ""
}

func cosKanbanCardTimeLabel(card bdCard) string {
	if s := cosKanbanCardTime(card.FinishedAt); s != "" && strings.TrimSpace(card.Column) == "done" {
		return "完成于 " + s
	}
	if s := cosKanbanCardTime(card.UpdatedAt); s != "" {
		return "更新于 " + s
	}
	if s := cosKanbanCardTime(card.CreatedAt); s != "" {
		return "创建于 " + s
	}
	return ""
}

// cosKanbanFetch 只读拉当前租户跟进看板。非强制时 3 秒内不重复请求；失败保留上次板内容并显示错误。
func (a *App) cosKanbanFetch(s *cosPanel, force bool) {
	if a == nil || s == nil || s.client == nil {
		return
	}
	cur, tname := s.client.tenantInfo()
	cur = strings.TrimSpace(cur)
	if cur == "" {
		return
	}
	st := cosKanbanSt
	if st.Tenant != cur {
		*st = cosKanbanState{Tenant: cur}
	}
	if st.Loading {
		return
	}
	if !force && st.Loaded && time.Since(st.At) < 3*time.Second {
		return
	}
	bd := a.bdSt()
	if bd == nil {
		st.Loaded, st.Loading, st.Err = true, false, "看板服务未连接"
		return
	}
	if bd.be == nil {
		bd.be = a.bdBackend(bd)
	}
	if bd.be == nil {
		st.Loaded, st.Loading, st.Err = true, false, "看板服务未连接（请刷新页面重试）"
		return
	}
	st.Loading = true
	st.Err = ""
	go func() {
		board, err := a.cosBoardFindTenantBoard(bd, cur, tname)
		var cards []bdCard
		if err == nil && board != nil && board.ID != "" {
			var detail struct {
				Board bdBoard  `json:"board"`
				Cards []bdCard `json:"cards"`
			}
			if err2 := a.bdCall(bd, http.MethodGet, bdPath(board.ID), nil, &detail); err2 != nil {
				err = err2
			} else {
				if detail.Board.ID != "" {
					board = &detail.Board
				}
				cards = detail.Cards
			}
		}
		a.update(func() {
			if st.Tenant != cur {
				return
			}
			st.Loading = false
			st.Loaded = true
			st.At = time.Now()
			if err != nil {
				st.Err = "读取看板失败：" + cosHumanError(err)
				st.ActionErr = ""
				return
			}
			st.Board = board
			st.Cards = cards
			st.Err = ""
		})
	}()
}

func cosKanbanActionError(err error) string {
	msg := strings.TrimSpace(err.Error())
	low := strings.ToLower(msg)
	if strings.Contains(low, "not found") || strings.Contains(msg, "404") {
		return "卡片可能已被删除，请刷新后重试。"
	}
	return "更新看板卡片失败：" + cosHumanError(err)
}

// cosKanbanMove 人工移动卡片（只允许 done / todo）。成功后立即回读看板与报警关联状态。
func (a *App) cosKanbanMove(s *cosPanel, cardID, column string) {
	if a == nil || s == nil || s.client == nil {
		return
	}
	st := cosKanbanSt
	if !cosRoleCanWriteCard(s) {
		st.ActionErr = "仅所有者或运营可以更新看板卡片。"
		return
	}
	if column != "done" && column != "todo" {
		return
	}
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return
	}
	if st.Busy == nil {
		st.Busy = map[string]bool{}
	}
	if st.Busy[cardID] {
		return
	}
	found := false
	for _, cd := range st.Cards {
		if cd.ID == cardID {
			found = true
			break
		}
	}
	if !found {
		return
	}
	bd := a.bdSt()
	if bd == nil || bd.be == nil {
		st.ActionErr = "看板服务未连接，请刷新页面后重试。"
		return
	}
	cur, _ := s.client.tenantInfo()
	st.Busy[cardID] = true
	st.ActionErr = ""
	go func() {
		err := a.bdCall(bd, http.MethodPatch, bdPath("cards", cardID), map[string]any{"column": column}, nil)
		a.update(func() {
			if st.Tenant != strings.TrimSpace(cur) {
				return
			}
			delete(st.Busy, cardID)
			if err != nil {
				st.ActionErr = cosKanbanActionError(err)
				return
			}
			for i := range st.Cards {
				if st.Cards[i].ID == cardID {
					st.Cards[i].Column = column
				}
			}
			a.cosKanbanFetch(s, true)
			a.cosBoardSyncEnsureIfAvailable(s, true)
		})
	}()
}

// ---- 渲染 ----

func (a *App) cosKanbanContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosKanbanFetch(s, false)
	st := cosKanbanSt
	cur, _ := s.client.tenantInfo()
	if st.Tenant != cur {
		// 刚切租户的这一帧先用空态，goroutine 回读后自然刷新。
		st = &cosKanbanState{Tenant: strings.TrimSpace(cur)}
	}
	title := "跟进看板"
	meta := ""
	if st.Board != nil {
		if name := strings.TrimSpace(st.Board.Name); name != "" {
			meta = name
		} else {
			meta = "承诺 OS 内"
		}
	} else {
		meta = "承诺 OS 内 · 已交事项的跟进看板"
	}
	cosOrcaHeader(c, s, p, "kanban", title, meta, "", nil, nil, "", nil, func() {
		if mgBtn(c.Key(s.key("kanban-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新", Spin: st.Loading}).Shrink(0).Clicked() {
			a.cosKanbanFetch(s, true)
		}
	})
	ui.Column(c.Key(s.key("kanban-body"))).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Padding(0, 20, 12, 20).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Margin(10, 0, 10, 0).Children(func() {
			ui.Text(c, "已交事项在这里集中跟进；可查看详情并人工标记完成 / 重新打开。").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if st.Loading && st.Loaded {
				ui.Text(c, "刷新中…").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		if st.ActionErr != "" {
			cosErrLine(c, p, st.ActionErr)
		}
		switch {
		case st.Err != "" && st.Board == nil && len(st.Cards) == 0:
			ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				cosEmptyLine(c, p, st.Err)
				if mgBtn(c.Key(s.key("kanban-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重新读取"}).Shrink(0).Clicked() {
					a.cosKanbanFetch(s, true)
				}
			})
		case !st.Loaded && st.Loading:
			ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
				cosLoadingLine(c, p)
				ui.Text(c, "正在读取跟进看板…").FontSize(cosTextMeta).TextColor(p.MutedForeground)
			})
		case st.Board == nil:
			ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "当前租户还没有跟进看板").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, "在今日运营或报警里点「交看板」，已交事项会出现在这里；刷新后也不会丢失。").FontSize(cosTextMeta).
					TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
			})
		default:
			if st.Err != "" {
				cosErrLine(c, p, st.Err)
			}
			a.cosKanbanBoardColumns(c, s, p, st)
		}
	})
	a.cosKanbanDetailOverlay(c, s, p)
}

func (a *App) cosKanbanBoardColumns(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosKanbanState) {
	ui.Row(c.Key(s.key("kanban-columns"))).FillWidth().Grow(1).MinHeight(0).MinWidth(0).Gap(12).AlignItems(ui.Stretch).Children(func() {
		for _, col := range cosKanbanColumns {
			col := col
			cards := cosKanbanCardsIn(st.Cards, col.ID)
			ui.Column(c.Key(s.key("kanban-col-"+col.ID))).Grow(1).Basis(0).MinWidth(0).FillHeight().
				Radius(10).Padding(8, 8, 8, 8).Background(p.Muted.Alpha(0.35)).Border(1, p.Border.Alpha(0.7)).Children(func() {
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Padding(2, 4, 6, 4).Children(func() {
					ui.Text(c, col.Label).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, fmt.Sprintf("%d", len(cards))).FontSize(cosTextMeta).FontWeight(600).
						TextColor(p.MutedForeground).Padding(1, 6).Radius(8).Background(p.Muted.Alpha(0.7))
				})
				if len(cards) == 0 {
					ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Padding(10, 8, 10, 8).Children(func() {
						ui.Text(c, cosKanbanEmptyColumnText(col.ID)).FontSize(cosTextMeta).TextColor(p.MutedForeground)
					})
					return
				}
				ui.Scroll(c.Key(s.key("kanban-scroll-" + col.ID))).FillWidth().Grow(1).MinHeight(0).Children(func() {
					ui.Column(c).FillWidth().Gap(8).Padding(0, 0, 4, 0).Children(func() {
						for _, cd := range cards {
							cd := cd
							a.cosKanbanCard(c, s, p, st, cd)
						}
					})
				})
			})
		}
	})
}

func cosKanbanEmptyColumnText(col string) string {
	switch col {
	case "todo":
		return "暂无待跟进事项"
	case "doing":
		return "暂无进行中事项"
	case "review":
		return "暂无待验收事项"
	case "done":
		return "暂无已完成事项"
	}
	return "暂无事项"
}

func (a *App) cosKanbanCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosKanbanState, cd bdCard) {
	busy := st.Busy != nil && st.Busy[cd.ID]
	ui.Column(c.Key(s.key("kanban-card-"+cd.ID))).FillWidth().Shrink(0).Radius(8).Padding(10, 10, 10, 10).
		Background(p.Background).Border(1, p.Border.Alpha(0.9)).Gap(6).Children(func() {
		ui.Text(c, cd.Title).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).MaxLines(2).Ellipsis("…")
		body := cosKanbanBodyText(cd.Body)
		if body != "" {
			ui.Text(c, body).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(3).Ellipsis("…")
		}
		if cd.LastReply != "" {
			ui.Text(c, "最近进展："+strings.TrimSpace(cd.LastReply)).FontSize(cosTextMeta).TextColor(p.Foreground.Alpha(0.8)).MaxLines(2).Ellipsis("…")
		}
		if cd.Error != "" && strings.TrimSpace(cd.Error) != "" {
			ui.Text(c, "上次执行未成功（不影响查看）").FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		}
		meta := cosKanbanCardTimeLabel(cd)
		if ref := cosKanbanRefLabel(cd); ref != "" {
			if meta != "" {
				meta += " · "
			}
			meta += ref
		}
		if meta != "" {
			ui.Text(c, meta).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
			if mgBtn(c.Key(s.key("kanban-card-detail-"+cd.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "查看详情"}).Shrink(0).Clicked() {
				st.OpenCard = cd.ID
			}
			ui.Box(c).Grow(1)
			if !cosRoleCanWriteCard(s) {
				return
			}
			switch strings.ToLower(strings.TrimSpace(cd.Column)) {
			case "done":
				if mgBtn(c.Key(s.key("kanban-card-reopen-"+cd.ID)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重新打开", Spin: busy, Disabled: busy}).Shrink(0).Clicked() {
					a.cosKanbanMove(s, cd.ID, "todo")
				}
			case "doing", "review":
				if mgBtn(c.Key(s.key("kanban-card-todo-"+cd.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "退回待跟进", Disabled: busy}).Shrink(0).Clicked() {
					a.cosKanbanMove(s, cd.ID, "todo")
				}
				if mgBtn(c.Key(s.key("kanban-card-done-"+cd.ID)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "标记完成", Spin: busy, Disabled: busy}).Shrink(0).Clicked() {
					a.cosKanbanMove(s, cd.ID, "done")
				}
			default:
				if mgBtn(c.Key(s.key("kanban-card-done-"+cd.ID)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "标记完成", Spin: busy, Disabled: busy}).Shrink(0).Clicked() {
					a.cosKanbanMove(s, cd.ID, "done")
				}
			}
		})
	})
}

func cosKanbanFindCard(st *cosKanbanState, id string) (bdCard, bool) {
	for _, cd := range st.Cards {
		if cd.ID == id {
			return cd, true
		}
	}
	return bdCard{}, false
}

func (a *App) cosKanbanDetailOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosKanbanSt
	if st.OpenCard == "" {
		return
	}
	cd, ok := cosKanbanFindCard(st, st.OpenCard)
	if !ok {
		// 刷新后卡片可能已不在当前看板：自动关闭，避免留空弹窗。
		st.OpenCard = ""
		return
	}
	curW, curH := c.Size()
	width := float32(640)
	if curW < 700 {
		width = curW - 24
	}
	if width < 320 {
		width = 320
	}
	scrollH := curH - 250
	if scrollH < 200 {
		scrollH = 200
	}
	if scrollH > 460 {
		scrollH = 460
	}
	open := st.OpenCard != ""
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Foreground.Alpha(0.18))
		panel.Children(func() {
			panel := mgMaterialPanel(ui.Column(c.Key(s.key("kanban-detail-panel"))).Width(width), p, mgMatModal)
			panel.Children(func() {
				ui.Row(c).FillWidth().Padding(10, 14, 8, 14).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "事项详情").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
					ui.Text(c, cosKanbanColumnLabel(cd.Column)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
					ui.Text(c, "Esc 关闭").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					if mgBtn(c.Key(s.key("kanban-detail-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
						st.OpenCard = ""
					}
				})
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
				ui.Scroll(c).FillWidth().MaxHeight(scrollH).Children(func() {
					ui.Column(c).FillWidth().Padding(14, 16, 14, 16).Gap(10).Children(func() {
						ui.Text(c, cd.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
							ui.Text(c, "状态："+cosKanbanColumnLabel(cd.Column)).FontSize(textXs).TextColor(p.MutedForeground)
							if t := cosKanbanCardTimeLabel(cd); t != "" {
								ui.Text(c, t).FontSize(textXs).TextColor(p.MutedForeground)
							}
							if ref := cosKanbanRefLabel(cd); ref != "" {
								ui.Text(c, ref).FontSize(textXs).TextColor(p.MutedForeground)
							}
						})
						body := cosKanbanBodyText(cd.Body)
						if body == "" {
							body = "（无补充说明）"
						}
						ui.Text(c, body).FontSize(textSm).TextColor(p.Foreground).LineHeight(1.6)
						if strings.TrimSpace(cd.LastReply) != "" {
							ui.Column(c).FillWidth().Radius(8).Padding(8, 10, 8, 10).Background(p.Muted.Alpha(0.45)).Gap(3).Children(func() {
								ui.Text(c, "最近进展").FontSize(textXs).TextColor(p.MutedForeground)
								ui.Text(c, strings.TrimSpace(cd.LastReply)).FontSize(textSm).TextColor(p.Foreground).LineHeight(1.55)
							})
						}
						if strings.TrimSpace(cd.Error) != "" {
							ui.Text(c, "说明：这张卡片的旧执行记录未成功，不影响查看与人工更新状态。").FontSize(textXs).TextColor(p.MutedForeground)
						}
					})
				})
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
				ui.Row(c).FillWidth().Padding(10, 14, 10, 14).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "仅展示与人工更新状态，不会启动旧 Alma Agent。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					if cosRoleCanWriteCard(s) {
						busy := st.Busy != nil && st.Busy[cd.ID]
						switch strings.ToLower(strings.TrimSpace(cd.Column)) {
						case "done":
							if mgBtn(c.Key(s.key("kanban-detail-reopen")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重新打开事项", Spin: busy, Disabled: busy}).Shrink(0).Clicked() {
								a.cosKanbanMove(s, cd.ID, "todo")
								st.OpenCard = ""
							}
						default:
							if cd.Column != "todo" {
								if mgBtn(c.Key(s.key("kanban-detail-todo")), p, btnOpt{V: btnGhost, Sm: true, Label: "退回待跟进", Disabled: busy}).Shrink(0).Clicked() {
									a.cosKanbanMove(s, cd.ID, "todo")
									st.OpenCard = ""
								}
							}
							if mgBtn(c.Key(s.key("kanban-detail-done")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "标记为完成", Spin: busy, Disabled: busy}).Shrink(0).Clicked() {
								a.cosKanbanMove(s, cd.ID, "done")
								st.OpenCard = ""
							}
						}
					}
					if mgBtn(c.Key(s.key("kanban-detail-close2")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
						st.OpenCard = ""
					}
				})
			})
		})
	})
	if !open {
		st.OpenCard = ""
	}
}
