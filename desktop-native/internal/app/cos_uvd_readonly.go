package app

// 无人车只读闭环（UP0-04）：右栏「今日运营」里的「跨日待卸 / 查单 / 任务详情」。
//
// 数据源（全部只读 GET，只调用 COS 只读接口，不触发任何 R2 写/确认写口）：
//   GET /v1/tenants/{t}/platform/pending-unloads?from=&to=&limit=&offset=
//   GET /v1/tenants/{t}/platform/tasks?q=&task_no=&plate=&status=&from=&to=&limit=&offset=
//   GET /v1/tenants/{t}/platform/tasks/{id}?day=
// 口径：
//   - 跨日待卸默认窗口「今天+前 2 天」（对齐旧平台跨天继承），支持近 3 日/近 7 天/昨天/今天；
//     列表分页（每页 20 条，加载更多），不再截断 12 条；只读，不出现确认卸货按钮。
//   - 查单支持关键词（单号/任务号/车牌/起终点）、状态筛选、日期区间与分页。
//   - 详情：raw 状态 + 生效状态 + 规范映射中文、车辆/站点/计费、时间线（任务行时间戳+平台事件）、
//     交付凭证、待卸/延误/低电报警基础、只读回执；缺字段显示「平台未提供」不编造。
//   - 旧后端 404（新接口未部署）→ 明确降级文案，不崩、不影响今日运营其余模块；
//     403 无权限/422 参数/502 平台失败分别中文提示；加载/空态/错误重试齐全。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	cosUVDReadonlyPageSize = 20 // 每页条数（后端上限 200；前端分页逐页加载）
	cosUVDReadonlyTabPend  = "pending"
	cosUVDReadonlyTabQuery = "search"
	cosUVDReadonlyTabDet   = "detail"
)

// ---- 数据模型 ----

type cosPlatformDayError struct {
	Day   string `json:"day"`
	Error string `json:"error"`
}

type cosPlatformPendingUnload struct {
	Kind            string   `json:"kind"`
	TaskID          any      `json:"task_id"`
	TaskNo          string   `json:"task_no"`
	ConfirmTaskID   any      `json:"confirm_task_id"`
	ConfirmTaskNo   string   `json:"confirm_task_no"`
	TaskDate        string   `json:"task_date"`
	PlateNo         string   `json:"plate_no"`
	VehicleCode     string   `json:"vehicle_code"`
	Origin          string   `json:"origin"`
	Dest            string   `json:"dest"`
	Status          string   `json:"status"`
	StatusLabel     string   `json:"status_label"`
	ArrivedAt       string   `json:"arrived_at"`
	PlannedDepartAt string   `json:"planned_depart_at"`
	WaitingMinutes  *float64 `json:"waiting_minutes"`
	Proxy           bool     `json:"proxy"`
	ProxyWhy        string   `json:"proxy_why"`
	Severity        string   `json:"severity"`
	Text            string   `json:"text"`
}

type cosPlatformPendingUnloads struct {
	ReadOnly    bool     `json:"read_only"`
	Source      string   `json:"source"`
	Mode        string   `json:"mode"`
	GeneratedAt string   `json:"generated_at"`
	Day         string   `json:"day"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	Days        []string `json:"days"`
	Thresholds  struct {
		UnloadWaitMinutes float64 `json:"unload_wait_minutes"`
	} `json:"thresholds"`
	Total       int                        `json:"total"`
	Returned    int                        `json:"returned"`
	Limit       int                        `json:"limit"`
	Offset      int                        `json:"offset"`
	HasMore     bool                       `json:"has_more"`
	CountsByDay map[string]int             `json:"counts_by_day"`
	DayErrors   []cosPlatformDayError      `json:"day_errors"`
	Warnings    []string                   `json:"warnings"`
	Items       []cosPlatformPendingUnload `json:"items"`
	Caveats     []string                   `json:"caveats"`
}

type cosPlatformQueryTask struct {
	TaskID                      int      `json:"task_id"`
	TaskNo                      string   `json:"task_no"`
	TaskDate                    string   `json:"task_date"`
	Status                      string   `json:"status"`
	EffectiveStatus             string   `json:"effective_status"`
	StatusLabel                 string   `json:"status_label"`
	EffectiveStatusLabel        string   `json:"effective_status_label"`
	CanonicalStatus             string   `json:"canonical_status"`
	CanonicalStatusLabel        string   `json:"canonical_status_label"`
	PlannedDepartAt             string   `json:"planned_depart_at"`
	CompletedAt                 string   `json:"completed_at"`
	PlateNo                     string   `json:"plate_no"`
	VehicleCode                 string   `json:"vehicle_code"`
	Origin                      string   `json:"origin"`
	Dest                        string   `json:"dest"`
	EstimatedFare               *float64 `json:"estimated_fare"`
	Billing                     int      `json:"billing"`
	PricingRuleCode             string   `json:"pricing_rule_code"`
	ArrivedAt                   string   `json:"arrived_at"`
	UnloadedAt                  string   `json:"unloaded_at"`
	PendingUnload               bool     `json:"pending_unload"`
	PendingUnloadConfirmTaskID  any      `json:"pending_unload_confirm_task_id"`
	PendingUnloadWaitingMinutes *float64 `json:"pending_unload_waiting_minutes"`
	RouteCode                   string   `json:"route_code"`
	OriginSiteCode              string   `json:"origin_site_code"`
	DestSiteCode                string   `json:"dest_site_code"`
	SourceChannel               string   `json:"source_channel"`
	FulfillmentStatus           any      `json:"fulfillment_status"`
	DispatchedAt                string   `json:"dispatched_at"`
	EnrouteAt                   string   `json:"enroute_at"`
	CancelledAt                 string   `json:"cancelled_at"`
	CanProxyUnload              *bool    `json:"can_proxy_unload"`
	ProxyUnloadWhy              string   `json:"proxy_unload_why"`
	UnloadTargetTaskID          any      `json:"unload_target_task_id"`
	UnloadTargetTaskNo          string   `json:"unload_target_task_no"`
	UnloadTargetCanProxyUnload  *bool    `json:"unload_target_can_proxy_unload"`
	UnloadTargetProxyUnloadWhy  string   `json:"unload_target_proxy_unload_why"`
}

type cosPlatformTasksQueryResp struct {
	ReadOnly        bool                   `json:"read_only"`
	Source          string                 `json:"source"`
	Mode            string                 `json:"mode"`
	Day             string                 `json:"day"`
	From            string                 `json:"from"`
	To              string                 `json:"to"`
	Days            []string               `json:"days"`
	GeneratedAt     string                 `json:"generated_at"`
	Total           int                    `json:"total"`
	Returned        int                    `json:"returned"`
	Limit           *int                   `json:"limit"`
	Offset          int                    `json:"offset"`
	HasMore         bool                   `json:"has_more"`
	Counts          map[string]int         `json:"counts"`
	EffectiveCounts map[string]int         `json:"effective_counts"`
	DayErrors       []cosPlatformDayError  `json:"day_errors"`
	Warnings        []string               `json:"warnings"`
	Items           []cosPlatformQueryTask `json:"items"`
	Caveats         []string               `json:"caveats"`
}

type cosTaskDetailTask struct {
	TaskID               int    `json:"task_id"`
	TaskNo               string `json:"task_no"`
	TaskDate             string `json:"task_date"`
	RawStatus            string `json:"raw_status"`
	RawStatusLabel       string `json:"raw_status_label"`
	EffectiveStatus      string `json:"effective_status"`
	EffectiveStatusLabel string `json:"effective_status_label"`
	CanonicalStatus      string `json:"canonical_status"`
	CanonicalStatusLabel string `json:"canonical_status_label"`
	PlannedDepartAt      string `json:"planned_depart_at"`
	DispatchedAt         string `json:"dispatched_at"`
	EnrouteAt            string `json:"enroute_at"`
	ArrivedAt            string `json:"arrived_at"`
	UnloadedAt           string `json:"unloaded_at"`
	ReturningAt          string `json:"returning_at"`
	CompletedAt          string `json:"completed_at"`
	CancelledAt          string `json:"cancelled_at"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
	Remark               string `json:"remark"`
	SourceChannel        string `json:"source_channel"`
	TaskType             string `json:"task_type"`
	TaskMode             string `json:"task_mode"`
	ProductType          string `json:"product_type"`
	CustomerName         string `json:"customer_name"`
	FulfillmentStatus    any    `json:"fulfillment_status"`
}

type cosTaskDetailLiveVehicle struct {
	Code           string   `json:"code"`
	PlateNo        string   `json:"plate_no"`
	Status         string   `json:"status"`
	BatteryPercent *float64 `json:"battery_percent"`
	InMaintenance  bool     `json:"in_maintenance"`
	Online         bool     `json:"online"`
	UpdatedAt      string   `json:"updated_at"`
}

type cosTaskDetailVehicle struct {
	PlateNo             string                    `json:"plate_no"`
	VehicleCode         string                    `json:"vehicle_code"`
	AssignedVehicleCode string                    `json:"assigned_vehicle_code"`
	ActualVehicleCode   string                    `json:"actual_vehicle_code"`
	PlanPlateNo         string                    `json:"plan_plate_no"`
	RunnerVehicleCode   string                    `json:"runner_vehicle_code"`
	Swapped             bool                      `json:"swapped"`
	Live                *cosTaskDetailLiveVehicle `json:"live"`
}

type cosTaskDetailSites struct {
	OriginCode   string   `json:"origin_code"`
	OriginName   string   `json:"origin_name"`
	Origin       string   `json:"origin"`
	DestCode     string   `json:"dest_code"`
	DestName     string   `json:"dest_name"`
	Dest         string   `json:"dest"`
	RouteCode    string   `json:"route_code"`
	ViaSiteCodes []string `json:"via_site_codes"`
}

type cosTaskDetailBilling struct {
	Billing            int            `json:"billing"`
	EstimatedFare      *float64       `json:"estimated_fare"`
	PricingRuleCode    string         `json:"pricing_rule_code"`
	ActualDistanceKM   *float64       `json:"actual_distance_km"`
	PricingBasis       string         `json:"pricing_basis"`
	BillingOperability map[string]any `json:"billing_operability"`
}

type cosTaskDetailDelayAlert struct {
	Kind            string `json:"kind"`
	TaskNo          string `json:"task_no"`
	TaskID          any    `json:"task_id"`
	PlateNo         string `json:"plate_no"`
	VehicleCode     string `json:"vehicle_code"`
	PlannedDepartAt string `json:"planned_depart_at"`
	Origin          string `json:"origin"`
	Dest            string `json:"dest"`
	LateMinutes     int    `json:"late_minutes"`
	Severity        string `json:"severity"`
	Text            string `json:"text"`
}

type cosTaskDetailBatteryAlert struct {
	Kind           string  `json:"kind"`
	VehicleCode    string  `json:"vehicle_code"`
	PlateNo        string  `json:"plate_no"`
	BatteryPercent float64 `json:"battery_percent"`
	Status         string  `json:"status"`
	Online         bool    `json:"online"`
	InMaintenance  bool    `json:"in_maintenance"`
	Severity       string  `json:"severity"`
	Text           string  `json:"text"`
}

type cosTaskDetailAlerts struct {
	Thresholds struct {
		LowBatteryPct     float64 `json:"low_battery_pct"`
		TaskDelayMinutes  int     `json:"task_delay_minutes"`
		UnloadWaitMinutes float64 `json:"unload_wait_minutes"`
	} `json:"thresholds"`
	PendingUnload     *cosPlatformPendingUnload  `json:"pending_unload"`
	TaskDelay         *cosTaskDetailDelayAlert   `json:"task_delay"`
	VehicleLowBattery *cosTaskDetailBatteryAlert `json:"vehicle_low_battery"`
}

type cosTaskDetailTimelineItem struct {
	At              string `json:"at"`
	Kind            string `json:"kind"`
	Key             string `json:"key"`
	Label           string `json:"label"`
	Planned         bool   `json:"planned"`
	EventID         any    `json:"event_id"`
	EventType       string `json:"event_type"`
	EventTypeLabel  string `json:"event_type_label"`
	FromStatus      string `json:"from_status"`
	ToStatus        string `json:"to_status"`
	FromStatusLabel string `json:"from_status_label"`
	ToStatusLabel   string `json:"to_status_label"`
	Operator        string `json:"operator"`
	Payload         any    `json:"payload"`
	Source          string `json:"source"`
}

type cosTaskDetailProof struct {
	ProofType      string `json:"proof_type"`
	ProofTypeLabel string `json:"proof_type_label"`
	Source         string `json:"source"`
	FileUUID       string `json:"file_uuid"`
	ConfirmedAt    string `json:"confirmed_at"`
	Actor          string `json:"actor"`
	Data           any    `json:"data"`
}

type cosTaskDetailEvidence struct {
	Source  string               `json:"source"`
	Count   int                  `json:"count"`
	Items   []cosTaskDetailProof `json:"items"`
	Error   string               `json:"error"`
	URLNote string               `json:"url_note"`
}

type cosTaskDetailConfirmEvent struct {
	EventID        any    `json:"event_id"`
	EventType      string `json:"event_type"`
	EventTypeLabel string `json:"event_type_label"`
	At             string `json:"at"`
	Operator       string `json:"operator"`
	FromStatus     string `json:"from_status"`
	ToStatus       string `json:"to_status"`
	Payload        any    `json:"payload"`
}

type cosTaskDetailReceipt struct {
	Source       string                     `json:"source"`
	ArrivedAt    string                     `json:"arrived_at"`
	UnloadedAt   string                     `json:"unloaded_at"`
	CompletedAt  string                     `json:"completed_at"`
	CancelledAt  string                     `json:"cancelled_at"`
	UpdatedAt    string                     `json:"updated_at"`
	ConfirmEvent *cosTaskDetailConfirmEvent `json:"confirm_event"`
	Note         string                     `json:"note"`
}

type cosTaskDetailMissingField struct {
	Field string `json:"field"`
	Note  string `json:"note"`
}

type cosTaskDetailResp struct {
	ReadOnly      bool                        `json:"read_only"`
	Source        string                      `json:"source"`
	DetailSource  string                      `json:"detail_source"`
	GeneratedAt   string                      `json:"generated_at"`
	Task          cosTaskDetailTask           `json:"task"`
	Vehicle       cosTaskDetailVehicle        `json:"vehicle"`
	Sites         cosTaskDetailSites          `json:"sites"`
	Billing       cosTaskDetailBilling        `json:"billing"`
	PendingUnload *cosPlatformPendingUnload   `json:"pending_unload"`
	Alerts        cosTaskDetailAlerts         `json:"alerts"`
	Timeline      []cosTaskDetailTimelineItem `json:"timeline"`
	Evidence      cosTaskDetailEvidence       `json:"evidence"`
	Mission       map[string]any              `json:"mission"`
	MissionReason string                      `json:"mission_reason"`
	Receipt       cosTaskDetailReceipt        `json:"receipt"`
	MissingFields []cosTaskDetailMissingField `json:"missing_fields"`
	EventsError   string                      `json:"events_error"`
	VehiclesError string                      `json:"vehicles_error"`
	Warnings      []string                    `json:"warnings"`
	Caveats       []string                    `json:"caveats"`
}

// cosUVDReadErr 只读接口错误：保留状态码 + RFC7807 code/detail，用于区分「旧后端 404 未部署」
// 「任务不存在 404」「无权限 403」与其它失败；Error() 给中文人话，不露响应体原文/令牌。
type cosUVDReadErr struct {
	Status int
	Code   string
	Detail string
	Label  string
	// Raw 诊断原文（RFC7807 body 原样留存，供 UP0-11 cosErrRefLine/cosHumanTraceID 提取
	// request_id/trace_id 并做「复制诊断信息」；不进主文案、不含令牌）。
	Raw string
}

func (e *cosUVDReadErr) Error() string {
	d := strings.TrimSpace(e.Detail)
	switch e.Status {
	case 401:
		return "登录已过期，请重新登录后再试（HTTP 401）"
	case 403:
		if d == "" {
			d = e.Label + "不可用"
		}
		return d + "（无权限，HTTP 403）"
	case 404:
		if e.Code != "" && d != "" {
			return d
		}
		return e.Label + "暂不可用（HTTP 404，服务端可能尚未部署该只读接口）"
	case 422:
		if d != "" {
			return d
		}
		return "查询参数不合法（HTTP 422）"
	case 502, 503:
		if d != "" {
			return d
		}
		return "平台读取失败，请稍后重试（HTTP " + strconv.Itoa(e.Status) + "）"
	}
	if d != "" {
		return d
	}
	return e.Label + "读取失败（HTTP " + strconv.Itoa(e.Status) + "）"
}

// cosUVDErrStatus 取 HTTP 状态（兼容 HTTPError 与只读错误类型）。
func cosUVDErrStatus(err error) int {
	if err == nil {
		return 0
	}
	var e *cosUVDReadErr
	if errors.As(err, &e) {
		return e.Status
	}
	var he *cosHTTPError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

// cosUVDErrIsOldBackend 旧后端（接口未部署）判定：404 且没有 RFC7807 code（不是 TASK_NOT_FOUND）。
func cosUVDErrIsOldBackend(err error) bool {
	var e *cosUVDReadErr
	return errors.As(err, &e) && e.Status == 404 && e.Code == ""
}

// cosUVDErrDiagRaw 错误诊断原文（HTTP 状态 + RFC7807 原文；没有原文时按状态码合成，供 UP0-11 复用）。
// 主文案仍走 cosUVDErrText（中文人话）；诊断只在独立行/复制按钮里出现。
func cosUVDErrDiagRaw(err error) string {
	if err == nil {
		return ""
	}
	var e *cosUVDReadErr
	if errors.As(err, &e) {
		if e.Status < 400 {
			return ""
		}
		body := strings.TrimSpace(e.Raw)
		if body == "" && e.Code != "" {
			body = "{\"code\":\"" + e.Code + "\"}"
		}
		return "HTTP " + strconv.Itoa(e.Status) + "：" + body
	}
	return strings.TrimSpace(err.Error())
}

// cosUVDErrText 错误 → 中文人话（用于界面展示；403/404/422/502 都有明确说明）。
func cosUVDErrText(err error, label string) string {
	if err == nil {
		return ""
	}
	var e *cosUVDReadErr
	if errors.As(err, &e) {
		return e.Error()
	}
	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return label + "读取失败，请重试"
	}
	return cosHumanErrorText(raw)
}

func cosUVDParseErrBody(label string, status int, body []byte) *cosUVDReadErr {
	e := &cosUVDReadErr{Status: status, Label: label, Raw: strings.TrimSpace(string(body))}
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		if s, ok := m["code"].(string); ok {
			e.Code = strings.TrimSpace(s)
		}
		if s, ok := m["detail"].(string); ok {
			e.Detail = strings.TrimSpace(s)
		}
		if e.Detail == "" {
			if s, ok := m["title"].(string); ok {
				e.Detail = strings.TrimSpace(s)
			}
		}
	}
	if status == 403 {
		if strings.Contains(e.Detail, "UNMANNED_TENANT_REQUIRED") {
			e.Detail = "仅无人车租户可读（租户数据隔离）"
		} else if strings.Contains(e.Detail, "FEATURE_NOT_AVAILABLE") {
			e.Detail = "当前工作区未启用该功能"
		}
	}
	if rs := []rune(e.Detail); len(rs) > 200 {
		e.Detail = string(rs[:200]) + "…"
	}
	return e
}

// ---- 客户端只读方法（全部 GET） ----

func (c *cosClient) uvdGetTenantJSON(path string, out any, label string) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	if c.hc == nil {
		return fmt.Errorf("未登录")
	}
	resp, err := c.do(http.MethodGet, "/v1/tenants/"+tenant+path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return cosUVDParseErrBody(label, resp.StatusCode, b)
	}
	if err := decodeJSONBody(resp.Body, out); err != nil {
		return &cosUVDReadErr{Status: resp.StatusCode, Label: label, Detail: label + "响应解析失败：" + err.Error()}
	}
	return nil
}

func (c *cosClient) platformPendingUnloads(from, to string, limit, offset int) (*cosPlatformPendingUnloads, error) {
	q := url.Values{}
	if v := strings.TrimSpace(from); v != "" {
		q.Set("from", v)
	}
	if v := strings.TrimSpace(to); v != "" {
		q.Set("to", v)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	path := "/platform/pending-unloads"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out cosPlatformPendingUnloads
	if err := c.uvdGetTenantJSON(path, &out, "跨日待卸"); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosTaskQueryOpts struct {
	Q             string
	TaskNo        string
	Plate         string
	Status        string
	From          string
	To            string
	Day           string
	PendingUnload bool
	Limit         int
	Offset        int
}

func (c *cosClient) platformTasksQuery(o cosTaskQueryOpts) (*cosPlatformTasksQueryResp, error) {
	q := url.Values{}
	if v := strings.TrimSpace(o.Q); v != "" {
		q.Set("q", v)
	}
	if v := strings.TrimSpace(o.TaskNo); v != "" {
		q.Set("task_no", v)
	}
	if v := strings.TrimSpace(o.Plate); v != "" {
		q.Set("plate", v)
	}
	if v := strings.TrimSpace(o.Status); v != "" {
		q.Set("status", v)
	}
	if v := strings.TrimSpace(o.From); v != "" {
		q.Set("from", v)
	}
	if v := strings.TrimSpace(o.To); v != "" {
		q.Set("to", v)
	}
	if v := strings.TrimSpace(o.Day); v != "" {
		q.Set("day", v)
	}
	if o.PendingUnload {
		q.Set("pending_unload", "true")
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	if o.Offset > 0 {
		q.Set("offset", strconv.Itoa(o.Offset))
	}
	path := "/platform/tasks"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out cosPlatformTasksQueryResp
	if err := c.uvdGetTenantJSON(path, &out, "查单"); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) platformTaskDetail(taskID int, day string) (*cosTaskDetailResp, error) {
	path := fmt.Sprintf("/platform/tasks/%d", taskID)
	if v := strings.TrimSpace(day); v != "" {
		path += "?day=" + url.QueryEscape(v)
	}
	var out cosTaskDetailResp
	if err := c.uvdGetTenantJSON(path, &out, "任务详情"); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 状态 ----

type cosUVDReadonlyState struct {
	tenant string
	open   bool
	tab    string

	// 跨日待卸
	pendWindow  string // 3d | 7d | yesterday | today
	pendLoading bool
	pendLoaded  bool
	pendErr     error
	pendData    *cosPlatformPendingUnloads
	pendMore    bool

	// 查单
	searchQ       string
	searchStatus  string // ""=全部，或平台状态原值
	searchRange   string // 3d | 7d | yesterday | today
	searchLoading bool
	searchLoaded  bool
	searchErr     error
	searchData    *cosPlatformTasksQueryResp
	searchMore    bool

	// 详情
	detailID      int
	detailDay     string
	detailFrom    string // pending | search
	detailLoading bool
	detailErr     error
	detailData    *cosTaskDetailResp

	// 请求代号（A1/A2 竞态修复）：每次新查询/切换条件/新详情递增；回调只在代号仍为最新时落地，
	// 过期响应（慢的旧窗口/旧关键词/旧任务/旧 load-more）直接丢弃，不覆盖新状态。
	pendSeq   int
	searchSeq int
	detailSeq int

	copyNote string
}

var cosUVDReadonlySt = &cosUVDReadonlyState{
	open:        true,
	tab:         cosUVDReadonlyTabPend,
	pendWindow:  "3d",
	searchRange: "3d",
}

func cosUVDReadonlyGet() *cosUVDReadonlyState {
	if cosUVDReadonlySt == nil {
		cosUVDReadonlySt = &cosUVDReadonlyState{open: true, tab: cosUVDReadonlyTabPend, pendWindow: "3d", searchRange: "3d"}
	}
	if cosUVDReadonlySt.tab == "" {
		cosUVDReadonlySt.tab = cosUVDReadonlyTabPend
	}
	if cosUVDReadonlySt.pendWindow == "" {
		cosUVDReadonlySt.pendWindow = "3d"
	}
	if cosUVDReadonlySt.searchRange == "" {
		cosUVDReadonlySt.searchRange = "3d"
	}
	return cosUVDReadonlySt
}

// cosUVDReadonlyResetForTenant 换租户清空本卡状态（保留卡片开合与页签，回待卸页）。
func cosUVDReadonlyResetForTenant(tenant string) {
	st := cosUVDReadonlyGet()
	st.tenant = tenant
	st.tab = cosUVDReadonlyTabPend
	// 递增代号让换租户前在途的旧响应全部作废（不覆盖新租户状态）。
	st.pendSeq++
	st.searchSeq++
	st.detailSeq++
	st.pendLoading, st.pendLoaded, st.pendErr, st.pendData, st.pendMore = false, false, nil, nil, false
	st.searchLoading, st.searchLoaded, st.searchErr, st.searchData, st.searchMore = false, false, nil, nil, false
	st.searchQ, st.searchStatus = "", ""
	st.detailID, st.detailDay, st.detailFrom, st.detailLoading, st.detailErr, st.detailData = 0, "", "", false, nil, nil
	st.copyNote = ""
}

// ---- 纯函数（测试靶） ----

// cosUVDReadonlyWindow 预设日期窗口（东八今天 todayISO）→ [from,to] 闭区间；未知预设按近 3 日。
func cosUVDReadonlyWindow(preset, todayISO string) (string, string) {
	today := strings.TrimSpace(todayISO)
	switch preset {
	case "today":
		return today, today
	case "yesterday":
		d := cosDayResolve(cosDatePresetYesterday, today)
		return d, d
	case "7d":
		return cosDateRangeResolve(cosDatePresetLast7, today)
	default: // "3d": 今天及前 2 天
		t, err := time.Parse("2006-01-02", today)
		if err != nil {
			return "", ""
		}
		return t.AddDate(0, 0, -2).Format("2006-01-02"), today
	}
}

// cosUVDReadonlyDateLabel 日期分组标题：今天/昨天/前天标中文，其余原样日期。
func cosUVDReadonlyDateLabel(dayISO, todayISO string) string {
	d := strings.TrimSpace(dayISO)
	today := strings.TrimSpace(todayISO)
	if d == "" {
		return "日期未知"
	}
	t, err := time.Parse("2006-01-02", today)
	if err != nil {
		return d
	}
	switch d {
	case today:
		return "今日 " + d
	case t.AddDate(0, 0, -1).Format("2006-01-02"):
		return "昨日 " + d
	case t.AddDate(0, 0, -2).Format("2006-01-02"):
		return "前日 " + d
	}
	return d
}

type cosUVDDateGroup struct {
	Date  string
	Label string
	Items []cosPlatformPendingUnload
}

// cosUVDGroupPendingByDate 按任务日期倒序分组（同组保持后端顺序：等待越久越靠前）。
func cosUVDGroupPendingByDate(items []cosPlatformPendingUnload, todayISO string) []cosUVDDateGroup {
	byDate := map[string][]cosPlatformPendingUnload{}
	for _, it := range items {
		d := strings.TrimSpace(it.TaskDate)
		if d == "" {
			d = "日期未知"
		}
		byDate[d] = append(byDate[d], it)
	}
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Slice(dates, func(i, j int) bool {
		if dates[i] == "日期未知" {
			return false
		}
		if dates[j] == "日期未知" {
			return true
		}
		return dates[i] > dates[j]
	})
	out := make([]cosUVDDateGroup, 0, len(dates))
	for _, d := range dates {
		out = append(out, cosUVDDateGroup{Date: d, Label: cosUVDReadonlyDateLabel(d, todayISO), Items: byDate[d]})
	}
	return out
}

// cosUVDStatusCN 兼容旧调用名：委托 UP0-02 状态单源（cos_uvd_task_status.go 的 9 态映射）。
// 语义与 cosUVDTaskStatusLabel 完全一致：canceled 归一 cancelled、未知原样 raw、空值「—」；
// 不再保留平行词典（整合契约：状态标签只认 cos_uvd_task_status.go 单源）。
func cosUVDStatusCN(status string) string {
	return cosUVDTaskStatusLabel(status)
}

// cosUVDTimeText 平台时间（"2026-12-31 10:00:00" / ISO8601）→ "01-02 15:04"；解析不了原样返回。
func cosUVDTimeText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("01-02 15:04")
		}
	}
	return s
}

func cosUVDAnyText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case json.Number:
		return x.String()
	}
	return fmt.Sprintf("%v", v)
}

func cosUVDAnyInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

func cosUVDPendingTaskID(x cosPlatformPendingUnload) int {
	if id := cosUVDAnyInt(x.TaskID); id > 0 {
		return id
	}
	return cosUVDAnyInt(x.ConfirmTaskID)
}

func cosUVDFloatText(p *float64) string {
	if p == nil {
		return "—"
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

// cosUVDPendingWaitingText 等待分钟人话：缺到站时间→「缺到站时间」，超阈值标「超 60 分钟」。
func cosUVDPendingWaitingText(x cosPlatformPendingUnload, threshold float64) string {
	if x.WaitingMinutes == nil {
		return "缺到站时间"
	}
	m := int(*x.WaitingMinutes + 0.5)
	if threshold > 0 && *x.WaitingMinutes > threshold {
		return fmt.Sprintf("已等待 %d 分钟（超 %.0f 分钟）", m, threshold)
	}
	return fmt.Sprintf("已等待 %d 分钟", m)
}

// cosUVDQueryStatusLabel 查单行的状态中文：优先服务端 label，旧服务端缺字段时兜底词典。
func cosUVDQueryStatusLabel(t cosPlatformQueryTask) string {
	if s := strings.TrimSpace(t.EffectiveStatusLabel); s != "" {
		return s
	}
	if s := strings.TrimSpace(t.StatusLabel); s != "" {
		return s
	}
	st := t.EffectiveStatus
	if st == "" {
		st = t.Status
	}
	return cosUVDStatusCN(st)
}

// ---- 拉取/分页（全部只读 GET；异步回主线程改状态） ----

func (a *App) cosUVDReadonlyLoadPending(s *cosPanel, force bool) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st := cosUVDReadonlyGet()
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !force && st.pendLoading {
		return
	}
	if !force && st.pendLoaded && st.tenant == cur && st.pendErr == nil {
		return
	}
	from, to := cosUVDReadonlyWindow(st.pendWindow, cosOpsToday())
	if from == "" || to == "" {
		return
	}
	// A2：加载中切换窗口/刷新也立即按新参数发请求；seq 递增让旧窗口响应在回调里作废。
	win := st.pendWindow
	st.pendSeq++
	seq := st.pendSeq
	st.tenant = cur
	st.pendLoading = true
	st.pendLoaded = false
	st.pendErr = nil
	st.pendMore = false
	st.pendData = nil
	go func() {
		d, err := s.client.platformPendingUnloads(from, to, cosUVDReadonlyPageSize, 0)
		a.cosMutateState(s, func() {
			if now, _ := s.client.tenantInfo(); now != cur {
				return
			}
			if seq != st.pendSeq || st.pendWindow != win {
				return // 过期响应：新条件请求已接管状态
			}
			st.pendLoading = false
			st.pendLoaded = true
			if err != nil {
				st.pendErr = err
				st.pendData = nil
				return
			}
			st.pendData = d
			st.pendErr = nil
		})
	}()
}

func (a *App) cosUVDReadonlyLoadPendingMore(s *cosPanel) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st := cosUVDReadonlyGet()
	cur, _ := s.client.tenantInfo()
	if cur == "" || st.pendLoading || st.pendMore || st.pendData == nil || !st.pendData.HasMore {
		return
	}
	win := st.pendWindow
	seq := st.pendSeq
	from, to := cosUVDReadonlyWindow(win, cosOpsToday())
	offset := len(st.pendData.Items)
	st.pendMore = true
	go func() {
		d, err := s.client.platformPendingUnloads(from, to, cosUVDReadonlyPageSize, offset)
		a.cosMutateState(s, func() {
			if now, _ := s.client.tenantInfo(); now != cur {
				return // 旧租户响应：不碰新租户的加载标志
			}
			if seq != st.pendSeq || st.pendWindow != win {
				// 旧查询的“加载更多”迟到：丢弃，不覆盖新窗口结果、也不清掉新查询的 pendMore（A2）。
				return
			}
			st.pendMore = false
			if err != nil {
				st.pendErr = err
				return
			}
			if st.pendData == nil {
				return
			}
			seen := map[string]bool{}
			for _, it := range st.pendData.Items {
				seen[cosUVDPendingKey(it)] = true
			}
			for _, it := range d.Items {
				if !seen[cosUVDPendingKey(it)] {
					st.pendData.Items = append(st.pendData.Items, it)
				}
			}
			st.pendData.Total = d.Total
			st.pendData.HasMore = d.HasMore
			st.pendData.Offset = d.Offset
			st.pendData.Warnings = d.Warnings
			st.pendData.DayErrors = d.DayErrors
			if len(d.CountsByDay) > 0 {
				st.pendData.CountsByDay = d.CountsByDay
			}
		})
	}()
}

func cosUVDPendingKey(x cosPlatformPendingUnload) string {
	return fmt.Sprintf("%d|%s|%s", cosUVDPendingTaskID(x), x.TaskNo, cosUVDAnyText(x.ConfirmTaskID))
}

func (a *App) cosUVDReadonlyRunSearch(s *cosPanel, more bool) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	st := cosUVDReadonlyGet()
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if more && (st.searchLoading || st.searchMore || st.searchData == nil || !st.searchData.HasMore) {
		return
	}
	from, to := cosUVDReadonlyWindow(st.searchRange, cosOpsToday())
	if from == "" || to == "" {
		return
	}
	q := strings.TrimSpace(st.searchQ)
	status := strings.TrimSpace(st.searchStatus)
	if more {
		// 加载更多沿用当前查询代号；若期间发起新搜索（searchSeq 递增）本响应迟到即作废（A2）。
		seq := st.searchSeq
		offset := len(st.searchData.Items)
		st.searchMore = true
		go func() {
			resp, err := s.client.platformTasksQuery(cosTaskQueryOpts{
				Q: q, Status: status, From: from, To: to, Limit: cosUVDReadonlyPageSize, Offset: offset,
			})
			a.cosMutateState(s, func() {
				if now, _ := s.client.tenantInfo(); now != cur {
					return // 旧租户响应：不碰新租户的加载标志
				}
				if seq != st.searchSeq {
					return // 旧查询的 load-more 迟到：丢弃，不清新查询的 searchMore（A2）
				}
				st.searchMore = false
				if err != nil {
					st.searchErr = err
					return
				}
				if st.searchData == nil {
					return
				}
				seen := map[int]bool{}
				for _, it := range st.searchData.Items {
					seen[it.TaskID] = true
				}
				for _, it := range resp.Items {
					if it.TaskID == 0 || !seen[it.TaskID] {
						st.searchData.Items = append(st.searchData.Items, it)
						seen[it.TaskID] = true
					}
				}
				st.searchData.Total = resp.Total
				st.searchData.Returned = len(st.searchData.Items)
				st.searchData.HasMore = resp.HasMore
				st.searchData.Offset = resp.Offset
				st.searchData.Warnings = resp.Warnings
				st.searchData.DayErrors = resp.DayErrors
			})
		}()
		return
	}
	// 新一轮查询：加载中也允许按新条件/关键词立即发新请求，旧基础/旧 more 响应按 seq 丢弃（A2）。
	st.searchSeq++
	seq := st.searchSeq
	st.searchLoading = true
	st.searchLoaded = false
	st.searchErr = nil
	st.searchMore = false
	st.searchData = nil
	go func() {
		resp, err := s.client.platformTasksQuery(cosTaskQueryOpts{
			Q: q, Status: status, From: from, To: to, Limit: cosUVDReadonlyPageSize, Offset: 0,
		})
		a.cosMutateState(s, func() {
			if now, _ := s.client.tenantInfo(); now != cur {
				return
			}
			if seq != st.searchSeq {
				return // 过期响应：新查询已接管状态
			}
			st.searchLoading = false
			st.searchLoaded = true
			if err != nil {
				st.searchErr = err
				st.searchData = nil
				return
			}
			st.searchData = resp
			st.searchErr = nil
		})
	}()
}

func (a *App) cosUVDReadonlyOpenDetail(s *cosPanel, taskID int, day, from string) {
	if s == nil || s.client == nil || taskID <= 0 {
		return
	}
	st := cosUVDReadonlyGet()
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if from != "" {
		st.detailFrom = from
	}
	st.tab = cosUVDReadonlyTabDet
	st.detailID = taskID
	st.detailDay = strings.TrimSpace(day)
	st.detailLoading = true
	st.detailErr = nil
	st.detailData = nil
	st.copyNote = ""
	// A1：请求代号防乱序——快速点 501（慢）再点 502（快），501 迟到响应按 seq/taskID 丢弃。
	st.detailSeq++
	seq := st.detailSeq
	if s.client.hc == nil {
		st.detailLoading = false
		st.detailErr = fmt.Errorf("未登录")
		return
	}
	daySnap := st.detailDay
	go func() {
		d, err := s.client.platformTaskDetail(taskID, daySnap)
		a.cosMutateState(s, func() {
			if now, _ := s.client.tenantInfo(); now != cur {
				return
			}
			if seq != st.detailSeq || st.detailID != taskID {
				return // 过期详情响应：用户已打开别的任务
			}
			st.detailLoading = false
			if err != nil {
				st.detailErr = err
				st.detailData = nil
				return
			}
			st.detailData = d
			st.detailErr = nil
		})
	}()
}

func (a *App) cosUVDReadonlyRetryDetail(s *cosPanel) {
	st := cosUVDReadonlyGet()
	if st.detailID > 0 {
		a.cosUVDReadonlyOpenDetail(s, st.detailID, st.detailDay, st.detailFrom)
	}
}
