package app

// 自动化规则原生页（2026-12-29 P1，批7/8）：
//   GET    /slack/automation-rules
//   POST   /slack/automation-rules（owner/ops）
//   PATCH  /slack/automation-rules/{rule_id}
//   DELETE /slack/automation-rules/{rule_id}
// source_type=channel 支持 trigger mention/keyword/schedule.cron；source_type=app 支持
// app.action/app.webhook/app.intake/schedule.cron；keyword 规则必填 keyword；
// rate_limit.max_per_hour 非空时必须为 ≥1 整数；其它 condition/rate_limit/output 按 JSON 对象编辑。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecAutomations = "automations"

type cosAutomationRule struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	SourceType       string         `json:"source_type"`
	SourceID         string         `json:"source_id"`
	TriggerType      string         `json:"trigger_type"`
	Keyword          string         `json:"keyword"`
	TaskType         string         `json:"task_type"`
	Role             string         `json:"role"`
	TitleTemplate    string         `json:"title_template"`
	GoalTemplate     string         `json:"goal_template"`
	ReplyTemplate    string         `json:"reply_template"`
	Condition        map[string]any `json:"condition"`
	RateLimit        map[string]any `json:"rate_limit"`
	ApprovalRequired bool           `json:"approval_required"`
	Output           map[string]any `json:"output"`
	SkillID          string         `json:"skill_id"`
	Enabled          bool           `json:"enabled"`
	Warnings         []string       `json:"warnings"`
}

type cosAutomationForm struct {
	editingID        string
	Name             string
	SourceType       string
	SourceID         string
	TriggerType      string
	Keyword          string
	TaskType         string
	Role             string
	TitleTemplate    string
	GoalTemplate     string
	ReplyTemplate    string
	SkillID          string
	ConditionJSON    string
	RateLimitJSON    string
	OutputJSON       string
	ApprovalRequired bool
	Enabled          bool
}

type cosAutomationsState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	rules    []cosAutomationRule
	formOpen bool
	form     cosAutomationForm
	confirm  string // save | delete:<id>
	busy     string
	note     string
	actErr   string
}

var cosAutomationsSt *cosAutomationsState

func cosAutomationsGetState() *cosAutomationsState {
	if cosAutomationsSt == nil {
		cosAutomationsSt = &cosAutomationsState{}
	}
	return cosAutomationsSt
}

func (c *cosClient) cosAutomationRulesFor(tenant string) ([]cosAutomationRule, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/slack/automation-rules")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Items []cosAutomationRule `json:"items"`
		Count int                 `json:"count"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Items, nil
}

func (c *cosClient) cosAutomationCreateFor(tenant string, body map[string]any) (*cosAutomationRule, error) {
	var out cosAutomationRule
	if err := c.cosPluginPostJSONFor(tenant, "/slack/automation-rules", body, &out, 30*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAutomationPatchFor(tenant, ruleID string, body map[string]any) (*cosAutomationRule, error) {
	var out cosAutomationRule
	path := "/slack/automation-rules/" + ruleID
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if err := c.cosJSONDoFor(tenant, "PATCH", path, raw, &out, 30*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAutomationDeleteFor(tenant, ruleID string) error {
	return c.cosJSONDoFor(tenant, "DELETE", "/slack/automation-rules/"+ruleID, nil, nil, 30*time.Second)
}

// cosJSONDoFor 通用 JSON 写请求（PATCH/DELETE 等；路径不含 /v1/tenants/{t} 前缀）。
func (c *cosClient) cosJSONDoFor(tenant, method, path string, body []byte, out any, timeout time.Duration) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+path, rd)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.hc
	if timeout > 0 {
		hc = &http.Client{Timeout: timeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return cosRuleProposalError(resp.StatusCode, data)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

// ---- 纯函数 ----

func cosAutomationTriggers(source string) []string {
	if strings.TrimSpace(source) == "app" {
		return []string{"app.action", "app.webhook", "app.intake", "schedule.cron"}
	}
	return []string{"mention", "keyword", "schedule.cron"}
}

func cosAutomationTriggerLabel(t string) string {
	switch strings.TrimSpace(t) {
	case "mention":
		return "频道 @ 提及"
	case "keyword":
		return "关键词"
	case "schedule.cron":
		return "定时 cron"
	case "app.action":
		return "应用动作"
	case "app.webhook":
		return "应用 webhook"
	case "app.intake":
		return "应用收件"
	default:
		return strings.TrimSpace(t)
	}
}

func cosAutomationJSONObject(text, field string) (map[string]any, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(t), &out); err != nil {
		return nil, fmt.Errorf("%s 不是合法 JSON 对象：%v", field, err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func cosAutomationValidate(f cosAutomationForm) (cosAutomationForm, map[string]any, error) {
	f.Name = strings.TrimSpace(f.Name)
	f.SourceType = strings.TrimSpace(f.SourceType)
	if f.SourceType == "" {
		f.SourceType = "channel"
	}
	f.SourceID = strings.TrimSpace(f.SourceID)
	if f.SourceID == "" {
		f.SourceID = "*"
	}
	f.TriggerType = strings.TrimSpace(f.TriggerType)
	if f.TriggerType == "" {
		f.TriggerType = "keyword"
	}
	f.Keyword = strings.TrimSpace(f.Keyword)
	f.TaskType = strings.TrimSpace(f.TaskType)
	if f.TaskType == "" {
		f.TaskType = "workflow.custom"
	}
	f.Role = strings.TrimSpace(f.Role)
	if f.Role == "" {
		f.Role = "operations"
	}
	f.SkillID = strings.TrimSpace(f.SkillID)
	if f.Name == "" || len([]rune(f.Name)) > 120 {
		return f, nil, fmt.Errorf("名称必填且不超过 120 字")
	}
	if f.SourceType != "channel" && f.SourceType != "app" {
		return f, nil, fmt.Errorf("source_type 只能是 channel / app")
	}
	allowed := cosAutomationTriggers(f.SourceType)
	ok := false
	for _, a := range allowed {
		if a == f.TriggerType {
			ok = true
		}
	}
	if !ok {
		return f, nil, fmt.Errorf("source_type=%s 时 trigger_type 只能是 %s", f.SourceType, strings.Join(allowed, "/"))
	}
	if f.TriggerType == "keyword" && f.Keyword == "" {
		return f, nil, fmt.Errorf("keyword 规则必须填写 keyword")
	}
	if len([]rune(f.Keyword)) > 160 {
		return f, nil, fmt.Errorf("keyword 不超过 160 字")
	}
	if len([]rune(f.SourceID)) > 80 || len([]rune(f.TaskType)) > 60 || len([]rune(f.Role)) > 40 || len([]rune(f.SkillID)) > 40 {
		return f, nil, fmt.Errorf("source_id/task_type/role/skill_id 超长")
	}
	if len([]rune(f.TitleTemplate)) > 200 || len([]rune(f.GoalTemplate)) > 500 || len([]rune(f.ReplyTemplate)) > 500 {
		return f, nil, fmt.Errorf("模板字段超长（标题≤200，目标/回复≤500）")
	}
	cond, err := cosAutomationJSONObject(f.ConditionJSON, "condition")
	if err != nil {
		return f, nil, err
	}
	rl, err := cosAutomationJSONObject(f.RateLimitJSON, "rate_limit")
	if err != nil {
		return f, nil, err
	}
	out, err := cosAutomationJSONObject(f.OutputJSON, "output")
	if err != nil {
		return f, nil, err
	}
	if v, ok := rl["max_per_hour"]; ok && v != nil {
		fv, isFloat := v.(float64)
		if !isFloat || fv < 1 || fv != float64(int64(fv)) {
			return f, nil, fmt.Errorf("rate_limit.max_per_hour 必须是不小于 1 的整数")
		}
	}
	body := map[string]any{
		"name": f.Name, "source_type": f.SourceType, "source_id": f.SourceID,
		"trigger_type": f.TriggerType, "keyword": f.Keyword, "task_type": f.TaskType,
		"role": f.Role, "title_template": strings.TrimSpace(f.TitleTemplate),
		"goal_template": strings.TrimSpace(f.GoalTemplate), "reply_template": strings.TrimSpace(f.ReplyTemplate),
		"condition": cond, "rate_limit": rl, "approval_required": f.ApprovalRequired,
		"output": out, "skill_id": f.SkillID, "enabled": f.Enabled,
	}
	return f, body, nil
}

func cosAutomationFormFromRule(r cosAutomationRule) cosAutomationForm {
	enc := func(v map[string]any, empty string) string {
		if len(v) == 0 {
			return empty
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return empty
		}
		return string(raw)
	}
	cond, rl, out := enc(r.Condition, "{}"), enc(r.RateLimit, "{}"), enc(r.Output, "{}")
	return cosAutomationForm{
		editingID: r.ID, Name: r.Name, SourceType: r.SourceType, SourceID: r.SourceID,
		TriggerType: r.TriggerType, Keyword: r.Keyword, TaskType: r.TaskType, Role: r.Role,
		TitleTemplate: r.TitleTemplate, GoalTemplate: r.GoalTemplate, ReplyTemplate: r.ReplyTemplate,
		SkillID: r.SkillID, ConditionJSON: cond, RateLimitJSON: rl, OutputJSON: out,
		ApprovalRequired: r.ApprovalRequired, Enabled: r.Enabled,
	}
}

// ---- 状态/动作 ----

func (a *App) cosAutomationsEnsure(s *cosPanel) {
	st := cosAutomationsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.rules != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosAutomationsFetch(s)
}

func (a *App) cosAutomationsFetch(s *cosPanel) {
	st := cosAutomationsGetState()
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
		rules, err := cosFetchRetry2(func() ([]cosAutomationRule, error) { return s.client.cosAutomationRulesFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.rules = cur, err.Error(), nil
				return
			}
			if st.tenant != cur {
				st.formOpen, st.form, st.confirm, st.busy, st.note, st.actErr = false, cosAutomationForm{}, "", "", "", ""
			}
			st.tenant, st.rules, st.err = cur, rules, ""
		})
	}()
}

func (a *App) cosAutomationSave(s *cosPanel) {
	st := cosAutomationsGetState()
	if st.busy != "" {
		return
	}
	f, body, err := cosAutomationValidate(st.form)
	if err != nil {
		st.actErr, st.note = err.Error(), ""
		return
	}
	st.form, st.formOpen, st.confirm, st.actErr, st.note = f, false, "", "", ""
	cur, _ := s.client.tenantInfo()
	editing := f.editingID
	st.busy = "save"
	go func() {
		var rule *cosAutomationRule
		if editing != "" {
			rule, err = s.client.cosAutomationPatchFor(cur, editing, body)
		} else {
			rule, err = s.client.cosAutomationCreateFor(cur, body)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "保存自动化规则失败：" + err.Error()
				st.formOpen = true
				return
			}
			if editing != "" {
				st.note = "已更新自动化规则"
			} else {
				st.note = "已创建自动化规则"
			}
			if rule != nil && len(rule.Warnings) > 0 {
				st.note += " · 提示：" + strings.Join(rule.Warnings, "；")
			}
		})
		a.update(func() { a.cosAutomationsFetch(s) })
	}()
}

func (a *App) cosAutomationDelete(s *cosPanel, ruleID string) {
	st := cosAutomationsGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.busy, st.confirm, st.actErr, st.note = "delete", "", "", ""
	go func() {
		err := s.client.cosAutomationDeleteFor(cur, ruleID)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "删除自动化规则失败：" + err.Error()
				return
			}
			st.note = "已删除自动化规则 " + ruleID
		})
		a.update(func() { a.cosAutomationsFetch(s) })
	}()
}

func (a *App) cosAutomationsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAutomationsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.rules == nil && st.err == "")) {
		a.cosAutomationsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("auto-retry")).Shrink(0).OnClick(func() { a.cosAutomationsFetch(s) })
			})
		})
		return
	}
	if st.rules == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-automations")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("自动化规则 · %d 条（owner/ops 写，viewer 只读）", len(st.rules))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("auto-refresh")).Shrink(0).OnClick(func() { a.cosAutomationsFetch(s) })
			if canWrite {
				ui.Button(c, "新建规则").Key(s.key("auto-new")).Shrink(0).OnClick(func() {
					st.form = cosAutomationForm{SourceType: "channel", SourceID: "*", TriggerType: "keyword", TaskType: "workflow.custom", Role: "operations", ConditionJSON: "{}", RateLimitJSON: "{}", OutputJSON: "{}", Enabled: true}
					st.formOpen, st.confirm, st.actErr, st.note = true, "", "", ""
				})
			}
		})
		if st.actErr != "" {
			ui.Text(c, st.actErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 0, 0).Wrap()
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		if canWrite && st.formOpen {
			a.cosAutomationFormView(c, s, p, st)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(st.rules) == 0 {
					cosEmptyLine(c, p, "还没有自动化规则。")
					return
				}
				for _, r := range st.rules {
					a.cosAutomationRuleCard(c, s, p, st, r, canWrite)
				}
			})
		})
	})
}

func (a *App) cosAutomationRuleCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAutomationsState, r cosAutomationRule, canWrite bool) {
	ui.Column(c.Key("cos-auto-"+r.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			enabled := "停用"
			if r.Enabled {
				enabled = "启用"
			}
			g2Badge(c, enabled, p.MutedForeground, ui.Color{}, p.Border)
		})
		meta := []string{r.ID, r.SourceType + "/" + r.SourceID, cosAutomationTriggerLabel(r.TriggerType)}
		if r.TriggerType == "keyword" && r.Keyword != "" {
			meta = append(meta, "关键词="+r.Keyword)
		}
		meta = append(meta, "任务="+r.TaskType, "角色="+r.Role)
		if r.ApprovalRequired {
			meta = append(meta, "需审批")
		}
		if r.SkillID != "" {
			meta = append(meta, "技能="+r.SkillID)
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if r.TitleTemplate != "" || r.GoalTemplate != "" || r.ReplyTemplate != "" {
			line := ""
			if r.TitleTemplate != "" {
				line += "标题：" + r.TitleTemplate + " "
			}
			if r.GoalTemplate != "" {
				line += "目标：" + r.GoalTemplate + " "
			}
			if r.ReplyTemplate != "" {
				line += "回复：" + r.ReplyTemplate
			}
			ui.Text(c, strings.TrimSpace(line)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
		}
		if len(r.Condition) > 0 || len(r.RateLimit) > 0 || len(r.Output) > 0 {
			ui.Text(c, fmt.Sprintf("condition=%s · rate_limit=%s · output=%s", cosWLCompact(r.Condition), cosWLCompact(r.RateLimit), cosWLCompact(r.Output))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
		}
		if canWrite {
			if st.confirm == "delete:"+r.ID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认删除自动化规则「"+r.Name+"」？删除不可恢复（写审计）。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("auto-del-cancel-" + r.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认删除").Key(s.key("auto-del-ok-" + r.ID)).Shrink(0).OnClick(func() { a.cosAutomationDelete(s, r.ID) })
				})
			} else {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					ui.Button(c, "编辑").Key(s.key("auto-edit-" + r.ID)).Shrink(0).OnClick(func() {
						st.form = cosAutomationFormFromRule(r)
						st.formOpen, st.confirm, st.actErr, st.note = true, "", "", ""
					})
					ui.Button(c, "删除").Key(s.key("auto-del-" + r.ID)).Shrink(0).OnClick(func() { st.confirm = "delete:" + r.ID })
				})
			}
		}
	})
}

func (a *App) cosAutomationFormView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosAutomationsState) {
	f := &st.form
	title := "新建自动化规则"
	if f.editingID != "" {
		title = "编辑自动化规则 " + f.editingID
	}
	ui.Column(c.Key("cos-auto-form")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("auto-form-close")).Shrink(0).OnClick(func() { st.formOpen = false; st.confirm, st.actErr = "", "" })
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("auto-f-name")), &f.Name).Grow(1).MinWidth(0).Placeholder("名称（必填 ≤120）")
			ui.PopoverMenuButton(c, map[string]string{"channel": "来源 channel", "app": "来源 app"}[f.SourceType], func(m *ui.Menu) {
				for _, sv := range []string{"channel", "app"} {
					if m.Item("来源 " + sv).Checked(f.SourceType == sv).Chosen() {
						f.SourceType = sv
						trigs := cosAutomationTriggers(sv)
						valid := false
						for _, t := range trigs {
							if t == f.TriggerType {
								valid = true
							}
						}
						if !valid {
							f.TriggerType = trigs[0]
						}
					}
				}
			})
			ui.TextInput(c.Key(s.key("auto-f-sourceid")), &f.SourceID).Width(120).Placeholder("source_id（* 或频道/应用）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, cosAutomationTriggerLabel(f.TriggerType), func(m *ui.Menu) {
				for _, tr := range cosAutomationTriggers(f.SourceType) {
					if m.Item(cosAutomationTriggerLabel(tr)).Checked(f.TriggerType == tr).Chosen() {
						f.TriggerType = tr
					}
				}
			})
			ui.TextInput(c.Key(s.key("auto-f-keyword")), &f.Keyword).Grow(1).MinWidth(0).Placeholder("keyword（trigger=keyword 必填，≤160）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("auto-f-task")), &f.TaskType).Grow(1).MinWidth(0).Placeholder("task_type（默认 workflow.custom）")
			ui.TextInput(c.Key(s.key("auto-f-role")), &f.Role).Width(110).Placeholder("role")
			ui.TextInput(c.Key(s.key("auto-f-skill")), &f.SkillID).Width(120).Placeholder("skill_id（可空）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, func() string {
				if f.Enabled {
					return "启用"
				}
				return "停用"
			}(), func(m *ui.Menu) {
				if m.Item("启用").Checked(f.Enabled).Chosen() {
					f.Enabled = true
				}
				if m.Item("停用").Checked(!f.Enabled).Chosen() {
					f.Enabled = false
				}
			})
			ui.PopoverMenuButton(c, func() string {
				if f.ApprovalRequired {
					return "需审批=true"
				}
				return "需审批=false"
			}(), func(m *ui.Menu) {
				if m.Item("需审批=true").Checked(f.ApprovalRequired).Chosen() {
					f.ApprovalRequired = true
				}
				if m.Item("需审批=false").Checked(!f.ApprovalRequired).Chosen() {
					f.ApprovalRequired = false
				}
			})
			ui.TextInput(c.Key(s.key("auto-f-title")), &f.TitleTemplate).Grow(1).MinWidth(0).Placeholder("title_template（可空 ≤200）")
		})
		ui.TextInput(c.Key(s.key("auto-f-goal")), &f.GoalTemplate).FillWidth().Margin(4, 0, 0, 0).Placeholder("goal_template（可空 ≤500）")
		ui.TextInput(c.Key(s.key("auto-f-reply")), &f.ReplyTemplate).FillWidth().Margin(4, 0, 0, 0).Placeholder("reply_template（可空 ≤500）")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("auto-f-cond")), &f.ConditionJSON).Grow(1).MinWidth(0).Placeholder("condition JSON（默认 {}）")
			ui.TextInput(c.Key(s.key("auto-f-rate")), &f.RateLimitJSON).Grow(1).MinWidth(0).Placeholder("rate_limit JSON（默认 {}，max_per_hour≥1）")
			ui.TextInput(c.Key(s.key("auto-f-out")), &f.OutputJSON).Grow(1).MinWidth(0).Placeholder("output JSON（默认 {}）")
		})
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Grow(1)
			if st.busy == "save" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm == "save" {
				ui.Text(c, "确认保存自动化规则并写审计？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("auto-save-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("auto-save-ok")).Shrink(0).OnClick(func() { a.cosAutomationSave(s) })
			} else {
				ui.Button(c, "保存").Key(s.key("auto-save")).Shrink(0).OnClick(func() {
					f2, _, err := cosAutomationValidate(*f)
					if err != nil {
						st.actErr, st.note = err.Error(), ""
						return
					}
					*f = f2
					st.actErr, st.note, st.confirm = "", "", "save"
				})
			}
		})
	})
}
