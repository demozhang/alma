package app

// 委托详情/回执（P0-1 第四增量）：卡内「看详情」展开内嵌证据面板，不跳页；「下一步建议 ▾」复用
// 既有规则处理口径（cosWorkRuleHint / 00-facts §3）。只读：GET /v1/tenants/{t}/delegations/{id}
//   → {delegation:{...D1 字段}, receipt:{delegation_id,delegation_status,receipt:{result,process,
//        evidence,pending_items,readback,final_state}} | null}
// 无权/失败如实显示「不在查询范围」或错误文本；不编内容。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosDelegationReceipt struct {
	ID           string         `json:"id"`
	DelegationID string         `json:"delegation_id"`
	Result       map[string]any `json:"result"`
	Process      map[string]any `json:"process"`
	Evidence     []any          `json:"evidence"`
	PendingItems []any          `json:"pending_items"`
	Readback     map[string]any `json:"readback"`
	FinalState   string         `json:"final_state"`
	CreatedAt    string         `json:"created_at"`
}

type cosDelegationReceiptWrap struct {
	DelegationID     string               `json:"delegation_id"`
	DelegationStatus string               `json:"delegation_status"`
	Receipt          cosDelegationReceipt `json:"receipt"`
}

type cosDelegationDetailResp struct {
	Delegation cosDelegation             `json:"delegation"`
	Receipt    *cosDelegationReceiptWrap `json:"receipt"`
}

// cosDelegationDetail 拉单条委托 + 回执（只读）。
func (c *cosClient) cosDelegationDetail(id string) (*cosDelegationDetailResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/delegations/%s", tenant, id), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "委托不存在或当前账号不可见")
		}
		return nil, cosErrf(resp.StatusCode, "委托详情拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosDelegationDetailResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosDelegationDetailToggle 点「看详情」：展开/收起；首次展开时懒加载详情（失败只影响该卡）。
func (a *App) cosDelegationDetailToggle(s *cosPanel, id string) {
	st := cosWorkbenchGet()
	if st.detailOpen[id] {
		delete(st.detailOpen, id)
		return
	}
	st.detailOpen[id] = true
	if st.details[id] != nil || st.detailLoading[id] || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st.detailLoading[id] = true
	delete(st.detailErr, id)
	client := s.client
	go func() {
		d, err := client.cosDelegationDetail(id)
		a.cosMutateState(s, func() {
			delete(st.detailLoading, id)
			if err != nil {
				st.detailErr[id] = err.Error()
				return
			}
			st.details[id] = d
			delete(st.detailErr, id)
		})
	}()
}

// cosDelegationHintToggle 点「下一步建议 ▾」：展开/收起规则口径（文本来自既有 cosWorkRuleHint）。
func (a *App) cosDelegationHintToggle(id string) {
	st := cosWorkbenchGet()
	if st.hintOpen[id] {
		delete(st.hintOpen, id)
		return
	}
	st.hintOpen[id] = true
}

func cosDelegationJSONText(v any) string {
	if v == nil {
		return "—"
	}
	if m, ok := v.(map[string]any); ok && len(m) == 0 {
		return "—"
	}
	if arr, ok := v.([]any); ok && len(arr) == 0 {
		return "—"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func cosDelegationStrings(v any) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			parts = append(parts, s)
		} else {
			parts = append(parts, cosDelegationJSONText(it))
		}
	}
	return strings.Join(parts, "；")
}

func cosDelegationVersionList(v any) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			parts = append(parts, cosDelegationJSONText(it))
			continue
		}
		id, _ := m["id"].(string)
		ver, _ := m["version"].(string)
		if id == "" {
			parts = append(parts, cosDelegationJSONText(m))
			continue
		}
		if ver != "" {
			parts = append(parts, id+"@"+ver)
		} else {
			parts = append(parts, id)
		}
	}
	return strings.Join(parts, "；")
}

// cosRoleHomeDelegationHint 卡底「下一步建议 ▾」展开文本：规则处理口径（真实）+ 当前等什么。
func (a *App) cosRoleHomeDelegationHint(c *ui.Context, p *theme.Palette, dg cosDelegation) {
	hint := cosWorkRuleHint(dg.RuleID)
	if hint == "" {
		ui.Text(c, "下一步建议：该规则暂无处理口径（不编）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		return
	}
	extra := ""
	if strings.TrimSpace(dg.WaitingReason) != "" {
		suffix := "（推断）"
		if !dg.WaitingInferred {
			suffix = ""
		}
		extra = " · 当前" + dg.WaitingReason + suffix
	}
	ui.Text(c, "下一步建议："+hint+extra).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
}

// cosRoleHomeDelegationDetail 卡内嵌详情面板：D1 字段 + 回执两面（收面/过程面）+ 看订单。
func (a *App) cosRoleHomeDelegationDetail(c *ui.Context, s *cosPanel, p *theme.Palette, dg cosDelegation) {
	st := cosWorkbenchGet()
	if st.detailErr[dg.ID] != "" {
		ui.Text(c, "详情加载失败："+st.detailErr[dg.ID]).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	d := st.details[dg.ID]
	if d == nil {
		if st.detailLoading[dg.ID] {
			ui.Text(c, "详情加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		return
	}
	det := d.Delegation
	if det.ID == "" {
		det = dg
	}
	ui.Column(c).FillWidth().Padding(6, 8).Margin(4, 0, 0, 0).Radius(radiusSm).
		Background(p.Muted.Alpha(0.25)).Border(1, p.Border.Alpha(0.6)).Children(func() {
		ui.Text(c, "委托详情 · "+dg.ID).FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		if strings.TrimSpace(det.Goal) != "" {
			ui.Text(c, "目标："+det.Goal).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		if strings.TrimSpace(det.SuccessCriteria) != "" {
			ui.Text(c, "成功判据："+det.SuccessCriteria).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Text(c, "约束："+cosDelegationJSONText(det.Constraints)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Text(c, "资源引用："+cosDelegationJSONText(det.Resources)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if strings.TrimSpace(dg.CapabilityID) != "" {
			ui.Text(c, "能力："+dg.CapabilityID+" · 参数 "+cosDelegationJSONText(det.Params)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if d.Receipt == nil {
			ui.Text(c, "回执：尚未交回执（催办不代替回执；智能服务接手后回传）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		} else {
			rc := d.Receipt.Receipt
			res := rc.Result
			ui.Text(c, "回执（最终态："+orDash(rc.FinalState)+"）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0)
			if v, ok := res["conclusion"].(string); ok && strings.TrimSpace(v) != "" {
				ui.Text(c, "结论："+v).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			}
			ui.Text(c, "建议动作："+cosDelegationStrings(res["suggested_actions"])).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if cc, ok := res["confirmation_card"]; ok && cosDelegationJSONText(cc) != "—" {
				ui.Text(c, "待确认卡："+cosDelegationJSONText(cc)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			proc := rc.Process
			ui.Text(c, "过程：能力 "+cosDelegationVersionList(proc["capabilities"])+
				" · 查了 "+cosDelegationJSONText(proc["data_queried"])+
				" · 命中规则 "+cosDelegationVersionList(proc["rules_hit"])).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "置信度 "+cosDelegationJSONText(proc["confidence"])+" · 未答上 "+cosDelegationStrings(proc["unanswered"])).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "证据："+cosDelegationJSONText(rc.Evidence)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "待确认项："+cosDelegationJSONText(rc.PendingItems)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "回读方式："+cosDelegationJSONText(rc.Readback)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if strings.TrimSpace(dg.ObjectID) != "" {
			ui.Button(c.Key(s.key("rh-deleg-detail-order-"+dg.ID)), "看订单").Shrink(0).Margin(4, 0, 0, 0).OnClick(func() {
				a.cosOpenOrderByNo(s, dg.ObjectID)
			})
		}
	})
}
