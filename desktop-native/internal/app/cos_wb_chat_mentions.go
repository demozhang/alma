package app

// 工作台 @ 通知 / 指派（2026-12-31）：
// - 成员目录 GET /v1/tenants/{t}/workspace/members（owner/ops；最小字段）。
// - @ 菜单选择成员 → 插入 @姓名 并记待发 mention ids；发送时带 ChatIn.mentions。
// - 后端在本轮回答完成后落站内通知（/slack/mentions 可读）+ 工作台待办（MessageTodo）；
//   响应 mentions.notice 回显在消息下。未知 @ 词只当引用文本，不通知不建待办。
import (
	"fmt"
	"net/http"
	"strings"
)

type cosWBMentionMember struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	RoleLabel   string `json:"role_label"`
	IsExternal  bool   `json:"is_external"`
}

type cosChatMentionUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	Role  string `json:"role,omitempty"`
}

type cosChatMentionTodo struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	Title        string `json:"title"`
	AssigneeID   string `json:"assignee_id"`
	AssigneeName string `json:"assignee_name"`
}

type cosChatMentions struct {
	Resolved      []cosChatMentionUser `json:"resolved"`
	Notified      []cosChatMentionUser `json:"notified"`
	UnresolvedIDs []string             `json:"unresolved_ids"`
	Todo          *cosChatMentionTodo  `json:"todo"`
	Notice        string               `json:"notice"`
}

func (c *cosClient) workspaceMentionMembers() ([]cosWBMentionMember, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if strings.TrimSpace(tenant) == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/workspace/members", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("当前环境暂不支持成员目录（@ 通知/指派需后端升级）")
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("成员目录拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Items []cosWBMentionMember `json:"items"`
	}
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// cosWBMentionMembersEnsure 每个租户加载一次成员目录；失败不挡问答，菜单里如实提示。
func (a *App) cosWBMentionMembersEnsure(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" || wb.mentionMembersFor == cur || wb.mentionMembersLoading {
		return
	}
	wb.mentionMembersFor = cur
	wb.mentionMembersLoading = true
	wb.mentionMembersErr = ""
	client := s.client
	go func() {
		ms, err := client.workspaceMentionMembers()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			wb.mentionMembersLoading = false
			if err != nil {
				wb.mentionMembers = nil
				wb.mentionMembersErr = err.Error()
				return
			}
			wb.mentionMembers = ms
			wb.mentionMembersErr = ""
		})
	}()
}

func cosWBMentionToken(m cosWBMentionMember) string {
	name := strings.TrimSpace(m.DisplayName)
	if name == "" {
		name = strings.TrimSpace(m.Email)
	}
	if name == "" {
		name = strings.TrimSpace(m.ID)
	}
	if name == "" {
		return ""
	}
	return "@" + name
}

// cosWBInsertMention 插入 @姓名 并把成员加入待发 mentions（同一成员不重复）。
func cosWBInsertMention(wb *cosWBState, m cosWBMentionMember) {
	if wb == nil || strings.TrimSpace(m.ID) == "" {
		return
	}
	token := cosWBMentionToken(m)
	if token == "" {
		return
	}
	for _, p := range wb.pendingMentions {
		if p.ID == m.ID {
			return
		}
	}
	cosWBInsertReference(wb, token)
	wb.pendingMentions = append(wb.pendingMentions, m)
}

// cosWBMentionIDsForSend 只把仍在输入文本里的已选成员发给后端（用户删掉 @姓名 就不发）。
func cosWBMentionIDsForSend(wb *cosWBState, text string) []string {
	if wb == nil || len(wb.pendingMentions) == 0 {
		return nil
	}
	low := strings.ToLower(text)
	var out []string
	seen := map[string]bool{}
	for _, m := range wb.pendingMentions {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		dn := strings.ToLower(strings.TrimSpace(m.DisplayName))
		em := strings.ToLower(strings.TrimSpace(m.Email))
		if (dn != "" && strings.Contains(low, "@"+dn)) || (em != "" && strings.Contains(low, "@"+em)) {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}

func cosWBCloneChatMentions(m *cosChatMentions) *cosChatMentions {
	if m == nil {
		return nil
	}
	out := &cosChatMentions{
		Resolved:      append([]cosChatMentionUser(nil), m.Resolved...),
		Notified:      append([]cosChatMentionUser(nil), m.Notified...),
		UnresolvedIDs: append([]string(nil), m.UnresolvedIDs...),
		Notice:        m.Notice,
	}
	if m.Todo != nil {
		t := *m.Todo
		out.Todo = &t
	}
	return out
}
