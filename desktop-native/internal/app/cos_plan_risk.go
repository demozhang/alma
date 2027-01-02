package app

// 排布页 · 任务风险详情与逐项处置（2027-01-02）。
//
// 处置链路与整组换车一致：Intent 只读预览（dry-run）→ 二次确认提交待审批 →
// 另一名 owner/ops 在审批中心批准后由服务端调平台写口并回读（不在这里直接写平台）。
// 未接写口的风险（计费模式、站点坐标、旧批批量清理、同车重复）只说明口径与人工核对，
// 不画假按钮。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPlanRiskPreview struct {
	IntentType string         `json:"intent_type"`
	DryRun     bool           `json:"dry_run"`
	Eligible   bool           `json:"eligible"`
	Summary    map[string]any `json:"summary"`
	Warnings   []string       `json:"warnings"`
	Note       string         `json:"note"`
}

type cosPlanRiskState struct {
	openTask    string
	action      string // assign | set | cancel
	newVehicle  string
	allowConf   bool
	reasonCode  string
	reasonNote  string
	preview     *cosPlanRiskPreview
	previewErr  string
	previewBusy bool
	confirm     bool
	submitBusy  bool
	submitErr   string
	approvalID  string
	note        string
}

var cosPlanRiskSt *cosPlanRiskState

func cosPlanRiskGet() *cosPlanRiskState {
	if cosPlanRiskSt == nil {
		cosPlanRiskSt = &cosPlanRiskState{}
	}
	return cosPlanRiskSt
}

// cosPlanRiskDay 处置动作使用的业务日（优先接口返回的 date，其次 day）。
func cosPlanRiskDay(d *cosPlanTasksResp) string {
	if d == nil {
		return ""
	}
	if v := strings.TrimSpace(d.Date); v != "" {
		return v
	}
	return strings.TrimSpace(d.Day)
}

func cosPlanRiskIntentType(action string) string {
	switch strings.TrimSpace(action) {
	case "assign":
		return "platform.task.assign_day"
	case "set":
		return "platform.task.set_vehicle"
	case "cancel":
		return "platform.task.cancel"
	}
	return ""
}

// cosPlanRiskParams 组出对应 Intent 的参数（day 必须 YYYY-MM-DD）。
func cosPlanRiskParams(st *cosPlanRiskState, day string) (map[string]any, error) {
	day = strings.TrimSpace(day)
	if len(day) != 10 {
		return nil, fmt.Errorf("排布日期缺失，无法提交（请先选择日期）")
	}
	switch strings.TrimSpace(st.action) {
	case "assign":
		return map[string]any{"day": day, "fix_conflicts": false, "fix_conflicts_scope": "both", "city": "", "source": "ui"}, nil
	case "set":
		nv := strings.TrimSpace(st.newVehicle)
		if nv == "" {
			return nil, fmt.Errorf("请填写目标车辆（车号）")
		}
		if strings.TrimSpace(st.openTask) == "" {
			return nil, fmt.Errorf("缺少任务号")
		}
		return map[string]any{"day": day, "task_no": strings.TrimSpace(st.openTask), "new_vehicle": nv,
			"allow_conflict": st.allowConf, "source": "ui"}, nil
	case "cancel":
		if strings.TrimSpace(st.reasonCode) == "" {
			return nil, fmt.Errorf("请选择取消原因")
		}
		if st.reasonCode == "other" && strings.TrimSpace(st.reasonNote) == "" {
			return nil, fmt.Errorf("选择「其他」时必须填写备注")
		}
		if strings.TrimSpace(st.openTask) == "" {
			return nil, fmt.Errorf("缺少任务号")
		}
		return map[string]any{"day": day, "task_no": strings.TrimSpace(st.openTask),
			"reason_code": strings.TrimSpace(st.reasonCode), "reason_detail": strings.TrimSpace(st.reasonNote), "source": "ui"}, nil
	}
	return nil, fmt.Errorf("请选择处置动作")
}

var cosPlanCancelReasons = []struct{ Code, Label string }{
	{"customer_cancel", "客户取消"},
	{"duplicate_order", "重复下单"},
	{"no_vehicle", "无可用车辆"},
	{"driver_no_accept", "司机未接单"},
	{"driver_not_arrived", "司机未到"},
	{"vehicle_swap", "换车/接替"},
	{"reschedule", "改期"},
	{"wrong_order", "错误单"},
	{"weather_safety", "天气/安全"},
	{"other", "其他（必填备注）"},
}

func cosPlanCancelReasonLabel(code string) string {
	for _, r := range cosPlanCancelReasons {
		if r.Code == code {
			return r.Label
		}
	}
	return code
}

func (c *cosClient) cosPlanIntentPreviewFor(tenant, intentType string, params map[string]any) (*cosPlanRiskPreview, error) {
	var out cosPlanRiskPreview
	if err := c.cosPluginPostJSONFor(tenant, "/agent-intents/preview", map[string]any{
		"type": intentType, "params": params,
	}, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPlanIntentSubmitFor(tenant, intentType string, params map[string]any) (map[string]any, error) {
	body := map[string]any{"type": intentType, "params": params, "requested_by": "console"}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := c.cosJSONDoFor(tenant, "POST", "/agent-intents", raw, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return out, nil
}

// cosPlanRiskHasAction 该行是否有可在线处置的动作（未派车/未匹配/冲突/车辆校验）或需人工核对的风险。
func cosPlanRiskHasAny(r cosPlanTaskRow) bool {
	return !r.Matched || !r.VehicleOK || r.ConflictWith != nil || r.BillingWarn || !r.CoordsOK ||
		strings.TrimSpace(r.VehicleCode) == "" || strings.TrimSpace(r.VehiclePlate) == ""
}

func (a *App) cosPlanRiskPreviewAction(s *cosPanel, day string) {
	st := cosPlanRiskGet()
	if st.previewBusy || st.submitBusy {
		return
	}
	params, err := cosPlanRiskParams(st, day)
	if err != nil {
		st.previewErr, st.preview = err.Error(), nil
		return
	}
	intent := cosPlanRiskIntentType(st.action)
	if intent == "" {
		st.previewErr, st.preview = "请选择处置动作", nil
		return
	}
	cur, _ := s.client.tenantInfo()
	st.previewBusy, st.previewErr, st.preview, st.confirm = true, "", nil, false
	st.approvalID, st.submitErr, st.note = "", "", ""
	go func() {
		pv, err := s.client.cosPlanIntentPreviewFor(cur, intent, params)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			st.previewBusy = false
			if err != nil {
				st.previewErr = "预览失败：" + cosHumanErrorText(err.Error())
				return
			}
			st.preview = pv
		})
	}()
}

func (a *App) cosPlanRiskSubmit(s *cosPanel, day string) {
	st := cosPlanRiskGet()
	if st.submitBusy || st.previewBusy {
		return
	}
	params, err := cosPlanRiskParams(st, day)
	if err != nil {
		st.submitErr = err.Error()
		return
	}
	intent := cosPlanRiskIntentType(st.action)
	if intent == "" {
		st.submitErr = "请选择处置动作"
		return
	}
	cur, _ := s.client.tenantInfo()
	st.submitBusy, st.submitErr, st.note = true, "", ""
	go func() {
		out, err := s.client.cosPlanIntentSubmitFor(cur, intent, params)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			st.submitBusy, st.confirm = false, false
			if err != nil {
				st.submitErr = "提交审批失败：" + cosHumanErrorText(err.Error())
				return
			}
			if id, _ := out["approval_id"]; id != nil {
				st.approvalID = fmt.Sprint(id)
			}
			st.note = "已生成待审批 " + orDash(st.approvalID) + "；批准前不写平台，批准后由服务端校验并回读。"
		})
	}()
}

// cosPlanRiskPanel 任务卡展开的风险详情与处置抽屉。
func (a *App) cosPlanRiskPanel(c *ui.Context, s *cosPanel, p *theme.Palette, r cosPlanTaskRow, day string) {
	st := cosPlanRiskGet()
	if st.openTask != strings.TrimSpace(r.TaskNo) {
		return
	}
	ui.Column(c.Key("plan-risk-"+r.TaskNo)).FillWidth().Padding(8).Margin(4, 0, 0, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Text(c, "风险详情与处置 · "+r.TaskNo).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ev := []string{"车 " + cosPlanVehicleText(r), "计划 " + cosPlanDepartText(r.PlannedDepartAt)}
		if !r.Matched {
			ev = append(ev, "未匹配")
		}
		if !r.VehicleOK {
			ev = append(ev, "车辆校验未通过")
		}
		if r.BillingWarn {
			ev = append(ev, "计费告警")
		}
		if !r.CoordsOK {
			ev = append(ev, "起点/终点无坐标")
		}
		if txt := cosPlanConflictText(r.ConflictWith); txt != "" {
			ev = append(ev, "冲突对象 "+txt)
		}
		ui.Text(c, "证据："+strings.Join(ev, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()

		// 逐项处置说明（未接写口的只说口径，不给假按钮）
		if r.BillingWarn {
			ui.Text(c, "计费告警：计费与成本口径绑定 per_km 尚未接入在线写口，请在旧平台排布页按任务号核对计费模式。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		}
		if !r.CoordsOK {
			ui.Text(c, "无坐标：站点经纬度维护尚未接入在线写口，请在旧平台站点档案补齐坐标后再回读排布表。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		}
		dup := cosPlanAnyText(r.DupMoveWith)
		if dup != "" {
			ui.Text(c, "同车重复组："+dup+"（重复组只报不删，请人工核对后再改车/取消）。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		}
		if !r.Matched && strings.TrimSpace(r.PlannedDepartAt) != "" && !r.VehicleOK {
			ui.Text(c, "超时未匹配：可先「改车/补派」；确实不发的走「取消计划单」（必带原因）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}

		// 动作选择
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			for _, opt := range []struct{ id, label string }{
				{"assign", "一键配车（当日）"},
				{"set", "改车 / 补派"},
				{"cancel", "取消计划单"},
			} {
				opt := opt
				label := opt.label
				if st.action == opt.id {
					label = "✓ " + label
				}
				if mgBtn(c.Key(s.key("plan-risk-act-"+opt.id+"-"+r.TaskNo)), p, btnOpt{V: btnOutline, Sm: true, Label: label}).Shrink(0).Clicked() {
					st.action, st.preview, st.previewErr, st.confirm = opt.id, nil, "", false
					st.submitErr, st.note, st.approvalID = "", "", ""
					if opt.id == "cancel" && st.reasonCode == "" {
						st.reasonCode = "customer_cancel"
					}
				}
			}
		})
		switch st.action {
		case "assign":
			ui.Text(c, "一键配车会为当日未派车任务按平台候选规则配车并提交审批（预览只读，批准后才写平台）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		case "set":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("plan-risk-veh-"+r.TaskNo)), &st.newVehicle).Grow(1).MinWidth(0).
					Placeholder("目标车辆车号（如 X6T9001）")
				if sCheckbox(c.Key(s.key("plan-risk-allow-"+r.TaskNo)), p, "允许时段冲突", st.allowConf, false) {
					st.allowConf = !st.allowConf
				}
			})
		case "cancel":
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, "取消原因："+cosPlanCancelReasonLabel(st.reasonCode)).FontSize(textXs).TextColor(p.MutedForeground)
				ui.PopoverMenuButton(c, "选择原因", func(m *ui.Menu) {
					for _, rr := range cosPlanCancelReasons {
						rr := rr
						it := m.Item(rr.Label).Checked(st.reasonCode == rr.Code)
						if it.Chosen() {
							st.reasonCode = rr.Code
							st.preview, st.confirm = nil, false
						}
					}
				})
			})
			if st.reasonCode == "other" {
				ui.TextInput(c.Key(s.key("plan-risk-reason-"+r.TaskNo)), &st.reasonNote).FillWidth().Margin(3, 0, 0, 0).
					Placeholder("选择「其他」时必填备注（≤200 字）")
			}
			ui.Text(c, "取消只允许 planned 待发车计划单；批准后服务端调平台作废并回读 status=cancelled 且 billing=0。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if st.previewErr != "" {
			ui.Text(c, st.previewErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
		}
		if st.submitErr != "" {
			ui.Text(c, st.submitErr).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if st.note != "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
		}
		if st.preview != nil {
			if st.preview.Eligible {
				ui.Text(c, "预览通过：可提交待审批。").FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
			} else {
				warn := strings.Join(st.preview.Warnings, "；")
				if warn == "" {
					warn = "当前不可提交"
				}
				ui.Text(c, "预览未通过："+warn).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
			}
			if len(st.preview.Warnings) > 0 && st.preview.Eligible {
				ui.Text(c, "提示："+strings.Join(st.preview.Warnings, "；")).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
			}
			if st.preview.Note != "" {
				ui.Text(c, st.preview.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			if st.previewBusy {
				ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if mgBtn(c.Key(s.key("plan-risk-preview-"+r.TaskNo)), p, btnOpt{V: btnOutline, Sm: true, Label: "预览（只读）"}).Shrink(0).Clicked() {
				a.cosPlanRiskPreviewAction(s, day)
			}
			if st.preview != nil && st.preview.Eligible {
				if st.submitBusy {
					ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else if st.confirm {
					ui.Text(c, "确认提交待审批？提交后需另一名 owner/ops 批准，批准前不写平台。").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
					if mgBtn(c.Key(s.key("plan-risk-submit-cancel-"+r.TaskNo)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = false
					}
					if mgBtn(c.Key(s.key("plan-risk-submit-ok-"+r.TaskNo)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认提交审批"}).Shrink(0).Clicked() {
						a.cosPlanRiskSubmit(s, day)
					}
				} else if mgBtn(c.Key(s.key("plan-risk-submit-"+r.TaskNo)), p, btnOpt{V: btnPrimary, Sm: true, Label: "提交待审批"}).Shrink(0).Clicked() {
					st.confirm, st.submitErr = true, ""
				}
			}
			if mgBtn(c.Key(s.key("plan-risk-close-"+r.TaskNo)), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭处置"}).Shrink(0).Clicked() {
				st.openTask, st.action, st.preview, st.previewErr, st.confirm = "", "", nil, "", false
				st.submitErr, st.note, st.approvalID = "", "", ""
			}
		})
		if st.preview != nil {
			cosHumanTechFold(c, p, "plan-risk-pv-"+r.TaskNo, cosHumanJSON(st.preview))
		}
	})
}

// cosPlanAnyText 把平台返回的 any（字符串/对象）转成一行可读文本；空返回空。
func cosPlanAnyText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	}
	return strings.TrimSpace(cosHumanJSON(v))
}
