package app

// 业务规则（只读清单 + 规则详情）原生页（2026-12-29 统一 Web 页面切片 #1）。
//
// 数据源与旧控制台「业务规则清单 / 规则管理」同一接口：
//
//	GET /v1/tenants/{t}/app-plugins/shengbao-waylink/alerts?object_type=order
//	  → business_rules:{version,business_day,rules[],rule_settings,can_manage}
//	    rules[] = {id,module,title,status_condition,time_condition,split_condition,
//	      owner,action,exception,basis,threshold_state,threshold_label,fields,
//	      owner_user_id,enabled,threshold_days,default_owner,default_threshold_days,
//	      workflow_id,default_workflow_id,data_quality_only,rule_version,workflow_name,
//	      hit_count,hit_severity,hit_summary}
//
// 红线：规则定义只读；写操作（启用/停用、负责人/账号、阈值、关联流程）在本页原生
// 填表提交「规则修改审批」（POST .../alerts/rules/proposals），批准前规则不变，批准后
// 自动应用并回读；不直接改规则、不自动批准。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecRules = "rules"

// ---- 接口模型（字段以本地 8010 实测响应为准，不猜）----

type cosRuleSettingsMeta struct {
	UpdatedAt string `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
	Note      string `json:"note"`
}

type cosBusinessRule struct {
	ID                   string            `json:"id"`
	Module               string            `json:"module"`
	Title                string            `json:"title"`
	StatusCondition      string            `json:"status_condition"`
	TimeCondition        string            `json:"time_condition"`
	SplitCondition       string            `json:"split_condition"`
	Owner                string            `json:"owner"`
	DefaultOwner         string            `json:"default_owner"`
	OwnerUserID          string            `json:"owner_user_id"`
	Action               string            `json:"action"`
	Exception            string            `json:"exception"`
	Basis                string            `json:"basis"`
	ThresholdState       string            `json:"threshold_state"`
	ThresholdLabel       string            `json:"threshold_label"`
	ThresholdDays        *int              `json:"threshold_days"`
	DefaultThresholdDays *int              `json:"default_threshold_days"`
	Fields               []string          `json:"fields"`
	Enabled              *bool             `json:"enabled"`
	WorkflowID           string            `json:"workflow_id"`
	DefaultWorkflowID    string            `json:"default_workflow_id"`
	WorkflowName         string            `json:"workflow_name"`
	DataQualityOnly      bool              `json:"data_quality_only"`
	RuleVersion          string            `json:"rule_version"`
	HitCount             int               `json:"hit_count"`
	HitSeverity          string            `json:"hit_severity"`
	HitSummary           string            `json:"hit_summary"`
	AvailableWorkflows   []cosRuleWorkflow `json:"available_workflows"`
}

type cosBusinessRules struct {
	Version      string               `json:"version"`
	BusinessDay  string               `json:"business_day"`
	Rules        []cosBusinessRule    `json:"rules"`
	RuleSettings *cosRuleSettingsMeta `json:"rule_settings"`
	CanManage    bool                 `json:"can_manage"`
}

type cosRulesResp struct {
	BusinessRules *cosBusinessRules `json:"business_rules"`
}

// cosDecodeBusinessRules 解析 /alerts 响应里的 business_rules 段（纯函数，测试靶）。
func cosDecodeBusinessRules(b []byte) (*cosBusinessRules, error) {
	var out cosRulesResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	if out.BusinessRules == nil {
		return nil, fmt.Errorf("接口未返回业务规则（版本可能不一致）")
	}
	return out.BusinessRules, nil
}

// cosBusinessRulesFor 按显式租户拉业务规则（换租户时旧请求不串到新租户）。
func (c *cosClient) cosBusinessRulesFor(tenant string) (*cosBusinessRules, error) {
	b, err := c.cosShengbaoGetFor(tenant, "/alerts?object_type=order")
	if err != nil {
		return nil, err
	}
	return cosDecodeBusinessRules(b)
}

// cosRuleEnabled 未显式 false 视为启用（与旧控制台 `x.enabled!==false` 同口径）。
func cosRuleEnabled(r cosBusinessRule) bool { return r.Enabled == nil || *r.Enabled }

// cosRuleOwnerText 负责人岗位展示（带默认岗位对照，空则如实写未指定）。
func cosRuleOwnerText(r cosBusinessRule) string {
	owner := strings.TrimSpace(r.Owner)
	def := strings.TrimSpace(r.DefaultOwner)
	if owner == "" {
		owner = def
	}
	if owner == "" {
		return ""
	}
	if def != "" && def != owner {
		return owner + "（默认 " + def + "）"
	}
	return owner
}

// cosRuleThresholdText 阈值天数展示：当前值 + 标注/待确认 + 与默认不同才写默认。
func cosRuleThresholdText(r cosBusinessRule) string {
	parts := make([]string, 0, 3)
	if r.ThresholdDays != nil {
		parts = append(parts, fmt.Sprintf("%d 天", *r.ThresholdDays))
	}
	if label := strings.TrimSpace(r.ThresholdLabel); label != "" {
		parts = append(parts, label)
	}
	if r.DefaultThresholdDays != nil && (r.ThresholdDays == nil || *r.DefaultThresholdDays != *r.ThresholdDays) {
		parts = append(parts, fmt.Sprintf("默认 %d 天", *r.DefaultThresholdDays))
	}
	if len(parts) == 0 {
		if state := strings.TrimSpace(r.ThresholdState); state != "" {
			switch strings.ToLower(state) {
			case "proposed":
				return "阈值待确认"
			case "system":
				return "系统规则"
			}
			if t := cosHumanTerm(state); t != "" {
				return t
			}
			if cosHumanHasHan(state) {
				return state
			}
			return "阈值未设置"
		}
	}
	return strings.Join(parts, " · ")
}

type cosRuleKV struct {
	Label string
	Value string
}

// cosRuleDetailRows 规则详情只读行（空字段不编不补；纯函数，测试靶）。
func cosRuleDetailRows(r cosBusinessRule) []cosRuleKV {
	rows := make([]cosRuleKV, 0, 12)
	add := func(label, value string) {
		if v := strings.TrimSpace(value); v != "" {
			rows = append(rows, cosRuleKV{Label: label, Value: v})
		}
	}
	add("状态条件", r.StatusCondition)
	add("时间条件", r.TimeCondition)
	add("拆单条件", r.SplitCondition)
	add("动作", r.Action)
	add("异常处理", r.Exception)
	add("负责人", cosRuleOwnerText(r))
	add("负责账号", r.OwnerUserID)
	add("预警阈值", cosRuleThresholdText(r))
	wf := strings.TrimSpace(r.WorkflowName)
	if wf == "" {
		wf = strings.TrimSpace(r.WorkflowID)
	}
	if wf == "" {
		wf = "未关联流程"
	}
	add("关联流程", wf)
	if len(r.Fields) > 0 {
		add("触发字段", strings.Join(r.Fields, " · "))
	}
	if r.DataQualityOnly {
		add("数据范围", "数据质量巡检（不计入履约报警）")
	}
	add("依据", r.Basis)
	add("规则版本", r.RuleVersion)
	return rows
}

// cosrulesFindRule 按规则号找规则（大小写/空白不敏感）。
func cosrulesFindRule(rules []cosBusinessRule, id string) (cosBusinessRule, bool) {
	id = strings.ToUpper(strings.TrimSpace(id))
	if id == "" {
		return cosBusinessRule{}, false
	}
	for _, r := range rules {
		if strings.ToUpper(strings.TrimSpace(r.ID)) == id {
			return r, true
		}
	}
	return cosBusinessRule{}, false
}

// ---- 分区状态（包级单例，同 cosalertsState 模式）----

type cosrulesState struct {
	tenant      string
	fetching    bool
	loading     bool
	err         string
	data        *cosBusinessRules
	ownerFilter string
	focus       string // 从异常卡「规则详情」跳来时展开的规则号
	expanded    map[string]bool

	// 写操作状态（规则管理原生表单；提交只生成 pending 审批）。
	accounts       []cosMember
	accountsLoaded bool
	accountsErr    string
	edits          map[string]*cosRuleEdit
	reason         string
	submittingID   string
	submitErr      string
	submitErrRule  string
	note           string
}

var cosrulesSt *cosrulesState

func cosrulesGetState() *cosrulesState {
	if cosrulesSt == nil {
		cosrulesSt = &cosrulesState{expanded: map[string]bool{}}
	}
	return cosrulesSt
}

func (a *App) cosrulesEnsure(s *cosPanel) {
	st := cosrulesGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.cosrulesFetch(s)
}

func (a *App) cosrulesFetch(s *cosPanel) {
	st := cosrulesGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		br, err := cosFetchRetry2(func() (*cosBusinessRules, error) { return s.client.cosBusinessRulesFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		var accounts []cosMember
		accountsLoaded, accountsErr := false, ""
		if err == nil && br != nil && br.CanManage {
			if accs, aerr := s.client.cosRuleAccountsFor(cur); aerr != nil {
				accountsErr = aerr.Error()
			} else {
				accounts, accountsLoaded = accs, true
			}
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			changedTenant := st.tenant != cur
			if changedTenant {
				st.ownerFilter = "" // 换租户不带旧角色的筛选
				st.reason, st.submitErr, st.submitErrRule, st.note = "", "", "", ""
			}
			if changedTenant || st.edits == nil {
				st.edits = cosrulesInitEdits(br)
			}
			st.accounts, st.accountsLoaded, st.accountsErr = accounts, accountsLoaded, accountsErr
			st.tenant, st.data, st.err = cur, br, ""
		})
	}()
}

// cosEnterRules 进入业务规则页；focus 非空时展开该规则（异常卡「规则详情」直达）。
func (a *App) cosEnterRules(s *cosPanel, focus string) {
	st := cosrulesGetState()
	st.focus = strings.ToUpper(strings.TrimSpace(focus))
	st.ownerFilter = ""
	if st.focus != "" {
		if st.expanded == nil {
			st.expanded = map[string]bool{}
		}
		st.expanded[st.focus] = true
	}
	a.cosEnterSection(s, cosSecRules)
}

// ---- 视图 ----

func (a *App) cosrulesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosrulesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosrulesFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			if cosHumanTenantUnavailable(st.err) {
				// 租户专属功能未启用：中性说明，不放红字/重试（原错误默认收起）。
				ui.Text(c, cosHumanTenantUnavailableNotice("业务规则")).FontSize(textBody).
					TextColor(p.MutedForeground).Padding(10, 12).Wrap()
				cosHumanTechFoldWithLabel(c, p, "rules-unavail", "查看技术详情", st.err)
				return
			}
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("rules-retry")).Shrink(0).OnClick(func() { a.cosrulesFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	br := st.data
	ui.Column(c.Key("cos-rules")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 分区头：计数 + 业务日/版本（不再提供旧控制台跳转；写操作在本页提交审批）。
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("业务规则 %d 条", len(br.Rules))
			if bd := strings.TrimSpace(br.BusinessDay); bd != "" {
				head += " · 业务日 " + bd
			}
			if v := strings.TrimSpace(br.Version); v != "" {
				head += " · v" + v
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		// 口径 + 上次规则参数修改信息（空则不编）。
		note := "规则定义只读；启停/负责人/账号/阈值/关联流程可在本页提交「规则修改审批」——批准前规则不变，批准后自动应用并回读。"
		if !br.CanManage {
			note = "当前角色只读：只有 owner/ops 可以提交规则修改审批；规则定义与参数不可在此直接修改。"
		}
		if br.RuleSettings != nil {
			if ts := strings.TrimSpace(br.RuleSettings.UpdatedAt); ts != "" {
				friendly := cosHumanDateTime(ts)
				if friendly == "" {
					friendly = cosHumanTimeOrText(ts)
				}
				meta := "规则参数上次修改 " + friendly
				if by := strings.TrimSpace(br.RuleSettings.UpdatedBy); by != "" {
					meta += " · " + by
				}
				if n := strings.TrimSpace(br.RuleSettings.Note); n != "" {
					meta += " · " + n
				}
				note = meta + "。" + note
			}
		}
		ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		if br.CanManage {
			ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "修改原因").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.TextInput(c.Key(s.key("rules-reason")), &st.reason).Grow(1).MinWidth(0).
					Placeholder("写审计，可留空（例：与供应经理确认，工厂直配超期改为 10 天）")
			})
		}
		if st.note != "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 4, 4).Wrap()
		}
		if st.submitErr != "" && st.submitErrRule == "" {
			cosHumanErrorBlock(c, p, "rules-submit-err", st.submitErr)
		}
		// 从异常卡跳来：提示当前聚焦的规则 + 一键看全部。
		if st.focus != "" {
			msg := "来自异常：已展开 " + st.focus + " 规则详情"
			if _, ok := cosrulesFindRule(br.Rules, st.focus); !ok {
				msg = "未找到规则 " + st.focus + "（规则目录可能已更新）"
			}
			ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, msg).FontSize(textXs).TextColor(p.Primary).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				b := ui.ButtonBase(c.Key(s.key("rules-clear-focus"))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label("查看全部规则")
				b.Children(func() { ui.Text(c, "查看全部规则").FontSize(textXs).TextColor(p.MutedForeground) })
				if b.Clicked() {
					st.focus = ""
				}
			})
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(br.Rules) == 0 {
					cosEmptyLine(c, p, "当前没有可展示的业务规则（接口未返回规则定义）。")
					return
				}
				a.cosRulesOwnerChips(c, s, p, br.Rules)
				focusedID := ""
				if st.focus != "" {
					if r, ok := cosrulesFindRule(br.Rules, st.focus); ok {
						focusedID = strings.ToUpper(strings.TrimSpace(r.ID))
						if st.ownerFilter == "" {
							a.cosRuleCard(c, s, p, br, r)
						}
					}
				}
				shown := 0
				for _, r := range br.Rules {
					if strings.ToUpper(strings.TrimSpace(r.ID)) == focusedID {
						continue
					}
					if !cosAlertMatchesOwner(r.Owner, st.ownerFilter) {
						continue
					}
					shown++
					a.cosRuleCard(c, s, p, br, r)
				}
				if shown == 0 && focusedID == "" {
					ui.Text(c, "该角色当前没有规则（换个分工筛选试试）。").FontSize(textBody).
						TextColor(p.MutedForeground).Margin(0, 0, 10, 0)
				}
			})
		})
	})
}

func (a *App) cosRulesOwnerChips(c *ui.Context, s *cosPanel, p *theme.Palette, rules []cosBusinessRule) {
	st := cosrulesGetState()
	counts := map[string]int{"": len(rules)}
	for _, r := range rules {
		for _, o := range cosAlertOwners(r.Owner) {
			counts[o]++
		}
	}
	opts := []string{""}
	for _, o := range cosAlertOwnerOrder {
		if counts[o] > 0 {
			opts = append(opts, o)
		}
	}
	row := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(2, 0, 6, 0)
	row.Children(func() {
		for _, o := range opts {
			o := o
			label := "全部 " + itoa(counts[""])
			if o != "" {
				label = o + " " + itoa(counts[o])
			}
			b := ui.ButtonBase(c.Key(s.key("rules-owner-"+o))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
			active := st.ownerFilter == o
			switch {
			case active:
				b.Background(p.Primary.Alpha(0.12))
			case b.Hovered():
				b.Background(p.Muted.Alpha(0.6))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() && st.ownerFilter != o {
				st.ownerFilter = o
			}
		}
	})
}

func (a *App) cosRuleCard(c *ui.Context, s *cosPanel, p *theme.Palette, br *cosBusinessRules, r cosBusinessRule) {
	st := cosrulesGetState()
	open := st.expanded[r.ID]
	if st.expanded == nil {
		st.expanded = map[string]bool{}
	}
	focused := st.focus != "" && strings.EqualFold(strings.TrimSpace(st.focus), strings.TrimSpace(r.ID))
	border := p.Border
	if focused {
		border = p.Primary.Alpha(0.45)
	}
	ui.Column(c.Key("cos-rule-"+r.ID)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, strings.TrimSpace(r.ID+" "+cosHumanLabelText(r.Title))).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if cosRuleEnabled(r) {
				g2Badge(c, "启用", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "已停用", p.MutedForeground, ui.Color{}, p.Border)
			}
			if r.HitCount > 0 {
				label, ink := "命中", p.MutedForeground
				switch r.HitSeverity {
				case "error":
					label, ink = "错误", p.Destructive
				case "warn":
					label, ink = "警告", cvIndAmber(p)
				}
				g2Badge(c, fmt.Sprintf("%s %d", label, r.HitCount), ink, ui.Color{}, p.Border)
			}
		})
		// 一行摘要：模块 · 负责人 · 阈值 · 流程（仅非空项）。
		meta := make([]string, 0, 4)
		if v := strings.TrimSpace(r.Module); v != "" {
			meta = append(meta, v)
		}
		if v := strings.TrimSpace(r.Owner); v != "" {
			meta = append(meta, "负责人 "+v)
		}
		if v := cosRuleThresholdText(r); v != "" {
			meta = append(meta, v)
		}
		if v := strings.TrimSpace(r.WorkflowName); v != "" {
			meta = append(meta, "流程 "+cosHumanLabelText(v))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
		if r.HitCount > 0 {
			if sum := strings.TrimSpace(r.HitSummary); sum != "" {
				ui.Text(c, "命中："+cosHumanRuleText(sum)).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(3, 0, 0, 0).Wrap()
			}
		}
		// 折叠时预览一行状态条件；展开后看完整只读详情。
		if !open {
			if cond := strings.TrimSpace(r.StatusCondition); cond != "" {
				ui.Text(c, "命中条件："+cosHumanRuleText(cond)).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(3, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if open {
				detailLabel := "只读详情"
				if br.CanManage {
					detailLabel = "规则详情（下方可提交修改审批）"
				}
				ui.Text(c, detailLabel).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			} else {
				ui.Box(c).Grow(1)
			}
			tb := ui.ButtonBase(c.Key(s.key("rule-toggle-" + r.ID))).Shrink(0).
				Label(map[bool]string{true: "收起 ▴", false: "详情 ▾"}[open])
			tb.Children(func() {
				ui.Text(c, map[bool]string{true: "收起 ▴", false: "详情 ▾"}[open]).
					FontSize(textXs).TextColor(p.Primary)
			})
			if tb.Clicked() {
				st.expanded[r.ID] = !open
			}
		})
		if open {
			for _, kv := range cosRuleDetailRows(r) {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, kv.Label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					ui.Text(c, cosHumanRuleText(kv.Value)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
			}
			cosHumanTechFold(c, p, "rule-"+r.ID, cosHumanJSON(r))
			if br.CanManage {
				a.cosRuleEditForm(c, s, p, r)
			}
		}
	})
}
