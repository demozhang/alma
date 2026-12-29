package app

// 「跟单工作台」（2026-12-28 创始人「继续」承接订单日更/7日计划后的 P0）：
// 每单记录下一步 / 负责人 / 下次跟进时间 / 上次联系结果 / 证据；
// 视图：待跟进 / 今日 / 逾期 / 我负责 / 已完成 / 全部；按客户与父单聚合 Top 组；
// 保存走 POST .../orders/followups（owner/ops，写 event_log），只记录本地跟单，不改源端/不自动外发。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecFollow = "followup"

type cosFollowupItem struct {
	ID                string `json:"id"`
	ExternalID        string `json:"external_id"`
	OrderNo           string `json:"order_no"`
	ParentOrderNo     string `json:"parent_order_no"`
	Customer          string `json:"customer"`
	Goods             string `json:"goods"`
	FulfillmentStatus string `json:"fulfillment_status"`
	WarehouseMode     string `json:"warehouse_mode"`
	OwnerUserID       string `json:"owner_user_id"`
	OwnerLabel        string `json:"owner_label"`
	NextStep          string `json:"next_step"`
	NextFollowAt      string `json:"next_follow_at"`
	LastContactAt     string `json:"last_contact_at"`
	LastContactResult string `json:"last_contact_result"`
	Evidence          string `json:"evidence"`
	Status            string `json:"status"`
	Priority          string `json:"priority"`
	Urgency           string `json:"urgency"`
	UpdatedAt         string `json:"updated_at"`
}

type cosFollowupGroup struct {
	Name    string   `json:"name"`
	Count   int      `json:"count"`
	Overdue int      `json:"overdue"`
	Today   int      `json:"today"`
	Orders  []string `json:"orders"`
}

type cosFollowupList struct {
	TenantID    string            `json:"tenant_id"`
	BusinessDay string            `json:"business_day"`
	View        string            `json:"view"`
	Summary     map[string]int    `json:"summary"`
	Total       int               `json:"total"`
	Items       []cosFollowupItem `json:"items"`
	Groups      struct {
		Customers []cosFollowupGroup `json:"customers"`
		Parents   []cosFollowupGroup `json:"parents"`
	} `json:"groups"`
	Caveats []string `json:"caveats"`
}

type cosFollowForm struct {
	ExternalID        string
	NextStep          string
	OwnerLabel        string
	NextFollowAt      string
	LastContactAt     string
	LastContactResult string
	Evidence          string
}

type cosFollowState struct {
	tenant  string
	roleSig string
	view    string
	loading bool
	err     string
	data    *cosFollowupList

	editID  string // 正在编辑的 external_id；"__new__" 新建
	form    cosFollowForm
	busy    bool
	formErr string
}

var cosFollowSt *cosFollowState

func cosFollowGet() *cosFollowState {
	if cosFollowSt == nil {
		cosFollowSt = &cosFollowState{view: "open"}
	}
	if cosFollowSt.view == "" {
		cosFollowSt.view = "open"
	}
	return cosFollowSt
}

func (c *cosClient) followupsList(view string) (*cosFollowupList, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if strings.TrimSpace(view) == "" {
		view = "open"
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/followups?view=%s&limit=200",
		tenant, cosAlertsPlugin, url.QueryEscape(view))
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有跟单工作台数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "跟单列表拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosFollowupList
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) followupSave(body map[string]any) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	raw, _ := json.Marshal(body)
	resp, err := c.do(http.MethodPost,
		fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/followups", tenant, cosAlertsPlugin),
		raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode >= 400 {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		detail := ""
		if d, ok := m["detail"]; ok {
			detail = fmt.Sprintf("%v", d)
		} else if t, ok := m["title"]; ok {
			detail = fmt.Sprintf("%v", t)
		}
		if detail == "" {
			detail = strings.TrimSpace(string(b))
		}
		return cosErrf(resp.StatusCode, "保存失败（HTTP %d）：%s", resp.StatusCode, detail)
	}
	return nil
}

func (a *App) cosFollowEnsure(s *cosPanel) {
	st := cosFollowGet()
	cur, _ := s.client.tenantInfo()
	uid, _, role, _, _ := s.client.myIdentity()
	sig := cur + "|" + uid + "|" + role
	if cur == "" || st.loading {
		return
	}
	if st.data != nil && st.tenant == cur && st.roleSig == sig && st.data.View == st.view {
		return
	}
	st.loading, st.err, st.tenant, st.roleSig = true, "", cur, sig
	view := st.view
	go func() {
		d, err := s.client.followupsList(view)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = d, ""
		})
	}()
}

func (a *App) cosFollowSwitchView(s *cosPanel, view string) {
	st := cosFollowGet()
	if st.view == view && st.data != nil && st.data.View == view {
		return
	}
	st.view = view
	st.tenant = "" // 强制重拉
	a.cosFollowEnsure(s)
}

func (a *App) cosFollowOpenEditor(s *cosPanel, it *cosFollowupItem) {
	st := cosFollowGet()
	if it == nil {
		st.editID = "__new__"
		st.form = cosFollowForm{}
		st.formErr = ""
		return
	}
	st.editID = it.ExternalID
	st.form = cosFollowForm{
		ExternalID: it.ExternalID, NextStep: it.NextStep, OwnerLabel: it.OwnerLabel,
		NextFollowAt: it.NextFollowAt, LastContactAt: it.LastContactAt,
		LastContactResult: it.LastContactResult, Evidence: it.Evidence,
	}
	st.formErr = ""
}

// cosFollowStart 从今日工作/订单重点行一键开始跟单（切到跟单工作台并预填编辑）。
func (a *App) cosFollowStart(s *cosPanel, externalID, customer, goods, suggested string) {
	st := cosFollowGet()
	st.editID = externalID
	st.form = cosFollowForm{ExternalID: externalID, OwnerLabel: "", NextStep: suggested}
	st.view = "open"
	st.tenant = ""
	st.formErr = ""
	a.cosEnterSection(s, cosSecFollow)
}

func (a *App) cosFollowSubmit(s *cosPanel, status string) {
	st := cosFollowGet()
	if st.busy {
		return
	}
	ext := strings.TrimSpace(st.form.ExternalID)
	if ext == "" {
		st.formErr = "请填写订单号（external_id）"
		return
	}
	body := map[string]any{
		"external_id":         ext,
		"next_step":           st.form.NextStep,
		"owner_label":         st.form.OwnerLabel,
		"next_follow_at":      st.form.NextFollowAt,
		"last_contact_at":     st.form.LastContactAt,
		"last_contact_result": st.form.LastContactResult,
		"evidence":            st.form.Evidence,
	}
	if status != "" {
		body["status"] = status
	}
	st.busy, st.formErr = true, ""
	cur, _ := s.client.tenantInfo()
	go func() {
		err := s.client.followupSave(body)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			st.busy = false
			if err != nil {
				st.formErr = err.Error()
				return
			}
			st.editID = ""
			s.note = "跟单已保存：" + ext
			st.tenant = ""
			a.cosFollowEnsure(s)
		})
	}()
}

func cosFollowUrgencyLabel(u string) (label string, col func(*theme.Palette) ui.Color) {
	switch u {
	case "overdue":
		return "逾期", func(p *theme.Palette) ui.Color { return p.Destructive }
	case "today":
		return "今日跟进", func(p *theme.Palette) ui.Color { return cvIndAmber(p) }
	case "upcoming":
		return "待跟进", func(p *theme.Palette) ui.Color { return p.Primary }
	case "done":
		return "已完成", func(p *theme.Palette) ui.Color { return cosIndGreen(p) }
	}
	return "未设下次跟进", func(p *theme.Palette) ui.Color { return p.MutedForeground }
}

func (a *App) cosFollowContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosFollowEnsure(s)
	a.cosBoardSyncEnsure(s, false)
	st := cosFollowGet()
	ui.Column(c.Key("cos-follow")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "跟单工作台").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			b := ui.ButtonBase(c.Key(s.key("follow-new"))).Shrink(0).Label("新建跟单")
			b.Children(func() { ui.Text(c, "＋新建跟单").FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				a.cosFollowOpenEditor(s, nil)
			}
			ui.Button(c.Key(s.key("follow-refresh")), "刷新").Shrink(0).OnClick(func() {
				st.tenant = ""
				a.cosFollowEnsure(s)
			})
		})
		// 视图 chips
		views := []struct{ key, label string }{
			{"open", "待跟进"}, {"today", "今日/逾期"}, {"overdue", "逾期"}, {"mine", "我负责"}, {"none", "未设跟进"}, {"done", "已完成"}, {"all", "全部"},
		}
		sum := map[string]int{}
		if st.data != nil {
			sum = st.data.Summary
		}
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
			for _, v := range views {
				v := v
				label := v.label
				switch v.key {
				case "open":
					label += " " + itoa(sum["open"])
				case "today":
					label += " " + itoa(sum["today"]+sum["overdue"])
				case "overdue":
					label += " " + itoa(sum["overdue"])
				case "mine":
					label += " " + itoa(sum["mine"])
				case "none":
					label += " " + itoa(sum["no_next"])
				case "done":
					label += " " + itoa(sum["done"])
				}
				cb := ui.ButtonBase(c.Key(s.key("follow-view-"+v.key))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
				active := st.view == v.key
				if active {
					cb.Background(p.Primary.Alpha(0.12))
				} else if cb.Hovered() {
					cb.Background(p.Muted.Alpha(0.6))
				}
				cb.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if cb.Clicked() && st.view != v.key {
					a.cosFollowSwitchView(s, v.key)
				}
			}
		})
		// 编辑/新建面板（open 才画）
		if st.editID != "" {
			a.cosFollowEditor(c, s, p, st)
		}
		if st.err != "" {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				ui.Button(c.Key(s.key("follow-retry")), "重试").Shrink(0).OnClick(func() {
					st.err = ""
					st.tenant = ""
					a.cosFollowEnsure(s)
				})
			})
			return
		}
		if st.loading && st.data == nil {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		if d == nil {
			cosLoadingLine(c, p)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(8, 12, 12, 12).Children(func() {
				ui.Text(c, fmt.Sprintf("业务日 %s · 待跟进 %d · 今日 %d · 逾期 %d · 未设跟进 %d · 我负责 %d · 已完成 %d",
					d.BusinessDay, d.Summary["open"], d.Summary["today"], d.Summary["overdue"], d.Summary["no_next"], d.Summary["mine"], d.Summary["done"])).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
				// 聚合组（客户 / 父单）
				if len(d.Groups.Customers) > 0 || len(d.Groups.Parents) > 0 {
					a.cosFollowGroupCard(c, p, "按客户聚合（未完成）", d.Groups.Customers)
					a.cosFollowGroupCard(c, p, "按父单聚合（未完成）", d.Groups.Parents)
				}
				if len(d.Items) == 0 {
					cosEmptyLine(c, p, "这一视图下没有跟单记录。可从「今日工作」重点订单行点「跟单」，或点上方「＋新建跟单」。")
					return
				}
				for i := range d.Items {
					it := d.Items[i]
					a.cosFollowCard(c, s, p, &it)
				}
			})
		})
	})
}

func (a *App) cosFollowGroupCard(c *ui.Context, p *theme.Palette, title string, groups []cosFollowupGroup) {
	if len(groups) == 0 {
		return
	}
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Border(1, p.Border).Margin(0, 0, 8, 0).Children(func() {
		ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 3, 0)
		for i, g := range groups {
			if i >= 5 {
				break
			}
			line := fmt.Sprintf("%s · %d 单", g.Name, g.Count)
			if g.Overdue > 0 {
				line += fmt.Sprintf(" · 逾期 %d", g.Overdue)
			}
			if g.Today > 0 {
				line += fmt.Sprintf(" · 今日 %d", g.Today)
			}
			if len(g.Orders) > 0 {
				line += " · 示例 " + strings.Join(g.Orders[:minInt(2, len(g.Orders))], "、")
			}
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
	})
}

func (a *App) cosFollowCard(c *ui.Context, s *cosPanel, p *theme.Palette, it *cosFollowupItem) {
	label, col := cosFollowUrgencyLabel(it.Urgency)
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Border(1, p.Border).Margin(0, 0, 8, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := it.ExternalID
			if it.Customer != "" {
				title += " · " + it.Customer
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			g2Badge(c, label, col(p), ui.Color{}, p.Border)
		})
		sub := []string{}
		if it.Goods != "" {
			sub = append(sub, it.Goods)
		}
		if it.FulfillmentStatus != "" {
			sub = append(sub, "源端 "+cosFSStatusLabel(it.FulfillmentStatus))
		}
		if it.StockWarehouse() != "" {
			sub = append(sub, "仓模式 "+it.WarehouseMode)
		}
		if it.ParentOrderNo != "" {
			sub = append(sub, "父单 "+it.ParentOrderNo)
		}
		if len(sub) > 0 {
			ui.Text(c, strings.Join(sub, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		lines := []string{}
		if it.NextStep != "" {
			lines = append(lines, "下一步："+it.NextStep)
		}
		if it.OwnerLabel != "" {
			lines = append(lines, "负责人："+it.OwnerLabel)
		}
		if it.NextFollowAt != "" {
			lines = append(lines, "下次跟进："+it.NextFollowAt)
		}
		if it.LastContactResult != "" {
			at := ""
			if it.LastContactAt != "" {
				at = "（" + it.LastContactAt + "）"
			}
			lines = append(lines, "上次联系："+it.LastContactResult+at)
		}
		if it.Evidence != "" {
			lines = append(lines, "证据："+it.Evidence)
		}
		if info, ok := cosBoardSyncGet(cosBoardRef{Kind: "order", RefID: it.ExternalID}); ok {
			lines = append(lines, "看板："+info.Status+"（按看板列自动回写）")
		}
		for _, ln := range lines {
			ui.Text(c, "· "+ln).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			eb := ui.ButtonBase(c.Key(s.key("follow-edit-" + it.ExternalID))).Shrink(0).Label("编辑/填写")
			eb.Children(func() { ui.Text(c, "编辑/填写").FontSize(textXs).TextColor(p.Primary) })
			if eb.Clicked() {
				a.cosFollowOpenEditor(s, it)
			}
			if it.Status == "open" {
				db := ui.ButtonBase(c.Key(s.key("follow-done-" + it.ExternalID))).Shrink(0).Label("标记完成")
				db.Children(func() { ui.Text(c, "标记完成").FontSize(textXs).TextColor(p.MutedForeground) })
				if db.Clicked() {
					st := cosFollowGet()
					st.editID = it.ExternalID
					st.form = cosFollowForm{ExternalID: it.ExternalID, NextStep: it.NextStep, OwnerLabel: it.OwnerLabel,
						NextFollowAt: it.NextFollowAt, LastContactAt: it.LastContactAt,
						LastContactResult: it.LastContactResult, Evidence: it.Evidence}
					a.cosFollowSubmit(s, "done")
				}
			}
		})
	})
}

func (it *cosFollowupItem) StockWarehouse() string { return it.WarehouseMode }

func (a *App) cosFollowEditor(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosFollowState) {
	newMode := st.editID == "__new__"
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.3)).Margin(0, 0, 8, 0).Children(func() {
		title := "编辑跟单 · " + st.editID
		if newMode {
			title = "新建跟单"
		}
		ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 4, 0).MaxLines(1).Ellipsis("…")
		if newMode {
			ui.TextInput(c.Key(s.key("follow-f-ext")), &st.form.ExternalID).FillWidth().Margin(0, 0, 4, 0).Placeholder("订单 external_id（如 10730）")
		}
		ui.TextInput(c.Key(s.key("follow-f-step")), &st.form.NextStep).FillWidth().Margin(0, 0, 4, 0).Placeholder("下一步（如：电话催签收 / 发对账单 / 核对少拣）")
		ui.Row(c).FillWidth().Gap(6).Margin(0, 0, 4, 0).Children(func() {
			ui.TextInput(c.Key(s.key("follow-f-next")), &st.form.NextFollowAt).Grow(1).MinWidth(0).Placeholder("下次跟进 YYYY-MM-DD")
			ui.TextInput(c.Key(s.key("follow-f-owner")), &st.form.OwnerLabel).Grow(1).MinWidth(0).Placeholder("负责人姓名")
		})
		ui.TextInput(c.Key(s.key("follow-f-result")), &st.form.LastContactResult).FillWidth().Margin(0, 0, 4, 0).Placeholder("上次联系结果（如：客户说周五回 / 未接）")
		ui.TextInput(c.Key(s.key("follow-f-evidence")), &st.form.Evidence).FillWidth().Margin(0, 0, 4, 0).Placeholder("证据（通话记录/截图/回单号）")
		ui.TextInput(c.Key(s.key("follow-f-lastat")), &st.form.LastContactAt).FillWidth().Margin(0, 0, 4, 0).Placeholder("上次联系日期 YYYY-MM-DD（可空）")
		if st.formErr != "" {
			ui.Text(c, st.formErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 0, 4, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			sb := ui.PrimaryButton(c, "保存").Key(s.key("follow-f-save"))
			sb.Shrink(0).OnClick(func() {
				if !st.busy {
					a.cosFollowSubmit(s, "")
				}
			})
			if newMode {
				cb := ui.ButtonBase(c.Key(s.key("follow-f-cancel"))).Shrink(0).Label("取消")
				cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
				if cb.Clicked() {
					st.editID = ""
				}
			} else {
				db := ui.ButtonBase(c.Key(s.key("follow-f-done"))).Shrink(0).Label("保存并标记完成")
				db.Children(func() { ui.Text(c, "保存并标记完成").FontSize(textXs).TextColor(p.MutedForeground) })
				if db.Clicked() && !st.busy {
					a.cosFollowSubmit(s, "done")
				}
				cb := ui.ButtonBase(c.Key(s.key("follow-f-cancel"))).Shrink(0).Label("取消")
				cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
				if cb.Clicked() {
					st.editID = ""
				}
			}
		})
	})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// 兼容排序使用（保留 sort import 防未来裁剪）
var _ = sort.Strings
var _ = time.Now
