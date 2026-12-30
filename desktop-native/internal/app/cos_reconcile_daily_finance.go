package app

// 无人车对账第 5 个 tab「每日应收应付」（2026-12-30 创始人拍板口径；前端先行，后端另一线程实现）。
//
// 接口契约（挂在既有 /v1/tenants/{t}/reconcile/ 前缀下）：
//
//	GET  /reconcile/daily-finance?day=YYYY-MM-DD          → {day, rows[], summary{}, edip{}}
//	PUT  /reconcile/daily-finance/{vehicle_code}?day=     → 单行保存（返回落库回读行）
//	POST /reconcile/daily-finance/confirm                 → {day, vehicle_codes[], confirm, note} 批量确认/取消
//	POST /reconcile/daily-finance/day-confirm             → {day, receivable_cents?, source?, note} 日应收确认
//	POST /reconcile/daily-finance/edip-review             → {day, review_status, note} EDIP 差异审核留痕（契约外补充，待后端对齐）
//
// 口径（2026-12-30 最终）：
//   - 车辆性质（vehicle_status：续租/备用/临时/停用/退租）与当日实际使用（usage_state：
//     运营使用/备用在用/备用闲置/维修/停用/退租）分开，运营每天逐车确认两者；
//   - 日租金/当日成本 = 系统按成本模型自动算（只读，无手填）；无成本 → 「待补」+ 原因，不编造；
//     所有在册车辆每天照常计成本（备用被使用=运营使用/备用在用照常计），不「备用一刀切不计」；
//   - 应收 = 平台账；EDIP 逐任务收入汇总只做对比（未接入/失败中文降级，不阻塞主流程）；
//   - 写操作 owner/ops（后端 require_card_writer）；viewer 与控制台 drill-in 只读；
//   - 确认后允许修改（后端 event_log before/after 留痕，无 N 天锁定）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

// cosReconDFRow 一行 = 一个业务日的一台车（vehicle_code 唯一；车牌只是展示维度，可能重复）。
// 指针字段 = 「没值」（NULL≠0）：daily_rent_cents/daily_cost_cents/rent_paid_cents/today_task_count。
type cosReconDFRow struct {
	VehicleCode       string `json:"vehicle_code"`
	PlateNo           string `json:"plate_no"`
	Model             string `json:"model"`
	ArchiveStatus     string `json:"archive_status"`
	LeaseStartDate    string `json:"lease_start_date"`
	LeaseEndDate      string `json:"lease_end_date"`
	UseMode           string `json:"use_mode"`
	UsageType         string `json:"usage_type"`
	CostModelName     string `json:"cost_model_name"`
	VehicleStatus     string `json:"vehicle_status"` // 性质：renewal/backup/temporary/inactive/returned（空=未确认）
	UsageState        string `json:"usage_state"`    // 当日使用：active/backup_in_use/backup_idle/maintenance/inactive/returned（空=未确认）
	TodayTaskCount    *int   `json:"today_task_count"`
	BillingMode       string `json:"billing_mode"`
	BillingModeAlt    string `json:"current_billing_mode"` // 后端字段名兼容位（档案原始键名）
	DailyRentCents    *int   `json:"daily_rent_cents"`
	DailyCostCents    *int   `json:"daily_cost_cents"`
	CostSource        string `json:"cost_source"`
	CostMissingReason string `json:"cost_missing_reason"`
	RentPaid          bool   `json:"rent_paid"`
	RentPaidAt        string `json:"rent_paid_at"`
	RentPaidCents     *int   `json:"rent_paid_cents"`
	RentVoucher       string `json:"rent_voucher"`
	Confirmed         bool   `json:"confirmed"`
	ConfirmedBy       string `json:"confirmed_by"`
	ConfirmedAt       string `json:"confirmed_at"`
	Notes             string `json:"notes"`
}

// billingMode 计费方式取值：billing_mode 优先，回落档案原始键 current_billing_mode。
func (r *cosReconDFRow) billingMode() string {
	if s := strings.TrimSpace(r.BillingMode); s != "" {
		return s
	}
	return strings.TrimSpace(r.BillingModeAlt)
}

// cosReconDFEdip EDIP 对比块（只对比、不参与应收；未接入/失败 status=unavailable 中文降级）。
type cosReconDFEdip struct {
	Status          string `json:"status"` // ok | unavailable
	Detail          string `json:"detail"`
	IncomeCents     *int   `json:"income_cents"`
	TaskCount       *int   `json:"task_count"`
	SuppressedCount *int   `json:"suppressed_count"`
	ReviewStatus    string `json:"review_status"` // pending | reviewed | discrepancy（默认 pending）
	ReviewNote      string `json:"review_note"`
}

// cosReconDFSummary 服务端汇总（字段可选；页面主数字以 rows 本地重算为准，只读应收确认状态）。
type cosReconDFSummary struct {
	ReceivableStatus string `json:"receivable_status"` // confirmed | pending
	ReceivableCents  *int   `json:"receivable_cents"`
	ReceivableSource string `json:"receivable_source"`
	ReceivableBy     string `json:"receivable_confirmed_by"`
	ReceivableAt     string `json:"receivable_confirmed_at"`
}

type cosReconDFResp struct {
	Day     string            `json:"day"`
	Rows    []cosReconDFRow   `json:"rows"`
	Summary cosReconDFSummary `json:"summary"`
	Edip    *cosReconDFEdip   `json:"edip"`
}

// ---- 请求 ----

// cosReconDFDo 通用 JSON 请求（GET 之外的写口也走它：错误统一 cosErrf 带 HTTP 状态，
// 主文案中文映射不丢状态码）。path 不含 /v1/tenants/{t} 前缀。
func (c *cosClient) cosReconDFDo(tenant, method, path string, body map[string]any, out any) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	var rdr io.Reader
	if raw != nil {
		rdr = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+path, rdr)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.hc
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		msg := ""
		var pe struct {
			Detail any    `json:"detail"`
			Title  string `json:"title"`
		}
		if json.Unmarshal(data, &pe) == nil {
			if s, ok := pe.Detail.(string); ok && strings.TrimSpace(s) != "" {
				msg = s
			} else if strings.TrimSpace(pe.Title) != "" {
				msg = pe.Title
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("请求失败（HTTP %d）", resp.StatusCode)
		}
		return cosErrf(resp.StatusCode, "%s", msg)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (c *cosClient) cosReconDFGetFor(tenant, day string) (*cosReconDFResp, error) {
	path := "/reconcile/daily-finance"
	if d := strings.TrimSpace(day); d != "" {
		path += "?day=" + urlQueryEscape(d)
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	out, derr := cosDecodeSource[cosReconDFResp](b)
	if derr != nil {
		return nil, derr
	}
	return &out, nil
}

// cosReconDFPutFor 单行保存；返回落库回读行（页面用它回显，避免整页重拉闪烁）。
func (c *cosClient) cosReconDFPutFor(tenant, day, vehicleCode string, body map[string]any) (*cosReconDFRow, error) {
	path := "/reconcile/daily-finance/" + url.PathEscape(strings.TrimSpace(vehicleCode))
	if d := strings.TrimSpace(day); d != "" {
		path += "?day=" + urlQueryEscape(d)
	}
	var out cosReconDFRow
	if err := c.cosReconDFDo(tenant, "PUT", path, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosReconDFConfirmFor(tenant string, body map[string]any) error {
	return c.cosReconDFDo(tenant, "POST", "/reconcile/daily-finance/confirm", body, nil)
}

func (c *cosClient) cosReconDFDayConfirmFor(tenant string, body map[string]any) error {
	return c.cosReconDFDo(tenant, "POST", "/reconcile/daily-finance/day-confirm", body, nil)
}

// cosReconDFEdipReviewFor EDIP 差异审核留痕（event_log op=daily_finance_edip_review）。
// 契约清单未列此端点：设计 §5 只定义了留痕动作，先按此路径实现，待后端对齐。
func (c *cosClient) cosReconDFEdipReviewFor(tenant string, body map[string]any) error {
	return c.cosReconDFDo(tenant, "POST", "/reconcile/daily-finance/edip-review", body, nil)
}

// ---- 纯函数（测试靶） ----

// cosDFVehicleStatusOpts 车辆性质 5 态（COS 侧运营确认；平台无「续租/临时」字段）。
func cosDFVehicleStatusOpts() [][2]string {
	return [][2]string{
		{"renewal", "续租"}, {"backup", "备用"}, {"temporary", "临时"},
		{"inactive", "停用"}, {"returned", "退租"},
	}
}

func cosDFVehicleStatusLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "未确认"
	}
	for _, o := range cosDFVehicleStatusOpts() {
		if o[0] == s {
			return o[1]
		}
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "未确认"
}

// cosDFUsageStateOpts 当日实际使用 6 态（与「性质」分开；「备用」和「备用在用」是两回事）。
func cosDFUsageStateOpts() [][2]string {
	return [][2]string{
		{"active", "运营使用"}, {"backup_in_use", "备用在用"}, {"backup_idle", "备用闲置"},
		{"maintenance", "维修"}, {"inactive", "停用"}, {"returned", "退租"},
	}
}

func cosDFUsageStateLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "未确认"
	}
	for _, o := range cosDFUsageStateOpts() {
		if o[0] == s {
			return o[1]
		}
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "未确认"
}

// cosDFBillingModeLabel 计费方式标注：免费/分成车无租金概念但照常确认状态。
func cosDFBillingModeLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "monthly_rent":
		return "月租"
	case "free":
		return "免费车"
	case "share":
		return "分成车"
	}
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "计费方式待核"
}

// cosDFCostSourceLabel 成本来源：系统成本自动算；空来源+空金额 = 待补（不编造）。
func cosDFCostSourceLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "system", "cost_model":
		return "系统成本"
	case "manual":
		return "人工调整"
	}
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "系统成本"
}

// cosDFLeaseText 租赁期展示：起 ~ 止（缺任一端显示「—」）。
func cosDFLeaseText(start, end string) string {
	s, e := strings.TrimSpace(start), strings.TrimSpace(end)
	if s == "" && e == "" {
		return "—"
	}
	if s == "" {
		s = "—"
	}
	if e == "" {
		e = "—"
	}
	return s + " ~ " + e
}

// cosDFYuanToCents 「元」文本 → 整数分（字符串拆分，不用浮点，避免精度漂移）。
// 返回 ok=false 表示格式不对（含负数/多余小数位）；空串由调用方单独判。
func cosDFYuanToCents(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, false
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
		if len(fracPart) > 2 {
			return 0, false
		}
	}
	if intPart == "" {
		intPart = "0"
	}
	yuan, err := strconv.Atoi(intPart)
	if err != nil || yuan < 0 {
		return 0, false
	}
	if fracPart == "" {
		fracPart = "00"
	}
	for len(fracPart) < 2 {
		fracPart += "0"
	}
	fen, err := strconv.Atoi(fracPart)
	if err != nil || fen < 0 {
		return 0, false
	}
	return yuan*100 + fen, true
}

// cosDFLocalSummary 本地汇总（主数字用 rows 重算，不依赖后端 summary 字段名收敛）。
type cosDFLocalSummary struct {
	Total, Confirmed, Unconfirmed int
	PaidCount, UnpaidCount        int
	ByStatus, ByUsage             map[string]int
	RentCents, CostCents          int // 已录金额合计（NULL 不计入，另计 MissingCostCount）
	PaidCentsSum                  int
	MissingCostCount              int
}

func cosDFSummarize(rows []cosReconDFRow) cosDFLocalSummary {
	sm := cosDFLocalSummary{ByStatus: map[string]int{}, ByUsage: map[string]int{}}
	for i := range rows {
		r := &rows[i]
		sm.Total++
		if r.Confirmed {
			sm.Confirmed++
		} else {
			sm.Unconfirmed++
		}
		if r.RentPaid {
			sm.PaidCount++
		} else {
			sm.UnpaidCount++
		}
		sm.ByStatus[cosDFVehicleStatusLabel(r.VehicleStatus)]++
		sm.ByUsage[cosDFUsageStateLabel(r.UsageState)]++
		if r.DailyRentCents != nil {
			sm.RentCents += *r.DailyRentCents
		} else {
			sm.MissingCostCount++
		}
		if r.DailyCostCents != nil {
			sm.CostCents += *r.DailyCostCents
		}
		if r.RentPaidCents != nil {
			sm.PaidCentsSum += *r.RentPaidCents
		}
	}
	return sm
}

// cosDFRowVisible 逐车本地筛选（性质/使用/确认/已付未付；空 = 全部）。纯函数（测试靶）。
func cosDFRowVisible(r *cosReconDFRow, statusFilter, usageFilter, confirmedFilter, paidFilter string) bool {
	if statusFilter != "" && strings.TrimSpace(r.VehicleStatus) != statusFilter {
		return false
	}
	if usageFilter != "" && strings.TrimSpace(r.UsageState) != usageFilter {
		return false
	}
	switch confirmedFilter {
	case "confirmed":
		if !r.Confirmed {
			return false
		}
	case "unconfirmed":
		if r.Confirmed {
			return false
		}
	}
	switch paidFilter {
	case "paid":
		if !r.RentPaid {
			return false
		}
	case "unpaid":
		if r.RentPaid {
			return false
		}
	}
	return true
}

// cosDFPutBody 单行保存请求体（校验中文报错；日租金/当日成本系统算，不接受手填）。
func cosDFPutBody(status, usage string, rentPaid bool, paidAt, paidAmountYuan, voucher, notes string) (map[string]any, error) {
	st := strings.TrimSpace(status)
	us := strings.TrimSpace(usage)
	if st != "" {
		found := false
		for _, o := range cosDFVehicleStatusOpts() {
			if o[0] == st {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("车辆性质只能选择：续租 / 备用 / 临时 / 停用 / 退租")
		}
	}
	if us != "" {
		found := false
		for _, o := range cosDFUsageStateOpts() {
			if o[0] == us {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("当日使用只能选择：运营使用 / 备用在用 / 备用闲置 / 维修 / 停用 / 退租")
		}
	}
	if pa := strings.TrimSpace(paidAt); pa != "" && !cosDateIsValid(pa) {
		return nil, fmt.Errorf("付款日期格式不对，请用 2026-12-29 这种日期")
	}
	body := map[string]any{
		"vehicle_status": st, "usage_state": us, "rent_paid": rentPaid,
		"rent_paid_at": strings.TrimSpace(paidAt), "rent_voucher": strings.TrimSpace(voucher),
		"notes": strings.TrimSpace(notes),
	}
	if s := strings.TrimSpace(paidAmountYuan); s != "" {
		cents, ok := cosDFYuanToCents(s)
		if !ok {
			return nil, fmt.Errorf("实付金额格式不对，请输入如 70.00 这样的元数（不能为负）")
		}
		body["rent_paid_cents"] = cents
	}
	if len([]rune(body["rent_voucher"].(string))) > 200 {
		return nil, fmt.Errorf("凭证备注不超过 200 字")
	}
	if len([]rune(body["notes"].(string))) > 500 {
		return nil, fmt.Errorf("备注不超过 500 字")
	}
	return body, nil
}

// cosDFConfirmBody 批量确认/取消确认请求体（confirm=false 为取消确认）。
func cosDFConfirmBody(day string, vehicleCodes []string, confirm bool, note string) (map[string]any, error) {
	d := strings.TrimSpace(day)
	if d == "" {
		return nil, fmt.Errorf("请先选择业务日")
	}
	if len(vehicleCodes) == 0 {
		return nil, fmt.Errorf("请先选择要操作的车辆")
	}
	n := strings.TrimSpace(note)
	if len([]rune(n)) > 500 {
		return nil, fmt.Errorf("备注不超过 500 字")
	}
	return map[string]any{"day": d, "vehicle_codes": vehicleCodes, "confirm": confirm, "note": n}, nil
}

// cosDFDayConfirmBody 日应收确认请求体：默认平台账（不传金额）；覆盖平台账必须填备注（留痕）。
// 同时携带 EDIP 差异审核（若填了审核状态）——后端可忽略。
func cosDFDayConfirmBody(day, overrideYuan, note string, edipReviewStatus, edipNote string) (map[string]any, error) {
	d := strings.TrimSpace(day)
	if d == "" {
		return nil, fmt.Errorf("请先选择业务日")
	}
	n := strings.TrimSpace(note)
	if len([]rune(n)) > 500 {
		return nil, fmt.Errorf("备注不超过 500 字")
	}
	body := map[string]any{"day": d, "note": n}
	if s := strings.TrimSpace(overrideYuan); s != "" {
		cents, ok := cosDFYuanToCents(s)
		if !ok {
			return nil, fmt.Errorf("覆盖金额格式不对，请输入如 2282.50 这样的元数（不能为负）")
		}
		if n == "" {
			return nil, fmt.Errorf("覆盖平台账口径必须填写备注（说明为什么改）")
		}
		body["receivable_cents"] = cents
		body["source"] = "manual"
	}
	if rs := strings.TrimSpace(edipReviewStatus); rs != "" {
		body["edip_review_status"] = rs
		if len([]rune(strings.TrimSpace(edipNote))) > 500 {
			return nil, fmt.Errorf("差异备注不超过 500 字")
		}
		body["edip_review_note"] = strings.TrimSpace(edipNote)
	}
	return body, nil
}

// cosDFEdipReviewBody EDIP 差异审核请求体（只留痕，不写回 EDIP、不改应收）。
func cosDFEdipReviewBody(day, reviewStatus, note string) (map[string]any, error) {
	d := strings.TrimSpace(day)
	if d == "" {
		return nil, fmt.Errorf("请先选择业务日")
	}
	switch strings.TrimSpace(reviewStatus) {
	case "pending", "reviewed", "discrepancy":
	default:
		return nil, fmt.Errorf("差异状态只能选择：待核对 / 已核对 / 有差异")
	}
	n := strings.TrimSpace(note)
	if len([]rune(n)) > 500 {
		return nil, fmt.Errorf("差异备注不超过 500 字")
	}
	return map[string]any{"day": d, "review_status": strings.TrimSpace(reviewStatus), "note": n}, nil
}

func cosDFEdipReviewLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "reviewed":
		return "已核对"
	case "discrepancy":
		return "有差异"
	}
	return "待核对"
}

func cosDFEdipReviewOpts() [][2]string {
	return [][2]string{{"pending", "待核对"}, {"reviewed", "已核对"}, {"discrepancy", "有差异"}}
}

// cosDFEdipDiffText EDIP 收入 − 我方应收 的差额文本；任一方未知 = 「—」。
func cosDFEdipDiffText(incomeCents *int, receivableCents *int) string {
	if incomeCents == nil || receivableCents == nil {
		return "—"
	}
	return cosDeltaMoneyText(*incomeCents - *receivableCents)
}

// cosDFEdipRatioText 差异率（差异÷应收；应收=0 或未知显示「—」）。展示用，非金额。
func cosDFEdipRatioText(incomeCents, receivableCents *int) string {
	if incomeCents == nil || receivableCents == nil || *receivableCents == 0 {
		return "—"
	}
	pct := float64(*incomeCents-*receivableCents) / float64(*receivableCents) * 100
	sign := "+"
	if pct < 0 {
		sign = ""
	}
	return fmt.Sprintf("%s%.1f%%", sign, pct)
}

func cosDFIntText(v *int) string {
	if v == nil {
		return "—"
	}
	return strconv.Itoa(*v)
}

// ---- 状态与拉取 ----

// cosDFEditForm 单车编辑草稿（金额输入用「元」文本，保存前转整数分）。
type cosDFEditForm struct {
	VehicleCode     string
	VehicleStatus   string
	UsageState      string
	RentPaid        bool
	RentPaidAt      string
	RentPaidAmountY string
	RentVoucher     string
	Notes           string
}

type cosReconDailyFinState struct {
	tenant     string
	day        cosListFilterState
	fetchedDay string
	fetching   bool
	loading    bool
	err        string
	data       *cosReconDFResp
	// 本地筛选（无后端参数，页面本地过滤并标注）
	filterStatus, filterUsage, filterConfirmed, filterPaid string
	// 单车编辑
	editing     *cosDFEditForm
	editBusy    bool
	editConfirm bool
	editErr     string
	editNote    string
	// 单行确认（二次确认用 vehicle_code）
	confirmCode string
	// 批量
	batch          map[string]bool
	batchConfirm   bool
	batchUnconfirm bool
	// 日应收确认
	dayOverrideY string
	dayNote      string
	dayBusy      bool
	dayConfirm   bool
	dayActErr    string
	dayNoteMsg   string
	// EDIP 差异审核
	edipReviewStatus string
	edipReviewDraft  string // 差异备注输入草稿（对齐落库值）
	edipReviewBusy   bool
	edipReviewErr    string
	edipReviewMsg    string // 保存结果提示
}

var cosreconDailyFinSt *cosReconDailyFinState

func cosReconDailyFinGetState() *cosReconDailyFinState {
	if cosreconDailyFinSt == nil {
		cosreconDailyFinSt = &cosReconDailyFinState{batch: map[string]bool{}, edipReviewStatus: "pending"}
	}
	return cosreconDailyFinSt
}

// cosReconDailyFinResetForTenant 换租户/换业务日清草稿与旧数据（确认草稿不跨租户残留）。
func cosReconDailyFinResetForTenant(st *cosReconDailyFinState, tenant string) {
	if st.tenant == tenant {
		return
	}
	st.tenant = tenant
	st.data, st.err, st.fetchedDay = nil, "", ""
	st.editing, st.editErr, st.editNote, st.editConfirm, st.editBusy = nil, "", "", false, false
	st.confirmCode, st.batch, st.batchConfirm, st.batchUnconfirm = "", map[string]bool{}, false, false
	st.dayOverrideY, st.dayNote, st.dayBusy, st.dayConfirm, st.dayActErr, st.dayNoteMsg = "", "", false, false, "", ""
	st.edipReviewMsg, st.edipReviewErr = "", ""
	st.edipReviewStatus = "pending"
}

func (a *App) cosReconDailyFinFetch(s *cosPanel) {
	st := cosReconDailyFinGetState()
	if st.fetching {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	cosReconDailyFinResetForTenant(st, cur)
	day := st.day.cosListFilterDay()
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosReconDFResp, error) {
			return s.client.cosReconDFGetFor(cur, day)
		})
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data, st.fetchedDay = cur, cosHumanError(err), nil, ""
				return
			}
			st.tenant, st.data, st.err, st.fetchedDay = cur, data, "", day
			// EDIP 审核草稿对齐最新落库值。
			if data.Edip != nil {
				if rs := strings.TrimSpace(data.Edip.ReviewStatus); rs != "" {
					st.edipReviewStatus = rs
				}
				st.edipReviewDraft = strings.TrimSpace(data.Edip.ReviewNote)
			}
		})
	}()
}

// ---- 视图 ----

func (a *App) cosReconDailyFinTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosReconDailyFinGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		cosConsoleDrillEmptyView(c, p)
		return
	}
	cosReconDailyFinResetForTenant(st, cur)
	if !st.fetching && !st.loading && (st.tenant != cur || st.fetchedDay != st.day.cosListFilterDay() || (st.data == nil && st.err == "")) {
		a.cosReconDailyFinFetch(s)
	}
	// 写权限：owner/ops 可写；viewer 只读；控制台 drill-in 只读（后端写闸也会拒平台管理员）。
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)

	ui.Text(c, "每日应收应付：车辆性质与当日使用分开逐车确认；日租金/当日成本按系统成本自动算（无成本标待补）；应收=平台账，EDIP 收入只对比。确认后仍可修改（写审计留痕）。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()

	// 业务日（与对账页同款单日筛选：今天/昨天/自定义）。
	ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Padding(0, 0, 4, 0).Children(func() {
		cosDateRangeBar(c, p, s.key("df-day"), &st.day, cosDayPresets(), func() { st.fetchedDay = "" })
		cosClearFiltersLink(c, p, s.key("df-day-clear"), &st.day, func() { st.fetchedDay = "" })
		ui.Button(c, "重新加载").Key(s.key("df-reload")).Shrink(0).OnClick(func() { st.fetchedDay = "" })
	})

	if st.tenant == cur && st.err != "" && st.data == nil {
		cosHumanErrorBlock(c, p, "df-load-err", st.err)
		ui.Button(c, "重试").Key(s.key("df-retry")).Shrink(0).OnClick(func() { st.fetchedDay = ""; a.cosReconDailyFinFetch(s) })
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}

	rows := st.data.Rows
	sm := cosDFSummarize(rows)
	a.cosDFSummaryCards(c, p, st, sm)
	a.cosDFEdipBlock(c, s, p, st, canWrite, sm)

	if len(rows) == 0 {
		ui.Text(c, "当日暂无车辆清单。车辆档案同步每 30 分钟一次，可能滞后；稍后重试。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		return
	}

	// 本地筛选（后端无筛选参数：本地过滤 + 标注）。
	ui.Row(c).FillWidth().Wrap().Gap(6).Margin(8, 0, 4, 0).Children(func() {
		a.cosDFMenu(c, s, p, "性质", &st.filterStatus, append([][2]string{{"", "全部性质"}}, cosDFVehicleStatusOpts()...))
		a.cosDFMenu(c, s, p, "使用", &st.filterUsage, append([][2]string{{"", "全部使用"}}, cosDFUsageStateOpts()...))
		a.cosDFMenu(c, s, p, "确认", &st.filterConfirmed, [][2]string{{"", "全部"}, {"confirmed", "已确认"}, {"unconfirmed", "未确认"}})
		a.cosDFMenu(c, s, p, "支付", &st.filterPaid, [][2]string{{"", "全部"}, {"paid", "已付租金"}, {"unpaid", "未付租金"}})
	})
	cosLocalFilterNote(c, p, "逐车筛选为当前清单本地过滤，不影响确认与汇总。")

	// 逐车列表：按车牌分组（车牌不唯一是常态；唯一键 vehicle_code，同牌多车分列并标注）。
	visible := make([]cosReconDFRow, 0, len(rows))
	for _, r := range rows {
		rw := r
		if cosDFRowVisible(&rw, st.filterStatus, st.filterUsage, st.filterConfirmed, st.filterPaid) {
			visible = append(visible, rw)
		}
	}
	if len(visible) == 0 {
		ui.Text(c, "没有符合筛选条件的车辆。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
	plateCounts := map[string]int{}
	for i := range visible {
		plate := strings.TrimSpace(visible[i].PlateNo)
		if plate == "" {
			plate = "（无车牌）"
		}
		plateCounts[plate]++
	}
	grouped := map[string][]int{}
	var plateOrder []string
	for i := range visible {
		plate := strings.TrimSpace(visible[i].PlateNo)
		if plate == "" {
			plate = "（无车牌）"
		}
		if _, ok := grouped[plate]; !ok {
			plateOrder = append(plateOrder, plate)
		}
		grouped[plate] = append(grouped[plate], i)
	}
	for _, plate := range plateOrder {
		idxs := grouped[plate]
		header := "车牌 " + plate
		if plateCounts[plate] > 1 {
			header += fmt.Sprintf("（同牌多车 %d 台）", plateCounts[plate])
		}
		ui.Text(c, header).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
		for _, i := range idxs {
			a.cosDFRowCard(c, s, p, &visible[i], canWrite, st)
		}
	}

	// 未确认提示。
	if sm.Unconfirmed > 0 {
		ui.Text(c, fmt.Sprintf("今日还有 %d 台未确认（性质与当日使用都填了才能确认）。", sm.Unconfirmed)).
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(8, 0, 0, 0).Wrap()
	}

	// 批量确认 / 取消确认（owner/ops）。
	if canWrite {
		n := len(st.batch)
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(10, 0, 0, 0).Children(func() {
			ui.Text(c, fmt.Sprintf("已选 %d 台", n)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			if st.batchConfirm {
				ui.Text(c, "确认批量确认所选车辆？（要求性质与当日使用已填）"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("df-batch-cancel")).Shrink(0).OnClick(func() { st.batchConfirm = false })
				ui.Button(c, "确认批量确认").Key(s.key("df-batch-ok")).Shrink(0).OnClick(func() { a.cosDFBatchConfirm(s, true) })
			} else if st.batchUnconfirm {
				ui.Text(c, "确认取消所选车辆的确认状态？（原确认记录保留在审计里）").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("df-batch-uncancel")).Shrink(0).OnClick(func() { st.batchUnconfirm = false })
				ui.Button(c, "确认取消确认").Key(s.key("df-batch-unok")).Shrink(0).OnClick(func() { a.cosDFBatchConfirm(s, false) })
			} else {
				ui.Button(c, "批量确认").Key(s.key("df-batch-go")).Shrink(0).OnClick(func() {
					if n == 0 {
						st.editErr = "批量确认失败：请先在车辆行上点「加入批量」选择车辆"
						return
					}
					st.editErr, st.batchConfirm, st.batchUnconfirm = "", true, false
				})
				ui.Button(c, "批量取消确认").Key(s.key("df-batch-un-go")).Shrink(0).OnClick(func() {
					if n == 0 {
						st.editErr = "取消确认失败：请先选择车辆"
						return
					}
					st.editErr, st.batchConfirm, st.batchUnconfirm = "", false, true
				})
			}
		})
	}

	// 日应收确认（默认平台账；覆盖需备注）。
	a.cosDFDayConfirmBlock(c, s, p, st, canWrite)

	if st.editErr != "" {
		cosHumanErrorBlock(c, p, "df-act-err", st.editErr)
	}
	if st.editNote != "" && st.editErr == "" {
		ui.Text(c, st.editNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
	}
}

// cosDFMenu 单选筛选菜单（选中即生效；label 前缀 + 当前选中中文）。
func (a *App) cosDFMenu(c *ui.Context, s *cosPanel, p *theme.Palette, prefix string, cur *string, opts [][2]string) {
	_ = s
	_ = p
	label := prefix + "：全部"
	for _, o := range opts {
		if o[0] == *cur {
			label = prefix + "：" + o[1]
			break
		}
	}
	if *cur == "" && len(opts) > 0 {
		label = prefix + "：" + opts[0][1]
	}
	ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
		for _, o := range opts {
			if m.Item(o[1]).Checked(*cur == o[0]).Chosen() {
				*cur = o[0]
			}
		}
	})
}

// cosDFSummaryCards 汇总一行：车辆数/已确认/未确认/在用/备用在用/备用闲置/停用/退租/应付/已付/未付/每日总成本/待补。
func (a *App) cosDFSummaryCards(c *ui.Context, p *theme.Palette, st *cosReconDailyFinState, sm cosDFLocalSummary) {
	ui.Column(c.Key("cos-df-summary")).FillWidth().Padding(10).Margin(2, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		line1 := fmt.Sprintf("车辆 %d 台 · 已确认 %d · 未确认 %d · 待补成本 %d 台", sm.Total, sm.Confirmed, sm.Unconfirmed, sm.MissingCostCount)
		ui.Text(c, line1).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		usageLine := fmt.Sprintf("运营使用 %d · 备用在用 %d · 备用闲置 %d · 维修 %d · 停用 %d · 退租 %d",
			sm.ByUsage["运营使用"], sm.ByUsage["备用在用"], sm.ByUsage["备用闲置"],
			sm.ByUsage["维修"], sm.ByUsage["停用"], sm.ByUsage["退租"])
		ui.Text(c, usageLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		moneyLine := fmt.Sprintf("应付租金 %s · 已付 %s（%d 台）· 未付 %d 台 · 每日总成本 %s",
			cosMoneyCentsText(sm.RentCents), cosMoneyCentsText(sm.PaidCentsSum), sm.PaidCount,
			sm.UnpaidCount, cosMoneyCentsText(sm.CostCents))
		ui.Text(c, moneyLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		if sm.MissingCostCount > 0 {
			ui.Text(c, fmt.Sprintf("有 %d 台未设置成本（标待补、按 0 展示），请补录成本模型后系统自动计算。", sm.MissingCostCount)).
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		}
	})
}

// cosDFEdipBlock EDIP 收入对比（只对比不阻塞；unavailable 中文降级 + 重试）。
func (a *App) cosDFEdipBlock(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconDailyFinState, canWrite bool, sm cosDFLocalSummary) {
	day := st.day.cosListFilterDay()
	receivable := a.cosDFReceivableCents(st)
	ui.Column(c.Key("cos-df-edip")).FillWidth().Padding(10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "EDIP 平台收入对比（只对比，不改应收）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if e := st.data.Edip; e == nil || strings.TrimSpace(e.Status) != "ok" {
				g2Badge(c, "未接入", cvIndAmber(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "差异状态："+cosDFEdipReviewLabel(e.ReviewStatus), p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		e := st.data.Edip
		if e == nil || strings.TrimSpace(e.Status) != "ok" {
			detail := "EDIP 收入未接入"
			if e != nil {
				if d := strings.TrimSpace(e.Detail); d != "" && cosHumanHasHan(d) {
					detail = "EDIP 收入读取失败：" + d
				} else if d := strings.TrimSpace(e.Detail); d != "" {
					detail = "EDIP 收入读取失败，请稍后重试"
				}
			}
			ui.Text(c, detail+"。车辆确认与汇总不受影响，可稍后重试。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			ui.Button(c, "重试 EDIP 对比").Key(s.key("df-edip-retry")).Shrink(0).Margin(4, 0, 0, 0).
				OnClick(func() { st.fetchedDay = "" })
			return
		}
		diff := cosDFEdipDiffText(e.IncomeCents, receivable)
		ratio := cosDFEdipRatioText(e.IncomeCents, receivable)
		gross := "—"
		if receivable != nil {
			gross = cosMoneyCentsText(*receivable - sm.CostCents)
		}
		ui.Text(c, fmt.Sprintf("EDIP 收入 %s（完成 %s 趟 · 抑制 %s 趟） · 我方应收 %s · 差异 %s（%s） · 车辆成本 %s · 毛利 %s",
			cosMoneyCentsTextOrDash(e.IncomeCents), cosDFIntText(e.TaskCount), cosDFIntText(e.SuppressedCount),
			cosMoneyCentsTextOrDash(receivable), diff, ratio,
			cosMoneyCentsText(sm.CostCents), gross)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "毛利口径 = 我方应收 − 已录当日成本合计（待补成本的车按 0 计，可能低估）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if st.edipReviewErr != "" {
			cosHumanErrorBlock(c, p, "df-edip-review-err", st.edipReviewErr)
		}
		if st.edipReviewMsg != "" && st.edipReviewErr == "" {
			ui.Text(c, st.edipReviewMsg).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
		}
		if canWrite {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.PopoverMenuButton(c, "差异状态："+cosDFEdipReviewLabel(st.edipReviewStatus), func(m *ui.Menu) {
					for _, o := range cosDFEdipReviewOpts() {
						if m.Item(o[1]).Checked(st.edipReviewStatus == o[0]).Chosen() {
							st.edipReviewStatus = o[0]
						}
					}
				})
				ui.TextInput(c.Key(s.key("df-edip-note")), &st.edipReviewDraft).Grow(1).MinWidth(0).Placeholder("差异备注（≤500 字）")
				if st.edipReviewBusy {
					ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else {
					ui.Button(c, "保存差异审核").Key(s.key("df-edip-save")).Shrink(0).OnClick(func() { a.cosDFEdipReviewSave(s, day) })
				}
			})
		}
	})
}

func cosMoneyCentsTextOrDash(v *int) string {
	if v == nil {
		return "—"
	}
	return cosMoneyCentsText(*v)
}

// cosDFReceivableCents 我方应收 = 平台账（对账页 platform-compare 已加载则取其平台账；
// 服务端日应收确认值优先）；都没有 = nil（显示「—」，不阻塞）。
func (a *App) cosDFReceivableCents(st *cosReconDailyFinState) *int {
	if st.data != nil && st.data.Summary.ReceivableCents != nil {
		return st.data.Summary.ReceivableCents
	}
	if rs := cosreconcileGetState(); rs != nil && rs.data != nil && rs.data.Platform != nil {
		v := rs.data.Platform.Compare.PlatformCents
		return &v
	}
	return nil
}

// cosDFRowCard 逐车卡：只读信息 + owner/ops 编辑表单 + 确认。
func (a *App) cosDFRowCard(c *ui.Context, s *cosPanel, p *theme.Palette, r *cosReconDFRow, canWrite bool, st *cosReconDailyFinState) {
	ui.Column(c.Key("cos-df-row-"+r.VehicleCode)).FillWidth().Padding(9).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		// 标题行：车牌 · 车型 + 徽标。
		title := strings.TrimSpace(r.PlateNo)
		if title == "" {
			title = "（无车牌）"
		}
		if m := strings.TrimSpace(r.Model); m != "" {
			title += " · " + m
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			g2Badge(c, "性质："+cosDFVehicleStatusLabel(r.VehicleStatus), p.MutedForeground, ui.Color{}, p.Border)
			g2Badge(c, "使用："+cosDFUsageStateLabel(r.UsageState), p.MutedForeground, ui.Color{}, p.Border)
			if r.Confirmed {
				g2Badge(c, "已确认", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "待确认", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if r.RentPaid {
				g2Badge(c, "已付租金", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "未付租金", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if bm := cosDFBillingModeLabel(r.billingMode()); bm != "" {
				g2Badge(c, bm, p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		// 档案信息行。
		info := "档案 " + orDash(cosDFArchiveLabel(r.ArchiveStatus)) +
			" · 租赁期 " + cosDFLeaseText(r.LeaseStartDate, r.LeaseEndDate)
		if cm := strings.TrimSpace(r.CostModelName); cm != "" {
			info += " · 成本模型 " + cm
		}
		if r.TodayTaskCount != nil {
			info += fmt.Sprintf(" · 今日任务 %d 趟", *r.TodayTaskCount)
		}
		ui.Text(c, info).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		// 金额行：日租金/当日成本只读（系统成本自动；无成本=待补+原因，不手填）。
		ui.Text(c, a.cosDFMoneyLine(r)).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		// 已付详情 + 备注 + 确认人。
		tail := []string{}
		if r.RentPaid {
			paid := "付款日期 " + orDash(strings.TrimSpace(r.RentPaidAt))
			if r.RentPaidCents != nil {
				paid += " · 实付 " + cosMoneyCentsText(*r.RentPaidCents)
			}
			if v := strings.TrimSpace(r.RentVoucher); v != "" {
				paid += " · 凭证 " + v
			}
			tail = append(tail, paid)
		}
		if n := strings.TrimSpace(r.Notes); n != "" {
			tail = append(tail, "备注 "+n)
		}
		if r.Confirmed {
			who := strings.TrimSpace(r.ConfirmedBy)
			if who == "" {
				who = "—"
			}
			tail = append(tail, "确认 "+who+" · "+cosHumanTimeOrText(strings.TrimSpace(r.ConfirmedAt)))
		}
		if len(tail) > 0 {
			ui.Text(c, strings.Join(tail, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		// 操作区。
		if !canWrite {
			ui.Text(c, "只读成员仅可查看：每日确认需所有者或运营操作。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
			return
		}
		editing := st.editing != nil && st.editing.VehicleCode == r.VehicleCode
		batched := st.batch[r.VehicleCode]
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if !editing {
				ui.Button(c, "编辑").Key(s.key("df-edit-" + r.VehicleCode)).Shrink(0).OnClick(func() {
					st.editing = &cosDFEditForm{
						VehicleCode: r.VehicleCode, VehicleStatus: r.VehicleStatus, UsageState: r.UsageState,
						RentPaid: r.RentPaid, RentPaidAt: r.RentPaidAt, RentVoucher: r.RentVoucher, Notes: r.Notes,
					}
					if r.RentPaidCents != nil {
						st.editing.RentPaidAmountY = strconv.Itoa(*r.RentPaidCents / 100)
					}
					st.editErr, st.editNote, st.editConfirm = "", "", false
					st.confirmCode = ""
				})
				if batched {
					ui.Button(c, "移出批量").Key(s.key("df-batchrm-" + r.VehicleCode)).Shrink(0).OnClick(func() { delete(st.batch, r.VehicleCode) })
				} else {
					ui.Button(c, "加入批量").Key(s.key("df-batchadd-" + r.VehicleCode)).Shrink(0).OnClick(func() { st.batch[r.VehicleCode] = true })
				}
				if st.confirmCode == r.VehicleCode {
					ui.Button(c, "取消").Key(s.key("df-conf-no-" + r.VehicleCode)).Shrink(0).OnClick(func() { st.confirmCode = "" })
					ui.Button(c, "确认本台").Key(s.key("df-conf-ok-" + r.VehicleCode)).Shrink(0).OnClick(func() { a.cosDFConfirmOne(s, r.VehicleCode) })
				} else {
					ui.Button(c, "确认").Key(s.key("df-conf-" + r.VehicleCode)).Shrink(0).OnClick(func() {
						if strings.TrimSpace(r.VehicleStatus) == "" || strings.TrimSpace(r.UsageState) == "" {
							st.editErr = "确认失败：请先填好车辆性质与当日使用"
							return
						}
						st.editErr, st.confirmCode = "", r.VehicleCode
					})
				}
				return
			}
			// 编辑表单（日租金/当日成本系统算，这里不提供手填）。
			form := st.editing
			ui.PopoverMenuButton(c, "性质："+cosDFVehicleStatusLabel(form.VehicleStatus), func(m *ui.Menu) {
				for _, o := range cosDFVehicleStatusOpts() {
					if m.Item(o[1]).Checked(form.VehicleStatus == o[0]).Chosen() {
						form.VehicleStatus = o[0]
					}
				}
			})
			ui.PopoverMenuButton(c, "使用："+cosDFUsageStateLabel(form.UsageState), func(m *ui.Menu) {
				for _, o := range cosDFUsageStateOpts() {
					if m.Item(o[1]).Checked(form.UsageState == o[0]).Chosen() {
						form.UsageState = o[0]
					}
				}
			})
			toggleLabel := "标为未付"
			if form.RentPaid {
				toggleLabel = "标为已付"
			}
			if form.RentPaid {
				toggleLabel = "改回未付"
			}
			ui.Button(c, toggleLabel).Key(s.key("df-paid-toggle-" + r.VehicleCode)).Shrink(0).OnClick(func() { form.RentPaid = !form.RentPaid })
		})
		if editing {
			form := st.editing
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("df-paidat-"+r.VehicleCode)), &form.RentPaidAt).Width(140).Placeholder("付款日期（可留空）")
				ui.TextInput(c.Key(s.key("df-paidamt-"+r.VehicleCode)), &form.RentPaidAmountY).Width(140).Placeholder("实付金额（元，可留空）")
				ui.TextInput(c.Key(s.key("df-voucher-"+r.VehicleCode)), &form.RentVoucher).Grow(1).MinWidth(0).Placeholder("付款凭证/备注（≤200 字）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("df-notes-"+r.VehicleCode)), &form.Notes).Grow(1).MinWidth(0).Placeholder("备注（≤500 字）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Button(c, "收起").Key(s.key("df-edit-close-" + r.VehicleCode)).Shrink(0).OnClick(func() {
					st.editing, st.editConfirm, st.editErr = nil, false, ""
				})
				ui.Box(c).Grow(1)
				if st.editBusy {
					ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else if st.editConfirm {
					ui.Text(c, "确认保存此车修改？已确认的车会覆盖当前值并留审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
					ui.Button(c, "取消").Key(s.key("df-save-no-" + r.VehicleCode)).Shrink(0).OnClick(func() { st.editConfirm = false })
					ui.Button(c, "确认保存").Key(s.key("df-save-ok-" + r.VehicleCode)).Shrink(0).OnClick(func() { a.cosDFRowSave(s, r.VehicleCode) })
				} else {
					ui.Button(c, "保存").Key(s.key("df-save-" + r.VehicleCode)).Shrink(0).OnClick(func() {
						if _, err := cosDFPutBody(form.VehicleStatus, form.UsageState, form.RentPaid,
							form.RentPaidAt, form.RentPaidAmountY, form.RentVoucher, form.Notes); err != nil {
							st.editErr = "保存失败：" + err.Error()
							return
						}
						st.editErr, st.editNote, st.editConfirm = "", "", true
					})
				}
			})
		}
	})
}

// cosDFArchiveLabel 档案状态中文（未知值中文兜底，不露英文）。
func cosDFArchiveLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "—"
	}
	switch strings.ToLower(s) {
	case "active":
		return "在册"
	case "archived":
		return "已归档"
	case "returned":
		return "已退租"
	case "maintenance":
		return "维修中"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "档案待核"
}

// cosDFMoneyLine 金额行：日租金/当日成本只读 + 来源/待补标注（计费提示：备用在用照常计成本）。
func (a *App) cosDFMoneyLine(r *cosReconDFRow) string {
	parts := []string{}
	if r.DailyRentCents != nil {
		src := cosDFCostSourceLabel(r.CostSource)
		if src == "" {
			src = "系统成本"
		}
		parts = append(parts, "日租金 "+cosMoneyCentsText(*r.DailyRentCents)+"（"+src+"，系统算）")
	} else {
		reason := strings.TrimSpace(r.CostMissingReason)
		if reason == "" {
			reason = "未设置成本模型"
		}
		parts = append(parts, "日租金 待补（"+reason+"）")
	}
	if r.DailyCostCents != nil {
		parts = append(parts, "当日成本 "+cosMoneyCentsText(*r.DailyCostCents))
	}
	line := strings.Join(parts, " · ")
	if us := strings.TrimSpace(r.UsageState); us == "active" || us == "backup_in_use" {
		line += " · 当日在用车，成本照常计"
	}
	return line
}

// ---- 动作 ----

func (a *App) cosDFRowSave(s *cosPanel, vehicleCode string) {
	st := cosReconDailyFinGetState()
	if st.editBusy || st.editing == nil {
		return
	}
	form := st.editing
	body, err := cosDFPutBody(form.VehicleStatus, form.UsageState, form.RentPaid,
		form.RentPaidAt, form.RentPaidAmountY, form.RentVoucher, form.Notes)
	if err != nil {
		st.editErr = "保存失败：" + err.Error()
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	day := st.day.cosListFilterDay()
	st.editBusy, st.editConfirm, st.editErr, st.editNote = true, false, "", ""
	go func() {
		row, err := s.client.cosReconDFPutFor(cur, day, vehicleCode, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.editBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.editBusy = false
			if err != nil {
				st.editErr = "保存失败：" + cosHumanError(err)
				return
			}
			// 回读：用落库行替换本地行（后端可能修正字段），关闭编辑表单。
			if row != nil && strings.TrimSpace(row.VehicleCode) != "" {
				for i := range st.data.Rows {
					if st.data.Rows[i].VehicleCode == row.VehicleCode {
						st.data.Rows[i] = *row
						break
					}
				}
			}
			st.editing = nil
			st.editNote = "已保存 " + orDash(strings.TrimSpace(rowPlate(st.data, vehicleCode))) + " 的当日确认（已回读落库值）"
		})
	}()
}

func rowPlate(data *cosReconDFResp, code string) string {
	if data == nil {
		return code
	}
	for i := range data.Rows {
		if data.Rows[i].VehicleCode == code {
			if pl := strings.TrimSpace(data.Rows[i].PlateNo); pl != "" {
				return pl
			}
			return code
		}
	}
	return code
}

func (a *App) cosDFConfirmOne(s *cosPanel, vehicleCode string) {
	st := cosReconDailyFinGetState()
	day := st.day.cosListFilterDay()
	if day == "" {
		st.editErr = "确认失败：请先选择业务日"
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.confirmCode, st.editErr, st.editNote = "", "", ""
	body := map[string]any{"day": day, "vehicle_codes": []string{vehicleCode}, "confirm": true, "note": ""}
	go func() {
		err := s.client.cosReconDFConfirmFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if err != nil {
				st.editErr = "确认失败：" + cosHumanError(err)
				return
			}
			st.editNote = "已确认 " + rowPlate(st.data, vehicleCode) + "（已写入审计）"
		})
		st.fetchedDay = "" // 重拉回读确认人/时间
	}()
}

func (a *App) cosDFBatchConfirm(s *cosPanel, confirm bool) {
	st := cosReconDailyFinGetState()
	day := st.day.cosListFilterDay()
	codes := make([]string, 0, len(st.batch))
	for code := range st.batch {
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		st.editErr = "批量操作失败：请先选择车辆"
		st.batchConfirm, st.batchUnconfirm = false, false
		return
	}
	body, err := cosDFConfirmBody(day, codes, confirm, "")
	if err != nil {
		st.editErr = "批量操作失败：" + err.Error()
		st.batchConfirm, st.batchUnconfirm = false, false
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	label := "确认"
	if !confirm {
		label = "取消确认"
	}
	st.batchConfirm, st.batchUnconfirm, st.editErr, st.editNote = false, false, "", ""
	go func() {
		err := s.client.cosReconDFConfirmFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if err != nil {
				st.editErr = "批量操作失败：" + cosHumanError(err)
				return
			}
			st.editNote = fmt.Sprintf("已批量%s %d 台（已写入审计）", label, len(codes))
		})
		st.batch = map[string]bool{}
		st.fetchedDay = ""
	}()
}

func (a *App) cosDFDayConfirmBlock(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosReconDailyFinState, canWrite bool) {
	day := st.day.cosListFilterDay()
	recv := a.cosDFReceivableCents(st)
	confirmed := st.data.Summary.ReceivableStatus == "confirmed"
	ui.Column(c.Key("cos-df-day-confirm")).FillWidth().Padding(10).Margin(10, 0, 0, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "日应收确认（口径：平台账 · 完成趟次运费合计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if confirmed {
				g2Badge(c, "已确认", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "待确认", cvIndAmber(p), ui.Color{}, p.Border)
			}
		})
		amount := "—"
		if recv != nil {
			amount = cosMoneyCentsText(*recv)
		}
		line := "当日应收 " + amount
		if st.data.Summary.ReceivableCents != nil {
			line = "已确认应收 " + cosMoneyCentsText(*st.data.Summary.ReceivableCents)
			if src := strings.TrimSpace(st.data.Summary.ReceivableSource); src != "" {
				line += " · 来源 " + src
			}
		}
		if by := strings.TrimSpace(st.data.Summary.ReceivableBy); by != "" {
			line += " · 确认人 " + by + " · " + cosHumanTimeOrText(strings.TrimSpace(st.data.Summary.ReceivableAt))
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		if day == "" {
			ui.Text(c, "请先选择业务日再确认日应收。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
		}
		if st.dayActErr != "" {
			cosHumanErrorBlock(c, p, "df-day-err", st.dayActErr)
		}
		if st.dayNoteMsg != "" && st.dayActErr == "" {
			ui.Text(c, st.dayNoteMsg).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
		}
		if !canWrite {
			return
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("df-day-override")), &st.dayOverrideY).Width(140).Placeholder("覆盖金额（元，留空=按平台账）")
			ui.TextInput(c.Key(s.key("df-day-note")), &st.dayNote).Grow(1).MinWidth(0).Placeholder("备注（覆盖平台账必填，≤500 字）")
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			if st.dayBusy {
				ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.dayConfirm {
				ui.Text(c, "确认该日应收？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("df-day-no")).Shrink(0).OnClick(func() { st.dayConfirm = false })
				ui.Button(c, "确认日应收").Key(s.key("df-day-ok")).Shrink(0).OnClick(func() { a.cosDFDayConfirm(s) })
			} else {
				ui.Button(c, "确认日应收").Key(s.key("df-day-go")).Shrink(0).OnClick(func() {
					if _, err := cosDFDayConfirmBody(day, st.dayOverrideY, st.dayNote, "", ""); err != nil {
						st.dayActErr = "确认失败：" + err.Error()
						return
					}
					st.dayActErr, st.dayConfirm = "", true
				})
			}
		})
	})
}

func (a *App) cosDFDayConfirm(s *cosPanel) {
	st := cosReconDailyFinGetState()
	day := st.day.cosListFilterDay()
	body, err := cosDFDayConfirmBody(day, st.dayOverrideY, st.dayNote, "", "")
	if err != nil {
		st.dayActErr = "确认失败：" + err.Error()
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.dayBusy, st.dayConfirm, st.dayActErr, st.dayNoteMsg = true, false, "", ""
	go func() {
		err := s.client.cosReconDFDayConfirmFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.dayBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.dayBusy = false
			if err != nil {
				st.dayActErr = "确认失败：" + cosHumanError(err)
				return
			}
			st.dayNoteMsg = "已确认该日应收（已写入审计；之后可修改，覆盖会留痕）"
		})
		st.fetchedDay = ""
	}()
}

func (a *App) cosDFEdipReviewSave(s *cosPanel, day string) {
	st := cosReconDailyFinGetState()
	if day == "" {
		day = st.day.cosListFilterDay()
	}
	body, err := cosDFEdipReviewBody(day, st.edipReviewStatus, st.edipReviewDraft)
	if err != nil {
		st.edipReviewErr = "保存失败：" + err.Error()
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.edipReviewBusy, st.edipReviewErr, st.edipReviewMsg = true, "", ""
	go func() {
		err := s.client.cosReconDFEdipReviewFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.edipReviewBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.edipReviewBusy = false
			if err != nil {
				st.edipReviewErr = "保存失败：" + cosHumanError(err)
				return
			}
			st.edipReviewMsg = "已保存差异审核（" + cosDFEdipReviewLabel(st.edipReviewStatus) + "，已写入审计）"
		})
		st.fetchedDay = ""
	}()
}

var _ = time.Second // time 用于占位（写口超时后续调整时引入）；先保持编译面最小。
