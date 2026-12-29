package app

// 工作流程管理 / Builder-lite 原生页（2026-12-29 P1，批7）：
//   GET  /slack/workflows                     → 当前生效工作流程（EventLog 快照）
//   POST /slack/workflows/change-requests     → 恒生成 pending 审批（批准前不生效）
// 保存必须走变更审批（最多 100 条、≤200KB）；前端提供 JSON 数组编辑（Builder-lite）、
// 新增空白模板、校验与二次确认；审批通过/驳回在审批中心完成。viewer 只读。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecWorkflows = "workflows"

type cosWorkflowsResp struct {
	Items     []map[string]any `json:"items"`
	Count     int              `json:"count"`
	UpdatedAt string           `json:"updated_at"`
}

type cosWorkflowChangeResp struct {
	OK          bool   `json:"ok"`
	ApprovalID  string `json:"approval_id"`
	Status      string `json:"status"`
	Action      string `json:"action"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	BaselineSeq int    `json:"baseline_seq"`
	Message     string `json:"message"`
}

type cosWorkflowsState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosWorkflowsResp
	draft    string
	editing  bool
	busy     string
	confirm  bool
	note     string
	actErr   string
	change   *cosWorkflowChangeResp
}

var cosWorkflowsSt *cosWorkflowsState

func cosWorkflowsGetState() *cosWorkflowsState {
	if cosWorkflowsSt == nil {
		cosWorkflowsSt = &cosWorkflowsState{}
	}
	return cosWorkflowsSt
}

func (c *cosClient) cosWorkflowsFor(tenant string) (*cosWorkflowsResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/slack/workflows")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosWorkflowsResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosWorkflowChangeRequestFor(tenant string, workflows []map[string]any) (*cosWorkflowChangeResp, error) {
	var out cosWorkflowChangeResp
	if err := c.cosPluginPostJSONFor(tenant, "/slack/workflows/change-requests", map[string]any{"workflows": workflows}, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数 ----

func cosWorkflowsPretty(items []map[string]any) string {
	if items == nil {
		items = []map[string]any{}
	}
	raw, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func cosWorkflowsParseDraft(text string) ([]map[string]any, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, fmt.Errorf("工作流程内容不能为空（至少保留一个工作流）")
	}
	var raw []any
	if err := json.Unmarshal([]byte(t), &raw); err != nil {
		return nil, fmt.Errorf("不是合法的 JSON 内容，请检查括号、引号与逗号")
	}
	if len(raw) > 100 {
		return nil, fmt.Errorf("最多保存 100 个工作流（当前 %d）", len(raw))
	}
	out := make([]map[string]any, 0, len(raw))
	for i, it := range raw {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("第 %d 项不是 JSON 对象", i+1)
		}
		out = append(out, m)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("内容格式无法保存，请检查后重试")
	}
	if len(encoded) > 200000 {
		return nil, fmt.Errorf("工作流程内容超过 200KB 上限（当前 %d 字节）", len(encoded))
	}
	return out, nil
}

func cosWorkflowLabel(m map[string]any, idx int) string {
	if s := strings.TrimSpace(fmt.Sprint(m["name"])); s != "" && s != "<nil>" {
		return s
	}
	if s := strings.TrimSpace(fmt.Sprint(m["id"])); s != "" && s != "<nil>" {
		return s
	}
	return fmt.Sprintf("工作流 #%d", idx+1)
}

// cosWorkflowMetaLines 抽取可读的流程元信息（trigger/enabled/validation/节点数等），
// 避免把整个工作流 JSON 原始串直接铺在列表卡片上；完整 JSON 仍在编辑区查看/编辑。
func cosWorkflowMetaLines(m map[string]any) []string {
	out := []string{}
	add := func(label string, v any, max int) {
		if v == nil {
			return
		}
		var text string
		switch x := v.(type) {
		case string:
			text = strings.TrimSpace(x)
			if t := cosHumanTerm(text); t != "" {
				text = t
			} else {
				text = cosHumanWorkbenchText(text)
			}
		case bool:
			text = cosHumanBool(x)
		default:
			text = cosHumanWorkbenchText(cosHumanValue(v))
		}
		if text == "" || text == "<nil>" || text == "暂无" {
			return
		}
		if max > 0 && len([]rune(text)) > max {
			text = string([]rune(text)[:max]) + "…"
		}
		out = append(out, label+"："+text)
	}
	add("描述", m["description"], 80)
	add("触发方式", m["trigger"], 120)
	add("触发类型", m["trigger_type"], 60)
	add("是否启用", m["enabled"], 0)
	add("状态", m["status"], 0)
	add("校验结果", m["validation"], 120)
	if v, ok := m["valid"]; ok {
		add("是否有效", v, 0)
	}
	if v, ok := m["nodes"].([]any); ok {
		out = append(out, fmt.Sprintf("节点数量：%d", len(v)))
	}
	for _, tk := range []struct{ key, label string }{{"created_at", "创建时间"}, {"updated_at", "更新时间"}} {
		if v, ok := m[tk.key]; ok && v != nil {
			if txt := cosHumanKeyValueText(tk.key, v); txt != "" && txt != "暂无" {
				out = append(out, tk.label+"："+txt)
			}
		}
	}
	return out
}

func cosWorkflowSummaryLine(m map[string]any) string {
	parts := make([]string, 0, 5)
	if id := strings.TrimSpace(fmt.Sprint(m["id"])); id != "" && id != "<nil>" {
		parts = append(parts, "编号 "+id)
	}
	if v, ok := m["steps"]; ok {
		if arr, ok := v.([]any); ok {
			parts = append(parts, fmt.Sprintf("步骤 %d 个", len(arr)))
		}
	}
	if s := strings.TrimSpace(fmt.Sprint(m["description"])); s != "" && s != "<nil>" {
		parts = append(parts, cosHumanWorkbenchText(s))
	}
	return strings.Join(parts, " · ")
}

func cosWorkflowBlankTemplate() map[string]any {
	return map[string]any{
		"id": "wf-new", "name": "新工作流", "description": "", "steps": []any{},
	}
}

// ---- 状态/动作 ----

func (a *App) cosWorkflowsEnsure(s *cosPanel) {
	st := cosWorkflowsGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosWorkflowsFetch(s)
}

func (a *App) cosWorkflowsFetch(s *cosPanel) {
	st := cosWorkflowsGetState()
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
		d, err := cosFetchRetry2(func() (*cosWorkflowsResp, error) { return s.client.cosWorkflowsFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			changed := st.tenant != cur
			st.tenant, st.data, st.err = cur, d, ""
			if changed {
				st.editing, st.busy, st.confirm, st.note, st.actErr, st.change = false, "", false, "", "", nil
				st.draft = cosWorkflowsPretty(d.Items)
			}
		})
	}()
}

func (a *App) cosWorkflowsOpenEditor(s *cosPanel) {
	st := cosWorkflowsGetState()
	if st.data == nil {
		return
	}
	st.draft = cosWorkflowsPretty(st.data.Items)
	st.editing, st.confirm, st.actErr, st.note, st.change = true, false, "", "", nil
}

func (a *App) cosWorkflowsAddTemplate(s *cosPanel) {
	st := cosWorkflowsGetState()
	items, err := cosWorkflowsParseDraft(st.draft)
	if err != nil {
		st.actErr, st.note = err.Error(), ""
		return
	}
	items = append(items, cosWorkflowBlankTemplate())
	st.draft = cosWorkflowsPretty(items)
	st.actErr = ""
}

func (a *App) cosWorkflowsSubmit(s *cosPanel) {
	st := cosWorkflowsGetState()
	if st.busy != "" {
		return
	}
	items, err := cosWorkflowsParseDraft(st.draft)
	if err != nil {
		st.actErr, st.note = err.Error(), ""
		return
	}
	st.confirm, st.actErr, st.note, st.busy = false, "", "", "submit"
	cur, _ := s.client.tenantInfo()
	go func() {
		resp, err := s.client.cosWorkflowChangeRequestFor(cur, items)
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
				st.actErr = "提交工作流程变更审批失败：" + err.Error()
				return
			}
			st.change = resp
			st.note = "已提交工作流程变更审批（待审批；批准前不生效）"
			st.editing = false
			st.draft = cosWorkflowsPretty(items)
		})
	}()
}

func (a *App) cosWorkflowsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWorkflowsGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosWorkflowsFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("wf-retry")).Shrink(0).OnClick(func() { a.cosWorkflowsFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-workflows")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("工作流程 · %d 条（保存走变更审批，批准前不生效）", st.data.Count)).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("wf-refresh")).Shrink(0).OnClick(func() { a.cosWorkflowsFetch(s) })
			if canWrite && !st.editing {
				ui.Button(c, "高级编辑（JSON）").Key(s.key("wf-edit")).Shrink(0).OnClick(func() { a.cosWorkflowsOpenEditor(s) })
			}
		})
		ui.Text(c, "保存必须经审批（最多 100 条、单份不超过 200KB）；只读角色仅查看；在审批中心批准后生效并自动回读。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 4, 6).Wrap()
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "wf-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		if st.change != nil {
			ui.Column(c.Key("cos-wf-change")).FillWidth().Padding(8).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Text(c, "变更审批："+st.change.ApprovalID+" · 状态 "+cosHumanStatus(st.change.Status)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
				if st.change.Title != "" {
					ui.Text(c, cosHumanWorkbenchText(st.change.Title)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				if st.change.Message != "" {
					ui.Text(c, cosHumanWorkbenchText(st.change.Message)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				if st.change.BaselineSeq > 0 {
					ui.Text(c, fmt.Sprintf("变更基线版本 %d", st.change.BaselineSeq)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}
			})
		}
		if canWrite && st.editing {
			ui.Column(c.Key("cos-wf-editor")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "工作流程列表（高级编辑；保存前需审批）").FontSize(textXs).FontWeight(600).
						TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
					ui.Button(c, "＋空白工作流").Key(s.key("wf-add-blank")).Shrink(0).OnClick(func() { a.cosWorkflowsAddTemplate(s) })
					ui.Button(c, "收起").Key(s.key("wf-edit-close")).Shrink(0).OnClick(func() { st.editing, st.confirm = false, false; st.actErr = "" })
				})
				ui.TextAreaBase(c.Key(s.key("wf-json")), &st.draft).Lines(8, 22).MinHeight(200).FillWidth().Margin(4, 0, 0, 0)
				ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					if st.busy == "submit" {
						ui.Text(c, "提交审批中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
					} else if st.confirm {
						ui.Text(c, "确认提交工作流程变更审批？批准前不生效；若期间有人改动，会提示冲突并拒绝。").
							FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
						ui.Button(c, "取消").Key(s.key("wf-submit-cancel")).Shrink(0).OnClick(func() { st.confirm = false })
						ui.Button(c, "确认提交审批").Key(s.key("wf-submit-ok")).Shrink(0).OnClick(func() { a.cosWorkflowsSubmit(s) })
					} else {
						ui.Box(c).Grow(1)
						ui.Button(c, "重置为当前生效").Key(s.key("wf-reset")).Shrink(0).OnClick(func() {
							st.draft = cosWorkflowsPretty(st.data.Items)
							st.actErr, st.confirm = "", false
						})
						ui.Button(c, "提交变更审批").Key(s.key("wf-submit")).Shrink(0).OnClick(func() {
							items, err := cosWorkflowsParseDraft(st.draft)
							if err != nil {
								st.actErr, st.note = err.Error(), ""
								return
							}
							if st.data != nil && len(items) == len(st.data.Items) {
								a1, _ := json.Marshal(items)
								a2, _ := json.Marshal(st.data.Items)
								if string(a1) == string(a2) {
									st.actErr, st.note = "工作流程没有变化，未生成审批。", ""
									return
								}
							}
							st.actErr, st.note, st.confirm = "", "", true
						})
					}
				})
			})
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(st.data.Items) == 0 {
					cosEmptyLine(c, p, "还没有配置工作流程（可点「＋空白工作流」后提交审批）。")
					return
				}
				for i, wf := range st.data.Items {
					ui.Column(c.Key(fmt.Sprintf("cos-wf-%d", i))).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
						ui.Text(c, cosWorkflowLabel(wf, i)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
						if line := cosWorkflowSummaryLine(wf); line != "" {
							ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						}
						if metas := cosWorkflowMetaLines(wf); len(metas) > 0 {
							ui.Text(c, strings.Join(metas, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
						}
						cosHumanTechFold(c, p, fmt.Sprintf("wf-raw-%d", i), cosHumanJSON(wf))
					})
				}
			})
		})
	})
}
