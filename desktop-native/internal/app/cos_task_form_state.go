package app

// 无人车「任务生成单」状态与交互（2027-01-01）：
//   - 状态独立于工作台 cosWBState（cosTaskFormState 单例，按租户隔离；关闭即结束这一单，
//     再点「建单」从空白新单开始，同租户目录缓存复用）；
//   - 目录/解析/测算/提交全部异步回主线程（cosMutateState），不阻塞渲染；租户切换/换输入用
//     generation 号让旧回调失效；
//   - 提交严格逐台顺序（禁并发）：报价 → 建单（到达时间按提交时刻重算）→ 自动调车 → 回读；
//     单条失败不中止后续；失败/未建单可重试（同一幂等单号），已成功不重跑；
//     409 ORDER_ALREADY_DISPATCHED 标「单号已建过」不报成功、不重复提交。

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type cosTaskFormRow struct {
	Site     string
	Quantity int
}

const (
	cosTaskFormStatusPending    = "pending"
	cosTaskFormStatusFailed     = "failed"
	cosTaskFormStatusConflict   = "conflict"
	cosTaskFormStatusCreated    = "created"
	cosTaskFormStatusDispatched = "dispatched"
	cosTaskFormStatusSkipped    = "skipped"
)

// cosTaskFormUnitResult 每台（每个 unit）的提交状态：重试只跑失败/未建单，靠这里保留已成功阶段。
type cosTaskFormUnitResult struct {
	UnitNo         int
	OrderNo        string
	OriginCode     string
	DestCode       string
	DestName       string
	VehicleCode    string
	VehicleModel   string
	DistanceKM     float64
	DistanceSource string
	TravelMinutes  int

	Status string // pending|failed|conflict|created|dispatched|skipped
	Stage  string // 报价中/建单中/自动调车中/回读中
	Err    string // 失败/冲突原因（含幂等单号提示）

	QuoteID      string
	CommitmentID string
	TaskID       string
	PromisedAt   string // 本次提交按当前时刻重算的预计到达（RFC3339）
	WindowStart  string
	WindowEnd    string

	AutoDone    bool // auto-dispatch 已返回明确结果（dispatched 或 skipped）
	Dispatched  *cosTaskFormAutoDispatched
	Skipped     *cosTaskFormAutoSkipped
	AutoErr     string
	Readback    *cosTaskFormDispatchOut
	ReadbackErr string
	Conflict    bool
}

type cosTaskFormState struct {
	open       bool
	tenant     string
	autoOpened bool // 解析失败时只收掉自动弹出的那层

	// 群消息与解析
	text          string
	parsing       bool
	parseErr      string
	parseExtra    []string // 前端合并/夹取时的额外提醒（不隐藏）
	parseGen      int
	parseFromChat bool
	parseForText  string
	parsed        *cosTaskFormParseResp

	// 站点/车型目录
	catalog        *cosTaskFormCatalog
	catalogTenant  string
	catalogLoading bool
	catalogErr     string
	catalogGen     int

	// 表单
	origin       string
	originQuery  string
	rows         []cosTaskFormRow
	vehicleModel string
	billable     bool
	orderType    string
	pickFor      string // "" | "origin" | "row:N"
	pickQuery    string

	// 预览
	plan           *cosTaskFormPlanResp
	planLoading    bool
	planErr        string
	planGen        int
	planAt         time.Time
	batchID        string
	submittedBatch string
	selected       map[int]string // unit_no → 指定/推荐车辆编码（""=不指定，待调车）
	vehiclePicker  int            // 0=关闭；否则正在改选车辆的 unit_no
	// 预览默认只展示摘要和每台任务；口径说明与不可派车辆按需展开，避免大段文字挤占主操作。
	showPlanDetails     bool // 预览卡片的“测算说明”是否展开
	showBlockedVehicles bool // 车辆选择器的“不可派车辆”分组是否展开

	// 二次确认与提交
	confirming    bool
	submitting    bool
	progressTotal int
	progressCur   int
	progressDone  int
	submission    []cosTaskFormSubmitUnit
	results       map[string]*cosTaskFormUnitResult
	resultOrder   []string
	submitErr     string
	layoutErr     string // 排布表 Excel 导出失败提示（成功时清空）

	// 结果区滚动（粘性进度/结果条的「查看结果」与提交开始时自动滚到底；新单从顶部开始）
	scroll      *ui.ScrollState
	scrollToEnd bool

	bypassText string // 预筛拦截解析失败后：同文下一次直接照常发 AI
}

var cosTaskFormSt *cosTaskFormState

func cosTaskFormGet() *cosTaskFormState {
	if cosTaskFormSt == nil {
		cosTaskFormSt = &cosTaskFormState{billable: true, orderType: cosTaskFormOrderTypeTemp}
	}
	if cosTaskFormSt.orderType == "" {
		cosTaskFormSt.orderType = cosTaskFormOrderTypeTemp
	}
	return cosTaskFormSt
}

// cosTaskFormReset 整单清空（换租户/首次打开）；gen 递增让在途回调失效。
func cosTaskFormReset(st *cosTaskFormState) {
	if st == nil {
		return
	}
	pg, cg, qg := st.planGen+1, st.catalogGen+1, st.parseGen+1
	*st = cosTaskFormState{
		billable: true, orderType: cosTaskFormOrderTypeTemp,
		planGen: pg, catalogGen: cg, parseGen: qg,
	}
}

// cosTaskFormResetDraft 新开一单：清空上一单的输入、预览、确认、批次号、提交结果和失败重试线索；
// 保留同租户目录缓存（站点/车型不重拉），避免每次点「建单」都等待目录。
func cosTaskFormResetDraft(st *cosTaskFormState) {
	if st == nil {
		return
	}
	tenant := st.tenant
	catalog, catalogTenant, catalogGen := st.catalog, st.catalogTenant, st.catalogGen
	catalogLoading, catalogErr := st.catalogLoading, st.catalogErr
	cosTaskFormReset(st)
	st.tenant = tenant
	st.catalog, st.catalogTenant, st.catalogGen = catalog, catalogTenant, catalogGen
	st.catalogLoading, st.catalogErr = catalogLoading, catalogErr
}

// cosTaskFormClose 关闭浮层即结束这一单：清掉输入/预览/确认/结果，下次点「建单」从空白新单开始。
// 提交中不允许关闭：逐台提交还在跑，关掉会丢掉失败项重试入口，旧单回调也可能混进下一单。
func cosTaskFormClose(st *cosTaskFormState) {
	if st == nil || st.submitting {
		return
	}
	cosTaskFormResetDraft(st)
}

// cosTaskFormCanUse 入口权限：无人车租户 + 可写角色（owner/ops；与控制台写动作同口径）。
func cosTaskFormCanUse(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	return cosTenantIsUnmanned(s) && s.client.cosCanOperate()
}

// cosTaskFormOpen 手动入口（composer「建单」）：打开浮层并加载目录。
func (a *App) cosTaskFormOpen(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st := cosTaskFormGet()
	if st.submitting {
		// 上一单还在逐台提交：不能重开成空白新单，保持当前提交界面（提交结束再关闭）。
		st.open = true
		return
	}
	if st.tenant != cur {
		cosTaskFormReset(st)
		st.tenant = cur
	}
	if strings.TrimSpace(st.origin) == "" {
		st.origin = cosTaskFormDefaultOriginCode
	}
	if strings.TrimSpace(st.orderType) == "" {
		st.orderType = cosTaskFormOrderTypeTemp
	}
	if len(st.rows) == 0 {
		st.rows = []cosTaskFormRow{{Quantity: 1}}
	}
	if st.catalog != nil {
		cosTaskFormApplyCatalog(st, st.catalog)
	}
	st.open = true
	st.confirming = false
	st.autoOpened = false
	st.parseErr = "" // 重新打开不残留上一次的识别失败提示
	st.vehiclePicker = 0
	st.showPlanDetails = false
	st.showBlockedVehicles = false
	a.cosTaskFormLoadCatalog(s, false)
}

// ---- 站点目录（GET /transport/task-form/catalog）----

func (a *App) cosTaskFormLoadCatalog(s *cosPanel, force bool) {
	st := cosTaskFormGet()
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !force {
		// 同一租户：已加载成功或已失败（等用户点「重试加载站点目录」force）都不自动重发，
		// 避免目录服务故障时每帧重试造成请求风暴。
		if st.catalogLoading && st.catalogTenant == cur {
			return
		}
		if st.catalogTenant == cur && (st.catalog != nil || st.catalogErr != "") {
			return
		}
	}
	st.catalogGen++
	gen := st.catalogGen
	st.catalogLoading = true
	st.catalogErr = ""
	st.catalogTenant = cur
	tenant := cur
	client := s.client
	go func() {
		var cat cosTaskFormCatalog
		err := client.cosTenantGetJSONFor(tenant, "/transport/task-form/catalog", &cat, 45*time.Second)
		a.cosMutateState(s, func() {
			if st.catalogGen != gen || st.catalogTenant != tenant {
				return
			}
			st.catalogLoading = false
			if err != nil {
				st.catalogErr = "站点目录读取失败：" + err.Error()
				return
			}
			st.catalog = &cat
			st.catalogErr = ""
			cosTaskFormApplyCatalog(st, &cat)
		})
	}()
}

// cosTaskFormModelAvailable 车型是否在目录里且可报价。
func cosTaskFormModelAvailable(cat *cosTaskFormCatalog, code string) bool {
	if cat == nil {
		return false
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	for _, m := range cat.Models {
		if strings.TrimSpace(m.Code) == code && (m.Quotable == nil || *m.Quotable) {
			return true
		}
	}
	return false
}

// cosTaskFormApplyCatalog 目录到达后只补默认值（起点 316DA、fleet_count 最大的可报价车型）；
// 不覆盖用户已选项；默认值变化不是用户输入改动，不清预览。
func cosTaskFormApplyCatalog(st *cosTaskFormState, cat *cosTaskFormCatalog) {
	if st == nil || cat == nil {
		return
	}
	if strings.TrimSpace(st.origin) == "" {
		code := strings.TrimSpace(cat.OriginDefault.Code)
		if code == "" {
			code = cosTaskFormDefaultOriginCode
		}
		st.origin = code
	}
	if !cosTaskFormModelAvailable(cat, st.vehicleModel) {
		if def := cosTaskFormDefaultModel(cat.Models); def != "" {
			st.vehicleModel = def
		}
	}
}

// ---- 群消息解析（POST /transport/task-form/parse）----

// cosTaskFormIntercept cosWBSend 开头的本地预筛入口：命中叫车文本则异步解析并拦截本次 AI 发送（返回 true）。
// 解析无结果/请求失败：恢复用户输入并让下一次同文返回 false（照常发 AI），不丢消息。
func (a *App) cosTaskFormIntercept(s *cosPanel, wb *cosWBState, text string) bool {
	if s == nil || s.client == nil || wb == nil {
		return false
	}
	if !cosTaskFormCanUse(s) {
		return false
	}
	st := cosTaskFormGet()
	if st.bypassText != "" && st.bypassText == text {
		st.bypassText = ""
		return false
	}
	if !cosTaskFormPrefilter(text) {
		return false
	}
	if st.parsing || st.submitting {
		return false
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return false
	}
	if st.tenant != cur {
		cosTaskFormReset(st)
		st.tenant = cur
	}
	if strings.TrimSpace(st.origin) == "" {
		st.origin = cosTaskFormDefaultOriginCode
	}
	if strings.TrimSpace(st.orderType) == "" {
		st.orderType = cosTaskFormOrderTypeTemp
	}
	// 先打开浮层显示「识别中」；若原本没开、且解析失败，则自动收起并恢复输入
	st.autoOpened = !st.open
	st.open = true
	st.text = text
	st.parsed = nil
	st.parseExtra = nil
	st.parseErr = ""
	st.rows = nil // 新消息替换表单：避免旧站点行与新消息原文对不上
	st.originQuery, st.pickQuery, st.pickFor = "", "", ""
	st.vehiclePicker = 0
	st.confirming = false
	cosTaskFormInvalidatePlan(st)
	a.cosTaskFormStartParse(s, text, true)
	return true
}

// cosTaskFormParseManual 表单内「识别群消息」兜底按钮。
func (a *App) cosTaskFormParseManual(s *cosPanel) {
	st := cosTaskFormGet()
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		st.parseErr = "未登录"
		return
	}
	text := strings.TrimSpace(st.text)
	if text == "" {
		st.parseErr = "请先粘贴群消息文本"
		return
	}
	if st.parsing || st.submitting {
		return
	}
	if st.tenant != cur {
		cosTaskFormReset(st)
		st.tenant = cur
		st.open = true
	}
	st.parseExtra = nil
	st.parseErr = ""
	a.cosTaskFormStartParse(s, text, false)
}

func (a *App) cosTaskFormStartParse(s *cosPanel, text string, fromChat bool) {
	st := cosTaskFormGet()
	cur, _ := s.client.tenantInfo()
	if cur == "" || s.client == nil {
		return
	}
	if st.tenant != cur {
		cosTaskFormReset(st)
		st.tenant = cur
		st.open = true
	}
	st.parseGen++
	gen := st.parseGen
	st.parsing = true
	st.parseErr = ""
	st.parseFromChat = fromChat
	st.parseForText = text
	tenant := cur
	client := s.client
	panel := s
	a.cosTaskFormLoadCatalog(s, false)
	go func() {
		var out cosTaskFormParseResp
		err := client.cosTenantPostJSONFor(tenant, "/transport/task-form/parse", map[string]any{"text": text}, &out, 45*time.Second)
		a.cosMutateState(panel, func() {
			if st.parseGen != gen || st.tenant != tenant {
				return
			}
			st.parsing = false
			usable := err == nil && cosTaskFormParseUsable(&out)
			if err != nil || !usable {
				msg := "未识别出可建单的站点/数量"
				if err != nil {
					msg = "识别失败：" + err.Error()
				}
				st.parseErr = msg
				if fromChat {
					// 不丢用户输入：恢复输入框（用户已另打内容则不覆盖，原文仍在表单文本框），
					// 下一次同文 Enter 直接走 AI，不再重复拦截。
					st.bypassText = text
					wb := cosWBGet()
					if wb != nil {
						if strings.TrimSpace(wb.input) == "" {
							wb.input = text
							wb.attachErr = msg + "；已恢复输入，再按 Enter 将照常发送给 AI（也可点「建单」在表单里手动粘贴识别）。"
						} else {
							// 用户在解析期间另打了内容：不覆盖；原文保留在「建单」表单的群消息框
							wb.attachErr = msg + "；输入框已有新内容未覆盖，原消息保留在「建单」表单的群消息框里。"
						}
					}
					if st.autoOpened {
						st.open = false
					}
					st.autoOpened = false
				}
				return
			}
			if strings.TrimSpace(out.Original) == "" {
				out.Original = text
			}
			st.text = out.Original
			st.parseErr = ""
			cosTaskFormApplyParsed(st, &out)
			if fromChat {
				wb := cosWBGet()
				if wb != nil && strings.TrimSpace(wb.input) == text {
					wb.input = ""
				}
			}
			st.autoOpened = false
			st.parseFromChat = false
		})
	}()
}

// cosTaskFormParseUsable 解析结果是否可用：至少有一条可落成终点行的站点请求（不编方向/不胡猜）。
func cosTaskFormParseUsable(parsed *cosTaskFormParseResp) bool {
	if parsed == nil {
		return false
	}
	kind := strings.TrimSpace(parsed.Kind)
	if kind == "unknown" {
		return false
	}
	for _, r := range parsed.Requests {
		if strings.EqualFold(strings.TrimSpace(r.Role), "origin") {
			continue
		}
		site := strings.TrimSpace(r.SiteCode)
		if site == "" {
			site = strings.TrimSpace(r.SiteName)
		}
		if site != "" {
			return true
		}
	}
	// 后端对「DA来三个无人车」返回 kind=single_station、origin=316DA、requests=[]，
	// 并在 unresolved/note 里说明「只识别到起点与台数，未指定终点」：这是有效叫车消息，
	// 不应回退去发 AI；打开表单预填起点并提示补充终点（不猜方向）。
	if strings.TrimSpace(parsed.Origin.Code) != "" || strings.TrimSpace(parsed.Origin.Name) != "" {
		return true
	}
	return false
}

// cosTaskFormApplyParsed 把解析结果预填进表单：原文 + 起点（只认显式 origin，不猜）+ 站点行（合并重复站）。
// 任何预填都让旧 plan 失效（必须重新测算）。
func cosTaskFormApplyParsed(st *cosTaskFormState, parsed *cosTaskFormParseResp) {
	if st == nil || parsed == nil {
		return
	}
	st.parsed = parsed
	st.parseExtra = nil
	st.bypassText = "" // 已成功识别：同文不再走「上轮失败直接发 AI」的旁路
	oc := strings.TrimSpace(parsed.Origin.Code)
	if oc == "" {
		oc = strings.TrimSpace(parsed.Origin.Name)
	}
	if oc != "" {
		st.origin = oc
	} else if strings.TrimSpace(st.origin) == "" {
		st.origin = cosTaskFormDefaultOriginCode
	}
	type entry struct {
		key  string
		site string
		qty  int
	}
	entries := make([]entry, 0, len(parsed.Requests))
	index := map[string]int{}
	for _, r := range parsed.Requests {
		if strings.EqualFold(strings.TrimSpace(r.Role), "origin") {
			// 只有明确起点才设 origin（不用终点反推方向）
			if oc == "" {
				site := strings.TrimSpace(r.SiteCode)
				if site == "" {
					site = strings.TrimSpace(r.SiteName)
				}
				if site != "" {
					st.origin = site
				}
			}
			continue
		}
		site := strings.TrimSpace(r.SiteCode)
		if site == "" {
			site = strings.TrimSpace(r.SiteName)
		}
		if site == "" {
			continue
		}
		if stn, ok := cosTaskFormFindStation(st.catalog, site); ok && strings.TrimSpace(stn.Code) != "" {
			site = stn.Code
		}
		qty := r.Quantity
		if qty <= 0 {
			qty = 1
		}
		if qty > 20 {
			st.parseExtra = append(st.parseExtra, fmt.Sprintf("%s 解析数量 %d 台超过单站上限 20，暂按 20 台记，请核对", site, qty))
			qty = 20
		}
		key := strings.ToUpper(site)
		if i, ok := index[key]; ok {
			entries[i].qty += qty
			if entries[i].qty > 20 {
				st.parseExtra = append(st.parseExtra, fmt.Sprintf("%s 合计数量超过单站上限 20，暂按 20 台记，请核对", site))
				entries[i].qty = 20
			}
			continue
		}
		index[key] = len(entries)
		entries = append(entries, entry{key: key, site: site, qty: qty})
	}
	rows := make([]cosTaskFormRow, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, cosTaskFormRow{Site: e.site, Quantity: e.qty})
	}
	st.rows = rows
	if strings.TrimSpace(st.orderType) == "" {
		st.orderType = cosTaskFormOrderTypeTemp
	}
	cosTaskFormInvalidatePlan(st)
	st.originQuery, st.pickQuery, st.pickFor = "", "", ""
	st.vehiclePicker = 0
}

// ---- 表单变更（任一输入改动 → 旧 plan 失效，必须重新测算）----

func cosTaskFormInvalidatePlan(st *cosTaskFormState) {
	if st == nil {
		return
	}
	st.planGen++
	st.plan = nil
	st.planErr = ""
	st.planLoading = false
	st.confirming = false
	st.selected = nil
	st.batchID = ""
	st.vehiclePicker = 0
	st.showPlanDetails = false
	st.showBlockedVehicles = false
	st.planAt = time.Time{}
}

func cosTaskFormSetOrigin(st *cosTaskFormState, code string) {
	code = strings.TrimSpace(code)
	if st == nil {
		return
	}
	st.pickFor, st.pickQuery = "", ""
	if code == "" || code == strings.TrimSpace(st.origin) {
		return
	}
	if st.submitting {
		return
	}
	st.origin = code
	cosTaskFormInvalidatePlan(st)
}

func cosTaskFormSetRowSite(st *cosTaskFormState, idx int, code string) {
	if st == nil || idx < 0 || idx >= len(st.rows) {
		return
	}
	st.pickFor, st.pickQuery = "", ""
	code = strings.TrimSpace(code)
	if code == "" || code == strings.TrimSpace(st.rows[idx].Site) || st.submitting {
		return
	}
	st.rows[idx].Site = code
	cosTaskFormInvalidatePlan(st)
}

func cosTaskFormChangeQty(st *cosTaskFormState, idx, delta int) {
	if st == nil || idx < 0 || idx >= len(st.rows) || st.submitting {
		return
	}
	q := st.rows[idx].Quantity + delta
	if q < 1 {
		q = 1
	}
	if q > 20 {
		q = 20
	}
	if q == st.rows[idx].Quantity {
		return
	}
	st.rows[idx].Quantity = q
	cosTaskFormInvalidatePlan(st)
}

func cosTaskFormAddRow(st *cosTaskFormState) {
	if st == nil || st.submitting {
		return
	}
	st.rows = append(st.rows, cosTaskFormRow{Quantity: 1})
	cosTaskFormInvalidatePlan(st)
	st.pickFor = fmt.Sprintf("row:%d", len(st.rows)-1)
	st.pickQuery = ""
}

func cosTaskFormRemoveRow(st *cosTaskFormState, idx int) {
	if st == nil || idx < 0 || idx >= len(st.rows) || st.submitting {
		return
	}
	st.rows = append(st.rows[:idx], st.rows[idx+1:]...)
	cosTaskFormInvalidatePlan(st)
	st.pickFor = ""
	st.pickQuery = ""
}

func cosTaskFormSetModel(st *cosTaskFormState, code string) {
	code = strings.TrimSpace(code)
	if st == nil || code == "" || st.submitting || code == strings.TrimSpace(st.vehicleModel) {
		return
	}
	st.vehicleModel = code
	cosTaskFormInvalidatePlan(st)
}

func cosTaskFormSetBillable(st *cosTaskFormState, on bool) {
	if st == nil || st.submitting || st.billable == on {
		return
	}
	st.billable = on
	cosTaskFormInvalidatePlan(st)
}

func cosTaskFormSetOrderType(st *cosTaskFormState, orderType string) {
	orderType = strings.TrimSpace(orderType)
	if orderType != cosTaskFormOrderTypeTemp && orderType != cosTaskFormOrderTypePlan {
		orderType = cosTaskFormOrderTypeTemp
	}
	if st == nil || st.submitting || st.orderType == orderType {
		return
	}
	st.orderType = orderType
	cosTaskFormInvalidatePlan(st)
}

// cosTaskFormSelectVehicle 指定/取消指定车辆：只改选择，不让已测算的路线/预览失效（plan 不重算）。
func cosTaskFormSelectVehicle(st *cosTaskFormState, unitNo int, code string) {
	if st == nil || st.submitting {
		return
	}
	if st.selected == nil {
		st.selected = map[int]string{}
	}
	st.selected[unitNo] = strings.TrimSpace(code)
	st.vehiclePicker = 0
	st.showBlockedVehicles = false
}

func cosTaskFormOrderTypeOrDefault(v string) string {
	v = strings.TrimSpace(v)
	if v != cosTaskFormOrderTypePlan {
		return cosTaskFormOrderTypeTemp
	}
	return v
}

// ---- 测算与生成预览（POST /transport/task-form/plan）----

// cosTaskFormValidateForm 表单静态校验（不联网、不编数据）。
func cosTaskFormValidateForm(st *cosTaskFormState) string {
	if st == nil {
		return "表单未初始化"
	}
	if strings.TrimSpace(st.origin) == "" {
		return "请选择起点"
	}
	if strings.TrimSpace(st.vehicleModel) == "" {
		if st.catalog == nil {
			return "站点/车型目录尚未加载完成，请稍后重试"
		}
		return "请选择可报价车型（目录里没有可报价车型时不能测算/建单）"
	}
	if len(st.rows) == 0 {
		return "至少添加一个终点站点"
	}
	total := 0
	for i, r := range st.rows {
		if strings.TrimSpace(r.Site) == "" {
			return fmt.Sprintf("第 %d 行还没选终点站点", i+1)
		}
		if r.Quantity < 1 || r.Quantity > 20 {
			return fmt.Sprintf("第 %d 行数量需在 1..20 台", i+1)
		}
		total += r.Quantity
	}
	if total > 60 {
		return fmt.Sprintf("合计 %d 台超过上限 60 台，请减少", total)
	}
	return ""
}

func cosTaskFormBuildPlanReq(st *cosTaskFormState, now time.Time) cosTaskFormPlanReq {
	rows := make([]cosTaskFormPlanReqRow, 0, len(st.rows))
	for _, r := range st.rows {
		rows = append(rows, cosTaskFormPlanReqRow{Site: strings.TrimSpace(r.Site), Quantity: r.Quantity})
	}
	return cosTaskFormPlanReq{
		Origin:       strings.TrimSpace(st.origin),
		Rows:         rows,
		VehicleModel: strings.TrimSpace(st.vehicleModel),
		DepartAt:     now.UTC().Format(time.RFC3339),
		OrderType:    cosTaskFormOrderTypeOrDefault(st.orderType),
		Billable:     st.billable,
	}
}

// cosTaskFormPlanRun 点「测算并生成预览」：调用 /task-form/plan；成功给本次 plan 生成 batchId。
func (a *App) cosTaskFormPlanRun(s *cosPanel) {
	st := cosTaskFormGet()
	if s == nil || s.client == nil || st.planLoading || st.submitting {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" || st.tenant != cur {
		return
	}
	if msg := cosTaskFormValidateForm(st); msg != "" {
		st.planErr = msg
		st.plan = nil
		return
	}
	now := time.Now()
	req := cosTaskFormBuildPlanReq(st, now)
	st.planGen++
	gen := st.planGen
	st.planLoading = true
	st.planErr = ""
	st.plan = nil
	st.confirming = false
	st.selected = nil
	st.batchID = ""
	st.planAt = now
	st.showPlanDetails = false
	st.showBlockedVehicles = false
	tenant := cur
	client := s.client
	go func() {
		var out cosTaskFormPlanResp
		err := client.cosTenantPostJSONFor(tenant, "/transport/task-form/plan", req, &out, 45*time.Second)
		a.cosMutateState(s, func() {
			if st.planGen != gen || st.tenant != tenant {
				return
			}
			st.planLoading = false
			if err != nil {
				st.planErr = "测算失败：" + err.Error()
				st.plan = nil
				return
			}
			if len(out.Units) == 0 {
				st.planErr = "测算结果没有可建任务（units 为空）；请核对站点/数量/车型"
				st.plan = nil
				return
			}
			st.plan = &out
			st.planErr = ""
			st.batchID = cosTaskFormNewBatchID(time.Now())
			st.selected = map[int]string{}
			for i, u := range out.Units {
				no := u.UnitNo
				if no <= 0 {
					no = i + 1
				}
				st.selected[no] = strings.TrimSpace(u.VehicleCode)
			}
			st.confirming = false
			st.vehiclePicker = 0
		})
	}()
}

// cosTaskFormUnitNo 单元号归一（后端未给 unit_no 时按位置 1..N 兜底）。
func cosTaskFormUnitNo(u cosTaskFormUnit, idx int) int {
	if u.UnitNo > 0 {
		return u.UnitNo
	}
	return idx + 1
}

// cosTaskFormOriginStation 当前起点编码/名称（优先本次 plan 回显，再目录默认起点，再兜底 316DA）。
func cosTaskFormOriginStation(st *cosTaskFormState) (string, string) {
	code := strings.TrimSpace(st.origin)
	name := ""
	if st.plan != nil && strings.EqualFold(strings.TrimSpace(st.plan.Origin.Code), code) {
		name = strings.TrimSpace(st.plan.Origin.Name)
	}
	if name == "" && st.catalog != nil {
		o := st.catalog.OriginDefault
		if strings.EqualFold(strings.TrimSpace(o.Code), code) {
			name = strings.TrimSpace(o.Name)
		}
		if name == "" {
			if stn, ok := cosTaskFormFindStation(st.catalog, code); ok && strings.EqualFold(strings.TrimSpace(stn.Code), code) {
				name = strings.TrimSpace(stn.Name)
			}
		}
	}
	if name == "" && code == cosTaskFormDefaultOriginCode {
		name = cosTaskFormDefaultOriginName
	}
	return code, name
}

// cosTaskFormBuildSubmitUnits 由 plan + 表单 + 选择构造提交快照（含本次批次幂等单号）。
// 提交时 arrival 不在这里算：每台在 dispatch 那一刻用 current now + TravelMinutes 重算。
func cosTaskFormBuildSubmitUnits(st *cosTaskFormState, now time.Time) ([]cosTaskFormSubmitUnit, string) {
	if st == nil || st.plan == nil {
		return nil, "预览已失效，请先重新测算"
	}
	if strings.TrimSpace(st.batchID) == "" {
		return nil, "缺少批次号，请重新测算"
	}
	if st.submitting {
		return nil, "正在建单，请等待完成"
	}
	if msg := cosTaskFormValidateForm(st); msg != "" {
		return nil, msg
	}
	total := 0
	for _, r := range st.rows {
		total += r.Quantity
	}
	if total != len(st.plan.Units) {
		return nil, fmt.Sprintf("测算结果 %d 台与当前表单合计 %d 台不一致，请重新测算", len(st.plan.Units), total)
	}
	model := strings.TrimSpace(st.vehicleModel)
	if st.plan.Model != "" && !strings.EqualFold(strings.TrimSpace(st.plan.Model), model) {
		return nil, fmt.Sprintf("测算车型 %s 与当前选择 %s 不一致，请重新测算", st.plan.Model, model)
	}
	originCode, originName := cosTaskFormOriginStation(st)
	if originCode == "" {
		return nil, "缺少起点"
	}
	orderType := cosTaskFormOrderTypeOrDefault(st.orderType)
	units := make([]cosTaskFormSubmitUnit, 0, len(st.plan.Units))
	seenNo := map[int]bool{}
	for i, u := range st.plan.Units {
		no := cosTaskFormUnitNo(u, i)
		if seenNo[no] {
			return nil, fmt.Sprintf("测算结果出现重复的 unit_no %d，请重新测算", no)
		}
		seenNo[no] = true
		if u.DistanceKM <= 0 {
			return nil, fmt.Sprintf("第 %d 台缺少里程（distance_km<=0），不能建单；请重新测算", no)
		}
		if u.TravelMinutes <= 0 {
			return nil, fmt.Sprintf("第 %d 台缺少行程分钟（travel_minutes<=0），不能建单；请重新测算", no)
		}
		destCode := strings.TrimSpace(u.DestCode)
		destName := strings.TrimSpace(u.DestName)
		if destCode == "" && destName == "" {
			return nil, fmt.Sprintf("第 %d 台缺少终点站点，不能建单；请重新测算", no)
		}
		vehicleCode := strings.TrimSpace(u.VehicleCode)
		if st.selected != nil {
			if sel, ok := st.selected[no]; ok {
				vehicleCode = strings.TrimSpace(sel)
			}
		}
		units = append(units, cosTaskFormSubmitUnit{
			UnitNo:         no,
			OrderNo:        cosTaskFormOrderNo(now, st.batchID, no),
			OriginCode:     originCode,
			OriginName:     originName,
			DestCode:       destCode,
			DestName:       destName,
			DistanceKM:     u.DistanceKM,
			DistanceSource: strings.TrimSpace(u.DistanceSource),
			TravelMinutes:  u.TravelMinutes,
			VehicleModel:   model,
			Billable:       st.billable,
			OrderType:      orderType,
			VehicleCode:    vehicleCode,
		})
	}
	return units, ""
}

// cosTaskFormPossibleUnassigned 确认阶段的「可能未派数量」：没选车，或选的候选车标了 blocked_reason。
func cosTaskFormPossibleUnassigned(st *cosTaskFormState) int {
	if st == nil || st.plan == nil {
		return 0
	}
	blocked := map[string]bool{}
	for _, v := range st.plan.Vehicles {
		if strings.TrimSpace(v.BlockedReason) != "" {
			blocked[strings.TrimSpace(v.VehicleCode)] = true
		}
	}
	n := 0
	for i, u := range st.plan.Units {
		no := cosTaskFormUnitNo(u, i)
		sel := strings.TrimSpace(u.VehicleCode)
		if st.selected != nil {
			if v, ok := st.selected[no]; ok {
				sel = strings.TrimSpace(v)
			}
		}
		if sel == "" || blocked[sel] {
			n++
		}
	}
	return n
}

// ---- 自动调车请求的跳过/派车判定 ----

// cosTaskFormPickAutoResult 在 auto-dispatch 响应里匹配本 task_id 的 dispatched/skipped（不张冠李戴）。
func cosTaskFormPickAutoResult(out cosTaskFormAutoDispatchOut, taskID string) (*cosTaskFormAutoDispatched, *cosTaskFormAutoSkipped) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, nil
	}
	for i := range out.Dispatched {
		if strings.TrimSpace(out.Dispatched[i].TaskID) == taskID {
			cp := out.Dispatched[i]
			return &cp, nil
		}
	}
	for i := range out.Skipped {
		if strings.TrimSpace(out.Skipped[i].TaskID) == taskID {
			cp := out.Skipped[i]
			return nil, &cp
		}
	}
	return nil, nil
}

// ---- 二次确认 → 提交 ----

// cosTaskFormConfirmOpen 点「确认建单」：只进入确认区（不提交）；预览失效时不允许。
func cosTaskFormConfirmOpen(st *cosTaskFormState) {
	if st == nil || st.plan == nil || st.submitting {
		return
	}
	if strings.TrimSpace(st.batchID) == "" {
		return
	}
	if st.submittedBatch != "" && st.submittedBatch == st.batchID {
		st.submitErr = "本批次已提交过，不会重复建单；如需再建请修改输入后重新测算"
		return
	}
	st.submitErr = ""
	st.confirming = true
}

func cosTaskFormConfirmBack(st *cosTaskFormState) {
	if st == nil {
		return
	}
	st.confirming = false
	st.vehiclePicker = 0
}

// cosTaskFormRetryable 是否属于「失败/未建单/未完成」可重试项；已派车/已跳过且回读完整的不重跑。
func cosTaskFormRetryable(r *cosTaskFormUnitResult) bool {
	if r == nil {
		return true
	}
	switch r.Status {
	case cosTaskFormStatusFailed:
		return true
	case cosTaskFormStatusConflict:
		return false
	case cosTaskFormStatusCreated:
		if r.ReadbackErr != "" {
			return true
		}
		return r.TaskID != "" && !r.AutoDone
	case cosTaskFormStatusDispatched, cosTaskFormStatusSkipped:
		return r.ReadbackErr != ""
	default:
		return false
	}
}

// cosTaskFormRetryUnits 重试只挑上次提交里失败/未建单/未完成的 unit（已成功不重跑）。
func cosTaskFormRetryUnits(st *cosTaskFormState) []cosTaskFormSubmitUnit {
	if st == nil || len(st.submission) == 0 {
		return nil
	}
	out := make([]cosTaskFormSubmitUnit, 0, len(st.submission))
	for _, u := range st.submission {
		r := st.results[u.OrderNo]
		if r == nil || cosTaskFormRetryable(r) {
			out = append(out, u)
		}
	}
	return out
}

// cosTaskFormClearResults 手动清空结果：同时让当前已提交批次的预览失效（避免同批次重复建单）。
func cosTaskFormClearResults(st *cosTaskFormState) {
	if st == nil || st.submitting {
		return
	}
	st.results = nil
	st.resultOrder = nil
	st.submission = nil
	st.submitErr = ""
	st.layoutErr = ""
	st.progressTotal, st.progressCur, st.progressDone = 0, 0, 0
	if st.submittedBatch != "" && st.submittedBatch == st.batchID {
		cosTaskFormInvalidatePlan(st)
	}
	st.submittedBatch = ""
}

// cosTaskFormSubmit 点「确认建单」（retry=false）或「重试失败项」（retry=true）。
func (a *App) cosTaskFormSubmit(s *cosPanel, retry bool) {
	st := cosTaskFormGet()
	if s == nil || s.client == nil || st.submitting {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		st.submitErr = "未登录"
		return
	}
	if st.tenant != cur {
		st.submitErr = "租户已切换，请重新打开任务生成单"
		return
	}
	var units []cosTaskFormSubmitUnit
	if retry {
		units = cosTaskFormRetryUnits(st)
		if len(units) == 0 {
			st.submitErr = "没有需要重试的失败/未完成项"
			return
		}
	} else {
		if st.plan == nil || st.batchID == "" {
			st.submitErr = "预览已失效，请先重新测算"
			return
		}
		if st.submittedBatch != "" && st.submittedBatch == st.batchID {
			st.submitErr = "本批次已提交过，不会重复建单；如需再建请修改输入后重新测算"
			return
		}
		built, msg := cosTaskFormBuildSubmitUnits(st, time.Now())
		if msg != "" {
			st.submitErr = msg
			return
		}
		if len(built) == 0 {
			st.submitErr = "没有可建单的任务"
			return
		}
		if st.results == nil {
			st.results = map[string]*cosTaskFormUnitResult{}
		}
		for _, u := range built {
			if r, ok := st.results[u.OrderNo]; ok && r != nil && r.Status != cosTaskFormStatusFailed {
				st.submitErr = "该批次已有提交记录，不会重复建单；如需再建请修改输入后重新测算"
				return
			}
		}
		st.submission = built
		units = built
		for _, u := range built {
			if old, ok := st.results[u.OrderNo]; ok && old != nil {
				continue
			}
			st.results[u.OrderNo] = &cosTaskFormUnitResult{
				UnitNo: u.UnitNo, OrderNo: u.OrderNo, OriginCode: u.OriginCode, DestCode: u.DestCode, DestName: u.DestName,
				VehicleCode: u.VehicleCode, VehicleModel: u.VehicleModel,
				DistanceKM: u.DistanceKM, DistanceSource: u.DistanceSource, TravelMinutes: u.TravelMinutes,
				Status: cosTaskFormStatusPending,
			}
			st.resultOrder = append(st.resultOrder, u.OrderNo)
		}
		st.submittedBatch = st.batchID
	}
	st.submitting = true
	st.submitErr = ""
	st.layoutErr = ""
	st.confirming = false
	st.vehiclePicker = 0
	st.progressTotal = len(units)
	st.progressCur = 0
	st.progressDone = 0
	// 提交开始自动滚到结果区/底部一次：真机上确认页切回表单后内容在滚动区最底部，
	// 不滚的话顶部看不到进度（另有固定粘性进度/结果条兜底）。
	st.scrollToEnd = true
	prior := map[string]cosTaskFormUnitResult{}
	if st.results == nil {
		st.results = map[string]*cosTaskFormUnitResult{}
	}
	for _, u := range units {
		r := st.results[u.OrderNo]
		if r == nil {
			continue
		}
		cp := *r
		cp.Status = cosTaskFormStatusPending
		cp.Err, cp.AutoErr, cp.ReadbackErr = "", "", ""
		cp.Stage = ""
		cp.Conflict = false
		// 重试时保留 QuoteID/CommitmentID/TaskID/AutoDone/Dispatched/Skipped/Readback 等已完成阶段，
		// 只清掉上次的瞬时错误与展示状态。
		st.results[u.OrderNo] = &cp
		prior[u.OrderNo] = cp
	}
	a.cosTaskFormRun(s, cur, units, prior)
}

// cosTaskFormRun 逐台顺序提交（一个 goroutine 串行 for 循环，禁止并发）。
func (a *App) cosTaskFormRun(s *cosPanel, tenant string, units []cosTaskFormSubmitUnit, prior map[string]cosTaskFormUnitResult) {
	client := s.client
	panel := s
	go func() {
		total := len(units)
		for i := range units {
			u := units[i]
			idx := i + 1
			res := cosTaskFormUnitResult{
				UnitNo: u.UnitNo, OrderNo: u.OrderNo, DestCode: u.DestCode, DestName: u.DestName,
				VehicleCode: u.VehicleCode, VehicleModel: u.VehicleModel,
				DistanceKM: u.DistanceKM, DistanceSource: u.DistanceSource, TravelMinutes: u.TravelMinutes,
				Status: cosTaskFormStatusPending,
			}
			if p, ok := prior[u.OrderNo]; ok {
				res = p
				res.UnitNo, res.OrderNo, res.DestCode, res.DestName = u.UnitNo, u.OrderNo, u.DestCode, u.DestName
				res.VehicleCode, res.VehicleModel = u.VehicleCode, u.VehicleModel
				res.DistanceKM, res.DistanceSource, res.TravelMinutes = u.DistanceKM, u.DistanceSource, u.TravelMinutes
				res.Status = cosTaskFormStatusPending
				res.Err, res.AutoErr, res.ReadbackErr = "", "", ""
			}
			capturedIdx := idx
			capturedTotal := total
			capturedOrderNo := u.OrderNo
			publish := func(r cosTaskFormUnitResult, stage string) {
				snap := r
				snap.Stage = stage
				a.cosMutateState(panel, func() {
					st := cosTaskFormGet()
					if st.tenant != tenant {
						return
					}
					if st.results == nil {
						st.results = map[string]*cosTaskFormUnitResult{}
					}
					st.results[capturedOrderNo] = &snap
					st.progressTotal = capturedTotal
					st.progressCur = capturedIdx
					if stage == "" {
						st.progressDone = capturedIdx
					}
				})
			}
			publish(res, "准备中")
			done := cosTaskFormSubmitOne(client, tenant, u, res, publish)
			done.Stage = ""
			snap := done
			a.cosMutateState(panel, func() {
				st := cosTaskFormGet()
				if st.tenant != tenant {
					return
				}
				if st.results == nil {
					st.results = map[string]*cosTaskFormUnitResult{}
				}
				st.results[capturedOrderNo] = &snap
				st.progressTotal = capturedTotal
				st.progressCur = capturedIdx
				st.progressDone = capturedIdx
				if capturedIdx >= capturedTotal {
					st.submitting = false
					st.progressCur = capturedTotal
				}
			})
		}
		// 防御：units 为空或循环未触发终态时收尾
		a.cosMutateState(panel, func() {
			st := cosTaskFormGet()
			if st.tenant != tenant {
				return
			}
			st.submitting = false
			st.progressCur = st.progressTotal
		})
	}()
}

// cosTaskFormSubmitOne 单台完整流程：报价 → 建单 → 自动调车 → 回读。
// 每完成一步就 publish 一次，UI 逐条回显；任何一步失败提前返回但仅影响本台（调用方继续下一台）。
func cosTaskFormSubmitOne(client *cosClient, tenant string, u cosTaskFormSubmitUnit, res cosTaskFormUnitResult, publish func(cosTaskFormUnitResult, string)) cosTaskFormUnitResult {
	fail := func(msg string) cosTaskFormUnitResult {
		res.Status = cosTaskFormStatusFailed
		res.Err = msg
		publish(res, "")
		return res
	}
	// 1) 报价（重试时已有 quote_id 就复用，不重复报价）
	if res.QuoteID == "" {
		publish(res, "报价中")
		var q cosTaskFormQuoteOut
		if err := client.cosTenantPostJSONFor(tenant, "/transport/quotes", cosTaskFormQuoteBody(u), &q, 45*time.Second); err != nil {
			return fail("报价失败：" + err.Error())
		}
		qid := strings.TrimSpace(q.quoteID())
		if qid == "" {
			return fail("报价响应缺少 id，未继续建单")
		}
		res.QuoteID = qid
		publish(res, "报价完成")
	}
	// 2) 建单（承诺 + 派车任务）；promised_at/window_end 在提交这一刻按 now+行程分钟重算
	if res.CommitmentID == "" {
		publish(res, "建单中")
		now := time.Now()
		body := cosTaskFormDispatchBody(now, res.QuoteID, u)
		arrival := cosTaskFormArrivalAt(now, u.TravelMinutes)
		res.WindowStart = now.UTC().Format(time.RFC3339)
		res.PromisedAt = arrival.UTC().Format(time.RFC3339)
		res.WindowEnd = res.PromisedAt
		var out cosTaskFormDispatchOut
		err := client.cosTenantPostJSONFor(tenant, "/transport/dispatches", body, &out, 45*time.Second)
		if err != nil {
			status, code, msg := cosTaskFormErrInfo(err)
			if status == http.StatusConflict || code == "ORDER_ALREADY_DISPATCHED" {
				res.Status = cosTaskFormStatusConflict
				res.Conflict = true
				res.Err = "该单号已建过/已派过车，请核对，未重复提交：" + msg + "（幂等单号 " + u.OrderNo + "）"
				publish(res, "")
				return res
			}
			return fail("建单失败：" + msg + "（幂等单号 " + u.OrderNo + " 保持不变，可重试）")
		}
		cid := strings.TrimSpace(out.Commitment.ID)
		tid := ""
		if out.Task != nil {
			tid = strings.TrimSpace(out.Task.ID)
		}
		if cid == "" {
			res.Status = cosTaskFormStatusFailed
			res.Err = "建单响应缺少 commitment.id（单据可能已生成，请核对后勿重复提交；幂等单号 " + u.OrderNo + "）"
			publish(res, "")
			return res
		}
		res.CommitmentID = cid
		res.TaskID = tid
		publish(res, "建单完成")
	}
	// 3) 自动调车：即使没指定车辆也调用，让后端算法派；拿到明确 dispatched/skipped 后重试不再重复调用
	if res.TaskID != "" && !res.AutoDone {
		publish(res, "系统内预排中")
		var out cosTaskFormAutoDispatchOut
		err := client.cosTenantPostJSONFor(tenant, "/transport/auto-dispatch", cosTaskFormAutoDispatchBody(res.TaskID), &out, 60*time.Second)
		if err != nil {
			res.AutoErr = "系统内预排请求失败：" + err.Error()
		} else {
			hitD, hitS := cosTaskFormPickAutoResult(out, res.TaskID)
			switch {
			case hitD != nil:
				res.Dispatched, res.Skipped = hitD, nil
				res.AutoDone, res.AutoErr = true, ""
			case hitS != nil:
				res.Skipped, res.Dispatched = hitS, nil
				res.AutoDone, res.AutoErr = true, ""
			default:
				res.AutoErr = "系统内预排没有返回本任务（task_id " + res.TaskID + "）的结果"
			}
		}
		publish(res, "")
	} else if res.TaskID == "" {
		res.AutoErr = "建单响应缺少 task_id，无法系统内预排；请到派车页核对"
	}
	// 4) 回读（无论 dispatched / skipped / auto 失败，只要已建单就 GET dispatches/{commitment_id}）
	if res.CommitmentID != "" {
		publish(res, "回读中")
		var d cosTaskFormDispatchOut
		if err := client.cosTenantGetJSONFor(tenant, "/transport/dispatches/"+url.PathEscape(res.CommitmentID), &d, 45*time.Second); err != nil {
			res.Readback = nil
			res.ReadbackErr = err.Error()
		} else {
			res.Readback = &d
			res.ReadbackErr = ""
		}
	}
	// 5) 终态：只按 auto-dispatch 的明确结果；回读只用于展示，不拿建单响应冒充回读
	switch {
	case res.Dispatched != nil:
		res.Status = cosTaskFormStatusDispatched
		res.Err = ""
	case res.Skipped != nil:
		res.Status = cosTaskFormStatusSkipped
		res.Err = ""
	default:
		res.Status = cosTaskFormStatusCreated
	}
	publish(res, "")
	return res
}
