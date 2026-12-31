package app

// 岗位目标（2026-12-30，只读；对应《运营梳理1.0》「岗位日目标」sheet）。
//
// 数据源：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/role-goals
//     → 2 个岗位 × 5 项 = 10 项目标的原文（定义/周期/取数/校验人/备注）
//       + 目标值（原表全部「待定」→ target=null，不设默认目标、不当考核线）
//       + 当日可算项的当前值、分子/分母、公式、口径警告；缺源数据 = unavailable「未接入」。
//
// 红线：只读聚合；不写库、不改规则、不自动设目标。缺数据的显示「未接入」，不显示 0。

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosRoleGoalCurrent struct {
	Value       *float64 `json:"value"`
	Display     string   `json:"display"`
	Unit        string   `json:"unit"`
	Status      string   `json:"status"` // measured | proxy | unavailable
	StatusLabel string   `json:"status_label"`
	Numerator   *int     `json:"numerator"`
	Denominator *int     `json:"denominator"`
	Formula     string   `json:"formula"`
	Caveat      string   `json:"caveat"`
}

type cosRoleGoalItem struct {
	ID            string             `json:"id"`
	Role          string             `json:"role"`
	Title         string             `json:"title"`
	Definition    string             `json:"definition"`
	Period        string             `json:"period"`
	Source        string             `json:"source"`
	VerifyMethod  string             `json:"verify_method"`
	Verifier      string             `json:"verifier"`
	Note          string             `json:"note"`
	Target        *string            `json:"target"`
	TargetStatus  string             `json:"target_status"`
	TargetDisplay string             `json:"target_display"`
	Current       cosRoleGoalCurrent `json:"current"`
}

type cosRoleGoalGroup struct {
	Role  string            `json:"role"`
	Items []cosRoleGoalItem `json:"items"`
}

type cosRoleGoalsSummary struct {
	Total         int `json:"total"`
	Computed      int `json:"computed"`
	Unavailable   int `json:"unavailable"`
	TargetPending int `json:"target_pending"`
}

type cosRoleGoalsResp struct {
	Schema      string              `json:"schema"`
	BusinessDay string              `json:"business_day"`
	GeneratedAt string              `json:"generated_at"`
	Source      string              `json:"source"`
	Note        string              `json:"note"`
	Summary     cosRoleGoalsSummary `json:"summary"`
	Roles       []cosRoleGoalGroup  `json:"roles"`
}

type cosRoleGoalsState struct {
	tenant  string
	data    *cosRoleGoalsResp
	loading bool
	err     string
	gen     int
}

var cosRoleGoalsSt *cosRoleGoalsState

func cosRoleGoalsGet() *cosRoleGoalsState {
	if cosRoleGoalsSt == nil {
		cosRoleGoalsSt = &cosRoleGoalsState{}
	}
	return cosRoleGoalsSt
}

// cosRoleGoals 拉岗位目标（盛包插件专属；别的租户 404，调用方如实空态）。
func (c *cosClient) cosRoleGoals() (*cosRoleGoalsResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/app-plugins/shengbao-waylink/role-goals", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有岗位目标数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "岗位目标拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosRoleGoalsResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosRoleGoalsEnsure(s *cosPanel) {
	st := cosRoleGoalsGet()
	if s == nil || s.client == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	a.cosRoleGoalsLoad(s)
}

func (a *App) cosRoleGoalsLoad(s *cosPanel) {
	st := cosRoleGoalsGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.gen++
	gen := st.gen
	st.loading, st.err = true, ""
	st.tenant, st.data = cur, nil
	client := s.client
	go func() {
		d, err := client.cosRoleGoals()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = d, ""
		})
	}()
}

func (a *App) cosRoleGoalsRefresh(s *cosPanel) {
	st := cosRoleGoalsGet()
	if st.loading {
		return
	}
	st.tenant, st.data, st.err = "", nil, ""
	a.cosRoleGoalsLoad(s)
}

// cosRoleGoalsStatusInk 状态色：已计算=绿、代理值=琥珀、未接入=灰（不用红，缺数据≠出错）。
func cosRoleGoalsStatusInk(p *theme.Palette, status string) ui.Color {
	switch status {
	case "measured":
		return cosIndGreen(p)
	case "proxy":
		return cvIndAmber(p)
	default:
		return p.MutedForeground
	}
}

func (a *App) cosRoleGoalsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosRoleGoalsEnsure(s)
	st := cosRoleGoalsGet()
	ui.Column(c.Key("cos-role-goals")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.err != "" && st.data == nil {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				if mgBtn(c.Key(s.key("role-goals-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
					a.cosRoleGoalsRefresh(s)
				}
			})
			return
		}
		if st.data == nil || st.loading {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		sm := d.Summary
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 2, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, d.Note).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(3).Wrap()
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("role-goals-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosRoleGoalsRefresh(s)
				}
			}
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 12, 4, 12).Children(func() {
			a.cosInvCard(c, s, p, "role-goals-total", "目标项", fmt.Sprintf("%d 项", sm.Total),
				d.Source, false)
			a.cosInvCard(c, s, p, "role-goals-computed", "当日可算", fmt.Sprintf("%d 项", sm.Computed),
				fmt.Sprintf("业务日 %s；截至查询时刻", d.BusinessDay), false)
			a.cosInvCard(c, s, p, "role-goals-unavail", "未接入", fmt.Sprintf("%d 项", sm.Unavailable),
				"缺源数据的如实空着，不补 0", false)
			a.cosInvCard(c, s, p, "role-goals-target", "目标值", "待定",
				fmt.Sprintf("%d 项目标原表全部待定", sm.TargetPending), false)
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 12, 10, 12).Children(func() {
				for _, g := range d.Roles {
					ui.Text(c, fmt.Sprintf("%s · %d 项", g.Role, len(g.Items))).
						FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 2, 6)
					for _, it := range g.Items {
						a.cosRoleGoalCard(c, s, p, it)
					}
				}
			})
		})
	})
}

// cosRoleGoalCard 一项目标：当前值/状态 + 口径 + 分子分母/公式 + 取数/校验 + 警告。
func (a *App) cosRoleGoalCard(c *ui.Context, s *cosPanel, p *theme.Palette, it cosRoleGoalItem) {
	cur := it.Current
	ink := cosRoleGoalsStatusInk(p, cur.Status)
	ui.Column(c.Key("role-goal-"+it.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, it.ID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, it.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			ui.Text(c, "今日 "+orDash(cur.Display)).FontSize(textBody).FontWeight(600).
				TextColor(ink).Shrink(0)
			ui.Text(c, orDash(cur.StatusLabel)).FontSize(textXs).TextColor(ink).Shrink(0)
		})
		ui.Text(c, it.Definition).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Wrap()
		if cur.Status != "unavailable" {
			nums := ""
			if cur.Numerator != nil {
				if cur.Denominator != nil {
					nums = fmt.Sprintf("%d / %d · ", *cur.Numerator, *cur.Denominator)
				} else {
					nums = fmt.Sprintf("%d · ", *cur.Numerator)
				}
			}
			ui.Text(c, nums+cur.Formula).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Text(c, fmt.Sprintf("目标：%s（原表待定） · 周期：%s · 取数：%s · 校验：%s（%s）",
			orDash(it.TargetDisplay), orDash(it.Period), orDash(it.Source), orDash(it.Verifier), orDash(it.VerifyMethod))).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if it.Note != "" {
			ui.Text(c, "备注："+it.Note).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
		if cur.Caveat != "" {
			ui.Text(c, "口径提醒："+cur.Caveat).FontSize(textXs).LineHeight(lhXs).TextColor(ink).
				Margin(2, 0, 0, 0).Wrap()
		}
	})
}
