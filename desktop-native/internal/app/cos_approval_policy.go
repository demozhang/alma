package app

// 审批分工表（租户 approval-settings）在客户端的只读投影。
//
// 后端 assert_can_decide 是唯一授权源；客户端拉同一份设置只是为了：
//  1) 在卡片上提前标「待我批 / 不在你的审批分工」，别让运营看到按钮点了才吃 403；
//  2) viewer 已有只读门面（cosCanDecide=false），这里再按动作分工判定。
// 设置拉不到（网络/旧服务端）时不预拦，交后端判定。
//
// 口径（与 core/app/services/approval_settings.py 对齐）：
//  - 动作键：shengbao.business_action → shengbao.business_action.<payload.params.kind>；
//  - 某动作在分工表里有行 → 只认这些指定人（覆盖默认审批人）；
//  - 没有分工行 → 默认 approver_roles 或 approver_user_ids 命中即可；
//  - 不在盛包固定动作目录里的审批（如平台 reconcile.*）原样交后端。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type cosApprovalAssignment struct {
	ActionKey string `json:"action_key"`
	RoleName  string `json:"role_name"`
	UserID    string `json:"user_id"`
}

type cosApprovalActionMeta struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type cosApprovalSettings struct {
	Settings struct {
		ApproverRoles     []string                `json:"approver_roles"`
		ApproverUserIDs   []string                `json:"approver_user_ids"`
		ActionAssignments []cosApprovalAssignment `json:"action_assignments"`
	} `json:"settings"`
	Actions []cosApprovalActionMeta `json:"actions"`
}

// cosApprovalActionKey 对齐后端 approval_action_key。
func cosApprovalActionKey(ap cosApproval) string {
	action := strings.TrimSpace(ap.Action)
	if action == "shengbao.business_action" {
		if payload, ok := ap.Payload["params"].(map[string]any); ok {
			if kind, _ := payload["kind"].(string); strings.TrimSpace(kind) != "" {
				return action + "." + strings.TrimSpace(kind)
			}
		}
	}
	return action
}

// fetchApprovalSettings 拉当前租户审批设置并缓存（在审批列表 fetch 的同一 goroutine 里调）。
func (c *cosClient) fetchApprovalSettings() {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	c.fetchApprovalSettingsFor(tenant)
}

// fetchApprovalSettingsFor 按显式租户拉审批设置并缓存（换租户时用，不依赖异步切的 c.tenant）。
func (c *cosClient) fetchApprovalSettingsFor(tenant string) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return
	}
	resp, err := c.do(http.MethodGet, "/v1/tenants/"+tenant+"/approval-settings", nil)
	if err != nil {
		c.mu.Lock()
		if c.tenant == tenant && c.apprCfgTenant != tenant {
			c.apprCfgTenant, c.apprCfg = tenant, nil
		}
		c.mu.Unlock()
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		c.mu.Lock()
		if c.tenant == tenant {
			c.apprCfgTenant, c.apprCfg = tenant, nil
		}
		c.mu.Unlock()
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return
	}
	var cfg cosApprovalSettings
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return
	}
	c.mu.Lock()
	if c.tenant == tenant { // 租户守卫：切走后旧设置不回写
		c.apprCfgTenant, c.apprCfg = tenant, &cfg
	}
	c.mu.Unlock()
}

func (c *cosClient) approvalSettings() *cosApprovalSettings {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tenant == "" || c.apprCfgTenant != c.tenant {
		return nil
	}
	return c.apprCfg
}

// cosCanDecideApproval 当前登录人能否批这张审批（客户端预判，后端仍兜底）。
func (c *cosClient) cosCanDecideApproval(ap cosApproval) bool {
	if !c.cosCanDecide() {
		return false
	}
	cfg := c.approvalSettings()
	if cfg == nil {
		return true
	}
	key := cosApprovalActionKey(ap)
	managed := false
	for _, a := range cfg.Actions {
		if a.Key == key {
			managed = true
			break
		}
	}
	if !managed {
		return true // 非盛包固定目录：不预拦
	}
	c.mu.Lock()
	uid, role := c.userID, c.role
	c.mu.Unlock()
	assigned := false
	for _, row := range cfg.Settings.ActionAssignments {
		if row.ActionKey == key {
			assigned = true
			if uid != "" && row.UserID == uid {
				return true
			}
		}
	}
	if assigned {
		return false // 有分工行：只认指定人
	}
	for _, r := range cfg.Settings.ApproverRoles {
		if r == role {
			return true
		}
	}
	for _, id := range cfg.Settings.ApproverUserIDs {
		if uid != "" && id == uid {
			return true
		}
	}
	return false
}
