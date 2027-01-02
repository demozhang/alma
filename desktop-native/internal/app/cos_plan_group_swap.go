package app

// 排布 · 整组换车（P2，批4/7）：无人员工平台意图 platform.group_swap。
//   POST /agent-intents/preview {type:"platform.group_swap", params:{day,old_vehicle,new_vehicle,allow_conflict,source}}
//   POST /agent-intents         {type, params, idempotency_key?, requested_by?}
// 预览只读；提交只建 pending Approval，批准后才调平台 by-car 写口并回读验证。
// 提交门槛 require_card_writer（owner/ops）；无人车租户专属（盛包 403 403）。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosGroupSwapPreview struct {
	IntentType string         `json:"intent_type"`
	DryRun     bool           `json:"dry_run"`
	Eligible   bool           `json:"eligible"`
	Params     map[string]any `json:"params"`
	Summary    map[string]any `json:"summary"`
	Preview    map[string]any `json:"preview"`
	Warnings   []string       `json:"warnings"`
	Note       string         `json:"note"`
}

type cosGroupSwapSubmitResp struct {
	IntentType       string         `json:"intent_type"`
	ApprovalID       string         `json:"approval_id"`
	Status           string         `json:"status"`
	IdempotencyKey   string         `json:"idempotency_key"`
	IdempotentReplay bool           `json:"idempotent_replay"`
	Summary          map[string]any `json:"summary"`
	Message          string         `json:"message"`
	HumanModified    bool           `json:"human_modified"`
	RevisedFrom      string         `json:"revised_from"`
}

type cosGroupSwapState struct {
	open          bool
	day           string
	oldVehicle    string
	newVehicle    string
	allowConflict bool
	noteIdem      string
	busy          string
	confirm       bool
	preview       *cosGroupSwapPreview
	previewErr    string
	result        *cosGroupSwapSubmitResp
	submitErr     string
	note          string
}

var cosGroupSwapSt *cosGroupSwapState

func cosGroupSwapGetState() *cosGroupSwapState {
	if cosGroupSwapSt == nil {
		cosGroupSwapSt = &cosGroupSwapState{}
	}
	return cosGroupSwapSt
}

func cosGroupSwapParams(day, oldV, newV string, allow bool) (map[string]any, error) {
	d := strings.TrimSpace(day)
	o := strings.TrimSpace(oldV)
	n := strings.TrimSpace(newV)
	if len(d) != 10 {
		return nil, fmt.Errorf("day 需 YYYY-MM-DD")
	}
	if o == "" || n == "" {
		return nil, fmt.Errorf("旧车与新车 vehicle_code 均必填")
	}
	if o == n {
		return nil, fmt.Errorf("旧车与新车相同，无需换车")
	}
	return map[string]any{"day": d, "old_vehicle": o, "new_vehicle": n, "allow_conflict": allow, "source": "ui"}, nil
}

func (c *cosClient) cosGroupSwapPreviewFor(tenant string, params map[string]any) (*cosGroupSwapPreview, error) {
	var out cosGroupSwapPreview
	if err := c.cosPluginPostJSONFor(tenant, "/agent-intents/preview", map[string]any{
		"type": "platform.group_swap", "params": params,
	}, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosGroupSwapSubmitFor(tenant string, params map[string]any, idem string) (*cosGroupSwapSubmitResp, error) {
	body := map[string]any{"type": "platform.group_swap", "params": params, "requested_by": "console"}
	if strings.TrimSpace(idem) != "" {
		body["idempotency_key"] = strings.TrimSpace(idem)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var out cosGroupSwapSubmitResp
	if err := c.cosJSONDoFor(tenant, "POST", "/agent-intents", raw, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosGroupSwapApprovalStatusText 审批/动作状态中文（与源平台任务状态分开；
// pending → 待审批，不把审批状态写成任务状态）。复用全仓决策状态词典。
func cosGroupSwapApprovalStatusText(st string) string {
	return cosHumanDecisionStatusLabel(st)
}

// cosGroupSwapResultLine 提交结果行：明确写「审批状态/审批号」，不露 status= 英文枚举。
func cosGroupSwapResultLine(res *cosGroupSwapSubmitResp) string {
	if res == nil {
		return ""
	}
	line := fmt.Sprintf("审批提交结果：审批状态=%s · 审批号=%s",
		cosGroupSwapApprovalStatusText(res.Status), orDash(res.ApprovalID))
	if res.IdempotentReplay {
		line += " · 幂等重放"
	}
	if res.HumanModified {
		line += " · 人工修改"
	}
	if res.RevisedFrom != "" {
		line += " · 原审批 " + res.RevisedFrom
	}
	return line
}

func cosGroupSwapSummaryLine(pv *cosGroupSwapPreview) string {
	if pv == nil || len(pv.Summary) == 0 {
		return ""
	}
	parts := []string{}
	add := func(k, label string) {
		if v, ok := pv.Summary[k]; ok && v != nil {
			if f, ok := v.(float64); ok {
				if f == float64(int64(f)) {
					parts = append(parts, fmt.Sprintf("%s=%d", label, int64(f)))
				} else {
					parts = append(parts, fmt.Sprintf("%s=%v", label, f))
				}
			} else if b, ok := v.(bool); ok {
				parts = append(parts, fmt.Sprintf("%s=%v", label, b))
			} else if arr, ok := v.([]any); ok {
				vals := make([]string, 0, len(arr))
				for _, x := range arr {
					vals = append(vals, fmt.Sprint(x))
				}
				parts = append(parts, label+"="+strings.Join(vals, ","))
			} else {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					if k == "new_vehicle_status" {
						s = cosVehiclePlatformStatusText(s)
					}
					parts = append(parts, label+"="+s)
				}
			}
		}
	}
	add("old_vehicle", "旧车")
	add("new_vehicle", "新车")
	add("old_vehicle_plate", "旧车牌")
	add("new_vehicle_plate", "新车牌")
	add("new_vehicle_status", "新车状态")
	add("battery_pct", "电量")
	add("conflict_count", "冲突数")
	add("conflict_task_nos", "冲突任务")
	add("assign_gate", "配牌闸")
	add("billing_warn", "计费告警")
	return strings.Join(parts, " · ")
}

func (a *App) cosGroupSwapPreview(s *cosPanel) {
	st := cosGroupSwapGetState()
	if st.busy != "" {
		return
	}
	params, err := cosGroupSwapParams(st.day, st.oldVehicle, st.newVehicle, st.allowConflict)
	if err != nil {
		st.previewErr, st.note = err.Error(), ""
		return
	}
	st.previewErr, st.submitErr, st.note, st.confirm, st.result = "", "", "", false, nil
	cur, _ := s.client.tenantInfo()
	st.busy = "preview"
	go func() {
		pv, err := s.client.cosGroupSwapPreviewFor(cur, params)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.previewErr = "换车预览失败：" + err.Error()
				st.preview = nil
				return
			}
			st.preview, st.previewErr = pv, ""
		})
	}()
}

func (a *App) cosGroupSwapSubmit(s *cosPanel) {
	st := cosGroupSwapGetState()
	if st.busy != "" {
		return
	}
	params, err := cosGroupSwapParams(st.day, st.oldVehicle, st.newVehicle, st.allowConflict)
	if err != nil {
		st.submitErr, st.note = err.Error(), ""
		return
	}
	if st.preview == nil || !st.preview.Eligible {
		st.submitErr, st.note = "请先预览且仅当预览判定「可提交」时才能提交待审批", ""
		return
	}
	st.submitErr, st.note, st.confirm = "", "", false
	cur, _ := s.client.tenantInfo()
	st.busy = "submit"
	go func() {
		res, err := s.client.cosGroupSwapSubmitFor(cur, params, st.noteIdem)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.submitErr = "提交换车审批失败：" + err.Error()
				return
			}
			st.result = res
			if res != nil && res.Status == "pending" {
				if res.IdempotentReplay {
					st.note = "同一幂等键已有待审批，返回原审批 " + res.ApprovalID
				} else {
					st.note = "已提交整组换车待审批 " + res.ApprovalID + "（批准前不改平台任务）"
				}
			} else {
				st.note = "未创建审批（审批状态：" + cosGroupSwapApprovalStatusText(res.Status) + "）"
			}
		})
	}()
}

func (a *App) cosPlanGroupSwapSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosGroupSwapGetState()
	ui.Text(c, "整组换车（平台意图 platform.group_swap：预览 → 提交待审批）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(14, 0, 4, 0)
	ui.Text(c, "把旧车当天名下未发车任务整组换到新车：预览只读；提交只建「待审批」记录（审批状态，不是源平台任务状态），批准后才调平台 by-car 写口并回读验证。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 4).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.TextInput(c.Key(s.key("gsw-day")), &st.day).Width(110).Placeholder("day YYYY-MM-DD")
		ui.TextInput(c.Key(s.key("gsw-old")), &st.oldVehicle).Grow(1).MinWidth(0).Placeholder("旧车 vehicle_code")
		ui.TextInput(c.Key(s.key("gsw-new")), &st.newVehicle).Grow(1).MinWidth(0).Placeholder("新车 vehicle_code")
		ui.PopoverMenuButton(c, func() string {
			if st.allowConflict {
				return "允许冲突=true"
			}
			return "允许冲突=false"
		}(), func(m *ui.Menu) {
			if m.Item("允许冲突=true").Checked(st.allowConflict).Chosen() {
				st.allowConflict = true
				st.preview = nil
				st.confirm = false
			}
			if m.Item("允许冲突=false").Checked(!st.allowConflict).Chosen() {
				st.allowConflict = false
				st.preview = nil
				st.confirm = false
			}
		})
	})
	if st.day == "" {
		st.day = cosOpsToday()
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("gsw-idem")), &st.noteIdem).Grow(1).MinWidth(0).Placeholder("idempotency_key（可空）")
		if st.busy == "preview" {
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "预览换车").Key(s.key("gsw-preview")).Shrink(0).OnClick(func() { a.cosGroupSwapPreview(s) })
		}
	})
	if st.previewErr != "" {
		ui.Text(c, st.previewErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
	}
	if st.submitErr != "" {
		ui.Text(c, st.submitErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
	}
	if st.note != "" && st.previewErr == "" && st.submitErr == "" {
		ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
	}
	if pv := st.preview; pv != nil {
		ui.Column(c.Key("cos-gsw-preview")).FillWidth().Padding(9).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				b2s := func(b bool) string {
					if b {
						return "是"
					}
					return "否"
				}
				ui.Text(c, fmt.Sprintf("换车预览（审批前不动平台）· 可提交：%s · 预演：%s", b2s(pv.Eligible), b2s(pv.DryRun))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).Wrap()
				if pv.Eligible {
					g2Badge(c, "可提交", cosIndGreen(p), ui.Color{}, p.Border)
				} else {
					g2Badge(c, "不可提交", cvIndAmber(p), ui.Color{}, p.Border)
				}
			})
			if line := cosGroupSwapSummaryLine(pv); line != "" {
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			}
			if len(pv.Warnings) > 0 {
				ui.Text(c, "提示："+strings.Join(pv.Warnings, "；")).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
			}
			if pv.Note != "" {
				ui.Text(c, pv.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(pv.Preview) > 0 {
				ui.Text(c, "预览明细："+cosWLCompact(pv.Preview)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
			}
		})
	}
	if cosRoleCanManageConsole(s) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			if st.busy == "submit" {
				ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm {
				ui.Text(c, "确认提交整组换车待审批？批准前不改平台任务。").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("gsw-submit-cancel")).Shrink(0).OnClick(func() { st.confirm = false })
				ui.Button(c, "确认提交").Key(s.key("gsw-submit-ok")).Shrink(0).OnClick(func() { a.cosGroupSwapSubmit(s) })
			} else {
				ui.Button(c, "提交换车审批").Key(s.key("gsw-submit")).Shrink(0).OnClick(func() {
					if _, err := cosGroupSwapParams(st.day, st.oldVehicle, st.newVehicle, st.allowConflict); err != nil {
						st.submitErr, st.note = err.Error(), ""
						return
					}
					if st.preview == nil || !st.preview.Eligible {
						st.submitErr, st.note = "请先预览且仅当预览判定「可提交」时才能提交待审批", ""
						return
					}
					st.submitErr, st.note, st.confirm = "", "", true
				})
			}
		})
	} else {
		ui.Text(c, "viewer/只读：预览可看，提交换车审批需 owner/ops。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	}
	if res := st.result; res != nil {
		ui.Text(c, cosGroupSwapResultLine(res)).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if res.Message != "" {
			ui.Text(c, res.Message).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
}
