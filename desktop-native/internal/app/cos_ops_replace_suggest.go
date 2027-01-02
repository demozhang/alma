package app

// 换车 / 接替建议（UVD-OS-03）：把报警里的「低电仍在执行任务」「任务已过计划发车还没走」
// 变成看得懂的提示卡：谁换谁、原因、影响哪些任务/时间，并在页内直接发起既有写口：
//   - 低电执行中车辆 → 整组换车（预览 → 提交待审批 → 批准后平台 by-car 写口并回读）；
//   - 延误未发车任务 → 改车接替（候选车选择卡 → 二次确认 → set-vehicle 写口 → 回读刷新）。
// 只读账号不渲染可点写入，只给中性提示；不新增写口、不造假成功。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosReplaceSuggestion struct {
	Key          string
	Kind         string // swap（整组换车）| pick（单任务改车接替）
	Title        string
	Who          string // 谁接替谁
	Reason       string // 原因
	Impact       string // 影响的任务/时间
	ActionLabel  string
	VehicleCode  string
	VehiclePlate string
	TaskID       int
	TaskNo       string
	CanDispatch  bool // 延误任务已配车（plate/code 非空），可直接立即发车
}

// cosReplaceSuggestions 纯函数：从报警数据 +（可选）排班板算出换车/接替建议。
// 只收有真实任务/任务号、且能落到既有写口的建议；不编造建议。
func cosReplaceSuggestions(d *cosOpsAlerts, board *cosOpsPlanBoard) []cosReplaceSuggestion {
	if d == nil {
		return nil
	}
	out := make([]cosReplaceSuggestion, 0, 4)
	boardTasks := func(code string) []cosOpsPlanRow {
		if board == nil || strings.TrimSpace(code) == "" {
			return nil
		}
		var rows []cosOpsPlanRow
		for _, r := range board.Rows {
			if strings.TrimSpace(r.VehicleCode) == code {
				rows = append(rows, r)
			}
		}
		return rows
	}
	// 1) 低电且还在跑任务 / 有未完成任务的车：整组换车接替（审批后才写平台）。
	for _, x := range d.LowBattery {
		hasTasks := x.Executing || len(x.TaskNos) > 0 || (x.HasTasks != nil && *x.HasTasks)
		if !hasTasks {
			continue
		}
		plate := strings.TrimSpace(x.PlateNo)
		if plate == "" {
			plate = strings.TrimSpace(x.VehicleCode)
		}
		if plate == "" {
			continue
		}
		status := "在线"
		if x.Executing {
			status = "在线且正在执行任务"
		} else if !x.Online {
			status = "离线/充电"
		} else if x.InMaintenance {
			status = "维保中"
		}
		bt := boardTasks(strings.TrimSpace(x.VehicleCode))
		impact := ""
		if len(bt) > 0 {
			parts := make([]string, 0, len(bt))
			for _, r := range bt {
				one := orDash(r.TaskNo)
				if t := cosOpsAlertTime(r.PlannedDepartAt); t != "" {
					one += "（计划 " + t + "）"
				}
				parts = append(parts, one)
			}
			impact = fmt.Sprintf("影响 %d 个任务：%s", len(bt), strings.Join(parts, "、"))
		} else if len(x.TaskNos) > 0 {
			impact = fmt.Sprintf("涉及任务：%s", strings.Join(x.TaskNos, "、"))
		} else {
			impact = "未返回任务号（换车预览时会核对）"
		}
		reason := fmt.Sprintf("电量 %s（低电阈值 %.0f%%），%s", cosOpsPct(&x.BatteryPercent), d.Thresholds.LowBatteryPct, status)
		out = append(out, cosReplaceSuggestion{
			Key: "swap-" + firstNonEmpty(x.VehicleCode, plate), Kind: "swap",
			Title: "换车建议：低电车仍在执行任务", Who: plate + " → 换在线车接替",
			Reason: reason, Impact: impact, ActionLabel: "选新车接替",
			VehicleCode: x.VehicleCode, VehiclePlate: x.PlateNo,
		})
	}
	// 2) 已过计划发车还没走的任务：改派在线车接替（单任务改车写口，写前二次确认）。
	for _, x := range d.TaskDelay {
		tid := cosUVDAnyInt(x.TaskID)
		no := strings.TrimSpace(x.TaskNo)
		if tid <= 0 || no == "" {
			continue
		}
		plate := strings.TrimSpace(x.PlateNo)
		if plate == "" {
			plate = strings.TrimSpace(x.VehicleCode)
		}
		who := no + " 改派在线车接替"
		if plate != "" {
			who += "（原计划车 " + plate + "）"
		}
		impact := fmt.Sprintf("计划发车 %s · %s → %s · 已延误 %d 分钟",
			orDash(cosOpsAlertTime(x.PlannedDepartAt)), orDash(x.Origin), orDash(x.Dest), x.LateMinutes)
		out = append(out, cosReplaceSuggestion{
			Key: fmt.Sprintf("pick-%d", tid), Kind: "pick",
			Title: "接替建议：任务还未发车", Who: who,
			Reason: fmt.Sprintf("已过计划发车 %d 分钟仍未发车", x.LateMinutes), Impact: impact,
			ActionLabel: "改车接替", VehicleCode: x.VehicleCode, VehiclePlate: x.PlateNo,
			TaskID: tid, TaskNo: no, CanDispatch: plate != "",
		})
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}

// cosOpsReplaceSection 在「排车 / 派车 / 换车 / 装卸确认」卡内渲染换车/接替建议提示卡。
func (a *App) cosOpsReplaceSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	d := cosOpsAlertsSnapshotFor(s)
	if d == nil {
		return
	}
	st := cosOpsGet()
	sg := cosReplaceSuggestions(d, st.board)
	if len(sg) == 0 {
		return
	}
	canWrite := cosRoleCanWriteCard(s)
	ui.Column(c.Key(s.key("ops-replace-suggest"))).FillWidth().Shrink(0).Margin(8, 0, 0, 0).Padding(10).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("换车 / 接替建议（%d 条）", len(sg))).FontSize(textBody).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if !canWrite {
				ui.Text(c, "只读账号：等待负责人或运营处理").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		ui.Text(c, "执行前都要二次确认；整组换车提交审批后才写平台。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 4, 0).Wrap()
		limit := len(sg)
		if limit > 4 {
			limit = 4
		}
		for i := 0; i < limit; i++ {
			x := sg[i]
			ui.Column(c.Key(s.key("ops-replace-"+x.Key))).FillWidth().Padding(8).Margin(0, 4, 0, 0).
				Radius(radiusSm).Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.22)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
					ui.Text(c, x.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
					ui.Box(c).Grow(1)
					if canWrite {
						switch x.Kind {
						case "swap":
							if mgBtn(c.Key(s.key("ops-replace-go-"+x.Key)), p, btnOpt{V: btnPrimary, Sm: true, Label: x.ActionLabel}).Shrink(0).Clicked() {
								g := cosOpsGroup{VehicleCode: x.VehicleCode, VehiclePlate: x.VehiclePlate, Unassigned: x.VehicleCode == ""}
								if st.board != nil {
									for _, bg := range cosOpsGroupBoard(st.board) {
										if bg.VehicleCode == x.VehicleCode && x.VehicleCode != "" {
											g = bg
											if g.VehiclePlate == "" {
												g.VehiclePlate = x.VehiclePlate
											}
											break
										}
									}
								}
								a.cosOpsStartSwap(s, g)
							}
						case "pick":
							if mgBtn(c.Key(s.key("ops-replace-go-"+x.Key)), p, btnOpt{V: btnPrimary, Sm: true, Label: x.ActionLabel}).Shrink(0).Clicked() {
								cur := x.VehiclePlate
								if cur == "" {
									cur = x.VehicleCode
								}
								a.cosOpsOpenPicker(s, x.TaskID, x.TaskNo, cur)
							}
							if x.CanDispatch {
								if mgBtn(c.Key(s.key("ops-replace-dispatch-"+x.Key)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "立即发车"}).Shrink(0).Clicked() {
									st.msg = ""
									st.dispatchConfirmID, st.dispatchTaskNo, st.dispatchSource = x.TaskID, x.TaskNo, "suggest"
								}
							}
						}
					}
				})
				ui.Text(c, "换："+x.Who).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
				ui.Text(c, "原因："+x.Reason).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Text(c, "影响："+x.Impact).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if x.CanDispatch {
					a.cosOpsDispatchConfirmBlock(c, s, p, "suggest", x.TaskID, x.TaskNo)
				}
			})
		}
		if len(sg) > limit {
			ui.Text(c, fmt.Sprintf("还有 %d 条建议，请到「报警」页查看。", len(sg)-limit)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
		}
	})
}
