package app

// COS 审批详情：盛包清理待审批（shengbao.purge_objects）的明细展示（2026-12-28 创始人
// 「显示待审批的详细内容」+ 外部评审：「只给出 shengbao.purge_objects 和过期时间，没有清除
// 清单/条数/影响范围/申请人/理由，无法判断」）。
//
// 真值（approval payload，见 core/app/api/app_plugins.py propose_shengbao_cleanup）：
//   {kind:"shengbao_cleanup", plugin_id, external_ids:[...≤200], count, reason, idempotency_key, requested_by}
// 执行器（core/app/services/approvals.py）：只删 payload 列出的、status=delete_candidate 的行；
// 任一不存在/非删除候选 → 整单 409 拒绝不删；删前整行快照写 event_log（可按留痕恢复）。
//
// 申请人 requested_by 是用户 id（USR-…）：用 GET /v1/tenants/{t}/members 映射成姓名/邮箱/角色
// （owner/ops 可读；读不到就如实显示原始 id）。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosMemberBrief struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	RoleLabel   string `json:"role_label"`
}

type cosMemberCacheState struct {
	tenant  string
	loading bool
	err     string
	items   map[string]cosMemberBrief
}

var cosMemberCache cosMemberCacheState

func (c *cosClient) listMembers() ([]cosMemberBrief, error) {
	tenant, err := c.opsTenant()
	if err != nil {
		return nil, err
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/members", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, cosErrf(resp.StatusCode, "成员读取失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Items []cosMemberBrief `json:"items"`
	}
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// cosMembersEnsure 拉租户成员目录（申请人 id → 姓名/邮箱/角色）；同租户只拉一次。
func (a *App) cosMembersEnsure(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if cosMemberCache.tenant == cur && (cosMemberCache.items != nil || cosMemberCache.loading) {
		return
	}
	cosMemberCache.tenant, cosMemberCache.loading, cosMemberCache.err = cur, true, ""
	cosMemberCache.items = nil
	c := s.client
	go func() {
		list, err := c.listMembers()
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			cosMemberCache.loading = false
			if err != nil {
				cosMemberCache.err = err.Error()
				return
			}
			m := make(map[string]cosMemberBrief, len(list))
			for _, it := range list {
				m[it.ID] = it
			}
			cosMemberCache.items = m
		})
	}()
}

// cosMemberLabel 用户 id → "盛包（shengbao@cos.local · 所有者）"；缓存没有就回落原始 id。
func cosMemberLabel(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	it, ok := cosMemberCache.items[id]
	if !ok {
		return id
	}
	name := strings.TrimSpace(it.DisplayName)
	if name == "" {
		name = strings.TrimSpace(it.Email)
	}
	if name == "" {
		return id
	}
	extra := []string{}
	if strings.TrimSpace(it.Email) != "" {
		extra = append(extra, strings.TrimSpace(it.Email))
	}
	role := strings.TrimSpace(it.RoleLabel)
	if role == "" {
		role = strings.TrimSpace(it.Role)
	}
	if role != "" {
		extra = append(extra, role)
	}
	if len(extra) > 0 {
		return name + "（" + strings.Join(extra, " · ") + "）"
	}
	return name
}

// ---- 纯函数（测试靶）----

func cosIsPurgeApproval(ap cosApproval) bool {
	return ap.Action == "shengbao.purge_objects"
}

func cosPurgeIDs(ap cosApproval) []string {
	raw, _ := ap.Payload["external_ids"].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func cosPurgeCount(ap cosApproval) int {
	ids := cosPurgeIDs(ap)
	n := 0
	if v, ok := cosApprovalNum(ap.Payload, "count"); ok {
		n = int(v)
	}
	if n < len(ids) {
		n = len(ids)
	}
	return n
}

func cosPurgePlugin(ap cosApproval) string {
	return cosApprovalStr(ap.Payload, "plugin_id")
}

func cosPurgeReason(ap cosApproval) string {
	if r := cosApprovalStr(ap.Payload, "reason"); r != "" {
		return r
	}
	return strings.TrimSpace(ap.Reason)
}

// cosPurgeBatchLabel 从 reason 里取「批次 x/y」（没有就空）。
func cosPurgeBatchLabel(ap cosApproval) string {
	r := cosPurgeReason(ap)
	if i := strings.Index(r, "批次 "); i >= 0 {
		tail := strings.TrimSpace(r[i:])
		if j := strings.IndexAny(tail, "·;；,"); j > 0 {
			tail = tail[:j]
		}
		return tail
	}
	return ""
}

func cosPurgeRequester(ap cosApproval) string {
	if v := cosApprovalStr(ap.Payload, "requested_by"); v != "" {
		return v
	}
	return strings.TrimSpace(ap.AgentID)
}

func cosPurgeTitles(ap cosApproval) string {
	if !cosIsPurgeApproval(ap) {
		return ""
	}
	parts := []string{"清理待删除快照"}
	if n := cosPurgeCount(ap); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 条", n))
	}
	if b := cosPurgeBatchLabel(ap); b != "" {
		parts = append(parts, b)
	}
	return strings.Join(parts, " · ")
}

// cosPurgeJsonIDs 调试/测试用：把 []string 变成 JSON（保持顺序）。
func cosPurgeJSON(ids []string) string {
	b, _ := json.Marshal(ids)
	return string(b)
}

// ---- 详情视图 ----

// cosApprPurgeDetail pending 清理审批的明细：对象类型 / 数量 / 申请人 / 理由 / 影响范围 / 关联单号（可展开全部）。
func (a *App) cosApprPurgeDetail(c *ui.Context, s *cosPanel, p *theme.Palette, ap cosApproval) {
	a.cosMembersEnsure(s)
	ids := cosPurgeIDs(ap)
	reason := cosPurgeReason(ap)
	req := cosPurgeRequester(ap)
	cosApprLine(c, p, "对象类型", "订单快照（order · 清理候选 delete_candidate）· 数据源 "+orDash(cosPurgePlugin(ap)))
	cosApprLine(c, p, "数量", fmt.Sprintf("%d 条（明细单号 %d 个）", cosPurgeCount(ap), len(ids)))
	cosApprLine(c, p, "申请人", orDash(cosMemberLabel(req)))
	cosApprLine(c, p, "理由", orDash(reason))
	cosApprLine(c, p, "影响范围", fmt.Sprintf(
		"批准后物理删除这 %d 条 delete_candidate 快照；删前整行快照写 event_log（可按留痕恢复）；任一单号不存在/非删除候选 → 整单 409 拒绝、不删。", len(ids)))
	cosApprLine(c, p, "提出 / 过期", orDash(cosApprTime(ap.RequestedAt))+" / "+orDash(cosApprTime(ap.ExpiresAt)))
	if req != "" {
		cosApprLine(c, p, "申请人 ID", req)
	}
	if len(ids) == 0 {
		ui.Text(c, "关联单号：无（payload 缺 external_ids）").FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 12).Wrap()
		return
	}
	allKey := "purge-all-" + ap.ID
	all := cosapprUI().expanded[allKey]
	n := 24
	if all {
		n = len(ids)
	}
	if n > len(ids) {
		n = len(ids)
	}
	ui.Text(c, fmt.Sprintf("关联单号（%d / %d）：", n, len(ids))).FontSize(textXs).TextColor(p.MutedForeground).
		Margin(4, 0, 0, 12).MaxLines(1)
	ui.Text(c, strings.Join(ids[:n], "、")).FontSize(textXs).TextColor(p.Foreground).LineHeight(lhXs).Wrap()
	if len(ids) > 24 {
		lbl := fmt.Sprintf("展开全部 %d 条 ▾", len(ids))
		if all {
			lbl = "收起 ▴"
		}
		b := ui.ButtonBase(c.Key(s.key(allKey))).Shrink(0).Margin(3, 0, 0, 12)
		b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
		if b.Clicked() {
			ast := cosapprUI()
			if ast.expanded[allKey] {
				delete(ast.expanded, allKey)
			} else {
				ast.expanded[allKey] = true
			}
		}
	}
}
