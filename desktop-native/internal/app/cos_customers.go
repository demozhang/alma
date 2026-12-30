package app

// 客户 360 v1（只读原生页，2026-12-30 按《运营梳理1.0》8.6 + 逐 sheet 评审 §4.5 A 阶段落地）：
//
// 数据源（既有接口，只读；不新造后端接口）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/objects/customer?q=&limit=
//   GET .../objects/order?customer=<客户名>&limit=200
//   GET .../objects/receivable?customer=<客户名>&limit=100
// 真实可用：客户基础档案（编号/状态/类型/结算/信用/销售/区域/配送日）、订单（单号/行号/商品/
// 履约状态/计划发货/金额）、应收（账单/到期/未回款/已回款/逾期）。
// **未接入一律显示「未接入」，不显示 0、不编**：合同/版本/到期、开票抬头/税号/票种/历史发票、
// 库存按客户 SKU（订单无 SKU 编码，不能可靠连库存余额）、按客户聚合的待办/告警/投诉赔付。
// 红线：只读；不导出；客户/金额按源端权限（这里只展示同步对象的既有字段）。

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecCustomers = "customers"

var cosINavCustomersIcon = lucide(`<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>`)

type cosObjectRow struct {
	ExternalID string         `json:"external_id"`
	Fields     map[string]any `json:"fields"`
}

type cosObjectListResp struct {
	Total   int            `json:"total"`
	Objects []cosObjectRow `json:"objects"`
}

// cosObjectList 通用对象列表（只读；objects/{type}?q=&customer=&limit=）。
func (c *cosClient) cosObjectList(objectType, q, customer string, limit int) (*cosObjectListResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if objectType == "" {
		return nil, fmt.Errorf("对象类型为空")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	vals := url.Values{}
	vals.Set("limit", strconv.Itoa(limit))
	if strings.TrimSpace(q) != "" {
		vals.Set("q", strings.TrimSpace(q))
	}
	if strings.TrimSpace(customer) != "" {
		vals.Set("customer", strings.TrimSpace(customer))
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/objects/" + url.PathEscape(objectType) + "?" + vals.Encode()
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有该数据源（%s）", objectType)
		}
		return nil, cosErrf(resp.StatusCode, "数据拉取失败（%s HTTP %d）", objectType, resp.StatusCode)
	}
	var out cosObjectListResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosCustomersState struct {
	tenant        string
	input         string // 输入框
	query         string // 已应用的搜索词
	list          *cosObjectListResp
	listLoading   bool
	listErr       string
	selected      string // 客户 external_id
	cur           *cosObjectRow
	detailLoading bool
	detailErr     string
	orders        *cosObjectListResp
	recv          *cosObjectListResp
	gen           int
	detailGen     int
}

var cosCustomersSt *cosCustomersState

func cosCustomersGet() *cosCustomersState {
	if cosCustomersSt == nil {
		cosCustomersSt = &cosCustomersState{}
	}
	return cosCustomersSt
}

func (a *App) cosCustomersEnsure(s *cosPanel) {
	st := cosCustomersGet()
	if s == nil || s.client == nil || st.listLoading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && st.list != nil {
		return
	}
	a.cosCustomersLoadList(s)
}

func (a *App) cosCustomersLoadList(s *cosPanel) {
	st := cosCustomersGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.gen++
	gen := st.gen
	q := st.query
	st.listLoading, st.listErr = true, ""
	client := s.client
	go func() {
		d, err := client.cosObjectList("customer", q, "", 60)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			st.listLoading = false
			if err != nil {
				st.listErr, st.list = err.Error(), nil
				return
			}
			st.list, st.listErr, st.tenant = d, "", cur
			// 新列表把当前选中项解绑，避免详情指向旧列表里的对象。
			if st.selected != "" {
				found := false
				for i := range d.Objects {
					if d.Objects[i].ExternalID == st.selected {
						st.cur, found = &d.Objects[i], true
						break
					}
				}
				if !found {
					st.selected, st.cur, st.orders, st.recv, st.detailErr = "", nil, nil, nil, ""
				}
			}
		})
	}()
}

func (a *App) cosCustomersSearch(s *cosPanel) {
	st := cosCustomersGet()
	st.query = strings.TrimSpace(st.input)
	st.selected, st.cur, st.orders, st.recv, st.detailErr = "", nil, nil, nil, ""
	a.cosCustomersLoadList(s)
}

func (a *App) cosCustomersSelect(s *cosPanel, externalID string) {
	st := cosCustomersGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	var picked *cosObjectRow
	if st.list != nil {
		for i := range st.list.Objects {
			if st.list.Objects[i].ExternalID == externalID {
				picked = &st.list.Objects[i]
				break
			}
		}
	}
	if picked == nil {
		return
	}
	name := cosStrField(picked.Fields, "customer_name")
	if name == "" {
		name = externalID
	}
	st.selected, st.cur = externalID, picked
	st.orders, st.recv, st.detailErr = nil, nil, ""
	st.detailLoading = true
	st.detailGen++
	gen := st.detailGen
	client := s.client
	go func() {
		ord, oerr := client.cosObjectList("order", "", name, 200)
		rec, rerr := client.cosObjectList("receivable", "", name, 100)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.detailGen != gen || st.selected != externalID {
				return
			}
			st.detailLoading = false
			st.orders, st.recv = ord, rec
			switch {
			case oerr != nil && rerr != nil:
				st.detailErr = "订单与应收都拉取失败：" + oerr.Error()
			case oerr != nil:
				st.detailErr = "订单拉取失败：" + oerr.Error() + "（应收已拉取）"
			case rerr != nil:
				st.detailErr = "应收拉取失败：" + rerr.Error() + "（订单已拉取）"
			default:
				st.detailErr = ""
			}
		})
	}()
}

func (a *App) cosCustomersBack(s *cosPanel) {
	st := cosCustomersGet()
	st.selected, st.cur, st.orders, st.recv = "", nil, nil, nil
	st.detailErr, st.detailLoading = "", false
	st.detailGen++
}

func (a *App) cosCustomersRefresh(s *cosPanel) {
	st := cosCustomersGet()
	if st.selected != "" {
		a.cosCustomersSelect(s, st.selected)
		return
	}
	a.cosCustomersLoadList(s)
}

// ---- 纯函数（测试靶）----

func cosCustNodeLabel(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "CUSTOMER":
		return "客户"
	case "STORE":
		return "门店"
	}
	return orDash(strings.TrimSpace(v))
}

func cosCustTypeLabel(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "ENTERPRISE":
		return "企业客户"
	case "INDIVIDUAL":
		return "个人客户"
	}
	return orDash(strings.TrimSpace(v))
}

// cosCustStatusLabel 源端 status 只有 "1"（2026-12-30 实测 200 行全 1）；暂停/流失风险源端无字段。
func cosCustStatusLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "":
		return "状态未填"
	case "1":
		return "启用（源端 status=1）"
	}
	return "源端 status=" + strings.TrimSpace(v)
}

func cosCustBool(f map[string]any, key string) bool {
	v := strings.ToLower(cosStrField(f, key))
	return v == "1" || v == "true" || v == "yes"
}

// cosCustSettlement 结算方式 + 账期（按 WayLink 客户档案四个开关拼；无配置如实「未配置」）。
func cosCustSettlement(f map[string]any) string {
	parts := make([]string, 0, 4)
	if cosCustBool(f, "allow_monthly_billing") {
		s := "月结"
		if d := int(math.Round(cosDataNum(f, "monthly_billing_settlement_day"))); d > 0 {
			s += fmt.Sprintf("（每月 %d 日结算）", d)
		}
		parts = append(parts, s)
	}
	if cosCustBool(f, "allow_cash_on_delivery") {
		s := "货到付款"
		if d := int(math.Round(cosDataNum(f, "cash_on_delivery_due_days"))); d > 0 {
			s += fmt.Sprintf("（账期 %d 天）", d)
		}
		parts = append(parts, s)
	}
	if cosCustBool(f, "allow_offline_prepay") {
		parts = append(parts, "线下预付")
	}
	if cosCustBool(f, "allow_wechat_pay") {
		parts = append(parts, "微信支付")
	}
	if len(parts) == 0 {
		return "未配置（源端无结算方式）"
	}
	return strings.Join(parts, " / ")
}

// cosCustOverdue 应收是否逾期：due_date < 今天（YYYY-MM-DD 字典序即时间序；空/非法 → 不判逾期）。
func cosCustOverdue(due string, now time.Time) bool {
	d := strings.TrimSpace(due)
	if len(d) < 10 {
		return false
	}
	t, err := time.ParseInLocation("2006-01-02", d[:10], now.Location())
	if err != nil {
		return false
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return t.Before(today)
}

// cosCustRecvStats 应收汇总：未回款、逾期未回款、账单金额、已回款、逾期笔数（只用应收对象现有字段）。
func cosCustRecvStats(rows []cosObjectRow, now time.Time) (outstanding, overdue, billed, collected, overdueN int) {
	for _, r := range rows {
		f := r.Fields
		out := cosDataCents(f, "outstanding_amount_cents")
		outstanding += out
		billed += cosDataCents(f, "receivable_amount_cents")
		collected += cosDataCents(f, "collected_amount_cents")
		if out > 0 && cosCustOverdue(cosStrField(f, "due_date"), now) {
			overdue += out
			overdueN++
		}
	}
	return
}

// cosCustOrderTerminal 履约终态（不再算「未签收/未取消」）。
func cosCustOrderTerminal(fs string) bool {
	switch strings.ToUpper(strings.TrimSpace(fs)) {
	case "SIGNED", "CANCELLED", "CANCELED", "CLOSED":
		return true
	}
	return false
}

// cosCustOrderStats 订单统计：未签收/未取消、已签收（仅按已载入的 200 条；调用方标「前 N 条」）。
func cosCustOrderStats(rows []cosObjectRow) (open, signed int) {
	for _, r := range rows {
		fs := strings.ToUpper(cosStrField(r.Fields, "fulfillment_status"))
		if fs == "SIGNED" {
			signed++
		}
		if fs != "" && !cosCustOrderTerminal(fs) {
			open++
		}
	}
	return
}

func cosCustOrdersSorted(rows []cosObjectRow) []cosObjectRow {
	out := append([]cosObjectRow(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		return cosStrField(out[i].Fields, "order_time") > cosStrField(out[j].Fields, "order_time")
	})
	return out
}

func (a *App) cosCustCard(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, value, sub string, danger bool) {
	ui.Column(c.Key(s.key("cust-card-"+key))).Shrink(0).MinWidth(160).Padding(8, 10).Gap(2).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
		ink := p.Foreground
		if danger {
			ink = p.Destructive
		}
		ui.Text(c, value).FontSize(textBody).FontWeight(600).TextColor(ink).MaxLines(1).Ellipsis("…")
		if sub != "" {
			ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
		}
	})
}

func (a *App) cosCustomersContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosCustomersEnsure(s)
	st := cosCustomersGet()
	ui.Column(c.Key("cos-customers")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosIAPageHead(c, p, "客户 360",
			"客户档案 + 订单/应收（只读）；合同、发票、库存按客户 SKU、待处理任务/告警聚合暂未接入，不显示 0。")
		ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			in := ui.TextInput(c.Key(s.key("cust-q")), &st.input).Grow(1).MinWidth(0).
				Placeholder("搜客户名称 / 编号，如：二胖家、W0036")
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if kbSFormat(k.Mods, k.Key) != "Enter" {
					return false
				}
				// 用 k.Text() 取当前输入框全文：IME/连续输入下 st.input 可能还差最后一字，
				// 直接读 st.input 会把「二胖」搜成「二」。
				if text := strings.TrimSpace(k.Text()); text != "" {
					st.input = text
				}
				a.cosCustomersSearch(s)
				return true
			})
			ui.PrimaryButton(c, "搜索").Key(s.key("cust-search")).Shrink(0).OnClick(func() {
				a.cosCustomersSearch(s)
			})
		})
		if st.selected != "" {
			a.cosCustomerDetail(c, s, p)
			return
		}
		a.cosCustomersList(c, s, p)
	})
}

func (a *App) cosCustomersList(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosCustomersGet()
	if st.listErr != "" {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, st.listErr)
			ui.Button(c.Key(s.key("cust-retry")), "重试").Shrink(0).OnClick(func() {
				a.cosCustomersLoadList(s)
			})
		})
		return
	}
	if st.list == nil {
		cosLoadingLine(c, p)
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 12, 10, 12).Children(func() {
			q := ""
			if st.query != "" {
				q = " · 搜索「" + st.query + "」"
			}
			ui.Text(c, fmt.Sprintf("共 %d 个客户/门店%s · 显示前 %d 个", st.list.Total, q, len(st.list.Objects))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
			if len(st.list.Objects) == 0 {
				cosEmptyLine(c, p, "没有匹配的客户（换个名称/编号再搜）")
				return
			}
			for i := range st.list.Objects {
				r := st.list.Objects[i]
				f := r.Fields
				name := orDash(cosStrField(f, "customer_name"))
				code := orDash(cosStrField(f, "customer_code"))
				meta := cosCustNodeLabel(cosStrField(f, "node_type")) + " · " + cosCustTypeLabel(cosStrField(f, "customer_type"))
				if sr := cosStrField(f, "sales_rep"); sr != "" {
					meta += " · 销售 " + sr
				}
				if rg := cosStrField(f, "region"); rg != "" {
					meta += " · " + rg
				}
				ui.Column(c).Key(s.key("cust-row-"+r.ExternalID)).FillWidth().Shrink(0).Radius(radiusSm).
					Padding(8, 10).Margin(0, 0, 6, 0).Border(1, p.Border).Background(p.Card).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						ui.Text(c, code).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
						if mgBtn(c.Key(s.key("cust-open-"+r.ExternalID)), p,
							btnOpt{V: btnOutline, Sm: true, Label: "查看 360"}).Shrink(0).Clicked() {
							a.cosCustomersSelect(s, r.ExternalID)
						}
					})
					ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				})
			}
		})
	})
}

func (a *App) cosCustomerDetail(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosCustomersGet()
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 2, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Button(c.Key(s.key("cust-back")), "← 返回客户列表").Shrink(0).OnClick(func() {
			a.cosCustomersBack(s)
		})
		name, code := st.selected, ""
		if st.cur != nil {
			if n := cosStrField(st.cur.Fields, "customer_name"); n != "" {
				name = n
			}
			code = cosStrField(st.cur.Fields, "customer_code")
		}
		if code != "" {
			name += " · " + code
		}
		ui.Text(c, name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		ui.Button(c.Key(s.key("cust-refresh")), "刷新").Shrink(0).OnClick(func() {
			a.cosCustomersRefresh(s)
		})
	})
	if st.detailErr != "" {
		ui.Column(c).FillWidth().Shrink(0).Padding(0, 12, 4, 12).Children(func() { cosErrLine(c, p, st.detailErr) })
	}
	if st.detailLoading && st.orders == nil && st.recv == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.cur == nil {
		cosLoadingLine(c, p)
		return
	}
	f := st.cur.Fields
	orders, recv := []cosObjectRow{}, []cosObjectRow{}
	ototal, rtotal := 0, 0
	if st.orders != nil {
		orders, ototal = st.orders.Objects, st.orders.Total
	}
	if st.recv != nil {
		recv, rtotal = st.recv.Objects, st.recv.Total
	}
	now := time.Now()
	outstanding, overdue, billed, collected, overdueN := cosCustRecvStats(recv, now)
	openN, signedN := cosCustOrderStats(orders)
	credit := cosDataCents(f, "credit_limit_cents")
	occupied := cosDataCents(f, "credit_occupied_cents")
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 12, 12, 12).Gap(4).Children(func() {
			// 身份条（客户档案现有字段；缺失如实标未维护）
			ui.Text(c, "身份与结算").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				a.cosCustCard(c, s, p, "status", "客户状态", cosCustStatusLabel(cosStrField(f, "status")),
					"源端字段只有状态码；暂停/流失未接入", false)
				a.cosCustCard(c, s, p, "node", "类型", cosCustNodeLabel(cosStrField(f, "node_type"))+" / "+cosCustTypeLabel(cosStrField(f, "customer_type")),
					"上级客户 "+orDash(cosStrField(f, "parent_customer_code")), false)
				sales := cosStrField(f, "sales_rep")
				if sales == "" {
					sales = "未维护"
				}
				region := cosStrField(f, "region")
				if region == "" {
					region = "未维护"
				}
				a.cosCustCard(c, s, p, "owner", "销售 / 区域", sales, "区域："+region, false)
				a.cosCustCard(c, s, p, "settle", "结算方式与账期", cosCustSettlement(f),
					fmt.Sprintf("月结日 %s · 货到账期 %s 天", orDash(strings.TrimSpace(cosDataQty(cosDataNum(f, "monthly_billing_settlement_day")))), orDash(strings.TrimSpace(cosDataQty(cosDataNum(f, "cash_on_delivery_due_days"))))), false)
				a.cosCustCard(c, s, p, "credit", "信用额度", cosMoneyCentsText(credit),
					"已占用 "+cosMoneyCentsText(occupied)+" · 剩余 "+cosMoneyCentsText(credit-occupied), credit-occupied < 0)
				days := cosStrField(f, "delivery_days")
				if days == "" {
					days = "未维护"
				}
				a.cosCustCard(c, s, p, "delivery", "配送日", days, "到货时间窗/特殊要求（如已维护）", false)
			})

			// 钱：应收（WayLink receivable 对象）
			ui.Text(c, "钱 · 应收").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				a.cosCustCard(c, s, p, "out", "应收未回款", cosMoneyCentsText(outstanding),
					fmt.Sprintf("应收 %d 笔（已加载 %d）", rtotal, len(recv)), outstanding > 0)
				a.cosCustCard(c, s, p, "overdue", "逾期未回款", cosMoneyCentsText(overdue),
					fmt.Sprintf("%d 笔逾期（按到期日 < 今天）", overdueN), overdue > 0)
				a.cosCustCard(c, s, p, "billed", "账单金额", cosMoneyCentsText(billed), "来源：应收对象 receivable_amount_cents", false)
				a.cosCustCard(c, s, p, "collected", "已回款", cosMoneyCentsText(collected), "来源：应收对象 collected_amount_cents", false)
				a.cosCustCard(c, s, p, "invoice", "已开票", "未接入", "发票数据未接入（不显示 0）", false)
			})
			ui.Text(c, "账龄 30/60/90+、本期账单/已开票/已回款三数对账、发票记录 → 未接入（缺账单与发票数据源）").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if len(recv) > 0 {
				for i, r := range recv {
					if i >= 6 {
						break
					}
					rf := r.Fields
					ui.Text(c, fmt.Sprintf("· 账单 %s · 账期 %s · 到期 %s · 未回款 %s / 应收 %s · %s",
						orDash(cosStrField(rf, "receivable_no")), orDash(cosStrField(rf, "billing_period")),
						orDash(cosStrField(rf, "due_date")), cosMoneyCentsText(cosDataCents(rf, "outstanding_amount_cents")),
						cosMoneyCentsText(cosDataCents(rf, "receivable_amount_cents")), orDash(cosStrField(rf, "status")))).
						FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				}
				if len(recv) > 6 {
					ui.Text(c, fmt.Sprintf("…其余 %d 笔应收未展示", len(recv)-6)).FontSize(textXs).TextColor(p.MutedForeground)
				}
			}

			// 货：订单（WayLink order 对象，按客户名匹配，最多 200 条）
			ui.Text(c, "货 · 订单").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				a.cosCustCard(c, s, p, "orders", "订单行数", itoa(ototal)+" 行",
					fmt.Sprintf("按客户名匹配 · 已载入 %d 条", len(orders)), false)
				a.cosCustCard(c, s, p, "open", "未签收/未取消", itoa(openN)+" 行",
					fmt.Sprintf("按已载入 %d 条统计（非全量）", len(orders)), false)
				a.cosCustCard(c, s, p, "signed", "已签收", itoa(signedN)+" 行",
					"履约状态 fulfillment_status=SIGNED", false)
				a.cosCustCard(c, s, p, "stock", "在库 / 可售 / 预占", "未接入",
					"订单无 SKU 编码，未可靠关联库存余额", false)
			})
			sorted := cosCustOrdersSorted(orders)
			if len(sorted) > 0 {
				ui.Text(c, "最近订单").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
				for i, r := range sorted {
					if i >= 8 {
						break
					}
					of := r.Fields
					no := cosStrField(of, "order_no")
					if no == "" {
						no = r.ExternalID
					}
					line := fmt.Sprintf("· 单号 %s（行号 %s）· %s · 计划发货 %s · %s · %s",
						no, orDash(cosStrField(of, "detail_id")), orDash(cosStrField(of, "goods_name")),
						orDash(cosStrField(of, "planned_ship_date")), orDash(cosFSLabel(cosStrField(of, "fulfillment_status"))),
						cosMoneyCentsText(cosDataCents(of, "amount_cents")))
					ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				}
				if len(sorted) > 8 {
					ui.Text(c, fmt.Sprintf("…其余 %d 行未展示（去「订单」按客户/单号查全部）", len(sorted)-8)).
						FontSize(textXs).TextColor(p.MutedForeground)
				}
			} else if st.orders != nil {
				ui.Text(c, "按客户名没有匹配到订单（客户名可能是简称/别名，别名映射待接入）").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}

			// 未接入清单（不显示 0，不编）
			ui.Text(c, "未接入（不显示 0）").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			for _, line := range []string{
				"待处理事项（按客户的待办/告警聚合）· 最紧急一件/SLA · 超期未处理 → 待接入（中控台待办/告警需按客户归集）",
				"在库/可售/预占（该客户常用 SKU）→ 未接入（订单无 SKU 编码，库存余额按 goods_name 匹配不可靠）",
				"合同状态与到期、合同版本与最近批复 → 未接入（无合同档案）",
				"默认开票抬头 + 税号 + 票种、历史抬头、最近一张发票 → 未接入（无票务主数据/发票记录）",
				"投诉 / 赔付历史（近 6 个月）→ 未接入（无售后工单）",
				"价格规则（协议价/报价单号/有效期）与近 3 月毛利 → 未接入（无报价/成本核算；毛利仅财务/管理层）",
			} {
				ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 0).Wrap()
			}
			ui.Text(c, "数据来源：WayLink 客户/订单/应收对象只读快照；订单/应收按客户名匹配，最多载入 200 条；截至时间以对象 update_time 为准。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		})
	})
}
