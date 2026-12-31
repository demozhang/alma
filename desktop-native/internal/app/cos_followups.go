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
	// q 跟单列表本地搜索词：后端 followups 没有 q 参数 → 只过滤当前视图已加载的 ≤200 条；
	// 切视图/切租户/切账号时清空。客户/父单聚合与摘要计数仍按服务端全量口径，不随搜索变化。
	q       string
	loading bool
	err     string
	data    *cosFollowupList

	openID       string // 正在查看详情的跟单键（external_id 优先）；空=列表态
	editID       string // 正在编辑的 external_id；"__new__" 新建；非空=详情态编辑表单
	form         cosFollowForm
	busy         bool
	formErr      string
	groupsClosed bool // 聚合提示区是否收起（默认展开，真实聚数据不丢）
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
	if st.tenant != cur || (st.roleSig != "" && st.roleSig != sig) {
		st.q = ""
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
	st.q = ""
	cosListSyncPrev(&st.q)
	st.tenant = "" // 强制重拉
	a.cosFollowEnsure(s)
}

func (a *App) cosFollowOpenEditor(s *cosPanel, it *cosFollowupItem) {
	st := cosFollowGet()
	if it == nil {
		st.openID = ""
		st.editID = "__new__"
		st.form = cosFollowForm{}
		st.formErr = ""
		return
	}
	st.openID = cosFollowKey(it)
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
	st.openID = ""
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
			st.openID = ""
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

// ---- 全部任务 · 跟单：列表态 / 详情态（Orca RailPage 对齐）----

// init 把跟单详情态注册到「全部任务」统一标题带：查看/编辑/新建时显示
// 「← 全部任务 + 单号·客户 + meta」，返回清 openID/editID。
func init() {
	cosIATasksDetailProviders["follow"] = cosFollowTaskDetail
}

func cosFollowTaskDetail() (cosIATaskDetail, bool) {
	st := cosFollowGet()
	if strings.TrimSpace(st.openID) == "" && strings.TrimSpace(st.editID) == "" {
		return cosIATaskDetail{}, false
	}
	isNew := st.editID == "__new__"
	key := strings.TrimSpace(st.openID)
	if key == "" && st.editID != "" && st.editID != "__new__" {
		key = strings.TrimSpace(st.editID)
	}
	it := cosFollowFind(st, key)
	title, meta := "", ""
	switch {
	case isNew:
		title = "新建跟单"
		meta = cosFollowFormMeta(st)
	case it != nil:
		title = cosFollowTitle(it)
		meta = cosFollowDetailMeta(it)
	default:
		title = key
		if title == "" {
			title = "跟单详情"
		}
		meta = cosFollowFormMeta(st)
	}
	return cosIATaskDetail{
		title: title,
		meta:  meta,
		back: func() {
			st.openID = ""
			st.editID = ""
			st.formErr = ""
		},
	}, true
}

// cosFollowKey 定位键：external_id 优先（写接口也以它为准），缺失才回落 order_no / 记录 id。
func cosFollowKey(it *cosFollowupItem) string {
	if it == nil {
		return ""
	}
	for _, v := range []string{it.ExternalID, it.OrderNo, it.ID} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func cosFollowFind(st *cosFollowState, key string) *cosFollowupItem {
	key = strings.TrimSpace(key)
	if st == nil || st.data == nil || key == "" {
		return nil
	}
	for i := range st.data.Items {
		it := st.data.Items[i]
		if strings.TrimSpace(it.ExternalID) == key || strings.TrimSpace(it.OrderNo) == key ||
			strings.TrimSpace(it.ID) == key {
			cp := it
			return &cp
		}
	}
	return nil
}

// cosFollowTitle 列表行/详情标题：单号（order_no，缺则 external_id）· 客户。
func cosFollowTitle(it *cosFollowupItem) string {
	if it == nil {
		return "跟单"
	}
	base := strings.TrimSpace(it.OrderNo)
	if base == "" {
		base = strings.TrimSpace(it.ExternalID)
	}
	if base == "" {
		base = strings.TrimSpace(it.ID)
	}
	if base == "" {
		base = "跟单"
	}
	if c := strings.TrimSpace(it.Customer); c != "" {
		base += " · " + c
	}
	return base
}

func cosFollowUrgencyTone(u string) string {
	switch u {
	case "overdue":
		return "red"
	case "today":
		return "amber"
	case "upcoming":
		return "blue"
	case "done":
		return "green"
	}
	return ""
}

func cosFollowStatusText(status string) string {
	switch strings.TrimSpace(status) {
	case "open":
		return "待跟进（open）"
	case "done":
		return "已完成（done）"
	case "":
		return "—"
	}
	return strings.TrimSpace(status)
}

// cosFollowDetailMeta 统一标题带详情态的 meta：紧急度 / 负责人 / 下次跟进等真实字段。
func cosFollowDetailMeta(it *cosFollowupItem) string {
	if it == nil {
		return ""
	}
	label, _ := cosFollowUrgencyLabel(it.Urgency)
	parts := []string{label}
	if v := strings.TrimSpace(it.OwnerLabel); v != "" {
		parts = append(parts, "负责人 "+v)
	}
	if v := strings.TrimSpace(it.NextFollowAt); v != "" {
		parts = append(parts, "下次跟进 "+v)
	}
	return strings.Join(parts, " · ")
}

func cosFollowFormMeta(st *cosFollowState) string {
	if st == nil {
		return ""
	}
	var parts []string
	if v := strings.TrimSpace(st.form.OwnerLabel); v != "" {
		parts = append(parts, "负责人 "+v)
	}
	if v := strings.TrimSpace(st.form.NextFollowAt); v != "" {
		parts = append(parts, "下次跟进 "+v)
	}
	return strings.Join(parts, " · ")
}

func cosFollowSummaryText(d *cosFollowupList) string {
	if d == nil {
		return ""
	}
	return fmt.Sprintf("业务日 %s · 待跟进 %d · 今日 %d · 逾期 %d · 未设跟进 %d · 我负责 %d · 已完成 %d",
		orDash(strings.TrimSpace(d.BusinessDay)), d.Summary["open"], d.Summary["today"], d.Summary["overdue"],
		d.Summary["no_next"], d.Summary["mine"], d.Summary["done"])
}

func cosFollowBoardInfo(it *cosFollowupItem) (cosBoardLinkInfo, bool) {
	if it == nil {
		return cosBoardLinkInfo{}, false
	}
	refID := strings.TrimSpace(it.ExternalID)
	if refID == "" {
		return cosBoardLinkInfo{}, false
	}
	return cosBoardSyncGet(cosBoardRef{Kind: "order", RefID: refID})
}

// cosFollowDetailRows 详情页全部真实字段（空字段如实显示「—」，不编造）。
func cosFollowDetailRows(it *cosFollowupItem) [][2]string {
	if it == nil {
		return nil
	}
	urgency, _ := cosFollowUrgencyLabel(it.Urgency)
	return [][2]string{
		{"单号", orDash(strings.TrimSpace(it.OrderNo))},
		{"订单 external_id", orDash(strings.TrimSpace(it.ExternalID))},
		{"记录 ID", orDash(strings.TrimSpace(it.ID))},
		{"客户", orDash(strings.TrimSpace(it.Customer))},
		{"商品", orDash(strings.TrimSpace(it.Goods))},
		{"源端状态", orDash(cosFSStatusLabel(strings.TrimSpace(it.FulfillmentStatus)))},
		{"仓模式", orDash(it.StockWarehouse())},
		{"父单", orDash(strings.TrimSpace(it.ParentOrderNo))},
		{"紧急度", urgency},
		{"优先级", orDash(strings.TrimSpace(it.Priority))},
		{"跟单状态", cosFollowStatusText(it.Status)},
		{"下一步", orDash(strings.TrimSpace(it.NextStep))},
		{"负责人", orDash(strings.TrimSpace(it.OwnerLabel))},
		{"负责人账号", orDash(strings.TrimSpace(it.OwnerUserID))},
		{"下次跟进", orDash(strings.TrimSpace(it.NextFollowAt))},
		{"上次联系", orDash(strings.TrimSpace(it.LastContactAt))},
		{"上次联系结果", orDash(strings.TrimSpace(it.LastContactResult))},
		{"证据", orDash(strings.TrimSpace(it.Evidence))},
		{"更新时间", orDash(strings.TrimSpace(it.UpdatedAt))},
	}
}

// cosFollowBoardRows 看板同步信息（仅当真实存在联动卡片时展示，不编状态）。
func cosFollowBoardRows(it *cosFollowupItem) [][2]string {
	info, ok := cosFollowBoardInfo(it)
	if !ok {
		return nil
	}
	rows := [][2]string{{"看板同步", info.Status + "（按看板列自动回写）"}}
	if v := strings.TrimSpace(info.BoardName); v != "" {
		rows = append(rows, [2]string{"看板", v})
	}
	if v := strings.TrimSpace(info.Column); v != "" {
		rows = append(rows, [2]string{"看板列", v})
	}
	if v := strings.TrimSpace(info.Title); v != "" {
		rows = append(rows, [2]string{"看板卡片", v})
	}
	return rows
}

// cosFollowSearchItems 在当前视图已加载的跟单里做多词 AND 本地过滤（cosMatchText）：
// 匹配单号/客户/货品/负责人/状态/紧急度/下一步/最近联系结果/证据等接口已返回字段；不发请求。
func cosFollowSearchItems(items []cosFollowupItem, q string) []cosFollowupItem {
	q = strings.TrimSpace(q)
	if q == "" {
		return items
	}
	out := make([]cosFollowupItem, 0, len(items))
	for _, it := range items {
		urgency, _ := cosFollowUrgencyLabel(it.Urgency)
		if cosMatchText(q, it.OrderNo, it.ExternalID, it.ParentOrderNo, it.Customer, it.Goods,
			it.FulfillmentStatus, cosFSStatusLabel(it.FulfillmentStatus), it.WarehouseMode,
			it.OwnerLabel, it.NextStep, it.NextFollowAt, it.LastContactResult, it.Evidence,
			it.Status, cosFollowStatusText(it.Status), it.Priority, urgency) {
			out = append(out, it)
		}
	}
	return out
}

func (a *App) cosFollowContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosFollowEnsure(s)
	a.cosBoardSyncEnsure(s, false)
	st := cosFollowGet()
	inDetail := strings.TrimSpace(st.openID) != "" || strings.TrimSpace(st.editID) != ""
	ui.Column(c.Key("cos-follow")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if !inDetail {
			// 工具栏（Orca RailPageToolbar）：左=下划线视图（真实计数），右=新建/刷新。
			views := []struct{ key, label string }{
				{"open", "待跟进"}, {"today", "今日/逾期"}, {"overdue", "逾期"}, {"mine", "我负责"}, {"none", "未设跟进"}, {"done", "已完成"}, {"all", "全部"},
			}
			sum := map[string]int{}
			if st.data != nil {
				sum = st.data.Summary
			}
			cosOrcaToolbar(c, p, func() {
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
					cosOrcaViewTab(c, s, p, "follow-view-"+v.key, label, st.view == v.key, func() {
						if st.view != v.key {
							a.cosFollowSwitchView(s, v.key)
						}
					})
				}
			}, func() {
				if mgBtn(c.Key(s.key("follow-new")), p, btnOpt{V: btnPrimary, Sm: true, Label: "新建跟单"}).Shrink(0).Clicked() {
					a.cosFollowOpenEditor(s, nil)
				}
				if mgBtn(c.Key(s.key("follow-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					st.tenant = ""
					a.cosFollowEnsure(s)
				}
			})
		}
		if st.err != "" {
			ui.Column(c).Padding(12, 24, 12, 24).Children(func() {
				cosErrLine(c, p, st.err)
				if mgBtn(c.Key(s.key("follow-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).AlignSelf(ui.Start).Clicked() {
					st.err = ""
					st.tenant = ""
					a.cosFollowEnsure(s)
				}
			})
			return
		}
		if st.loading && st.data == nil {
			cosLoadingLine(c, p)
			return
		}
		if inDetail {
			a.cosFollowDetail(c, s, p, st)
			return
		}
		d := st.data
		if d == nil {
			cosLoadingLine(c, p)
			return
		}
		q := strings.TrimSpace(st.q)
		items := d.Items
		if q != "" {
			items = cosFollowSearchItems(d.Items, q)
		}
		// 提示带：真实摘要。
		cosOrcaNotice(c, p, cosFollowSummaryText(d))
		// 关键词搜索：仅当前视图已加载（最多 200 条）；聚合/摘要计数仍是全量口径（下方标注）。
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Padding(0, 24, 6, 8).Children(func() {
			cosListSearchInput(c, p, s.key("follow"), "搜索", "搜单号 / 客户 / 货品 / 负责人 / 下一步 / 证据", &st.q, nil)
			if strings.TrimSpace(st.q) != "" {
				if mgBtn(c.Key(s.key("follow-search-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空搜索"}).Shrink(0).Clicked() {
					st.q = ""
					cosListSyncPrev(&st.q)
				}
			}
		})
		if q != "" {
			cosLocalFilterNote(c, p, fmt.Sprintf("仅搜当前视图已加载的跟单（最多 200 条）；客户/父单聚合与摘要计数仍为全量口径，不随搜索变化。匹配 %d / 已加载 %d 条。", len(items), len(d.Items)))
		}
		// 聚合提示（按客户 / 父单，各前 5）：非卡片的紧凑通栏信息行，可收起（默认展开）。
		if len(d.Groups.Customers) > 0 || len(d.Groups.Parents) > 0 {
			lbl := "聚合提示：按客户 Top 5 · 按父单 Top 5（点击收起）"
			if st.groupsClosed {
				lbl = "聚合提示：按客户 Top 5 · 按父单 Top 5（点击展开）"
			}
			gb := ui.ButtonBase(c.Key(s.key("follow-groups-toggle"))).FillWidth().Shrink(0).Padding(6, 24).
				AlignItems(ui.Center).Label(lbl)
			if gb.Hovered() {
				gb.Background(p.Muted.Alpha(0.6))
			}
			gb.Children(func() {
				ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
			if gb.Clicked() {
				st.groupsClosed = !st.groupsClosed
			}
			if !st.groupsClosed {
				a.cosFollowGroupRows(c, p, d)
			}
		}
		if len(d.Items) == 0 {
			cosEmptyLine(c, p, "这一视图下没有跟单记录。可从「今日工作」重点订单行点「跟单」，或点上方「新建跟单」。")
			return
		}
		if len(items) == 0 {
			cosEmptyLine(c, p, "当前视图已加载的跟单里没有匹配；清空搜索或切换视图看更多。")
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				cosOrcaListHead(c, p, func() {
					ui.Text(c, "单号 · 客户").Grow(1).MinWidth(0).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "紧急度").Width(64).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "下次跟进").Width(92).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "负责人").Width(84).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
				})
				for i := range items {
					a.cosFollowRow(c, s, p, st, items[i])
				}
			})
		})
	})
}

// cosFollowRow 一条跟单的通栏列表行（整行可点进详情页；真实字段紧凑三行）。
func (a *App) cosFollowRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosFollowState, it cosFollowupItem) {
	key := cosFollowKey(&it)
	title := cosFollowTitle(&it)
	b := cosOrcaRow(c, s.key("follow-row-"+key), p, strings.TrimSpace(st.openID) == key && key != "", title, func() {
		st.openID = key
		st.editID = ""
		st.formErr = ""
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Column(c).FillWidth().Gap(1).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				label, _ := cosFollowUrgencyLabel(it.Urgency)
				ui.Row(c).Width(64).AlignItems(ui.Center).Children(func() {
					cosOrcaPill(c, p, label, cosFollowUrgencyTone(it.Urgency))
				})
				ui.Text(c, orDash(strings.TrimSpace(it.NextFollowAt))).Width(92).FontSize(textXs).
					TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				ui.Text(c, orDash(strings.TrimSpace(it.OwnerLabel))).Width(84).FontSize(textXs).
					TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
			sub := []string{}
			if v := strings.TrimSpace(it.Goods); v != "" {
				sub = append(sub, v)
			}
			if v := strings.TrimSpace(it.FulfillmentStatus); v != "" {
				sub = append(sub, "源端 "+cosFSStatusLabel(v))
			}
			if v := it.StockWarehouse(); v != "" {
				sub = append(sub, "仓模式 "+v)
			}
			if v := strings.TrimSpace(it.ParentOrderNo); v != "" {
				sub = append(sub, "父单 "+v)
			}
			if len(sub) > 0 {
				ui.Text(c, strings.Join(sub, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
			}
			more := []string{}
			if v := strings.TrimSpace(it.NextStep); v != "" {
				more = append(more, "下一步："+v)
			}
			if v := strings.TrimSpace(it.LastContactResult); v != "" {
				at := ""
				if at2 := strings.TrimSpace(it.LastContactAt); at2 != "" {
					at = "（" + at2 + "）"
				}
				more = append(more, "上次联系："+v+at)
			}
			if v := strings.TrimSpace(it.Evidence); v != "" {
				more = append(more, "证据："+v)
			}
			if info, ok := cosFollowBoardInfo(&it); ok {
				more = append(more, "看板："+info.Status+"（按看板列自动回写）")
			}
			if len(more) > 0 {
				ui.Text(c, strings.Join(more, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
			}
		})
	})
}

// cosFollowGroupRows 聚合提示行（按客户/父单各前 5，真实计数与示例单号；非卡片）。
func (a *App) cosFollowGroupRows(c *ui.Context, p *theme.Palette, d *cosFollowupList) {
	cats := []struct {
		title  string
		groups []cosFollowupGroup
	}{
		{"按客户聚合（未完成）", d.Groups.Customers},
		{"按父单聚合（未完成）", d.Groups.Parents},
	}
	for _, cat := range cats {
		if len(cat.groups) == 0 {
			continue
		}
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 24).Children(func() {
			ui.Text(c, cat.title).FontSize(10.5).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		})
		for i, g := range cat.groups {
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
			ui.Row(c).FillWidth().Shrink(0).Padding(1, 24).BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border.Alpha(0.25)).Children(func() {
				ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
		}
	}
}

// cosFollowDetail 详情态内容：编辑/新建表单 + 该条跟单全部真实字段 + 看板同步信息 + 动作。
func (a *App) cosFollowDetail(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosFollowState) {
	key := strings.TrimSpace(st.openID)
	if key == "" && st.editID != "" && st.editID != "__new__" {
		key = strings.TrimSpace(st.editID)
	}
	it := cosFollowFind(st, key)
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(14, 24, 24, 24).Selectable().Children(func() {
			if st.editID == "__new__" {
				a.cosFollowEditor(c, s, p, st)
				return
			}
			if st.editID != "" {
				a.cosFollowEditor(c, s, p, st)
			}
			if it == nil {
				if st.editID == "" {
					cosEmptyLine(c, p, "该跟单不在当前视图列表里（可能已刷新或切换视图）。返回列表后刷新查看。")
				}
				return
			}
			a.cosFollowCard(c, s, p, st, it)
		})
	})
}

// cosFollowCard 跟单详情体 + 动作条（原跟单卡片；Orca 改造后列表改通栏行，
// 详情页在这里展示全部真实字段与既有动作。函数名保留以兼容按钮守卫的既存登记）。
func (a *App) cosFollowCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosFollowState, it *cosFollowupItem) {
	if it == nil {
		return
	}
	label, _ := cosFollowUrgencyLabel(it.Urgency)
	ui.Column(c).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(0, 0, 6, 0).Children(func() {
			ui.Text(c, cosFollowTitle(it)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			cosOrcaPill(c, p, label, cosFollowUrgencyTone(it.Urgency))
		})
		rows := cosFollowDetailRows(it)
		rows = append(rows, cosFollowBoardRows(it)...)
		for _, kv := range rows {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, kv[0]).Width(96).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
				ui.Text(c, kv[1]).Grow(1).MinWidth(0).FontSize(textXs).TextColor(p.Foreground).Wrap()
			})
		}
		if st.editID == "" {
			ui.Row(c).FillWidth().Margin(10, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				eb := ui.ButtonBase(c.Key(s.key("follow-edit-" + cosFollowKey(it)))).Shrink(0).Label("编辑/填写")
				eb.Children(func() { ui.Text(c, "编辑/填写").FontSize(textXs).TextColor(p.Primary) })
				if eb.Clicked() {
					a.cosFollowOpenEditor(s, it)
				}
				if it.Status == "open" {
					db := ui.ButtonBase(c.Key(s.key("follow-done-" + cosFollowKey(it)))).Shrink(0).Label("标记完成")
					db.Children(func() { ui.Text(c, "标记完成").FontSize(textXs).TextColor(p.MutedForeground) })
					if db.Clicked() {
						st.editID = it.ExternalID
						st.form = cosFollowForm{ExternalID: it.ExternalID, NextStep: it.NextStep, OwnerLabel: it.OwnerLabel,
							NextFollowAt: it.NextFollowAt, LastContactAt: it.LastContactAt,
							LastContactResult: it.LastContactResult, Evidence: it.Evidence}
						a.cosFollowSubmit(s, "done")
					}
				}
			})
		}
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
