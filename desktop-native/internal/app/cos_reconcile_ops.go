package app

// 对账写/导出操作（P2，批2/8）：无人车租户专属。
//   POST /reconcile/dispositions {day,order_id,kind,disposition,reason,note,reviewer}
//   GET  /reconcile/dispositions?day=
//   GET  /reconcile/fare-claims?limit=50；POST /reconcile/fare-claims {task_no,operator}
//   POST /reconcile/fare-claims/{claim_id}/receipt {result,note,operator}
//   GET  /reconcile/appeals/draft?format=json&min_delta=
//   GET  /reconcile/monthly-statement?month=YYYY-MM&include_test=&page=&page_size=50
// 所有写操作仅 UI 对 owner/ops 开放（部分后端端点未强制写闸，前端显隐 + 文案提示）；
// 处置 reason 除 reopen 外必填；receipt result 四选一，other 必附 note。

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosReconDisposition struct {
	Day              string `json:"day"`
	Kind             string `json:"kind"`
	OrderID          string `json:"order_id"`
	Disposition      string `json:"disposition"`
	DispositionLabel string `json:"disposition_label"`
	Resolved         bool   `json:"resolved"`
	Reason           string `json:"reason"`
	Note             string `json:"note"`
	Reviewer         string `json:"reviewer"`
	At               string `json:"at"`
}

type cosFareClaim struct {
	ID             string   `json:"id"`
	TaskNo         string   `json:"task_no"`
	Duty           string   `json:"duty"`
	OwnerSide      string   `json:"owner_side"`
	AgingBucket    string   `json:"aging_bucket"`
	TaskDate       string   `json:"task_date"`
	Km             *float64 `json:"km"`
	EstimatedCents *int     `json:"estimated_cents"`
	Status         string   `json:"status"`
	ReceiptResult  string   `json:"receipt_result"`
	ReceiptBy      string   `json:"receipt_by"`
	ReceiptAt      string   `json:"receipt_at"`
	ReceiptNote    string   `json:"receipt_note"`
	CreatedBy      string   `json:"created_by"`
	CreatedAt      string   `json:"created_at"`
}

type cosFareClaimsResp struct {
	Items   []cosFareClaim `json:"items"`
	Summary struct {
		OpenTotal       int            `json:"open_total"`
		OpenByDutyAging map[string]any `json:"open_by_duty_aging"`
		OpenStaleCount  int            `json:"open_stale_count"`
	} `json:"summary"`
}

type cosAppealsResp struct {
	Summary map[string]any   `json:"summary"`
	Rows    []map[string]any `json:"rows"`
}

type cosMonthlyCustomerRow struct {
	ID             string `json:"id"`
	OrderID        string `json:"order_id"`
	ExternalTaskNo string `json:"external_task_no"`
	Title          string `json:"title"`
	AmountCents    int    `json:"amount_cents"`
	Status         string `json:"status"`
	DueAt          string `json:"due_at"`
}

type cosMonthlyCustomer struct {
	CustomerID  string                  `json:"customer_id"`
	Count       int                     `json:"count"`
	AmountCents int                     `json:"amount_cents"`
	Rows        []cosMonthlyCustomerRow `json:"rows"`
}

type cosMonthlyStatement struct {
	Month             string               `json:"month"`
	Customers         []cosMonthlyCustomer `json:"customers"`
	TotalCount        int                  `json:"total_count"`
	Page              int                  `json:"page"`
	PageSize          int                  `json:"page_size"`
	TotalCents        int                  `json:"total_cents"`
	ExcludedTestCount int                  `json:"excluded_test_count"`
	ExcludedZeroCount int                  `json:"excluded_zero_count"`
	Note              string               `json:"note"`
}

type cosReconOpsState struct {
	tenant string
	tab    string // disposition | claims | appeals | monthly
	// disposition
	dDay, dOrder, dKind, dDisp, dReason, dNote, dReviewer string
	dispList                                              []cosReconDisposition
	dispErr                                               string
	dispLoaded                                            bool
	dispBusy                                              bool
	dispConfirm                                           bool
	dispNote                                              string
	dispActErr                                            string
	// claims
	claims                                                              *cosFareClaimsResp
	claimsErr                                                           string
	claimsLoaded                                                        bool
	claimTask, claimOperator                                            string
	claimBusy                                                           string
	claimConfirm                                                        string
	claimNote                                                           string
	claimActErr                                                         string
	claimReceiptID, claimResult, claimReceiptNote, claimReceiptOperator string
	// claims 多维筛选（后端真参数 status/duty/owner_side/aging/offset）
	claimStatus, claimDuty, claimOwner, claimAging string
	claimOffset                                    int
	claimMoreEnded                                 bool
	claimSig                                       string
	// appeals
	appeals       *cosAppealsResp
	appealsErr    string
	appealsLoaded bool
	appealMin     string
	appealBusy    bool
	// monthly
	monthly          *cosMonthlyStatement
	monthlyErr       string
	monthlyLoaded    bool
	monthlyBusy      bool
	month            string
	monthIncludeTest bool
	monthPage        int
}

var cosReconOpsSt *cosReconOpsState

func cosReconOpsGetState() *cosReconOpsState {
	if cosReconOpsSt == nil {
		cosReconOpsSt = &cosReconOpsState{
			tab: "disposition", dDay: cosOpsToday(), dKind: "unmanned_missing_in_os", dDisp: "supplement", dReviewer: "控制台",
			month: strings.TrimSpace(cosOpsToday()[:7]), monthPage: 1, claimResult: "rebilled", claimReceiptOperator: "控制台",
		}
	}
	return cosReconOpsSt
}

func (c *cosClient) cosReconDispositionsFor(tenant, day string) ([]cosReconDisposition, error) {
	path := "/reconcile/dispositions"
	if strings.TrimSpace(day) != "" {
		path += "?day=" + day
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Items []cosReconDisposition `json:"items"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Items, nil
}

func (c *cosClient) cosReconDispositionPostFor(tenant string, body map[string]any) error {
	return c.cosPluginPostJSONFor(tenant, "/reconcile/dispositions", body, nil, 30*time.Second)
}

func (c *cosClient) cosReconFareClaimsFor(tenant string) (*cosFareClaimsResp, error) {
	return c.cosReconFareClaimsFilteredFor(tenant, "", "", "", "", 0)
}

// cosReconFareClaimsFilteredFor 催办单列表（后端真值：fare-claims 支持 status/duty/
// owner_side/aging/limit/offset 多维筛选）。
func (c *cosClient) cosReconFareClaimsFilteredFor(tenant, status, duty, ownerSide, aging string, offset int) (*cosFareClaimsResp, error) {
	qm := url.Values{}
	if strings.TrimSpace(status) != "" {
		qm.Set("status", strings.TrimSpace(status))
	}
	if strings.TrimSpace(duty) != "" {
		qm.Set("duty", strings.TrimSpace(duty))
	}
	if strings.TrimSpace(ownerSide) != "" {
		qm.Set("owner_side", strings.TrimSpace(ownerSide))
	}
	if strings.TrimSpace(aging) != "" {
		qm.Set("aging", strings.TrimSpace(aging))
	}
	if offset > 0 {
		qm.Set("offset", strconv.Itoa(offset))
	}
	qm.Set("limit", "50")
	b, err := c.cosTenantGetBytesFor(tenant, "/reconcile/fare-claims?"+qm.Encode())
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosFareClaimsResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosReconFareClaimCreateFor(tenant, taskNo, operator string) error {
	return c.cosPluginPostJSONFor(tenant, "/reconcile/fare-claims", map[string]any{
		"task_no": strings.TrimSpace(taskNo), "operator": strings.TrimSpace(operator),
	}, nil, 30*time.Second)
}

func (c *cosClient) cosReconFareClaimReceiptFor(tenant, claimID, result, note, operator string) error {
	return c.cosPluginPostJSONFor(tenant, "/reconcile/fare-claims/"+claimID+"/receipt", map[string]any{
		"result": strings.TrimSpace(result), "note": strings.TrimSpace(note), "operator": strings.TrimSpace(operator),
	}, nil, 30*time.Second)
}

func (c *cosClient) cosReconAppealsFor(tenant, minDelta string) (*cosAppealsResp, error) {
	path := "/reconcile/appeals/draft?format=json"
	if strings.TrimSpace(minDelta) != "" {
		path += "&min_delta=" + strings.TrimSpace(minDelta)
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosAppealsResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosReconMonthlyFor(tenant, month string, includeTest bool, page int) (*cosMonthlyStatement, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/reconcile/monthly-statement?month=%s&include_test=%v&page=%d&page_size=50", month, includeTest, page)
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosMonthlyStatement](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func cosDispositionLabel(d string) string {
	s := strings.TrimSpace(d)
	switch s {
	case "supplement":
		return "认可补单（待补录）"
	case "waive":
		return "放弃（无需补录）"
	case "needs_info":
		return "待核实（暂缓）"
	case "reopen":
		return "已恢复待核"
	}
	if s == "" {
		return "其他处置"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他处置"
}

func cosFareClaimResultLabel(r string) string {
	s := strings.TrimSpace(r)
	switch s {
	case "rebilled":
		return "已补价"
	case "manual_priced":
		return "人工定价"
	case "written_no_charge":
		return "核销不计费"
	case "other":
		return "其它（必附说明）"
	}
	if s == "" {
		return "其他"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他"
}

// cosReconKindLabel 对账差异类型英文 code → 中文。
func cosReconKindLabel(k string) string {
	s := strings.TrimSpace(k)
	switch s {
	case "missing_in_os":
		return "系统账缺单"
	case "unmanned_missing_in_os":
		return "无人车系统账缺单"
	case "missing_in_source":
		return "来源账缺单"
	}
	if s == "" {
		return "其他漏单类型"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他漏单类型"
}

// cosReconReviewerLabel 审核人/操作人：角色英文 → 中文，控制台/系统映射，邮箱/工号保留。
func cosReconReviewerLabel(r string) string {
	s := strings.TrimSpace(r)
	if s == "" {
		return "—"
	}
	switch strings.ToLower(s) {
	case "console":
		return "控制台"
	case "system":
		return "系统"
	case "owner", "ops", "viewer", "guest", "admin", "platform_admin":
		return cosHumanRole(s)
	}
	if cosHumanHasHan(s) {
		return s
	}
	if strings.Contains(s, "@") || cosHumanIDLike(s) {
		return s
	}
	return "其他审核人"
}

func cosReconDispositionRecordLabel(d cosReconDisposition) string {
	if l := strings.TrimSpace(d.DispositionLabel); l != "" && cosHumanHasHan(l) {
		return l
	}
	if d.Disposition != "" {
		return cosDispositionLabel(d.Disposition)
	}
	if l := strings.TrimSpace(d.DispositionLabel); l != "" {
		return cosDispositionLabel(l)
	}
	return "其他处置"
}

// ---- 催办多维筛选选项（后端真值：status/duty/owner_side/aging 枚举） ----

func cosReconClaimStatusOpts() [][2]string {
	return [][2]string{{"", "全部"}, {"open", "待催办"}, {"closed", "已关闭"}, {"resolved", "已处理"}}
}

func cosReconClaimDutyOpts() [][2]string {
	return [][2]string{
		{"", "全部"}, {"carrier_unmetered", "承运方未计费"}, {"platform_unmetered", "平台方未计费"},
		{"ops_unmetered", "运营方未计费"}, {"unmanned", "无人车"},
	}
}

func cosReconClaimOwnerOpts() [][2]string {
	return [][2]string{{"", "全部"}, {"carrier", "承运方"}, {"platform", "平台方"}, {"ops", "运营方"}, {"unmanned", "无人车"}}
}

func cosReconClaimAgingOpts() [][2]string {
	return [][2]string{{"", "全部"}, {"recent", "近期"}, {"stale", "超期"}, {"aging", "长期未结"}, {"old", "历史"}}
}

// cosReconClaimMenuLabel 筛选菜单当前选中项的中文标签（未知值中文兜底「其他」）。
func cosReconClaimMenuLabel(prefix, cur string, opts [][2]string) string {
	if cur == "" {
		return prefix + "：全部"
	}
	for _, o := range opts {
		if o[0] == cur {
			return prefix + "：" + o[1]
		}
	}
	if cosHumanHasHan(cur) {
		return prefix + "：" + cur
	}
	return prefix + "：其他"
}

func cosFareClaimStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch s {
	case "open":
		return "待催办"
	case "closed":
		return "已关闭"
	case "resolved":
		return "已处理"
	}
	if s == "" {
		return "未知状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func cosFareClaimDutyLabel(v string) string {
	s := strings.TrimSpace(v)
	switch s {
	case "carrier_unmetered":
		return "承运方未计费"
	case "platform_unmetered":
		return "平台方未计费"
	case "ops_unmetered":
		return "运营方未计费"
	case "unmanned":
		return "无人车"
	}
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他责任类型"
}

func cosFareClaimOwnerLabel(v string) string {
	s := strings.TrimSpace(v)
	switch s {
	case "carrier":
		return "承运方"
	case "platform":
		return "平台方"
	case "ops":
		return "运营方"
	case "unmanned":
		return "无人车"
	}
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他归属方"
}

func cosFareClaimAgingLabel(v string) string {
	s := strings.TrimSpace(v)
	switch s {
	case "recent":
		return "近期"
	case "stale":
		return "超期"
	case "aging":
		return "长期未结"
	case "old":
		return "历史"
	}
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他账龄"
}

func cosReconMonthStatusLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "—"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if t := cosHumanStatus(s); t != "" && t != "未知状态" {
		return t
	}
	return "其他状态"
}

// cosReconReviewerWire 界面中文审核人/操作人 → 后端约定的原值（不改接口字段）。
func cosReconReviewerWire(s string) string {
	switch strings.TrimSpace(s) {
	case "控制台":
		return "console"
	case "系统":
		return "system"
	case "所有者":
		return "owner"
	case "运营":
		return "ops"
	case "只读":
		return "viewer"
	case "访客":
		return "guest"
	case "管理员":
		return "admin"
	}
	return strings.TrimSpace(s)
}

func cosReconDispositionBody(day, orderID, kind, disp, reason, note, reviewer string) (map[string]any, error) {
	d := strings.TrimSpace(day)
	o := strings.TrimSpace(orderID)
	k := strings.TrimSpace(kind)
	dp := strings.TrimSpace(disp)
	r := strings.TrimSpace(reason)
	n := strings.TrimSpace(note)
	rv := cosReconReviewerWire(reviewer)
	if d == "" || o == "" {
		return nil, fmt.Errorf("业务日与订单编号必填")
	}
	if k != "missing_in_os" && k != "unmanned_missing_in_os" && k != "missing_in_source" {
		return nil, fmt.Errorf("差异类型只能选择漏单类（系统账缺单 / 无人车系统账缺单 / 来源账缺单）")
	}
	if dp != "supplement" && dp != "waive" && dp != "needs_info" && dp != "reopen" {
		return nil, fmt.Errorf("处置方式只能选择：认可补单 / 放弃 / 待核实 / 恢复待核")
	}
	if rv == "" {
		return nil, fmt.Errorf("审核人必填（用于审计）")
	}
	if dp != "reopen" && r == "" {
		return nil, fmt.Errorf("放弃、认可补单或待核实必须填写原因")
	}
	if len([]rune(r)) > 500 || len([]rune(n)) > 500 {
		return nil, fmt.Errorf("原因和备注均不超过 500 字")
	}
	return map[string]any{"day": d, "order_id": o, "kind": k, "disposition": dp, "reason": r, "note": n, "reviewer": rv}, nil
}

func (a *App) cosReconOpsLoadTab(s *cosPanel, tab string) {
	st := cosReconOpsGetState()
	cur, _ := cosConsoleDrillTenant(s)
	switch tab {
	case "disposition":
		if st.dispBusy {
			return
		}
		st.dispBusy = true
		st.dispErr = ""
		go func() {
			items, err := s.client.cosReconDispositionsFor(cur, st.dDay)
			a.cosMutateState(s, func() {
				st.dispBusy = false
				st.dispLoaded = true
				if err != nil {
					st.dispErr = err.Error()
					st.dispList = nil
					return
				}
				st.dispList, st.dispErr = items, ""
			})
		}()
	case "claims":
		if st.claimsLoaded || st.claimBusy != "" {
			return
		}
		st.claimBusy = "load"
		st.claimOffset, st.claimMoreEnded = 0, false
		sig := cosReconClaimSig(st)
		go func() {
			r, err := cosFetchRetry2(func() (*cosFareClaimsResp, error) {
				return s.client.cosReconFareClaimsFilteredFor(cur, st.claimStatus, st.claimDuty, st.claimOwner, st.claimAging, 0)
			})
			a.cosMutateState(s, func() {
				st.claimBusy = ""
				st.claimsLoaded = true
				st.claimSig = sig
				if err != nil {
					st.claimsErr = err.Error()
					st.claims = nil
					return
				}
				st.claims, st.claimsErr = r, ""
				st.claimOffset = len(r.Items)
				if len(r.Items) == 0 {
					st.claimMoreEnded = true
				}
			})
		}()
	case "appeals":
		if st.appealsLoaded || st.appealBusy {
			return
		}
		st.appealBusy = true
		go func() {
			r, err := s.client.cosReconAppealsFor(cur, st.appealMin)
			a.cosMutateState(s, func() {
				st.appealBusy = false
				st.appealsLoaded = true
				if err != nil {
					st.appealsErr = err.Error()
					st.appeals = nil
					return
				}
				st.appeals, st.appealsErr = r, ""
			})
		}()
	case "monthly":
		if st.monthlyLoaded || st.monthlyBusy {
			return
		}
		st.monthlyBusy = true
		go func() {
			r, err := s.client.cosReconMonthlyFor(cur, st.month, st.monthIncludeTest, st.monthPage)
			a.cosMutateState(s, func() {
				st.monthlyBusy = false
				st.monthlyLoaded = true
				if err != nil {
					st.monthlyErr = err.Error()
					st.monthly = nil
					return
				}
				st.monthly, st.monthlyErr = r, ""
			})
		}()
	}
}

func (a *App) cosReconDispositionSubmit(s *cosPanel) {
	st := cosReconOpsGetState()
	if st.dispBusy {
		return
	}
	body, err := cosReconDispositionBody(st.dDay, st.dOrder, st.dKind, st.dDisp, st.dReason, st.dNote, st.dReviewer)
	if err != nil {
		st.dispActErr, st.dispNote = "处置失败："+err.Error(), ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.dispBusy, st.dispConfirm, st.dispActErr, st.dispNote = true, false, "", ""
	go func() {
		err := s.client.cosReconDispositionPostFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.dispBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.dispBusy = false
			if err != nil {
				st.dispActErr = "处置失败：" + err.Error()
				return
			}
			st.dispNote = "已记录差异处置（只追加审计记录）：" + cosDispositionLabel(st.dDisp)
			st.dOrder, st.dReason, st.dNote = "", "", ""
		})
		a.update(func() { a.cosReconOpsLoadTab(s, "disposition") })
	}()
}

func (a *App) cosReconClaimCreate(s *cosPanel) {
	st := cosReconOpsGetState()
	if st.claimBusy != "" {
		return
	}
	if strings.TrimSpace(st.claimTask) == "" {
		st.claimActErr, st.claimNote = "建催办单失败：任务编号必填", ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.claimBusy, st.claimConfirm, st.claimActErr, st.claimNote = "create", "", "", ""
	go func() {
		err := s.client.cosReconFareClaimCreateFor(cur, st.claimTask, cosReconReviewerWire(st.claimOperator))
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.claimBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.claimBusy = ""
			if err != nil {
				st.claimActErr = "建催办单失败：" + err.Error()
				return
			}
			st.claimNote = "已创建追价催办单：" + st.claimTask
			st.claimTask = ""
		})
		a.update(func() { st.claimsLoaded = false; a.cosReconOpsLoadTab(s, "claims") })
	}()
}

func (a *App) cosReconClaimReceipt(s *cosPanel, claimID string) {
	st := cosReconOpsGetState()
	if st.claimBusy != "" {
		return
	}
	res := strings.TrimSpace(st.claimResult)
	if res != "rebilled" && res != "manual_priced" && res != "written_no_charge" && res != "other" {
		st.claimActErr, st.claimNote = "回执失败：请选择回执结果（四选一）", ""
		return
	}
	if res == "other" && strings.TrimSpace(st.claimReceiptNote) == "" {
		st.claimActErr, st.claimNote = "回执失败：回执结果选择「其它」时必须填写说明", ""
		return
	}
	if strings.TrimSpace(st.claimReceiptOperator) == "" {
		st.claimActErr, st.claimNote = "回执失败：操作人必填", ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.claimBusy, st.claimConfirm, st.claimActErr, st.claimNote = "receipt:"+claimID, "", "", ""
	go func() {
		err := s.client.cosReconFareClaimReceiptFor(cur, claimID, res, st.claimReceiptNote, cosReconReviewerWire(st.claimReceiptOperator))
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.claimBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.claimBusy = ""
			if err != nil {
				st.claimActErr = "回执失败：" + err.Error()
				return
			}
			st.claimNote = "已登记回执：" + claimID + " → " + cosFareClaimResultLabel(res)
			st.claimReceiptID, st.claimReceiptNote = "", ""
		})
		a.update(func() { st.claimsLoaded = false; a.cosReconOpsLoadTab(s, "claims") })
	}()
}

// cosReconClaimSig 催办多维筛选签名（状态/责任/归属/账龄）；变化→重拉。
func cosReconClaimSig(st *cosReconOpsState) string {
	return strings.TrimSpace(st.claimStatus) + "|" + strings.TrimSpace(st.claimDuty) +
		"|" + strings.TrimSpace(st.claimOwner) + "|" + strings.TrimSpace(st.claimAging)
}

// cosReconClaimsReload 筛选变化后重拉（清缓存重入 load）。
func (a *App) cosReconClaimsReload(s *cosPanel) {
	st := cosReconOpsGetState()
	st.claimsLoaded, st.claims, st.claimsErr = false, nil, ""
	st.claimReceiptID, st.claimConfirm = "", ""
	a.cosReconOpsLoadTab(s, "claims")
}

// cosReconClaimsMore 加载更多（offset 续拉）。
func (a *App) cosReconClaimsMore(s *cosPanel) {
	st := cosReconOpsGetState()
	if st.claimBusy != "" || st.claims == nil || st.claimMoreEnded {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.claimBusy = "more"
	off := st.claimOffset
	go func() {
		more, err := cosFetchRetry2(func() (*cosFareClaimsResp, error) {
			return s.client.cosReconFareClaimsFilteredFor(cur, st.claimStatus, st.claimDuty, st.claimOwner, st.claimAging, off)
		})
		a.cosMutateState(s, func() {
			st.claimBusy = ""
			if err != nil {
				st.claimsErr = err.Error()
				return
			}
			if len(more.Items) == 0 {
				st.claimMoreEnded = true
				return
			}
			st.claims.Items = append(st.claims.Items, more.Items...)
			st.claimOffset += len(more.Items)
		})
	}()
}

// cosReconClaimMenu 多维筛选菜单（状态/责任/归属/账龄；选中即重拉）。
func (a *App) cosReconClaimMenu(c *ui.Context, s *cosPanel, p *theme.Palette, label string, cur *string, opts [][2]string) {
	_ = p
	ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
		for _, o := range opts {
			it := m.Item(o[1]).Checked(*cur == o[0])
			if it.Chosen() && *cur != o[0] {
				*cur = o[0]
				a.cosReconClaimsReload(s)
			}
		}
	})
}

func (a *App) cosReconOpsSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosReconOpsGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.tenant != cur {
		// 换租户清对账操作旧页态并重拉（本分区按 tab 懒加载，不自动按租户失效）。
		st.tenant = cur
		st.dispList, st.claims, st.appeals, st.monthly = nil, nil, nil, nil
		st.dispLoaded, st.claimsLoaded, st.appealsLoaded, st.monthlyLoaded = false, false, false, false
		st.dispErr, st.claimsErr, st.appealsErr, st.monthlyErr = "", "", "", ""
		st.dispConfirm, st.claimConfirm = false, ""
		st.dispNote, st.dispActErr, st.claimNote, st.claimActErr = "", "", "", ""
	}
	ui.Text(c, "对账处置 / 追价催办 / 申诉草案 / 月结对账单 / 每日应收应付").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(14, 0, 4, 0)
	if st.tab == "" {
		st.tab = "disposition"
	}
	a.cosReconOpsLoadTab(s, st.tab)
	ui.Row(c).FillWidth().Wrap().Gap(6).Margin(0, 0, 6, 0).Children(func() {
		for _, tb := range []struct{ id, label string }{{"disposition", "对账处置"}, {"claims", "追价催办"}, {"appeals", "申诉草案"}, {"monthly", "月结对账单"}, {"daily", "每日应收应付"}} {
			active := st.tab == tb.id
			b := ui.ButtonBase(c.Key(s.key("ro-tab-"+tb.id))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
			if active {
				b.Background(p.Primary.Alpha(0.12))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() {
				st.tab = tb.id
			}
		}
	})
	switch st.tab {
	case "disposition":
		a.cosReconOpsDispositionTab(c, s, p, st)
	case "claims":
		a.cosReconOpsClaimsTab(c, s, p, st)
	case "appeals":
		a.cosReconOpsAppealsTab(c, s, p, st)
	case "monthly":
		a.cosReconOpsMonthlyTab(c, s, p, st)
	case "daily":
		// 第 5 tab：每日应收应付（无人车专属；实现在 cos_reconcile_daily_finance.go）。
		a.cosReconDailyFinTab(c, s, p)
	}
}

func (a *App) cosReconOpsDispositionTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconOpsState) {
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	ui.Text(c, "人工审核对账差异（缺漏单）：放弃 / 认可补单（待补录）/ 待核实 / 恢复待核；只追加审计记录，不删除原差异。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("ro-d-day")), &st.dDay).Width(110).Placeholder("业务日 YYYY-MM-DD")
			ui.TextInput(c.Key(s.key("ro-d-order")), &st.dOrder).Grow(1).MinWidth(0).Placeholder("订单编号（必填）")
			ui.PopoverMenuButton(c, cosReconKindLabel(st.dKind), func(m *ui.Menu) {
				for _, k := range []string{"missing_in_os", "unmanned_missing_in_os", "missing_in_source"} {
					if m.Item(cosReconKindLabel(k)).Checked(st.dKind == k).Chosen() {
						st.dKind = k
						st.dispConfirm = false
					}
				}
			})
			ui.PopoverMenuButton(c, cosDispositionLabel(st.dDisp), func(m *ui.Menu) {
				for _, d := range []string{"supplement", "waive", "needs_info", "reopen"} {
					if m.Item(cosDispositionLabel(d)).Checked(st.dDisp == d).Chosen() {
						st.dDisp = d
						st.dispConfirm = false
					}
				}
			})
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("ro-d-reason")), &st.dReason).Grow(1).MinWidth(0).Placeholder("原因（「恢复待核」外必填，≤500 字）")
			ui.TextInput(c.Key(s.key("ro-d-note")), &st.dNote).Grow(1).MinWidth(0).Placeholder("备注（≤500 字）")
			ui.TextInput(c.Key(s.key("ro-d-reviewer")), &st.dReviewer).Width(130).Placeholder("审核人（必填）")
		})
		if st.dispActErr != "" {
			cosHumanErrorBlock(c, p, "recon-disp-act-err", st.dispActErr)
		}
		if st.dispNote != "" && st.dispActErr == "" {
			ui.Text(c, st.dispNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			if st.dispBusy {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.dispConfirm {
				ui.Text(c, "确认记录处置？只追加审计记录，不删除原差异。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("ro-d-cancel")).Shrink(0).OnClick(func() { st.dispConfirm = false })
				ui.Button(c, "确认处置").Key(s.key("ro-d-ok")).Shrink(0).OnClick(func() { a.cosReconDispositionSubmit(s) })
			} else {
				ui.Button(c, "记录处置").Key(s.key("ro-d-submit")).Shrink(0).OnClick(func() {
					if _, err := cosReconDispositionBody(st.dDay, st.dOrder, st.dKind, st.dDisp, st.dReason, st.dNote, st.dReviewer); err != nil {
						st.dispActErr, st.dispNote = "处置失败："+err.Error(), ""
						return
					}
					st.dispActErr, st.dispNote, st.dispConfirm = "", "", true
				})
			}
		})
	} else {
		ui.Text(c, "只读成员仅可查看：差异处置需所有者或运营操作。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("处置记录（%d）", len(st.dispList))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Button(c, "刷新处置").Key(s.key("ro-d-refresh")).Shrink(0).OnClick(func() { a.cosReconOpsLoadTab(s, "disposition") })
	})
	if st.dispErr != "" {
		cosHumanErrorBlock(c, p, "recon-disp-load-err", st.dispErr)
	}
	if len(st.dispList) == 0 && st.dispLoaded {
		ui.Text(c, "该日暂无处置记录。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for i, d := range st.dispList {
		if i >= 30 {
			break
		}
		line := fmt.Sprintf("%s · %s · 订单 %s · 类型 %s · %s · 审核人 %s · %s",
			cosHumanTimeOrText(d.At), orDash(d.Day), orDash(d.OrderID), cosReconKindLabel(d.Kind),
			cosReconDispositionRecordLabel(d), cosReconReviewerLabel(d.Reviewer), orDash(d.Reason))
		ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}

func (a *App) cosReconOpsClaimsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconOpsState) {
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	if st.claimsErr != "" {
		cosHumanErrorBlock(c, p, "recon-claims-load-err", st.claimsErr)
	}
	if st.claims != nil {
		sm := st.claims.Summary
		ui.Text(c, fmt.Sprintf("追价催办 · 待催办 %d 单 · 超期未回执 %d 单 · 列表 %d 条", sm.OpenTotal, sm.OpenStaleCount, len(st.claims.Items))).
			FontSize(textXs).TextColor(p.Foreground).FontWeight(600).Wrap()
	}
	ui.Text(c, "给无价趟次建催办单并登记回执（回执结果：已补价 / 人工定价 / 核销不计费 / 其它，选「其它」必须附说明；登记后该催办单关闭）。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0).Wrap()
	// 多维筛选（后端真参数：状态/责任类型/归属方/账龄；选中即重拉）
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(2, 0, 4, 0).Children(func() {
		a.cosReconClaimMenu(c, s, p, cosReconClaimMenuLabel("状态", st.claimStatus, cosReconClaimStatusOpts()), &st.claimStatus, cosReconClaimStatusOpts())
		a.cosReconClaimMenu(c, s, p, cosReconClaimMenuLabel("责任", st.claimDuty, cosReconClaimDutyOpts()), &st.claimDuty, cosReconClaimDutyOpts())
		a.cosReconClaimMenu(c, s, p, cosReconClaimMenuLabel("归属", st.claimOwner, cosReconClaimOwnerOpts()), &st.claimOwner, cosReconClaimOwnerOpts())
		a.cosReconClaimMenu(c, s, p, cosReconClaimMenuLabel("账龄", st.claimAging, cosReconClaimAgingOpts()), &st.claimAging, cosReconClaimAgingOpts())
		if cosReconClaimSig(st) != "|||" {
			cb := ui.ButtonBase(c.Key(s.key("ro-claims-filter-clear"))).Shrink(0).Label("清空筛选")
			cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
			if cb.Clicked() {
				st.claimStatus, st.claimDuty, st.claimOwner, st.claimAging = "", "", "", ""
				a.cosReconClaimsReload(s)
			}
		}
	})
	if cosReconClaimSig(st) != "|||" {
		cosLocalFilterNote(c, p, "催办多维筛选走后端参数，不是本地过滤。")
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.TextInput(c.Key(s.key("ro-c-task")), &st.claimTask).Grow(1).MinWidth(0).Placeholder("任务编号（建催办单）")
			ui.TextInput(c.Key(s.key("ro-c-op")), &st.claimOperator).Width(130).Placeholder("操作人（可空）")
			if st.claimBusy == "create" {
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.claimConfirm == "create" {
				ui.Button(c, "确认").Key(s.key("ro-c-create-ok")).Shrink(0).OnClick(func() { a.cosReconClaimCreate(s) })
				ui.Button(c, "取消").Key(s.key("ro-c-create-cancel")).Shrink(0).OnClick(func() { st.claimConfirm = "" })
			} else {
				ui.Button(c, "建催办单").Key(s.key("ro-c-create")).Shrink(0).OnClick(func() {
					if strings.TrimSpace(st.claimTask) == "" {
						st.claimActErr, st.claimNote = "建催办单失败：任务编号必填", ""
						return
					}
					st.claimActErr, st.claimNote, st.claimConfirm = "", "", "create"
				})
			}
		})
	}
	if st.claimActErr != "" {
		cosHumanErrorBlock(c, p, "recon-claim-act-err", st.claimActErr)
	}
	if st.claimNote != "" && st.claimActErr == "" {
		ui.Text(c, st.claimNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if st.claims == nil && st.claimBusy == "load" {
		ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	if st.claims != nil {
		for _, cl := range st.claims.Items {
			ui.Column(c.Key("ro-claim-"+cl.ID)).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, cl.ID+" · "+cl.TaskNo).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).Wrap()
					g2Badge(c, cosFareClaimStatusLabel(cl.Status), p.MutedForeground, ui.Color{}, p.Border)
				})
				lines := []string{
					"责任类型：" + cosFareClaimDutyLabel(cl.Duty),
					"归属方：" + cosFareClaimOwnerLabel(cl.OwnerSide),
					"账龄：" + cosFareClaimAgingLabel(cl.AgingBucket),
					"任务日期：" + orDash(cl.TaskDate),
				}
				if cl.Km != nil {
					lines = append(lines, fmt.Sprintf("里程：%.1f 公里", *cl.Km))
				}
				if cl.EstimatedCents != nil {
					lines = append(lines, "预估："+cosMoneyCentsText(*cl.EstimatedCents))
				}
				if cl.ReceiptResult != "" {
					rc := "回执：" + cosFareClaimResultLabel(cl.ReceiptResult)
					if cl.ReceiptBy != "" {
						rc += " · 操作人 " + cosReconReviewerLabel(cl.ReceiptBy)
					}
					if cl.ReceiptAt != "" {
						rc += " · " + cosHumanTimeOrText(cl.ReceiptAt)
					}
					if n := strings.TrimSpace(cl.ReceiptNote); n != "" && (cosHumanHasHan(n) || cosHumanIDLike(n)) {
						rc += " · " + n
					}
					lines = append(lines, rc)
				}
				ui.Text(c, strings.Join(lines, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if canWrite && cl.Status == "open" {
					if st.claimReceiptID != cl.ID {
						ui.Button(c, "登记回执").Key(s.key("ro-claim-open-" + cl.ID)).Shrink(0).OnClick(func() {
							st.claimReceiptID, st.claimResult, st.claimReceiptNote, st.claimConfirm, st.claimActErr = cl.ID, "rebilled", "", "", ""
						})
					} else {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
							ui.PopoverMenuButton(c, cosFareClaimResultLabel(st.claimResult), func(m *ui.Menu) {
								for _, r := range []string{"rebilled", "manual_priced", "written_no_charge", "other"} {
									if m.Item(cosFareClaimResultLabel(r)).Checked(st.claimResult == r).Chosen() {
										st.claimResult = r
										st.claimConfirm = ""
									}
								}
							})
							ui.TextInput(c.Key(s.key("ro-claim-note-"+cl.ID)), &st.claimReceiptNote).Grow(1).MinWidth(0).Placeholder("说明（选「其它」时必填，≤500 字）")
							ui.TextInput(c.Key(s.key("ro-claim-op-"+cl.ID)), &st.claimReceiptOperator).Width(110).Placeholder("操作人")
						})
						ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Button(c, "收起").Key(s.key("ro-claim-close-" + cl.ID)).Shrink(0).OnClick(func() { st.claimReceiptID, st.claimConfirm, st.claimActErr = "", "", "" })
							ui.Box(c).Grow(1)
							if st.claimBusy == "receipt:"+cl.ID {
								ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							} else if st.claimConfirm == "receipt" {
								ui.Text(c, "确认登记回执？登记后该催办单将关闭。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
								ui.Button(c, "取消").Key(s.key("ro-claim-rcancel-" + cl.ID)).Shrink(0).OnClick(func() { st.claimConfirm = "" })
								ui.Button(c, "确认回执").Key(s.key("ro-claim-rok-" + cl.ID)).Shrink(0).OnClick(func() { a.cosReconClaimReceipt(s, cl.ID) })
							} else {
								ui.Button(c, "登记回执").Key(s.key("ro-claim-rsubmit-" + cl.ID)).Shrink(0).OnClick(func() {
									res := strings.TrimSpace(st.claimResult)
									if res == "other" && strings.TrimSpace(st.claimReceiptNote) == "" {
										st.claimActErr = "回执失败：回执结果选择「其它」时必须填写说明"
										return
									}
									if strings.TrimSpace(st.claimReceiptOperator) == "" {
										st.claimActErr = "回执失败：操作人必填"
										return
									}
									st.claimActErr, st.claimConfirm = "", "receipt"
								})
							}
						})
					}
				}
			})
		}
		// 加载更多（offset 续拉）
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if st.claimBusy == "more" {
				ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else if !st.claimMoreEnded && len(st.claims.Items) > 0 {
				mb := ui.ButtonBase(c.Key(s.key("ro-claims-more"))).Shrink(0).Label("加载更多")
				mb.Children(func() { ui.Text(c, "加载更多").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
				if mb.Clicked() {
					a.cosReconClaimsMore(s)
				}
			} else if st.claimMoreEnded {
				ui.Text(c, "已加载全部催办单").FontSize(textXs).TextColor(p.MutedForeground)
			}
		})
	}
}

func (a *App) cosReconOpsAppealsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconOpsState) {
	ui.Text(c, "申诉包草案：从最新对账报告挑出该对外申诉的行（只读；不改任何数据；CSV 导出可走旧导出或后续原生下载）。").
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("ro-a-min")), &st.appealMin).Width(130).Placeholder("最小差额（分）")
		if st.appealBusy {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "刷新草案").Key(s.key("ro-a-load")).Shrink(0).OnClick(func() {
				st.appealsLoaded = false
				a.cosReconOpsLoadTab(s, "appeals")
			})
		}
	})
	if st.appealsErr != "" {
		cosHumanErrorBlock(c, p, "recon-appeals-load-err", st.appealsErr)
	}
	if st.appeals != nil {
		ui.Text(c, "摘要："+cosHumanMapText(st.appeals.Summary)).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if len(st.appeals.Rows) == 0 {
			ui.Text(c, "没有需要对外申诉的行。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		for i, row := range st.appeals.Rows {
			if i >= 40 {
				break
			}
			line := cosHumanMapText(row)
			if line == "" || line == "暂无" {
				line = "申诉明细（详见技术详情）"
			}
			ui.Text(c, fmt.Sprintf("%d. %s", i+1, line)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
		}
		if len(st.appeals.Rows) > 40 {
			ui.Text(c, fmt.Sprintf("仅显示前 40 / %d 行。", len(st.appeals.Rows))).FontSize(textXs).TextColor(p.MutedForeground)
		}
		cosHumanTechFold(c, p, "recon-appeals", cosHumanJSON(st.appeals))
	}
}

func (a *App) cosReconOpsMonthlyTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconOpsState) {
	ui.Text(c, "月结对账单（按客户聚合承诺；系统算的账，客户侧核对用；发不发客户由人决定，本表不涉及收钱）。").
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("ro-m-month")), &st.month).Width(100).Placeholder("YYYY-MM")
		ui.PopoverMenuButton(c, func() string {
			if st.monthIncludeTest {
				return "含测试残留"
			}
			return "不含测试残留"
		}(), func(m *ui.Menu) {
			if m.Item("不含测试残留（滤除测试数据）").Checked(!st.monthIncludeTest).Chosen() {
				st.monthIncludeTest = false
				st.monthlyLoaded = false
			}
			if m.Item("含测试残留（包含测试数据）").Checked(st.monthIncludeTest).Chosen() {
				st.monthIncludeTest = true
				st.monthlyLoaded = false
			}
		})
		if st.monthlyBusy {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "查询月结").Key(s.key("ro-m-load")).Shrink(0).OnClick(func() {
				st.monthPage = 1
				st.monthlyLoaded = false
				a.cosReconOpsLoadTab(s, "monthly")
			})
		}
	})
	if st.monthlyErr != "" {
		cosHumanErrorBlock(c, p, "recon-monthly-err", st.monthlyErr)
	}
	if st.monthly != nil {
		ms := st.monthly
		ui.Text(c, fmt.Sprintf("月份 %s · 客户 %d 个 · 第 %d 页（每页 %d 条，共 %d 条）· 合计 %s · 排除测试 %d / 零元 %d",
			ms.Month, len(ms.Customers), ms.Page, ms.PageSize, ms.TotalCount, cosMoneyCentsText(ms.TotalCents), ms.ExcludedTestCount, ms.ExcludedZeroCount)).
			FontSize(textXs).TextColor(p.Foreground).FontWeight(600).Margin(4, 0, 0, 0).Wrap()
		if ms.Note != "" {
			ui.Text(c, ms.Note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		for _, cu := range ms.Customers {
			ui.Column(c.Key("ro-month-"+cu.CustomerID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Text(c, fmt.Sprintf("客户 %s · %d 条 · %s", cu.CustomerID, cu.Count, cosMoneyCentsText(cu.AmountCents))).
					FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
				for i, rw := range cu.Rows {
					if i >= 5 {
						break
					}
					ui.Text(c, fmt.Sprintf("  %s · %s · %s · %s · %s", rw.ID, orDash(rw.OrderID), orDash(rw.ExternalTaskNo), cosMoneyCentsText(rw.AmountCents), cosReconMonthStatusLabel(rw.Status))).
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				if len(cu.Rows) > 5 {
					ui.Text(c, fmt.Sprintf("  … 共 %d 行", len(cu.Rows))).FontSize(textXs).TextColor(p.MutedForeground)
				}
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if ms.Page > 1 {
				ui.Button(c, "上一页").Key(s.key("ro-m-prev")).Shrink(0).OnClick(func() {
					st.monthPage = ms.Page - 1
					st.monthlyLoaded = false
					a.cosReconOpsLoadTab(s, "monthly")
				})
			}
			if ms.Page*ms.PageSize < ms.TotalCount {
				ui.Button(c, "下一页").Key(s.key("ro-m-next")).Shrink(0).OnClick(func() {
					st.monthPage = ms.Page + 1
					st.monthlyLoaded = false
					a.cosReconOpsLoadTab(s, "monthly")
				})
			}
		})
	}
}
