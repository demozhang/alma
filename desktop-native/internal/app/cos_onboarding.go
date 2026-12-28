package app

// 开通向导原生页（2026-12-29 P1，批10）：四件套盘点 + Agent 编制阶段。
//   GET  /onboarding/overview
//   GET  /v1/job-templates（根路径，非租户前缀）
//   GET  /agents、POST /agents（owner/ops；409 已存在可忽略）
//   GET  /agent-jobs、POST /agent-jobs {template, agent_id}
//   POST /agent-jobs/{id}/onboarding/advance {stage, evidence:{source,<阈值键>}, actor}
// 阶段顺序 observe→propose→execute→autonomous；证据门槛：
//   propose: shadow_match_rate ≥ 0.90
//   execute: approval_rate ≥ 0.80
//   autonomous: exception_rate ≤ 0.05
// 服务端校验为准；前端先校验数值门槛。connectors 用 GET /connectors 读取。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecOnboarding = "onboarding"

type cosOnboardingChecklistItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	OK    bool   `json:"ok"`
}

type cosOnboardingJobRow struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Stage      string `json:"stage"`
	StageIndex int    `json:"stage_index"`
}

type cosOnboardingOverview struct {
	TenantID          string                       `json:"tenant_id"`
	Stages            []string                     `json:"stages"`
	StageDistribution map[string]int               `json:"stage_distribution"`
	Jobs              []cosOnboardingJobRow        `json:"jobs"`
	Counts            map[string]int               `json:"counts"`
	Checklist         []cosOnboardingChecklistItem `json:"checklist"`
	Ready             bool                         `json:"ready"`
	Connectors        any                          `json:"connectors"`
}

type cosJobTemplate struct {
	JobKey           string   `json:"job_key"`
	Title            string   `json:"title"`
	Role             string   `json:"role"`
	ReportsTo        string   `json:"reports_to"`
	HumanOwner       string   `json:"human_owner"`
	Scope            string   `json:"scope"`
	Systems          []string `json:"systems"`
	SkillNames       []string `json:"skill_names"`
	OnboardingStages []string `json:"onboarding_stages"`
}

type cosAgentRow struct {
	ID      string `json:"id"`
	AgentID string `json:"agent_id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Status  string `json:"status"`
	Owner   string `json:"owner"`
}

type cosAgentJobRow struct {
	ID                 string         `json:"id"`
	JobKey             string         `json:"job_key"`
	Title              string         `json:"title"`
	AgentID            string         `json:"agent_id"`
	HumanOwner         string         `json:"human_owner"`
	OnboardingStage    string         `json:"onboarding_stage"`
	OnboardingEvidence map[string]any `json:"onboarding_evidence"`
	Status             string         `json:"status"`
}

type cosOnboardingState struct {
	tenant     string
	fetching   bool
	loading    bool
	err        string
	overview   *cosOnboardingOverview
	templates  []cosJobTemplate
	tmplErr    string
	agents     []cosAgentRow
	agentErr   string
	jobs       []cosAgentJobRow
	jobErr     string
	connectors *cosConnectorsData
	connErr    string
	// quick create
	formOpen      bool
	quickTemplate string
	quickAgentID  string
	quickName     string
	quickOwner    string
	// advance
	advJob   string
	advValue string
	actor    string
	busy     string
	confirm  string
	note     string
	actErr   string
}

var cosOnboardingSt *cosOnboardingState

func cosOnboardingGetState() *cosOnboardingState {
	if cosOnboardingSt == nil {
		cosOnboardingSt = &cosOnboardingState{actor: "console"}
	}
	return cosOnboardingSt
}

// ---- 客户端 ----

func (c *cosClient) cosOnboardingOverviewFor(tenant string) (*cosOnboardingOverview, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/onboarding/overview")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosOnboardingOverview](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosJobTemplatesFor() ([]cosJobTemplate, error) {
	resp, err := c.do("GET", "/v1/job-templates", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("拉取岗位模板失败（HTTP %d）", resp.StatusCode)
	}
	var out []cosJobTemplate
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *cosClient) cosAgentsFor(tenant string) ([]cosAgentRow, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/agents")
	if err != nil {
		return nil, err
	}
	var out []cosAgentRow
	if err := json.Unmarshal(b, &out); err != nil {
		var wrap struct {
			Items []cosAgentRow `json:"items"`
		}
		if werr := json.Unmarshal(b, &wrap); werr != nil {
			return nil, err
		}
		out = wrap.Items
	}
	return out, nil
}

func (c *cosClient) cosCreateAgentFor(tenant, agentID, name, role, owner string) error {
	return c.cosPluginPostJSONFor(tenant, "/agents", map[string]any{
		"agent_id": strings.TrimSpace(agentID), "name": strings.TrimSpace(name),
		"role": strings.TrimSpace(role), "owner": strings.TrimSpace(owner),
	}, nil, 30*time.Second)
}

func (c *cosClient) cosAgentJobsFor(tenant string) ([]cosAgentJobRow, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/agent-jobs")
	if err != nil {
		return nil, err
	}
	var out []cosAgentJobRow
	if err := json.Unmarshal(b, &out); err != nil {
		var wrap struct {
			Items []cosAgentJobRow `json:"items"`
		}
		if werr := json.Unmarshal(b, &wrap); werr != nil {
			return nil, err
		}
		out = wrap.Items
	}
	return out, nil
}

func (c *cosClient) cosCreateAgentJobFor(tenant, template, agentID string) error {
	return c.cosPluginPostJSONFor(tenant, "/agent-jobs", map[string]any{
		"template": strings.TrimSpace(template), "agent_id": strings.TrimSpace(agentID),
	}, nil, 30*time.Second)
}

func (c *cosClient) cosAdvanceOnboardingFor(tenant, jobID, stage string, evidence map[string]any, actor string) error {
	return c.cosPluginPostJSONFor(tenant, "/agent-jobs/"+jobID+"/onboarding/advance", map[string]any{
		"stage": stage, "evidence": evidence, "actor": strings.TrimSpace(actor),
	}, nil, 30*time.Second)
}

// ---- 纯函数 ----

func cosOnboardingNextStage(stage string) string {
	switch strings.TrimSpace(stage) {
	case "", "observe":
		return "propose"
	case "propose":
		return "execute"
	case "execute":
		return "autonomous"
	default:
		return ""
	}
}

func cosOnboardingStageLabel(stage string) string {
	switch strings.TrimSpace(stage) {
	case "observe":
		return "观察（observe）"
	case "propose":
		return "建议（propose）"
	case "execute":
		return "执行（execute）"
	case "autonomous":
		return "自治（autonomous）"
	default:
		return strings.TrimSpace(stage)
	}
}

// cosOnboardingGate 返回某阶段所需证据键、阈值与方向（>= 或 <=）。
func cosOnboardingGate(stage string) (key string, threshold float64, op string, ok bool) {
	switch strings.TrimSpace(stage) {
	case "propose":
		return "shadow_match_rate", 0.90, ">=", true
	case "execute":
		return "approval_rate", 0.80, ">=", true
	case "autonomous":
		return "exception_rate", 0.05, "<=", true
	default:
		return "", 0, "", false
	}
}

func cosOnboardingEvidence(stage, raw, actor string) (map[string]any, error) {
	key, threshold, op, ok := cosOnboardingGate(stage)
	if !ok {
		return nil, fmt.Errorf("未知阶段：%s", stage)
	}
	var v float64
	if _, err := fmt.Sscanf(strings.TrimSpace(raw), "%f", &v); err != nil {
		return nil, fmt.Errorf("证据 %s 需填写数值", key)
	}
	if op == ">=" && v < threshold {
		return nil, fmt.Errorf("%s=%g 未达门槛（需 %s %g）", key, v, op, threshold)
	}
	if op == "<=" && v > threshold {
		return nil, fmt.Errorf("%s=%g 未达门槛（需 %s %g）", key, v, op, threshold)
	}
	act := strings.TrimSpace(actor)
	if act == "" {
		act = "console"
	}
	return map[string]any{"source": "console", key: v, "actor": act}, nil
}

func cosOnboardingIsAlreadyExists(err error) bool {
	if err == nil {
		return false
	}
	var he *cosHTTPError
	if errorsAs(err, &he) {
		return he.Status == 409
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "409") || strings.Contains(s, "已存在") || strings.Contains(s, "already exists") || strings.Contains(s, "exists")
}

// errorsAs 小包装避免额外依赖导入顺序问题。
func errorsAs(err error, target **cosHTTPError) bool {
	for err != nil {
		if he, ok := err.(*cosHTTPError); ok {
			*target = he
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// ---- 状态/动作 ----

func (a *App) cosOnboardingEnsure(s *cosPanel) {
	st := cosOnboardingGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.overview != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosOnboardingFetch(s)
}

func (a *App) cosOnboardingFetch(s *cosPanel) {
	st := cosOnboardingGetState()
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
		type res struct {
			ov     *cosOnboardingOverview
			err    error
			tmpl   []cosJobTemplate
			terr   error
			agents []cosAgentRow
			aerr   error
			jobs   []cosAgentJobRow
			jerr   error
			conn   *cosConnectorsData
			cerr   error
		}
		ch := make(chan res, 1)
		go func() {
			var r res
			r.ov, r.err = s.client.cosOnboardingOverviewFor(cur)
			r.tmpl, r.terr = s.client.cosJobTemplatesFor()
			r.agents, r.aerr = s.client.cosAgentsFor(cur)
			r.jobs, r.jerr = s.client.cosAgentJobsFor(cur)
			r.conn, r.cerr = s.client.cosConnectorsFor(cur)
			ch <- r
		}()
		r := <-ch
		if r.err != nil && a.cosAuthGone(s, r.err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if st.tenant != cur {
				st.formOpen, st.quickTemplate, st.quickAgentID, st.quickName, st.quickOwner = false, "", "", "", ""
				st.advJob, st.advValue, st.busy, st.confirm, st.note, st.actErr = "", "", "", "", "", ""
				st.actor = "console"
			}
			st.tenant, st.err = cur, ""
			if r.err != nil {
				st.err = r.err.Error()
				st.overview = nil
			} else {
				st.overview = r.ov
			}
			if r.terr != nil {
				st.tmplErr = r.terr.Error()
			} else {
				st.tmplErr = ""
				st.templates = r.tmpl
			}
			if r.aerr != nil {
				st.agentErr = r.aerr.Error()
			} else {
				st.agentErr = ""
				st.agents = r.agents
			}
			if r.jerr != nil {
				st.jobErr = r.jerr.Error()
			} else {
				st.jobErr = ""
				st.jobs = r.jobs
			}
			if r.cerr != nil {
				st.connErr = r.cerr.Error()
				st.connectors = nil
			} else {
				st.connErr = ""
				st.connectors = r.conn
			}
		})
	}()
}

func (a *App) cosOnboardingQuickCreate(s *cosPanel) {
	st := cosOnboardingGetState()
	if st.busy != "" {
		return
	}
	key := strings.TrimSpace(st.quickTemplate)
	if key == "" {
		st.actErr, st.note = "一键创建失败：请先选择岗位模板", ""
		return
	}
	var tmpl *cosJobTemplate
	for i := range st.templates {
		if st.templates[i].JobKey == key {
			tmpl = &st.templates[i]
			break
		}
	}
	if tmpl == nil {
		st.actErr, st.note = "一键创建失败：模板不存在", ""
		return
	}
	agentID := strings.TrimSpace(st.quickAgentID)
	if agentID == "" {
		agentID = "bot-" + key
	}
	name := strings.TrimSpace(st.quickName)
	if name == "" {
		name = tmpl.Title + "值班 Agent"
	}
	role := strings.TrimSpace(tmpl.Role)
	owner := strings.TrimSpace(st.quickOwner)
	cur, _ := s.client.tenantInfo()
	st.busy, st.confirm, st.actErr, st.note = "quick", "", "", ""
	go func() {
		agentErr := s.client.cosCreateAgentFor(cur, agentID, name, role, owner)
		agentExists := agentErr == nil || cosOnboardingIsAlreadyExists(agentErr)
		if !agentExists {
			if a.cosAuthGone(s, agentErr) {
				a.cosMutateState(s, func() { st.busy = "" })
				return
			}
			a.cosMutateState(s, func() {
				st.busy = ""
				if st.tenant != cur {
					return
				}
				st.actErr = "一键创建失败（创建 Agent）：" + agentErr.Error()
			})
			return
		}
		jobErr := s.client.cosCreateAgentJobFor(cur, key, agentID)
		jobExists := jobErr != nil && cosOnboardingIsAlreadyExists(jobErr)
		if jobErr != nil && !jobExists && a.cosAuthGone(s, jobErr) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if jobErr != nil && !jobExists {
				st.actErr = "一键创建失败（创建 AgentJob）：" + jobErr.Error()
				return
			}
			if jobExists {
				st.note = "Agent 与岗位已存在（409 已忽略）：" + agentID + " / " + key
			} else if agentErr != nil {
				st.note = "Agent 已存在（409 已忽略），已创建岗位：" + key + " ← " + agentID
			} else {
				st.note = "已创建值班 Agent 与岗位：" + agentID + " / " + key
			}
			st.formOpen = false
		})
		a.update(func() { a.cosOnboardingFetch(s) })
	}()
}

func (a *App) cosOnboardingAdvance(s *cosPanel, job *cosAgentJobRow) {
	st := cosOnboardingGetState()
	if st.busy != "" || job == nil {
		return
	}
	next := cosOnboardingNextStage(job.OnboardingStage)
	if next == "" {
		st.actErr, st.note = "该岗位已到最终阶段（autonomous）", ""
		return
	}
	evidence, err := cosOnboardingEvidence(next, st.advValue, st.actor)
	if err != nil {
		st.actErr, st.note = "推进失败："+err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	jobID := job.ID
	st.busy, st.confirm, st.actErr, st.note = "advance:"+jobID, "", "", ""
	go func() {
		err := s.client.cosAdvanceOnboardingFor(cur, jobID, next, evidence, st.actor)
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
				st.actErr = "推进失败：" + err.Error()
				return
			}
			st.advJob, st.advValue = "", ""
			st.note = "已推进岗位到 " + cosOnboardingStageLabel(next) + "（写审计）"
		})
		a.update(func() { a.cosOnboardingFetch(s) })
	}()
}

func (a *App) cosOnboardingContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOnboardingGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.overview == nil && st.err == "")) {
		a.cosOnboardingFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("onb-retry")).Shrink(0).OnClick(func() { a.cosOnboardingFetch(s) })
			})
		})
		return
	}
	if st.overview == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	ov := st.overview
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-onboarding")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("开通向导 · 四件套盘点 + Agent 编制阶段（ready=%v）", ov.Ready)).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("onb-refresh")).Shrink(0).OnClick(func() { a.cosOnboardingFetch(s) })
			if canWrite {
				ui.Button(c, "一键创建 Agent + 岗位").Key(s.key("onb-new")).Shrink(0).OnClick(func() {
					st.formOpen, st.confirm, st.actErr, st.note = true, "", "", ""
					if st.quickTemplate == "" && len(st.templates) > 0 {
						st.quickTemplate = st.templates[0].JobKey
					}
				})
			}
		})
		if st.actErr != "" {
			ui.Text(c, st.actErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 0, 0).Wrap()
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 四件套 checklist
				ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
					for _, ck := range ov.Checklist {
						mark := "✗"
						if ck.OK {
							mark = "✓"
						}
						ui.Text(c, mark+" "+ck.Label).FontSize(textXs).TextColor(func() ui.Color {
							if ck.OK {
								return cosIndGreen(p)
							}
							return cvIndAmber(p)
						}()).
							Padding(3, 8).Border(1, p.Border).Radius(999)
					}
					if len(ov.Checklist) == 0 {
						ui.Text(c, "暂无 checklist 数据。").FontSize(textXs).TextColor(p.MutedForeground)
					}
				})
				// 阶段分布
				ui.Row(c).FillWidth().Wrap().Gap(6).Margin(6, 0, 0, 0).Children(func() {
					stages := ov.Stages
					if len(stages) == 0 {
						stages = []string{"observe", "propose", "execute", "autonomous"}
					}
					for _, sg := range stages {
						ui.Text(c, fmt.Sprintf("%s：%d", cosOnboardingStageLabel(sg), ov.StageDistribution[sg])).FontSize(textXs).
							TextColor(p.MutedForeground).Padding(3, 8).Border(1, p.Border).Radius(999)
					}
				})
				// connectors
				connLine := "连接器：未读取"
				if st.connectors != nil && st.connectors.Cards != nil {
					connLine = fmt.Sprintf("连接器：%d 个（已连 %d · 可接入 %d）", len(st.connectors.Cards.Connectors), st.connectors.Cards.Connected, st.connectors.Cards.Available)
				} else if st.connErr != "" {
					connLine = "连接器：读取失败（" + st.connErr + "）"
				}
				ui.Text(c, connLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				if st.tmplErr != "" {
					ui.Text(c, "岗位模板读取失败："+st.tmplErr).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
				}

				if canWrite && st.formOpen {
					a.cosOnboardingQuickForm(c, s, p, st)
				}

				// jobs 阶段推进
				ui.Text(c, fmt.Sprintf("Agent 岗位（%d）", len(st.jobs))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
				if st.jobErr != "" {
					cosErrLine(c, p, "岗位读取失败："+st.jobErr)
				}
				if len(st.jobs) == 0 && st.jobErr == "" {
					ui.Text(c, "还没有 Agent 岗位。").FontSize(textXs).TextColor(p.MutedForeground)
				}
				for i := range st.jobs {
					job := &st.jobs[i]
					ui.Column(c.Key("cos-onb-job-"+job.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, job.Title+" · "+job.JobKey).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
							g2Badge(c, cosOnboardingStageLabel(job.OnboardingStage), p.MutedForeground, ui.Color{}, p.Border)
						})
						meta := []string{job.ID, "agent=" + job.AgentID}
						if job.HumanOwner != "" {
							meta = append(meta, "负责人="+job.HumanOwner)
						}
						if job.Status != "" {
							meta = append(meta, job.Status)
						}
						ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						if len(job.OnboardingEvidence) > 0 {
							ui.Text(c, "已记录证据："+cosWLCompact(job.OnboardingEvidence)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						}
						next := cosOnboardingNextStage(job.OnboardingStage)
						if next == "" {
							ui.Text(c, "已到最终阶段 autonomous。").FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0)
							return
						}
						key, threshold, op, _ := cosOnboardingGate(next)
						if !canWrite {
							ui.Text(c, fmt.Sprintf("下一阶段 %s 需证据 %s %s %g", cosOnboardingStageLabel(next), key, op, threshold)).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
							return
						}
						if st.advJob != job.ID {
							ui.Text(c, fmt.Sprintf("下一阶段 %s：证据门槛 %s %s %g", cosOnboardingStageLabel(next), key, op, threshold)).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
							ui.Row(c).FillWidth().Margin(3, 0, 0, 0).Children(func() {
								ui.Box(c).Grow(1)
								ui.Button(c, "推进阶段").Key(s.key("onb-adv-open-" + job.ID)).Shrink(0).OnClick(func() {
									st.advJob, st.advValue, st.confirm, st.actErr, st.note = job.ID, "", "", "", ""
								})
							})
						} else {
							ui.Text(c, fmt.Sprintf("推进到 %s：请填写证据 %s（门槛 %s %g）与操作人（写审计）", cosOnboardingStageLabel(next), key, op, threshold)).
								FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
								ui.TextInput(c.Key(s.key("onb-adv-val-"+job.ID)), &st.advValue).Width(120).Placeholder(key)
								ui.TextInput(c.Key(s.key("onb-actor-"+job.ID)), &st.actor).Grow(1).MinWidth(0).Placeholder("操作人 email（actor）")
							})
							if st.busy == "advance:"+job.ID {
								ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
							} else if st.confirm == "advance:"+job.ID {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
									ui.Text(c, "确认推进到 "+cosOnboardingStageLabel(next)+"？服务端会再校验证据门槛并写审计。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
									ui.Button(c, "取消").Key(s.key("onb-adv-cancel-" + job.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
									ui.Button(c, "确认推进").Key(s.key("onb-adv-ok-" + job.ID)).Shrink(0).OnClick(func() { a.cosOnboardingAdvance(s, job) })
								})
							} else {
								ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Button(c, "收起").Key(s.key("onb-adv-close-" + job.ID)).Shrink(0).OnClick(func() { st.advJob, st.actErr = "", "" })
									ui.Box(c).Grow(1)
									ui.Button(c, "下一步").Key(s.key("onb-adv-next-" + job.ID)).Shrink(0).OnClick(func() {
										if _, err := cosOnboardingEvidence(next, st.advValue, st.actor); err != nil {
											st.actErr, st.note = "推进失败："+err.Error(), ""
											return
										}
										st.actErr, st.note, st.confirm = "", "", "advance:"+job.ID
									})
								})
							}
						}
					})
				}

				// agents
				ui.Text(c, fmt.Sprintf("Agent（%d）", len(st.agents))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
				if st.agentErr != "" {
					cosErrLine(c, p, "Agent 读取失败："+st.agentErr)
				}
				if len(st.agents) == 0 && st.agentErr == "" {
					ui.Text(c, "还没有 Agent。").FontSize(textXs).TextColor(p.MutedForeground)
				}
				for _, ag := range st.agents {
					line := ag.AgentID + " · " + ag.Name + " · role=" + ag.Role
					if ag.Owner != "" {
						line += " · owner=" + ag.Owner
					}
					if ag.Status != "" {
						line += " · " + ag.Status
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}

				// templates
				ui.Text(c, fmt.Sprintf("岗位模板（%d）", len(st.templates))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 4, 0)
				for _, tp := range st.templates {
					line := tp.Title + "（" + tp.JobKey + "）· role=" + tp.Role
					if tp.Scope != "" {
						line += " · " + tp.Scope
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
				}
			})
		})
	})
}

func (a *App) cosOnboardingQuickForm(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOnboardingState) {
	ui.Column(c.Key("cos-onb-quick")).FillWidth().Padding(9).Margin(8, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "一键创建值班 Agent + 岗位模板").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("onb-form-close")).Shrink(0).OnClick(func() { st.formOpen = false; st.confirm, st.actErr = "", "" })
		})
		var tmpl *cosJobTemplate
		for i := range st.templates {
			if st.templates[i].JobKey == st.quickTemplate {
				tmpl = &st.templates[i]
				break
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, func() string {
				if tmpl != nil {
					return tmpl.Title + "（" + tmpl.JobKey + "）"
				}
				if st.quickTemplate != "" {
					return st.quickTemplate
				}
				return "选择岗位模板"
			}(), func(m *ui.Menu) {
				for _, tp := range st.templates {
					if m.Item(tp.Title + "（" + tp.JobKey + "）").Checked(st.quickTemplate == tp.JobKey).Chosen() {
						st.quickTemplate = tp.JobKey
						st.quickAgentID = "bot-" + tp.JobKey
						st.quickName = tp.Title + "值班 Agent"
					}
				}
			})
			if tmpl != nil {
				ui.Text(c, "role="+tmpl.Role).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("onb-q-agent")), &st.quickAgentID).Grow(1).MinWidth(0).Placeholder("agent_id（默认 bot-<job_key>）")
			ui.TextInput(c.Key(s.key("onb-q-name")), &st.quickName).Grow(1).MinWidth(0).Placeholder("Agent 名称（默认 <岗位>值班 Agent）")
			ui.TextInput(c.Key(s.key("onb-q-owner")), &st.quickOwner).Width(140).Placeholder("owner（可空）")
		})
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if st.busy == "quick" {
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if st.confirm == "quick" {
				ui.Text(c, "确认创建 Agent 与岗位？409 已存在会忽略；写审计。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("onb-q-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认创建").Key(s.key("onb-q-ok")).Shrink(0).OnClick(func() { a.cosOnboardingQuickCreate(s) })
			} else {
				ui.Box(c).Grow(1)
				ui.Button(c, "创建 Agent + 岗位").Key(s.key("onb-q-save")).Shrink(0).OnClick(func() {
					if st.quickTemplate == "" {
						st.actErr, st.note = "一键创建失败：请先选择岗位模板", ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", "quick"
				})
			}
		})
	})
}
