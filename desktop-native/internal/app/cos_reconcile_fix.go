package app

// 对账漏单补账（2026-12-29 P1，批8）：
//   POST /v1/tenants/{t}/reconcile/fix-preview  {day} 只读预览
//   POST /v1/tenants/{t}/reconcile/fix-submit   {day, task_nos?, idempotency_key?}
//     owner/ops；只建 pending 审批 reconcile.backfill_missing，批准后才写承诺；
//     无 eligible 返回 {approval_id:null,status:"no_changes"}；同 idempotency_key 重放返回原审批。
// 不改账、不自动补；前端只展示预览/审批结果。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosFixEligible struct {
	TaskNo          string `json:"task_no"`
	AmountCents     int    `json:"amount_cents"`
	Status          string `json:"status"`
	Billing         int    `json:"billing"`
	EstimatedFare   any    `json:"estimated_fare"`
	VehicleCode     string `json:"vehicle_code"`
	PlateNo         string `json:"plate_no"`
	OriginSiteName  string `json:"origin_site_name"`
	DestSiteName    string `json:"dest_site_name"`
	CustomerID      any    `json:"customer_id"`
	PricingRuleCode string `json:"pricing_rule_code"`
	CompletedAt     string `json:"completed_at"`
}

type cosFixSkipped struct {
	TaskNo string `json:"task_no"`
	Reason string `json:"reason"`
}

type cosReconcileFixPreview struct {
	Day           string           `json:"day"`
	Kind          string           `json:"kind"`
	ReadOnly      bool             `json:"read_only"`
	EligibleCount int              `json:"eligible_count"`
	TotalCents    int              `json:"total_cents"`
	Eligible      []cosFixEligible `json:"eligible"`
	Skipped       []cosFixSkipped  `json:"skipped"`
	Note          string           `json:"note"`
}

type cosReconcileFixSubmitResp struct {
	ApprovalID       *string        `json:"approval_id"`
	Status           string         `json:"status"`
	Day              string         `json:"day"`
	IdempotencyKey   string         `json:"idempotency_key"`
	IdempotentReplay bool           `json:"idempotent_replay"`
	Summary          map[string]any `json:"summary"`
	Message          string         `json:"message"`
	HumanModified    bool           `json:"human_modified"`
}

func (r *cosReconcileFixSubmitResp) approvalText() string {
	if r == nil || r.ApprovalID == nil || strings.TrimSpace(*r.ApprovalID) == "" {
		return "—"
	}
	return strings.TrimSpace(*r.ApprovalID)
}

func (c *cosClient) cosReconcileFixPreviewFor(tenant, day string) (*cosReconcileFixPreview, error) {
	var out cosReconcileFixPreview
	if err := c.cosPluginPostJSONFor(tenant, "/reconcile/fix-preview", map[string]any{"day": strings.TrimSpace(day)}, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosReconcileFixSubmitFor(tenant, day string, taskNos []string, idem string) (*cosReconcileFixSubmitResp, error) {
	body := map[string]any{"day": strings.TrimSpace(day)}
	if len(taskNos) > 0 {
		body["task_nos"] = taskNos
	}
	if strings.TrimSpace(idem) != "" {
		body["idempotency_key"] = strings.TrimSpace(idem)
	}
	var out cosReconcileFixSubmitResp
	if err := c.cosPluginPostJSONFor(tenant, "/reconcile/fix-submit", body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

func cosFixStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch s {
	case "pending":
		return "待审批"
	case "no_changes":
		return "无可补漏单"
	case "approved":
		return "已批准"
	case "rejected":
		return "已驳回"
	}
	if s == "" {
		return "其他状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func (a *App) cosReconcileFixPreview(s *cosPanel) {
	st := cosreconcileGetState()
	if st.fixBusy != "" {
		return
	}
	day := strings.TrimSpace(st.fixDay)
	if len(day) != 10 {
		st.fixErr, st.fixNote = "预览失败：日期格式应为 YYYY-MM-DD", ""
		return
	}
	st.fixErr, st.fixNote, st.fixConfirm, st.fixResult = "", "", false, nil
	cur, _ := cosConsoleDrillTenant(s)
	st.fixBusy = "preview"
	go func() {
		res, err := s.client.cosReconcileFixPreviewFor(cur, day)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fixBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.fixBusy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.fixErr = "漏单预览失败：" + err.Error()
				st.fixPreview = nil
				return
			}
			st.fixPreview, st.fixErr = res, ""
		})
	}()
}

func (a *App) cosReconcileFixSubmit(s *cosPanel) {
	st := cosreconcileGetState()
	if st.fixBusy != "" {
		return
	}
	day := strings.TrimSpace(st.fixDay)
	if len(day) != 10 {
		st.fixErr, st.fixNote = "提交失败：日期格式应为 YYYY-MM-DD", ""
		return
	}
	taskNos := cosAppCSV(st.fixTaskNos)
	st.fixErr, st.fixNote, st.fixConfirm = "", "", false
	cur, _ := cosConsoleDrillTenant(s)
	st.fixBusy = "submit"
	go func() {
		res, err := s.client.cosReconcileFixSubmitFor(cur, day, taskNos, st.fixIdem)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fixBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.fixBusy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.fixErr = "提交补漏审批失败：" + err.Error()
				return
			}
			st.fixResult, st.fixErr = res, ""
			if res != nil && res.Status == "pending" {
				if res.IdempotentReplay {
					st.fixNote = "同一幂等键已有待审批，返回原审批 " + res.approvalText()
				} else {
					st.fixNote = "已提交补漏待审批 " + res.approvalText() + "（批准前不写承诺）"
				}
			} else {
				st.fixNote = "未生成审批：" + cosFixStatusLabel(res.Status)
			}
		})
	}()
}

func (a *App) cosReconcileFixSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosreconcileState) {
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	ui.Text(c, "漏单补账（只读预览 → 提交待审批）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(14, 0, 4, 0)
	ui.Text(c, "只读预览：已完成、已计费且有运价、但账上还没有的任务；提交只会创建待审批记录，批准后才写入承诺，不会自动补账。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 4).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "业务日").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		ui.TextInput(c.Key(s.key("recon-fix-day")), &st.fixDay).Width(110).Placeholder("YYYY-MM-DD")
		if st.fixBusy == "preview" {
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "预览漏单").Key(s.key("recon-fix-preview")).Shrink(0).OnClick(func() { a.cosReconcileFixPreview(s) })
		}
		if !canWrite {
			ui.Text(c, "仅所有者/运营可提交补漏审批").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	if st.fixErr != "" {
		cosHumanErrorBlock(c, p, "recon-fix-err", st.fixErr)
	}
	if st.fixNote != "" && st.fixErr == "" {
		ui.Text(c, st.fixNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
	}
	if pv := st.fixPreview; pv != nil {
		ui.Column(c.Key("cos-recon-fix-preview")).FillWidth().Padding(9).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, fmt.Sprintf("业务日 %s · 可补 %d 条 · 合计 %s · 跳过 %d 条 · 只读：%s",
				pv.Day, pv.EligibleCount, cosMoneyCentsText(pv.TotalCents), len(pv.Skipped), cosHumanBool(pv.ReadOnly))).
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			if note := cosHumanDataText(pv.Note); note != "" && note != "暂无" && cosHumanHasHan(note) {
				ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			for _, e := range pv.Eligible {
				line := fmt.Sprintf("%s · %s", e.TaskNo, cosMoneyCentsText(e.AmountCents))
				if e.VehicleCode != "" || e.PlateNo != "" {
					line += " · " + strings.TrimSpace(e.VehicleCode+" "+e.PlateNo)
				}
				if e.OriginSiteName != "" || e.DestSiteName != "" {
					line += " · " + strings.TrimSpace(e.OriginSiteName+"→"+e.DestSiteName)
				}
				if e.CompletedAt != "" {
					line += " · " + cosalertsTime(e.CompletedAt)
				}
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if pv.EligibleCount == 0 {
				ui.Text(c, "该日没有可补漏单。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			}
			for _, sk := range pv.Skipped {
				reason := cosHumanDataText(sk.Reason)
				if reason == "" || reason == "暂无" {
					reason = "不符合补录条件"
				}
				ui.Text(c, "跳过 "+sk.TaskNo+"："+reason).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
		})
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("recon-fix-tasks")), &st.fixTaskNos).Grow(1).MinWidth(0).Placeholder("任务编号子集（逗号分隔，可空=全部可补任务）")
			ui.TextInput(c.Key(s.key("recon-fix-idem")), &st.fixIdem).Width(170).Placeholder("幂等标识（可空）")
			if st.fixBusy == "submit" {
				ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.fixConfirm {
				ui.Text(c, "确认提交待审批？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("recon-fix-cancel")).Shrink(0).OnClick(func() { st.fixConfirm = false })
				ui.Button(c, "确认提交").Key(s.key("recon-fix-ok")).Shrink(0).OnClick(func() { a.cosReconcileFixSubmit(s) })
			} else {
				ui.Button(c, "提交补漏审批").Key(s.key("recon-fix-submit")).Shrink(0).OnClick(func() {
					if len(strings.TrimSpace(st.fixDay)) != 10 {
						st.fixErr, st.fixNote = "提交失败：日期格式应为 YYYY-MM-DD", ""
						return
					}
					st.fixErr, st.fixNote, st.fixConfirm = "", "", true
				})
			}
		})
	}
	if res := st.fixResult; res != nil {
		line := fmt.Sprintf("结果：%s · 审批 %s · 业务日 %s", cosFixStatusLabel(res.Status), res.approvalText(), res.Day)
		if res.IdempotentReplay {
			line += " · 幂等重放"
		}
		if res.HumanModified {
			line += " · 人工修改"
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if msg := cosHumanDataText(res.Message); msg != "" && msg != "暂无" && cosHumanHasHan(msg) {
			ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if len(res.Summary) > 0 {
			ui.Text(c, "摘要："+cosHumanMapText(res.Summary)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		cosHumanTechFold(c, p, "recon-fix-result", cosHumanJSON(res))
	}
}
