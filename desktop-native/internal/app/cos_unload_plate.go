package app

// COS「按车牌确认（手动）」——卸货确认面板手动段（2026-12-28 追加②）。
// 背景（创始人转 bot 答复）：车牌 鲁B40047T「有卸货确认照片但任务对不上（唯一任务
// 已 cancelled）」，bot 只读拒了写动作；客户端给手动路径：按车牌 → 预览 → 发起。
//
// 真值（commitment-os core/app/api/agent_intents.py 读码 + curl 实测 2026-12-28）：
//   POST /v1/tenants/{t}/agent-intents/preview  （只读 dry-run，不写库）
//     body {type:"trip.unload", params:{plate_no}} →
//     {eligible, summary:{plate_no, can_mark, outcome, message, task_id, vehicle_code}, note}
//     实测（无人车 TEN-2304）：鲁B40047T → eligible=false, can_mark=false,
//       outcome=no_task_for_plate, message「车牌 鲁B40047T（LHT…）当前没有在跑的卸货任务可标…」；
//       鲁B30054T → eligible=true, can_mark=true, outcome=ok, task_id=277529, vehicle_code=LHT…。
//     实测（盛包 TEN-39A）：403 FEATURE_NOT_AVAILABLE「当前工作区未启用该功能」——如实显示。
//   POST /v1/tenants/{t}/agent-intents
//     body {type:"trip.unload", params:{plate_no, source:"console"}} → 生成 trip.unload 待批：
//     {approval_id, status:"pending", message, idempotent_replay?}；不可确认 → 409
//     INTENT_NOT_ELIGIBLE（detail=summary.message）。
// 红线：预览只读；提交由人点按钮（只生成待批，不执行）；批准仍走既有 cosDecide。
// 不新造写口——只用 agent-intents preview / submit 两个既有端点。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosUnloadPreviewSummary struct {
	PlateNo     string `json:"plate_no"`
	CanMark     bool   `json:"can_mark"`
	Outcome     string `json:"outcome"`
	Message     string `json:"message"`
	TaskID      *int64 `json:"task_id"`
	VehicleCode string `json:"vehicle_code"`
}

type cosUnloadPreview struct {
	Eligible bool                    `json:"eligible"`
	Summary  cosUnloadPreviewSummary `json:"summary"`
	Note     string                  `json:"note"`
}

type cosUnloadIntentResult struct {
	IntentType       string `json:"intent_type"`
	ApprovalID       string `json:"approval_id"`
	Status           string `json:"status"`
	Message          string `json:"message"`
	IdempotentReplay bool   `json:"idempotent_replay"`
}

// cosIntentErr 把 agent-intents 的 4xx/5xx RFC7807 体（detail/code/title）拼进错误：
// 403 FEATURE_NOT_AVAILABLE / 409 INTENT_NOT_ELIGIBLE / 422 的 detail 原样展示。
func cosIntentErr(status int, body []byte) error {
	var e struct {
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &e)
	d := strings.TrimSpace(e.Detail)
	if d == "" {
		d = strings.TrimSpace(e.Title)
	}
	if d == "" {
		d = strings.TrimSpace(string(body))
	}
	if r := []rune(d); len(r) > 200 {
		d = string(r[:200]) + "…"
	}
	// 5xx：FastAPI 裸 500 的 body 就是 "Internal Server Error"（没信息量）→ 换成
	// 人话提示；有原文（如 "boom"）则保留原文 + 追加提示（守卫 TestCosIntentErr 钉死）。
	if status >= 500 {
		hint := cosHTTPErrText(status, "")
		if d == "" || strings.EqualFold(d, "Internal Server Error") {
			return cosErrf(status, "%s", hint)
		}
	}
	if c := strings.TrimSpace(e.Code); c != "" {
		return cosErrf(status, "失败（HTTP %d %s）：%s", status, c, d)
	}
	msg := fmt.Sprintf("失败（HTTP %d）：%s", status, d)
	if status >= 500 {
		msg += " —— " + cosHTTPErrText(status, "")
	}
	return cosErrf(status, "%s", msg)
}

// intentPost agent-intents 的 POST 公共路（带租户 cookie；错误走 cosIntentErr）。
func (c *cosClient) intentPost(path string, body map[string]any, out any) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	b, _ := json.Marshal(body)
	resp, err := c.do("POST", "/v1/tenants/"+tenant+path, b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return cosIntentErr(resp.StatusCode, raw)
	}
	return decodeJSONBody(resp.Body, out)
}

// intentUnloadPreview trip.unload 只读预览。
func (c *cosClient) intentUnloadPreview(plate string) (*cosUnloadPreview, error) {
	var out cosUnloadPreview
	err := c.intentPost("/agent-intents/preview", map[string]any{
		"type":   "trip.unload",
		"params": map[string]any{"plate_no": plate},
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// intentUnloadSubmit trip.unload 提交（生成待批；不执行）。
func (c *cosClient) intentUnloadSubmit(plate string) (*cosUnloadIntentResult, error) {
	var out cosUnloadIntentResult
	err := c.intentPost("/agent-intents", map[string]any{
		"type":   "trip.unload",
		"params": map[string]any{"plate_no": plate, "source": "console"},
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// cosUnloadPlatePreview 「预览」：只读 dry-run 匹配在跑任务。
func (a *App) cosUnloadPlatePreview(s *cosPanel) {
	st := cosUnloadGet()
	if st.plateBusy || st.plateSubBusy {
		return
	}
	plate := strings.TrimSpace(st.plateIn)
	if plate == "" {
		st.plateErr = "先填车牌号再预览"
		return
	}
	c := s.client
	if c == nil {
		st.plateErr = "COS 客户端未就绪"
		return
	}
	st.plateBusy, st.plateErr, st.platePrev, st.plateResult = true, "", nil, nil
	go func() {
		pv, err := c.intentUnloadPreview(plate)
		a.cosMutateState(s, func() {
			st.plateBusy = false
			if err != nil {
				st.plateErr = err.Error()
				return
			}
			st.platePrev, st.platePrevNo = pv, plate
			if !pv.Eligible {
				// 不能确认：预览成功但如实展示 message（不假装能发）。
				st.plateErr = ""
			}
		})
	}()
}

// cosUnloadPlateSubmit 「发起卸货确认」：POST agent-intents 生成待批（批准仍走 cosDecide）。
func (a *App) cosUnloadPlateSubmit(s *cosPanel) {
	st := cosUnloadGet()
	plate := strings.TrimSpace(st.plateIn)
	if st.plateSubBusy || st.platePrev == nil || !st.platePrev.Eligible || st.platePrevNo != plate {
		return
	}
	c := s.client
	if c == nil {
		st.plateErr = "COS 客户端未就绪"
		return
	}
	st.plateSubBusy, st.plateErr, st.plateResult = true, "", nil
	go func() {
		res, err := c.intentUnloadSubmit(plate)
		a.cosMutateState(s, func() {
			st.plateSubBusy = false
			if err != nil {
				st.plateErr = err.Error()
				return
			}
			st.plateResult = res
			if res.ApprovalID != "" {
				a.cosRefreshMain(s) // 新待批刷新（去审批能选到）
			}
		})
	}()
}

// cosUnloadPlateSection 面板手动段：车牌输入 → 预览 → 发起 → 去审批。
func (a *App) cosUnloadPlateSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosUnloadGet()
	ui.Text(c, "② 按车牌确认（手动）").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 0, 0)
	ui.Text(c, "照片没拍到 / 任务对不上时直接输车牌：先只读预览匹配在跑任务，可确认才能发起（生成待批 → 去审批里批）").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	plate := strings.TrimSpace(st.plateIn)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key("unload-plate-in"), &st.plateIn).Grow(1).MinWidth(0).
			Placeholder("车牌号（例：鲁B30054T）")
		if st.plateBusy {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			pv := ui.ButtonBase(c.Key("unload-plate-preview")).Shrink(0).Label("预览")
			pv.Children(func() { ui.Text(c, "预览").FontSize(textXs).TextColor(p.Primary) })
			if pv.Clicked() {
				a.cosUnloadPlatePreview(s)
			}
		}
		if st.platePrev != nil && st.platePrev.Eligible && st.platePrevNo == plate && !st.plateBusy {
			if st.plateSubBusy {
				ui.Spinner(c).FontSize(textXs)
				ui.Text(c, "发起中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				goBtn := ui.PrimaryButton(c, "发起卸货确认").Key("unload-plate-go")
				goBtn.Shrink(0)
				if goBtn.Clicked() {
					a.cosUnloadPlateSubmit(s)
				}
			}
		}
	})
	if st.plateErr != "" {
		ui.Text(c, st.plateErr).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
	}
	// 预览结果（只读）：可确认=绿徽标；不能确认=琥珀徽标 + message 原样（不假装能发）。
	if st.platePrev != nil && st.platePrevNo == plate {
		pv := st.platePrev
		sum := pv.Summary
		row := ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35))
		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if sum.CanMark {
					g2Badge(c, "可确认", cosIndGreen(p), ui.Color{}, p.Border)
				} else {
					g2Badge(c, "不能确认", cvIndAmber(p), ui.Color{}, p.Border)
				}
				ui.Text(c, sum.Outcome).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				if sum.VehicleCode != "" {
					ui.Text(c, sum.VehicleCode).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
			})
			if msg := strings.TrimSpace(sum.Message); msg != "" {
				ink := p.Foreground
				if !sum.CanMark {
					ink = p.Destructive // 不能确认：如实红字（不假装能发）
				}
				ui.Text(c, msg).FontSize(textXs).LineHeight(lhXs).TextColor(ink).Margin(4, 0, 0, 0).Wrap()
			}
			if sum.CanMark && sum.TaskID != nil {
				ui.Text(c, fmt.Sprintf("匹配任务 #%d · 车 %s —— 点「发起卸货确认」生成待批", *sum.TaskID, sum.VehicleCode)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		})
	}
	// 提交结果：已生成审批 APV-xxx + 去审批。
	if res := st.plateResult; res != nil {
		row := ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35))
		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				g2Badge(c, "已生成审批", cosIndGreen(p), ui.Color{}, p.Border)
				ui.Text(c, orDash(res.ApprovalID)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				if res.ApprovalID != "" {
					goAppr := ui.ButtonBase(c.Key("unload-plate-approval")).Shrink(0).Label("去审批")
					goAppr.Children(func() { ui.Text(c, "去审批").FontSize(textXs).TextColor(p.Primary) })
					if goAppr.Clicked() {
						cosapprUI().selected = res.ApprovalID
						a.cosEnterSection(s, cosSecApprovals)
					}
				}
			})
			if msg := strings.TrimSpace(res.Message); msg != "" {
				ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		})
	}
}

// cosUnloadCanManualHint OCR 结果是否该给「改用手牌确认」入口（no_task_for_plate / plate_unknown）。
func cosUnloadCanManualHint(outcome string) bool {
	return outcome == "no_task_for_plate" || outcome == "plate_unknown"
}
