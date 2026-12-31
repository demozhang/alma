package app

// 消息待办（工作台 @ 指派 / 通知页我的消息待办，2026-12-31）：
// 真值 GET /v1/tenants/{t}/slack/todos?mine=1（MessageTodo），
// 完成 POST .../{id}/complete，忽略 POST .../{id}/dismiss（两步确认避免误点）。
// 不新建待办、不改源端业务、不代批；只展示并调用既有接口，错误如实回填。
import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosMessageTodoAssignee struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cosMessageTodo struct {
	ID              string                  `json:"id"`
	Channel         string                  `json:"channel"`
	SourceMessageID string                  `json:"source_message_id"`
	Title           string                  `json:"title"`
	Quantity        string                  `json:"quantity"`
	Assignee        *cosMessageTodoAssignee `json:"assignee"`
	AssigneeName    string                  `json:"assignee_name"`
	DueAt           string                  `json:"due_at"`
	DueLabel        string                  `json:"due_label"`
	DueRaw          string                  `json:"due_raw"`
	Status          string                  `json:"status"`
	StatusLabel     string                  `json:"status_label"`
	Overdue         bool                    `json:"overdue"`
	Missing         []string                `json:"missing"`
	MissingLabels   []string                `json:"missing_labels"`
	ReminderCount   int                     `json:"reminder_count"`
	CompletedAt     string                  `json:"completed_at"`
	CompletedBy     string                  `json:"completed_by"`
	DismissedAt     string                  `json:"dismissed_at"`
	DismissedBy     string                  `json:"dismissed_by"`
	DismissReason   string                  `json:"dismiss_reason"`
	CreatedAt       string                  `json:"created_at"`
}

type cosMessageTodosResp struct {
	Items  []cosMessageTodo `json:"items"`
	Count  int              `json:"count"`
	Counts map[string]int   `json:"counts"`
}

type cosMessageTodosState struct {
	tenant         string
	loading        bool
	fetching       bool
	err            string
	data           *cosMessageTodosResp
	busy           map[string]bool
	actErr         map[string]string
	confirmDismiss map[string]bool
	note           string
}

var cosMessageTodosSt *cosMessageTodosState

func cosMessageTodosGetState() *cosMessageTodosState {
	if cosMessageTodosSt == nil {
		cosMessageTodosSt = &cosMessageTodosState{}
	}
	st := cosMessageTodosSt
	if st.busy == nil {
		st.busy = map[string]bool{}
	}
	if st.actErr == nil {
		st.actErr = map[string]string{}
	}
	if st.confirmDismiss == nil {
		st.confirmDismiss = map[string]bool{}
	}
	return st
}

func cosTodoProblem(status int, raw []byte) error {
	msg := ""
	var pe struct {
		Detail any    `json:"detail"`
		Title  string `json:"title"`
	}
	if json.Unmarshal(raw, &pe) == nil {
		switch d := pe.Detail.(type) {
		case string:
			msg = strings.TrimSpace(d)
		case []any:
			parts := make([]string, 0, len(d))
			for _, it := range d {
				if m, ok := it.(map[string]any); ok {
					if s, _ := m["msg"].(string); strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
			}
			msg = strings.Join(parts, "；")
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Title)
		}
	}
	if msg == "" {
		msg = fmt.Sprintf("操作失败（HTTP %d）", status)
	}
	return cosErrf(status, "%s", msg)
}

func (c *cosClient) cosMessageTodos() (*cosMessageTodosResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if strings.TrimSpace(tenant) == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/slack/todos?mine=1&limit=50", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		return nil, cosErrf(403, "当前账号不是该租户成员，消息待办仅对租户成员可见")
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "消息待办拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosMessageTodosResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosMessageTodoAct(id, action, reason string) (*cosMessageTodo, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if strings.TrimSpace(tenant) == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/slack/todos/" + id + "/" + action
	body := []byte("{}")
	if action == "dismiss" && strings.TrimSpace(reason) != "" {
		b, _ := json.Marshal(map[string]string{"reason": strings.TrimSpace(reason)})
		body = b
	}
	resp, err := c.do("POST", path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, cosTodoProblem(resp.StatusCode, raw)
	}
	var out struct {
		OK   bool            `json:"ok"`
		Todo *cosMessageTodo `json:"todo"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("消息待办响应解析失败：%w", err)
	}
	if out.Todo == nil {
		return nil, fmt.Errorf("后端没有返回更新后的待办")
	}
	return out.Todo, nil
}

func (a *App) cosMessageTodosEnsure(s *cosPanel) {
	st := cosMessageTodosGetState()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	a.cosMessageTodosFetch(s)
}

func (a *App) cosMessageTodosFetch(s *cosPanel) {
	st := cosMessageTodosGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		out, err := cosFetchRetry2(func() (*cosMessageTodosResp, error) { return s.client.cosMessageTodos() })
		if err != nil && a.cosAuthGone(s, err) {
			return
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

// cosMessageTodoDo 完成/忽略（忽略前已在 UI 两步确认；成功后就地回写该条真实 todo）。
func (a *App) cosMessageTodoDo(s *cosPanel, id, action string) {
	st := cosMessageTodosGetState()
	if st.busy[id] {
		return
	}
	st.busy[id] = true
	st.actErr[id] = ""
	st.note = ""
	go func() {
		td, err := s.client.cosMessageTodoAct(id, action, "")
		a.cosMutateState(s, func() {
			st.busy[id] = false
			delete(st.confirmDismiss, id)
			if err != nil {
				st.actErr[id] = err.Error()
				return
			}
			if st.data != nil && td != nil {
				for i := range st.data.Items {
					if st.data.Items[i].ID == id {
						st.data.Items[i] = *td
						break
					}
				}
			}
			if action == "complete" {
				st.note = "已确认完成"
			} else {
				st.note = "已忽略该条待办"
			}
		})
	}()
}

// cosMessageTodosBlock 通知页顶部的「我的消息待办」区块（完成/忽略调用既有接口）。
func (a *App) cosMessageTodosBlock(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosMessageTodosGetState()
	a.cosMessageTodosEnsure(s)
	if st.err != "" {
		ui.Row(c).FillWidth().Padding(6, 12, 6, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "消息待办读取失败："+st.err).FontSize(textXs).TextColor(p.Destructive).
				Grow(1).MinWidth(0).Wrap()
			if mgBtn(c.Key(s.key("mtodo-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
				st.tenant = ""
				a.cosMessageTodosFetch(s)
			}
		})
		return
	}
	if st.data == nil {
		return
	}
	items := st.data.Items
	if len(items) == 0 {
		return
	}
	// 只显示未终态 + 最近完成/忽略的各最多 3 条，避免通知页被历史占满。
	show := make([]cosMessageTodo, 0, len(items))
	closed := 0
	for _, it := range items {
		if it.Status == "done" || it.Status == "dismissed" {
			if closed >= 3 {
				continue
			}
			closed++
		}
		show = append(show, it)
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(4, 12, 6, 12).Padding(8, 10).Radius(8).
		Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "我的消息待办").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, fmt.Sprintf("%d 条", len(items))).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Box(c).Grow(1)
			if st.note != "" {
				ui.Text(c, st.note).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		for i := range show {
			it := show[i]
			ui.Column(c).FillWidth().Padding(5, 0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					label := strings.TrimSpace(it.StatusLabel)
					if label == "" {
						label = map[string]string{"open": "待办", "needs_confirm": "待确认", "done": "已完成", "dismissed": "已忽略"}[it.Status]
					}
					tone := p.Primary
					if it.Status == "done" || it.Status == "dismissed" {
						tone = p.MutedForeground
					} else if it.Overdue {
						tone = p.Destructive
					}
					ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(tone).Shrink(0)
					ui.Text(c, it.Title).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).
						MaxLines(2).Wrap()
				})
				meta := make([]string, 0, 4)
				if strings.TrimSpace(it.AssigneeName) != "" {
					meta = append(meta, "负责人 "+it.AssigneeName)
				}
				if strings.TrimSpace(it.DueLabel) != "" {
					meta = append(meta, "截止 "+it.DueLabel)
				}
				if strings.TrimSpace(it.Quantity) != "" {
					meta = append(meta, "数量 "+it.Quantity)
				}
				if strings.TrimSpace(it.CompletedBy) != "" {
					meta = append(meta, "完成人 "+it.CompletedBy)
				}
				if strings.TrimSpace(it.DismissReason) != "" {
					meta = append(meta, "忽略原因 "+it.DismissReason)
				}
				if len(it.MissingLabels) > 0 {
					meta = append(meta, "还缺 "+strings.Join(it.MissingLabels, "、"))
				}
				if len(meta) > 0 {
					ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				if st.actErr[it.ID] != "" {
					ui.Text(c, "操作失败："+st.actErr[it.ID]).FontSize(textXs).TextColor(p.Destructive).Wrap()
				}
				if it.Status == "open" || it.Status == "needs_confirm" {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(2, 0, 0, 0).Children(func() {
						busy := st.busy[it.ID]
						if it.Status == "open" {
							if mgBtn(c.Key(s.key("mtodo-done-"+it.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "完成", Disabled: busy}).Shrink(0).Clicked() && !busy {
								a.cosMessageTodoDo(s, it.ID, "complete")
							}
						}
						if st.confirmDismiss[it.ID] {
							ui.Text(c, "确认忽略这条待办？").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							if mgBtn(c.Key(s.key("mtodo-dismiss-yes-"+it.ID)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "确认忽略", Disabled: busy}).Shrink(0).Clicked() && !busy {
								a.cosMessageTodoDo(s, it.ID, "dismiss")
							}
							if mgBtn(c.Key(s.key("mtodo-dismiss-no-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消", Disabled: busy}).Shrink(0).Clicked() && !busy {
								delete(st.confirmDismiss, it.ID)
							}
						} else if mgBtn(c.Key(s.key("mtodo-dismiss-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "忽略", Disabled: busy}).Shrink(0).Clicked() && !busy {
							st.confirmDismiss[it.ID] = true
						}
					})
				}
			})
		}
	})
}
