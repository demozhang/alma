package app

// 第3项（部分）：页面对象上下文（2026-12-31 第3批）。
//
// 工作台当前选中的真实收件箱事项 → ChatIn.context 白名单字段（entity_type/entity_id/title，
// 后端 _ui_context_note 已接收并写进提示词）。只辅助模型理解“这单/这件事”；不改工具权限、
// 审批或口径，后端仍要求模型用只读工具核实。没有真实选中项时不猜、不带。

import "strings"

// cosWBSelectedContext 返回当前选中事项的上下文；ID 对应不到真实收件箱项时返回 nil。
func cosWBSelectedContext(wi *cosWorkInboxState, wb *cosWBState) map[string]any {
	if wi == nil || wi.data == nil || wb == nil {
		return nil
	}
	id := strings.TrimSpace(wb.selectedID)
	if id == "" {
		return nil
	}
	for _, it := range wi.data.Items {
		if strings.TrimSpace(it.ID) != id {
			continue
		}
		typ := strings.TrimSpace(it.ObjectType)
		if typ == "" {
			switch it.Kind {
			case "card":
				typ = "confirmation_card"
			case "flow":
				typ = "workflow"
			case "delegation":
				typ = "delegation"
			case "agent_improvement":
				typ = "agent_improvement"
			}
		}
		eid := strings.TrimSpace(it.OrderNo)
		if eid == "" {
			eid = strings.TrimSpace(it.ObjectID)
		}
		if eid == "" {
			eid = strings.TrimSpace(it.Subject)
		}
		if eid == "" {
			eid = strings.TrimSpace(it.RefID)
		}
		if typ == "" || eid == "" {
			return nil
		}
		out := map[string]any{"entity_type": typ, "entity_id": eid}
		if t := strings.TrimSpace(it.Title); t != "" {
			out["title"] = cosChatStreamClip(t, 80)
		}
		return out
	}
	return nil
}
