package app

// 岗位收件箱（2026-12-30 · 通知/流转改版 P1 前端）
//
//	GET /v1/tenants/{t}/work-inbox → {roles[{key,label,todo,waiting,done_today}], items[{id,kind,state,
//	  role_key,title,subject,order_no,customer,rule_id,actions[],ref_id,waited_minutes,…}], counts, as_of_label, note}
//
// 三列：岗位频道（左，选岗位=过滤） / 需要你处理 + 等待中（中，就地动作） / 队列概要（右）。
// 动作全部走既有接口：确认卡 approve/reject、流程 advance、委托 nudge；不新造写口、不自动批准。
// R5 数据质量不进本收件箱（后端已排除）。只读账号（viewer）只看不点。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecInbox = "work_inbox"

type cosWorkInboxRole struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Todo      int    `json:"todo"`
	Waiting   int    `json:"waiting"`
	DoneToday int    `json:"done_today"`
}

type cosWorkInboxItem struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	State         string   `json:"state"`
	RoleKey       string   `json:"role_key"`
	RoleLabel     string   `json:"role_label"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary"`
	Subject       string   `json:"subject"`
	ObjectType    string   `json:"object_type"`
	ObjectID      string   `json:"object_id"`
	OrderNo       string   `json:"order_no"`
	Customer      string   `json:"customer"`
	RuleID        string   `json:"rule_id"`
	ActionKind    string   `json:"action_kind"`
	Actions       []string `json:"actions"`
	RefID         string   `json:"ref_id"`
	Source        string   `json:"source"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	WaitedMinutes int      `json:"waited_minutes"`
}

type cosWorkInboxCounts struct {
	Todo      int `json:"todo"`
	Waiting   int `json:"waiting"`
	DoneToday int `json:"done_today"`
}

type cosWorkInboxResp struct {
	GeneratedAt string             `json:"generated_at"`
	AsOfLabel   string             `json:"as_of_label"`
	Roles       []cosWorkInboxRole `json:"roles"`
	Items       []cosWorkInboxItem `json:"items"`
	Counts      cosWorkInboxCounts `json:"counts"`
	Role        string             `json:"role"`
	State       string             `json:"state"`
	Note        string             `json:"note"`
}

func (c *cosClient) cosWorkInbox() (*cosWorkInboxResp, error) {
	c.mu.Lock()
	tenant := strings.TrimSpace(c.tenant)
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/work-inbox?limit=300", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "岗位收件箱拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosWorkInboxResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosWorkInboxState struct {
	tenant   string
	loading  bool
	fetching bool
	err      string
	data     *cosWorkInboxResp
	role     string
	busy     map[string]bool
	actErr   map[string]string
	note     string
}

var cosWISt *cosWorkInboxState

func cosWIGet() *cosWorkInboxState {
	if cosWISt == nil {
		cosWISt = &cosWorkInboxState{busy: map[string]bool{}, actErr: map[string]string{}}
	}
	if cosWISt.busy == nil {
		cosWISt.busy = map[string]bool{}
	}
	if cosWISt.actErr == nil {
		cosWISt.actErr = map[string]string{}
	}
	return cosWISt
}

func (a *App) cosWIFetch(s *cosPanel) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st := cosWIGet()
	if st.fetching {
		return
	}
	want, _ := s.client.tenantInfo()
	if want == "" {
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	if st.tenant != want {
		st.tenant, st.role = want, ""
		st.busy, st.actErr = map[string]bool{}, map[string]string{}
	}
	client := s.client
	go func() {
		d, err := client.cosWorkInbox()
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if cur, _ := client.tenantInfo(); cur != want {
				return
			}
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = d, ""
		})
	}()
}

func (a *App) cosWIEnsure(s *cosPanel) {
	st := cosWIGet()
	cur, _ := s.client.tenantInfo()
	if st.fetching || cur == "" {
		return
	}
	if st.tenant != cur || (st.data == nil && st.err == "") {
		a.cosWIFetch(s)
	}
}

func cosWIWaitedText(min int) string {
	if min <= 0 {
		return ""
	}
	if min < 60 {
		return fmt.Sprintf("已等 %d 分钟", min)
	}
	if min < 1440 {
		return fmt.Sprintf("已等 %d 小时", min/60)
	}
	return fmt.Sprintf("已等 %d 天", min/1440)
}

func cosWIActionLabel(act string) string {
	switch act {
	case "approve":
		return "批准"
	case "reject":
		return "驳回"
	case "advance":
		return "标记本步完成"
	case "nudge":
		return "催一下"
	}
	return ""
}

func cosWIItemMeta(it cosWorkInboxItem) string {
	parts := make([]string, 0, 6)
	if it.Kind == "card" {
		parts = append(parts, "待确认卡")
	} else if it.Kind == "flow" {
		parts = append(parts, "流程")
	} else if it.Kind == "delegation" {
		parts = append(parts, "跟进任务")
	}
	if s := strings.TrimSpace(it.Customer); s != "" {
		parts = append(parts, "客户 "+s)
	}
	if s := strings.TrimSpace(it.RuleID); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(it.RoleKey); s != "" {
		parts = append(parts, "负责 "+s)
	}
	if w := cosWIWaitedText(it.WaitedMinutes); w != "" {
		parts = append(parts, w)
	}
	if s := strings.TrimSpace(it.Subject); s != "" && it.Kind != "flow" {
		parts = append(parts, "对象 "+s)
	}
	return strings.Join(parts, " · ")
}

// cosWIDo 就地动作：全部走既有接口（确认卡 approve/reject、流程 advance、委托 nudge）。
func (a *App) cosWIDo(s *cosPanel, it cosWorkInboxItem, act string) {
	st := cosWIGet()
	if s == nil || s.client == nil || s.client.hc == nil || it.ID == "" || st.busy[it.ID] {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	client := s.client
	st.busy[it.ID] = true
	delete(st.actErr, it.ID)
	st.note = ""
	go func() {
		var err error
		switch {
		case it.Kind == "card" && act == "approve":
			err = client.cosCardApprove(it.RefID)
		case it.Kind == "card" && act == "reject":
			err = client.cosCardReject(it.RefID, "在「岗位收件箱」驳回")
		case it.Kind == "flow" && act == "advance":
			_, err = client.cosBoardAdvance(it.RefID, "advance", "")
		case it.Kind == "delegation" && act == "nudge":
			err = client.cosDelegationNudge(it.RefID)
		default:
			err = fmt.Errorf("未知动作")
		}
		a.cosMutateState(s, func() {
			delete(st.busy, it.ID)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.actErr[it.ID] = err.Error()
				return
			}
			if act == "nudge" {
				st.note = "已催一下（第 3 次会自动升维）"
			} else {
				st.note = "已处理：" + it.Title
			}
			a.cosWIFetch(s)
		})
	}()
}

func (a *App) cosWorkInboxContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosWIEnsure(s)
	st := cosWIGet()
	cur, _ := s.client.tenantInfo()
	if st.err != "" && st.tenant == cur {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, "岗位收件箱读取失败："+st.err)
			if mgBtn(c.Key(s.key("wi-retry")), p, btnOpt{V: btnPrimary, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
				a.cosWIFetch(s)
			}
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	ui.Column(c.Key("cos-work-inbox")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "岗位收件箱").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, fmt.Sprintf("截至 %s · 需要你处理 %d · 等待中 %d · 今日完成 %d",
				orDash(d.AsOfLabel), d.Counts.Todo, d.Counts.Waiting, d.Counts.DoneToday)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if mgBtn(c.Key(s.key("wi-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosWIFetch(s)
			}
		})
		if strings.TrimSpace(st.note) != "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 12, 2, 12)
		}
		ui.Row(c).Grow(1).FillWidth().AlignItems(ui.Start).Gap(10).Padding(12, 12, 6, 12).Children(func() {
			a.cosWIRoleColumn(c, s, p, st, d)
			a.cosWIThreadColumn(c, s, p, st, d)
			a.cosWIQueueColumn(c, p, d)
		})
	})
}

func (a *App) cosWIRoleColumn(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkInboxState, d *cosWorkInboxResp) {
	ui.Column(c).Width(190).Shrink(0).Children(func() {
		ui.Text(c, "岗位频道").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0)
		a.cosWIRoleBtn(c, s, p, st, "", "全部岗位", d.Counts.Todo, d.Counts.Waiting)
		for i := range d.Roles {
			r := d.Roles[i]
			a.cosWIRoleBtn(c, s, p, st, r.Key, r.Label, r.Todo, r.Waiting)
		}
		ui.Text(c, "点岗位 = 只看这个岗位的事；点头像像聊天一样，办完自动流转给下一个岗位。").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
	})
}

func (a *App) cosWIRoleBtn(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkInboxState,
	key, label string, todo, waiting int) {
	v := btnGhost
	if st.role == key {
		v = btnPrimary
	}
	lbl := fmt.Sprintf("%s  · 待办 %d / 等待 %d", label, todo, waiting)
	if mgBtn(c.Key(s.key("wi-role-"+key)), p, btnOpt{V: v, Sm: true, Label: lbl}).Shrink(0).Clicked() {
		st.role = key
	}
}

func (a *App) cosWIThreadColumn(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkInboxState, d *cosWorkInboxResp) {
	todo := make([]cosWorkInboxItem, 0)
	waiting := make([]cosWorkInboxItem, 0)
	for _, it := range d.Items {
		if st.role != "" && it.RoleKey != st.role {
			continue
		}
		if it.State == "todo" {
			todo = append(todo, it)
		} else if it.State == "waiting" {
			waiting = append(waiting, it)
		}
	}
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, fmt.Sprintf("需要你处理（%d）", len(todo))).FontSize(textSm).FontWeight(600).
					TextColor(p.Foreground).Margin(2, 0, 4, 0)
				if len(todo) == 0 {
					cosEmptyLine(c, p, "这个岗位现在没有需要你处理的事 ✓")
				}
				for i := range todo {
					a.cosWIItemCard(c, s, p, st, todo[i])
				}
				ui.Text(c, fmt.Sprintf("等待中（%d）", len(waiting))).FontSize(textSm).FontWeight(600).
					TextColor(p.Foreground).Margin(10, 0, 4, 0)
				if len(waiting) == 0 {
					cosEmptyLine(c, p, "没有等待中的 ✓")
				}
				for i := range waiting {
					a.cosWIWaitingRow(c, s, p, st, waiting[i])
				}
			})
		})
	})
}

func (a *App) cosWIItemCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkInboxState, it cosWorkInboxItem) {
	ui.Column(c.Key("wi-item-"+it.ID)).FillWidth().Padding(10).Margin(0, 0, 6, 0).Radius(radiusSm).
		Border(1, p.Border).Children(func() {
		ui.Text(c, it.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		if meta := cosWIItemMeta(it); meta != "" {
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			if s != nil && s.client != nil && s.client.cosCanOperate() {
				for _, act := range it.Actions {
					label := cosWIActionLabel(act)
					if label == "" {
						continue
					}
					if st.busy[it.ID] {
						ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
						continue
					}
					if mgBtn(c.Key(s.key("wi-act-"+it.ID+"-"+act)), p, btnOpt{V: btnPrimary, Sm: true, Label: label}).Shrink(0).Clicked() {
						a.cosWIDo(s, it, act)
					}
				}
			} else if len(it.Actions) > 0 {
				ui.Text(c, "只读账号：等待审批人/负责人处理").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			if id := strings.TrimSpace(it.ObjectID); id != "" {
				ui.Button(c.Key(s.key("wi-order-"+it.ID)), "看订单").Shrink(0).OnClick(func() {
					a.cosOpenOrderByNo(s, id)
				})
			}
			// 流程项还没办完/在等回读时，给真实落点：去流程看板按规则过滤。
			// 做不了的事不装按钮——这里是导航（只读页），viewer 也能去看到卡在哪一步。
			if it.Kind == "flow" {
				ui.Button(c.Key(s.key("wi-board-"+it.ID)), "去流程看板").Shrink(0).OnClick(func() {
					a.cosboardOpenRule(s, it.RuleID)
				})
			}
		})
		if e := st.actErr[it.ID]; e != "" {
			ui.Text(c, "失败："+e).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosWIWaitingRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkInboxState, it cosWorkInboxItem) {
	ui.Column(c.Key("wi-wait-"+it.ID)).FillWidth().Padding(8, 10).Margin(0, 0, 4, 0).
		Radius(radiusSm).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, it.Title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if it.RoleKey != "" {
				ui.Text(c, "负责 "+it.RoleKey).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			if w := cosWIWaitedText(it.WaitedMinutes); w != "" {
				ui.Text(c, w).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		if meta := cosWIItemMeta(it); meta != "" {
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		showActions := len(it.Actions) > 0 && s != nil && s.client != nil && s.client.cosCanOperate() && !st.busy[it.ID]
		showBoard := it.Kind == "flow" && s != nil
		if showActions || showBoard {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				if showActions {
					for _, act := range it.Actions {
						label := cosWIActionLabel(act)
						if label == "" {
							continue
						}
						if mgBtn(c.Key(s.key("wi-wact-"+it.ID+"-"+act)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
							a.cosWIDo(s, it, act)
						}
					}
				}
				if showBoard {
					ui.Button(c.Key(s.key("wi-wboard-"+it.ID)), "去流程看板").Shrink(0).OnClick(func() {
						a.cosboardOpenRule(s, it.RuleID)
					})
				}
			})
		}
		if e := st.actErr[it.ID]; e != "" {
			ui.Text(c, "失败："+e).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosWIQueueColumn(c *ui.Context, p *theme.Palette, d *cosWorkInboxResp) {
	ui.Column(c).Width(230).Shrink(0).Children(func() {
		ui.Text(c, "队列").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 4, 0)
		ui.Text(c, fmt.Sprintf("需要你处理  %d", d.Counts.Todo)).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0)
		ui.Text(c, fmt.Sprintf("等待中      %d", d.Counts.Waiting)).FontSize(textXs).TextColor(p.Foreground).Margin(1, 0, 0, 0)
		ui.Text(c, fmt.Sprintf("今日完成    %d", d.Counts.DoneToday)).FontSize(textXs).TextColor(p.Foreground).Margin(1, 0, 0, 0)
		ui.Text(c, "今日完成 · 按岗位").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
		for i := range d.Roles {
			r := d.Roles[i]
			if r.DoneToday <= 0 {
				continue
			}
			ui.Text(c, fmt.Sprintf("· %s  %d", r.Label, r.DoneToday)).FontSize(textXs).TextColor(p.MutedForeground)
		}
		ui.Text(c, "规则：每件事只属于一个岗位；你处理完，需要下一岗的自动进对方；不用记规则号，细节在「看订单/去流程看板」。动作走既有接口（确认卡批准驳回、流程推进、委托催办）；不自动批准、不改源端，闭单只认源端回读。R5 数据质量不进本收件箱。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 0, 0).Wrap()
	})
}
