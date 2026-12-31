package app

// 岗位收件箱数据/动作底座（2026-12-30；P0 统一工作台 UI 在 cos_unified_workbench.go）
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
	"time"
)

const cosSecInbox = "work_inbox"

// 工作台数据保鲜：进入工作台立即刷新（cosEnterSection），停留时最多每 60 秒重拉一次。
const cosWIRefreshAfter = 60 * time.Second

type cosWorkInboxRole struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Todo      int    `json:"todo"`
	Waiting   int    `json:"waiting"`
	DoneToday int    `json:"done_today"`
}

type cosWorkInboxItem struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	State      string   `json:"state"`
	RoleKey    string   `json:"role_key"`
	RoleLabel  string   `json:"role_label"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Subject    string   `json:"subject"`
	ObjectType string   `json:"object_type"`
	ObjectID   string   `json:"object_id"`
	OrderNo    string   `json:"order_no"`
	Customer   string   `json:"customer"`
	RuleID     string   `json:"rule_id"`
	ActionKind string   `json:"action_kind"`
	Actions    []string `json:"actions"`
	RefID      string   `json:"ref_id"`
	Source     string   `json:"source"`
	// Agent 改进聚合入口：来源为 work_items 的库存核账/源单补录；AgentKind 仅在
	// 该岗位只有一类时非空，供跳转 Agent 改进队列时带 kind 过滤。
	AgentKind     string `json:"agent_kind"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	WaitedMinutes int    `json:"waited_minutes"`
	// 右栏状态分组用真值（2026-12-31 Orca 式）：未来提醒/到期/升级时间、已关闭时间。
	RemindAt   string `json:"remind_at"`
	DueAt      string `json:"due_at"`
	EscalateAt string `json:"escalate_at"`
	ClosedAt   string `json:"closed_at"`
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
	DoneItems   []cosWorkInboxItem `json:"done_items"`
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
	// 后台最多回 500：状态分组要同时拿到 todo 与 waiting；limit 太小会被 todo 挤掉 waiting。
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/work-inbox?limit=500", nil)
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
	tenant    string
	loading   bool
	fetching  bool
	err       string
	data      *cosWorkInboxResp
	fetchedAt time.Time
	role      string
	// todoQuery 工作台右栏「待办」本地搜索词：只过滤当前已加载的待办事项（不发请求）；
	// 切租户/切岗位时清空，避免上一条租户/岗位的搜索词串到新视图。
	todoQuery string
	busy      map[string]bool
	actErr    map[string]string
	note      string
	// 每个事项最近一次动作成功后的真实反馈（按事项 ID；刷新收件箱不清，切租户清）。
	notes map[string]string
}

var cosWISt *cosWorkInboxState

func cosWIGet() *cosWorkInboxState {
	if cosWISt == nil {
		cosWISt = &cosWorkInboxState{busy: map[string]bool{}, actErr: map[string]string{}, notes: map[string]string{}}
	}
	if cosWISt.busy == nil {
		cosWISt.busy = map[string]bool{}
	}
	if cosWISt.actErr == nil {
		cosWISt.actErr = map[string]string{}
	}
	if cosWISt.notes == nil {
		cosWISt.notes = map[string]string{}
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
		st.todoQuery = ""
		st.fetchedAt = time.Time{}
		st.busy, st.actErr = map[string]bool{}, map[string]string{}
		st.notes = map[string]string{}
	}
	client := s.client
	go func() {
		d, err := client.cosWorkInbox()
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if cur, _ := client.tenantInfo(); cur != want {
				return
			}
			st.fetchedAt = time.Now()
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
	stale := !st.fetchedAt.IsZero() && time.Since(st.fetchedAt) > cosWIRefreshAfter
	if st.tenant != cur || (st.data == nil && st.err == "") || stale {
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
	case "open_agent":
		return "查看研判"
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
	if st.notes == nil {
		st.notes = map[string]string{}
	}
	delete(st.notes, it.ID)
	go func() {
		var err error
		var card *cosConfirmationCard
		switch {
		case it.Kind == "card" && act == "approve":
			card, err = client.cosCardApprove(it.RefID)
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
			switch {
			case act == "nudge":
				st.note = "已催一下（第 3 次会自动升维）"
				st.notes[it.ID] = st.note
			case it.Kind == "card" && act == "approve":
				// 第1增量：按后端真实 write_status 显示；无写口/待回读不假报源端已刷新。
				st.note = "已处理：" + it.Title
				st.notes[it.ID] = cosCardApproveOutcome(card)
			case it.Kind == "card" && act == "reject":
				st.note = "已处理：" + it.Title
				st.notes[it.ID] = "已驳回，已记录原因"
			case it.Kind == "flow" && act == "advance":
				// 人工推进只把 manual 步骤推进到下一步「等源端回读」，关单仍由 runner 回读决定。
				st.note = "已处理：" + it.Title
				st.notes[it.ID] = "已推进本步，等待源端回读"
			default:
				st.note = "已处理：" + it.Title
				st.notes[it.ID] = "已处理"
			}
			a.cosWIFetch(s)
		})
	}()
}
