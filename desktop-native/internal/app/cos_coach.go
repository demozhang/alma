package app

// Product Coach P0（2026-12-29 按默认签认）：小诺教练模式。
// 只读课程 + 现有小诺线程；进度走 COS 的 /coach/* 接口，事件账在服务端。
// 不发起审批、催办、流程推进等写动作；AI 回答只作提示。

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosCoachMarker       = "【教练模式】"
	cosCoachPlaybookPath = "/coach/playbook"
	cosCoachProgressPath = "/coach/progress"
	cosCoachEventsPath   = "/coach/events"
	cosCoachStepSection  = "section_enter"
)

type cosCoachStep struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Instruction   string `json:"instruction"`
	Check         string `json:"check"`
	TargetSection string `json:"target_section"`
}

type cosCoachTask struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Goal     string         `json:"goal"`
	ReadOnly bool           `json:"read_only"`
	Steps    []cosCoachStep `json:"steps"`
}

type cosCoachRole struct {
	BaseRole   string `json:"base_role"`
	RoleLabel  string `json:"role_label"`
	Track      string `json:"track"`
	TrackLabel string `json:"track_label"`
}

type cosCoachPlaybook struct {
	Version  string         `json:"version"`
	TenantID string         `json:"tenant_id"`
	Role     cosCoachRole   `json:"role"`
	ReadOnly bool           `json:"read_only"`
	Tasks    []cosCoachTask `json:"tasks"`
}

type cosCoachTaskProgress struct {
	TaskID         string   `json:"task_id"`
	Started        bool     `json:"started"`
	Completed      bool     `json:"completed"`
	StepsCompleted []string `json:"steps_completed"`
	TotalSteps     int      `json:"total_steps"`
	LastEventAt    string   `json:"last_event_at"`
}

type cosCoachProgress struct {
	Version  string                 `json:"version"`
	TenantID string                 `json:"tenant_id"`
	Track    string                 `json:"track"`
	Tasks    []cosCoachTaskProgress `json:"tasks"`
}

type cosCoachStepResponse struct {
	OK               bool                   `json:"ok"`
	TaskID           string                 `json:"task_id"`
	StepID           string                 `json:"step_id"`
	AlreadyCompleted bool                   `json:"already_completed"`
	Progress         []cosCoachTaskProgress `json:"progress"`
}

type cosCoachState struct {
	enabled  bool
	loading  bool
	busy     bool
	err      string
	tenant   string
	version  string
	track    string
	role     string
	tasks    []cosCoachTask
	progress map[string]cosCoachTaskProgress
}

var cosCoachSt *cosCoachState

func cosCoachGet() *cosCoachState {
	if cosCoachSt == nil {
		cosCoachSt = &cosCoachState{progress: map[string]cosCoachTaskProgress{}}
	}
	if cosCoachSt.progress == nil {
		cosCoachSt.progress = map[string]cosCoachTaskProgress{}
	}
	return cosCoachSt
}

// cosCoachReset 换账号/退出/换租户时清掉教练状态，避免把上一个账号的进度带出来。
func cosCoachReset() {
	if cosCoachSt != nil {
		*cosCoachSt = cosCoachState{progress: map[string]cosCoachTaskProgress{}}
	}
}

func cosCoachProgressMap(items []cosCoachTaskProgress) map[string]cosCoachTaskProgress {
	out := make(map[string]cosCoachTaskProgress, len(items))
	for _, item := range items {
		out[item.TaskID] = item
	}
	return out
}

func cosCoachStepDone(progress map[string]cosCoachTaskProgress, taskID, stepID string) bool {
	item, ok := progress[taskID]
	if !ok {
		return false
	}
	for _, done := range item.StepsCompleted {
		if done == stepID {
			return true
		}
	}
	return false
}

// cosCoachPick 找第一个未完成任务的第一条未完成步骤。全部完成返回 ok=false。
func cosCoachPick(tasks []cosCoachTask, progress map[string]cosCoachTaskProgress) (int, int, bool) {
	for ti := range tasks {
		task := tasks[ti]
		if item, ok := progress[task.ID]; ok && item.Completed {
			continue
		}
		for si := range task.Steps {
			if !cosCoachStepDone(progress, task.ID, task.Steps[si].ID) {
				return ti, si, true
			}
		}
	}
	return -1, -1, false
}

func cosCoachSectionName(sec string) string {
	switch sec {
	case cosSecAlerts:
		return "全部任务 · 按规则"
	case cosSecBoard:
		return "全部任务"
	case cosSecBrief:
		return "总览"
	case cosSecAnalysis:
		return "分析"
	case cosSecWorkspaceFiles:
		return "资料与规则"
	case cosSecMentions:
		return "通知归档"
	case cosSecApprovals:
		return "审批"
	case cosSecApprovalCenter:
		return "审批分工"
	default:
		return cosAskSectionLabel(sec)
	}
}

func cosCoachToggleLabel() string {
	if cosCoachGet().enabled {
		return "退出教练"
	}
	return "教练模式"
}

func cosCoachTenantOK(s *cosPanel) bool {
	if s == nil || s.client == nil || s.client.platform {
		return false
	}
	st := cosCoachGet()
	return st.enabled && st.tenant != "" && st.tenant == s.client.tenant
}

func (c *cosClient) cosCoachGetFor(tenant, path string, out any) error {
	raw, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (c *cosClient) cosCoachCompleteFor(tenant, taskID, stepID string, out any) error {
	body, _ := json.Marshal(map[string]string{"task_id": taskID, "step_id": stepID})
	return c.cosJSONDoFor(tenant, "POST", cosCoachEventsPath, body, out, 30*time.Second)
}

// cosCoachPlatformNotice 平台管理员客户端没有岗位角色；教练模式只对当前租户账号开放。
// 不能静默 return：用户点了开关必须知道为什么没有进入课程、该换哪个账号。
const cosCoachPlatformNotice = "教练模式只支持租户账号（运营/财务/所有者）；当前是平台管理员，请退出并改用盛包租户账号登录。"

func (a *App) cosCoachEnable(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosCoachGet()
	if s.client.platform {
		*st = cosCoachState{err: cosCoachPlatformNotice, progress: map[string]cosCoachTaskProgress{}}
		a.cosMutateState(s, func() {})
		return
	}
	tenant := s.client.tenant
	if tenant == "" {
		st.err = "未登录，无法加载教练课程"
		return
	}
	*st = cosCoachState{
		enabled:  true,
		loading:  true,
		tenant:   tenant,
		progress: map[string]cosCoachTaskProgress{},
	}
	// 开关在已展开的抽屉里时，必须立刻重绘加载态；否则要等异步 GET 回来才有反馈。
	a.cosMutateState(s, func() {})
	client := s.client
	go func() {
		var book cosCoachPlaybook
		err := client.cosCoachGetFor(tenant, cosCoachPlaybookPath, &book)
		var prog cosCoachProgress
		if err == nil {
			err = client.cosCoachGetFor(tenant, cosCoachProgressPath, &prog)
		}
		a.cosMutateState(s, func() {
			if !st.enabled || st.tenant != tenant || s.client == nil || s.client.tenant != tenant {
				return
			}
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.version, st.track, st.role = book.Version, book.Role.Track, book.Role.RoleLabel
			st.tasks = book.Tasks
			st.progress = cosCoachProgressMap(prog.Tasks)
			st.err = ""
		})
	}()
}

func (a *App) cosCoachToggle(s *cosPanel) {
	if s == nil {
		return
	}
	st := cosCoachGet()
	if st.enabled {
		cosCoachReset()
		return
	}
	a.cosCoachEnable(s)
	if !cosAskGet().open {
		a.cosAskOpenFor(s, s.section, "")
	}
}

func (a *App) cosCoachCompleteStep(s *cosPanel, taskID, stepID string) {
	st := cosCoachGet()
	if !st.enabled || st.busy || st.loading || !cosCoachTenantOK(s) {
		return
	}
	if cosCoachStepDone(st.progress, taskID, stepID) {
		return
	}
	tenant := st.tenant
	client := s.client
	st.busy, st.err = true, ""
	go func() {
		var resp cosCoachStepResponse
		err := client.cosCoachCompleteFor(tenant, taskID, stepID, &resp)
		a.cosMutateState(s, func() {
			if !st.enabled || st.tenant != tenant {
				return
			}
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.progress = cosCoachProgressMap(resp.Progress)
			st.err = ""
		})
	}()
}

func (a *App) cosCoachOnSection(s *cosPanel, sec string) {
	st := cosCoachGet()
	if st.loading || st.busy || !cosCoachTenantOK(s) {
		return
	}
	ti, si, ok := cosCoachPick(st.tasks, st.progress)
	if !ok {
		return
	}
	task, step := st.tasks[ti], st.tasks[ti].Steps[si]
	if step.Check == cosCoachStepSection && step.TargetSection == sec {
		a.cosCoachCompleteStep(s, task.ID, step.ID)
	}
}

func (a *App) cosCoachContextBlock(s *cosPanel, section string) string {
	st := cosCoachGet()
	if !cosCoachTenantOK(s) || st.loading || len(st.tasks) == 0 {
		return ""
	}
	ti, si, ok := cosCoachPick(st.tasks, st.progress)
	if !ok {
		return ""
	}
	task, step := st.tasks[ti], st.tasks[ti].Steps[si]
	current := cosCoachSectionName(section)
	if strings.TrimSpace(current) == "" {
		current = "当前页"
	}
	role := strings.TrimSpace(s.client.cosRoleDisplay())
	if role == "" {
		role = strings.TrimSpace(s.client.role)
	}
	target := cosCoachSectionName(step.TargetSection)
	var b strings.Builder
	b.WriteString(cosCoachMarker + "\n")
	b.WriteString("角色：" + role + "\n")
	b.WriteString("当前页面：" + current + "\n")
	b.WriteString("当前课程：" + task.Title + "\n")
	b.WriteString("课程目标：" + task.Goal + "\n")
	b.WriteString("当前步骤：" + step.Title + "（本课第 " + itoa(si+1) + " 步）\n")
	b.WriteString("步骤说明：" + step.Instruction + "\n")
	if target != "" && target != current {
		b.WriteString("目标页面：" + target + "\n")
	}
	b.WriteString("请按教练方式回答：只围绕当前步骤，先给 1 到 2 条具体操作提示或一个理解检查问题；说明在本页怎样验证；不要编造按钮或数据；不要建议批准、驳回、推进、催办等写操作；不确定就直说。")
	return b.String()
}

// cosCoachDecorate 把当前角色/页面/课程/步骤拼到用户提问前面；原有诊断/卡片提示不走这里。
func (a *App) cosCoachDecorate(s *cosPanel, section, text string) string {
	if strings.HasPrefix(strings.TrimSpace(text), cosCoachMarker) {
		return text
	}
	block := a.cosCoachContextBlock(s, section)
	if block == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		text = "请用教练方式带我完成当前步骤。"
	}
	return block + "\n\n我的问题：" + text
}

func (a *App) cosCoachAsk(s *cosPanel) {
	if !cosCoachTenantOK(s) {
		return
	}
	prompt := a.cosCoachDecorate(s, s.section, "请用教练方式带我完成当前步骤。")
	a.cosAskOpenFor(s, s.section, prompt)
}

func (a *App) cosCoachRetry(s *cosPanel) {
	if a == nil || s == nil {
		return
	}
	cosCoachReset()
	a.cosCoachEnable(s)
}

func (a *App) cosCoachStrip(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosCoachGet()
	if s == nil || s.client == nil || s.client.platform || !st.enabled {
		return
	}
	if st.tenant == "" || st.tenant != s.client.tenant {
		return
	}
	bg, border := p.Primary.Alpha(0.06), p.Primary.Alpha(0.22)
	ui.Column(c.Key("cos-coach-strip")).Grow(0).Shrink(0).FillWidth().Margin(8, 12, 8, 12).
		Padding(9, 12).Radius(radiusMd).Background(bg).Border(1, border).Children(func() {
		if st.loading {
			ui.Text(c, "教练模式：正在加载你的课程…").FontSize(textSm).TextColor(p.Foreground)
			return
		}
		if st.err != "" {
			ui.Text(c, "教练模式："+st.err).FontSize(textSm).LineHeight(lhSm).TextColor(p.Destructive).Wrap()
			if mgBtn(c.Key(s.key("cos-coach-retry")), p, btnOpt{V: btnOutline, Sm: true, Label: "重试"}).Clicked() {
				a.cosCoachRetry(s)
			}
			return
		}
		ti, si, ok := cosCoachPick(st.tasks, st.progress)
		if !ok {
			ui.Text(c, "教练模式：当前角色的 P0 课程已完成。可以退出教练模式继续正常工作。").
				FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Wrap()
			return
		}
		task := st.tasks[ti]
		step := task.Steps[si]
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "教练模式 · "+task.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			ui.Text(c, "任务 "+itoa(ti+1)+"/"+itoa(len(st.tasks))+" · 步骤 "+itoa(si+1)+"/"+itoa(len(task.Steps))).
				FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		ui.Text(c, task.Goal).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, "当前步骤："+step.Title+"。"+step.Instruction).FontSize(textSm).LineHeight(lhSm).
			TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			current := s.section
			if current != step.TargetSection {
				if mgBtn(c.Key(s.key("cos-coach-go")), p, btnOpt{V: btnPrimary, Sm: true, Label: "去这一步"}).Clicked() {
					a.cosEnterSection(s, step.TargetSection)
				}
			} else if step.Check == cosCoachStepSection {
				if mgBtn(c.Key(s.key("cos-coach-here")), p, btnOpt{V: btnPrimary, Sm: true, Label: "完成这一步"}).Clicked() {
					a.cosCoachCompleteStep(s, task.ID, step.ID)
				}
			} else {
				if mgBtn(c.Key(s.key("cos-coach-done")), p, btnOpt{V: btnPrimary, Sm: true, Label: "我完成了这一步"}).Clicked() {
					a.cosCoachCompleteStep(s, task.ID, step.ID)
				}
			}
			if mgBtn(c.Key(s.key("cos-coach-ask")), p, btnOpt{V: btnOutline, Sm: true, Label: "问教练"}).Clicked() {
				a.cosCoachAsk(s)
			}
			if st.busy {
				ui.Text(c, "正在记录…").FontSize(textXs).TextColor(p.MutedForeground)
			}
			if st.err != "" {
				ui.Text(c, "记录失败："+st.err).FontSize(textXs).TextColor(p.Destructive).Wrap()
			}
		})
	})
}
