package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosTaskFormLayoutSection 任务生成单结果底部的六列「车辆排布表」。
// 放在结果明细之后：既有「查看结果 / 提交后自动滚到底」会直接落在这张表上；
// 只展示已建单任务（与导出同一份数据，不另算口径）。
func (a *App) cosTaskFormLayoutSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	if s == nil || st == nil || st.submitting || len(st.resultOrder) == 0 {
		return
	}
	rows := cosTaskFormLayoutRows(st)
	if len(rows) == 0 {
		return
	}
	excluded := len(st.resultOrder) - len(rows)
	ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Padding(9, 10, 10, 10).Radius(8).
		Border(1, p.Border).Background(p.Background).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "车辆排布表").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			note := fmt.Sprintf("已建单 %d 行", len(rows))
			if excluded > 0 {
				note += fmt.Sprintf(" · %d 台失败/冲突未列入", excluded)
			}
			note += " · 未派车保留空车号"
			ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if cosTaskFormLayoutExportAvailable() {
				exp := mgBtn(c.Key(s.key("tf-layout-export")), p, btnOpt{
					V: btnOutlineSm, Sm: true, Label: "导出 Excel",
				})
				exp.Shrink(0)
				exp.Tooltip("下载车辆排布表 .xlsx（车号 / 车型 / 线路 / 始发网点代码 / 目的地网点代码 / 发车时间）")
				if exp.Clicked() && !st.submitting {
					if err := a.cosTaskFormExportLayout(st); err != nil {
						st.layoutErr = err.Error()
					} else {
						st.layoutErr = ""
					}
				}
			}
		})
		if st.layoutErr != "" {
			cosTaskFormErrText(c, p, "导出失败："+st.layoutErr)
		}
		ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Radius(6).Border(1, p.Border).
			Background(p.Background).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(6, 8).
				Background(p.Muted.Alpha(0.45)).Children(func() {
				for i, h := range cosTaskFormLayoutHeaders {
					cosTaskFormLayoutCell(c, p, h, cosTaskFormLayoutWeights[i], true)
				}
			})
			for i, row := range rows {
				if i > 0 {
					ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
				}
				r := row
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(5, 8).Children(func() {
					vals := [6]string{r.PlateNo, r.VehicleModel, r.RouteCode, r.OriginCode, r.DestCode, r.DepartTime}
					for j, v := range vals {
						cosTaskFormLayoutCell(c, p, v, cosTaskFormLayoutWeights[j], false)
					}
				})
			}
		})
	})
}

func cosTaskFormLayoutCell(c *ui.Context, p *theme.Palette, text string, weight float32, header bool) {
	t := ui.Text(c, text).FontSize(textXs).Grow(weight).MinWidth(0).MaxLines(1).Ellipsis("…")
	if header {
		t = t.FontWeight(600).TextColor(p.MutedForeground)
	} else {
		t = t.TextColor(p.Foreground)
	}
	if text != "" {
		t = t.Tooltip(text)
	}
}
