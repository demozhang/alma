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
	// 只读实时校验（现在能不能批）：按 object_type 核对 仍 delete_candidate / 缺失 / 非候选。
	a.cosCleanupCheckEnsure(s, ap)
	chk := cosCleanupCheckGet(ap.ID)
	var chkData *cosCleanupCheck
	if chk == nil || (chk.loading && chk.data == nil && chk.err == "") {
		ui.Text(c, "实时校验中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 12)
	} else if chk.err != "" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 12).Children(func() {
			ui.Text(c, "实时校验失败："+chk.err).FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).Wrap()
			rb := ui.ButtonBase(c.Key(s.key("purge-chk-retry-" + ap.ID))).Shrink(0).Label("重试")
			rb.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.Primary) })
			if rb.Clicked() {
				delete(cosCleanupCheckCache, ap.ID)
			}
		})
	} else if chk.data != nil {
		chkData = chk.data
		cosApprLine(c, p, "实时校验", chk.data.Summary)
		if len(chk.data.MissingSample) > 0 {
			ui.Text(c, "缺失样例："+strings.Join(chk.data.MissingSample, "、")).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 12).Wrap()
		}
		if len(chk.data.NonCandidateSample) > 0 {
			ui.Text(c, "非删除候选样例："+strings.Join(chk.data.NonCandidateSample, "、")).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 12).Wrap()
		}
	}
	// 复制明细（给评审/群聊贴）：标题/审批号/对象类型/数量/申请人/理由/影响范围/实时校验/全部关联单号。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(2, 0, 0, 12).Children(func() {
		cp := ui.ButtonBase(c.Key(s.key("purge-copy-" + ap.ID))).Shrink(0).Label("复制明细")
		cp.Children(func() { ui.Text(c, "复制明细").FontSize(textXs).TextColor(p.Primary) })
		if cp.Clicked() {
			c.WriteClipboard(cosPurgeCopyText(ap, chkData))
			s.note = "已复制清理明细（含全部关联单号）"
		}
		ui.Text(c, "含全部关联单号，可直接贴给评审").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 6, 0, 0)
	})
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

// ---- 清理审批只读实时校验（2026-12-28 完善：详情直接显示「现在能不能批」）----
// GET /v1/tenants/{t}/approvals/{id}/cleanup-check
//   → {kind, object_type, checked_at, total, still_delete_candidate, missing_count,
//      non_candidate_count, missing_sample, non_candidate_sample, actionable, summary}
// 与执行器同口径（按 object_type 过滤；旧待审批单缺 object_type 默认 order）。

type cosCleanupCheck struct {
	Kind                 string   `json:"kind"`
	ObjectType           string   `json:"object_type"`
	CheckedAt            string   `json:"checked_at"`
	Total                int      `json:"total"`
	StillDeleteCandidate int      `json:"still_delete_candidate"`
	MissingCount         int      `json:"missing_count"`
	NonCandidateCount    int      `json:"non_candidate_count"`
	MissingSample        []string `json:"missing_sample"`
	NonCandidateSample   []string `json:"non_candidate_sample"`
	Actionable           bool     `json:"actionable"`
	Summary              string   `json:"summary"`
}

type cosCleanupCheckEntry struct {
	loading bool
	err     string
	data    *cosCleanupCheck
}

var cosCleanupCheckCache = map[string]*cosCleanupCheckEntry{}

func (c *cosClient) cleanupCheck(approvalID string) (*cosCleanupCheck, error) {
	var out cosCleanupCheck
	if err := c.opsGet("/approvals/"+approvalID+"/cleanup-check", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosCleanupCheckEnsure 拉一张清理审批的实时校验（按审批 id 缓存；同 id 只拉一次，失败可手动重试）。
func (a *App) cosCleanupCheckEnsure(s *cosPanel, ap cosApproval) {
	if s == nil || s.client == nil || !cosIsPurgeApproval(ap) || ap.ID == "" {
		return
	}
	if e := cosCleanupCheckCache[ap.ID]; e != nil && (e.loading || e.data != nil || e.err != "") {
		return
	}
	ent := &cosCleanupCheckEntry{loading: true}
	cosCleanupCheckCache[ap.ID] = ent
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		data, err := c.cleanupCheck(ap.ID)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			ent.loading = false
			if err != nil {
				ent.err = err.Error()
				return
			}
			ent.data = data
		})
	}()
}

func cosCleanupCheckGet(id string) *cosCleanupCheckEntry {
	if cosCleanupCheckCache == nil {
		return nil
	}
	return cosCleanupCheckCache[id]
}

// cosPurgeCopyText 清理审批明细的纯文本（「复制明细」按钮用；含全部关联单号与实时校验）。
// 纯函数，测试靶；缺字段略过不编。
func cosPurgeCopyText(ap cosApproval, chk *cosCleanupCheck) string {
	var b strings.Builder
	title := cosPurgeTitles(ap)
	if title == "" {
		title = "清理待删除快照"
	}
	b.WriteString(title + "\n")
	b.WriteString("审批号：" + ap.ID + "\n")
	b.WriteString("对象类型：订单快照（order · 清理候选 delete_candidate）· 数据源 " + orDash(cosPurgePlugin(ap)) + "\n")
	ids := cosPurgeIDs(ap)
	b.WriteString(fmt.Sprintf("数量：%d 条（明细单号 %d 个）\n", cosPurgeCount(ap), len(ids)))
	req := cosPurgeRequester(ap)
	if req != "" {
		b.WriteString("申请人：" + cosMemberLabel(req) + "（" + req + "）\n")
	}
	if r := cosPurgeReason(ap); r != "" {
		b.WriteString("理由：" + r + "\n")
	}
	if t := strings.TrimSpace(ap.RequestedAt); t != "" || strings.TrimSpace(ap.ExpiresAt) != "" {
		b.WriteString("提出 / 过期：" + orDash(cosApprTime(ap.RequestedAt)) + " / " + orDash(cosApprTime(ap.ExpiresAt)) + "\n")
	}
	b.WriteString(fmt.Sprintf("影响范围：批准后物理删除这 %d 条 delete_candidate 快照；删前整行快照写 event_log（可按留痕恢复）；任一单号不存在/非删除候选 → 整单 409 拒绝、不删。\n", len(ids)))
	if chk != nil && strings.TrimSpace(chk.Summary) != "" {
		b.WriteString("实时校验：" + chk.Summary + "\n")
	}
	if len(ids) > 0 {
		b.WriteString(fmt.Sprintf("关联单号（%d）：%s", len(ids), strings.Join(ids, "、")))
	}
	return strings.TrimSpace(b.String())
}
