package app

// 无人车「任务生成单」（2027-01-01）：类型定义、容错解码、纯函数、HTTP 小件与本地预筛。
//
// 契约：docs/plans/2027-01-01-无人车任务生成单.md「二、前端契约」（路径/字段按「一」）。
// 交互：统一工作台无人车会话底部「建单」按钮或发送叫车群消息时本地预筛命中后异步解析，
// 预填表单 → 运营改站点/数量/车型 → 测距预览（到达时间只由后端按路程测算，不可手填）→
// 二次确认 → 逐台顺序 报价 → 建单 → 自动调车 → 回读。
//
// 边界：不改老控制台；不猜站点/方向；不把坐标估算写成实测；不拿建单响应当回读；
// 不把 skipped/no_vehicle 写成派车成功；不输出/记录 cookie 等凭证。

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// ---- 错误类型（保留 HTTP 状态码与 RFC7807 code，供 409/ORDER_ALREADY_DISPATCHED 判定）----

type cosTaskFormHTTPError struct {
	Status int
	Code   string
	Msg    string
}

func (e *cosTaskFormHTTPError) Error() string { return e.Msg }

// cosTaskFormErrInfo 拆出状态码/code/文案；非本类型错误按网络错误处理（status=0）。
func cosTaskFormErrInfo(err error) (status int, code string, msg string) {
	if err == nil {
		return 0, "", ""
	}
	var he *cosTaskFormHTTPError
	if errors.As(err, &he) {
		return he.Status, he.Code, he.Msg
	}
	return 0, "", err.Error()
}

// cosTaskFormHTTPErrorFrom 解析 RFC7807（detail/title/code）；非 JSON 错误体截断保留原文。
func cosTaskFormHTTPErrorFrom(status int, raw []byte) error {
	msg, code := "", ""
	var pe struct {
		Detail  any    `json:"detail"`
		Title   string `json:"title"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &pe) == nil {
		code = strings.TrimSpace(pe.Code)
		switch d := pe.Detail.(type) {
		case string:
			msg = strings.TrimSpace(d)
		case []any:
			parts := make([]string, 0, len(d))
			for _, it := range d {
				switch x := it.(type) {
				case string:
					if s := strings.TrimSpace(x); s != "" {
						parts = append(parts, s)
					}
				case map[string]any:
					if s, _ := x["msg"].(string); strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
			}
			msg = strings.Join(parts, "；")
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Title)
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Message)
		}
	}
	if msg == "" {
		txt := strings.TrimSpace(string(raw))
		if rs := []rune(txt); len(rs) > 200 {
			txt = string(rs[:200]) + "…"
		}
		msg = txt
	}
	if msg == "" {
		msg = fmt.Sprintf("请求失败（HTTP %d）", status)
	}
	if code != "" && code != msg {
		msg = code + "：" + msg
	}
	return &cosTaskFormHTTPError{Status: status, Code: code, Msg: msg}
}

// cosTenantPostJSONFor 带当前会话 cookie 的租户级 POST（RFC7807 文案、可设超时）。
// 超时由调用方传 45~60s（auto-dispatch 会拉实时平台，不能太短）。
func (c *cosClient) cosTenantPostJSONFor(tenant, path string, body any, out any, timeout time.Duration) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.cosTaskFormJSONDo(tenant, http.MethodPost, path, raw, out, timeout)
}

// cosTenantGetJSONFor 同风格 GET（回读派车单用，错误也保留状态码/code）。
func (c *cosClient) cosTenantGetJSONFor(tenant, path string, out any, timeout time.Duration) error {
	return c.cosTaskFormJSONDo(tenant, http.MethodGet, path, nil, out, timeout)
}

func (c *cosClient) cosTaskFormJSONDo(tenant, method, path string, body []byte, out any, timeout time.Duration) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	if c == nil {
		return fmt.Errorf("COS 服务未就绪")
	}
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+path, rd)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := &http.Client{Timeout: timeout}
	if c.hc != nil && c.hc.Transport != nil {
		hc.Transport = c.hc.Transport
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, rerr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if rerr != nil {
		return rerr
	}
	if resp.StatusCode >= 400 {
		return cosTaskFormHTTPErrorFrom(resp.StatusCode, data)
	}
	if out != nil {
		if len(bytes.TrimSpace(data)) == 0 {
			return fmt.Errorf("响应为空（HTTP %d）", resp.StatusCode)
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("响应解析失败：%w", err)
		}
	}
	return nil
}

// ---- 容错解码小件 ----

// cosTaskFormFlexList 接受字符串数组或单个字符串；元素是对象时优先取可读文本键，
// 否则保留紧凑 JSON（unresolved 不隐藏）。避免后端字段形态微差把整包解码搞挂。
type cosTaskFormFlexList []string

func (l *cosTaskFormFlexList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*l = nil
		return nil
	}
	if b[0] == '[' {
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		out := make([]string, 0, len(raw))
		for _, it := range raw {
			if s := cosTaskFormRawText(it); s != "" {
				out = append(out, s)
			}
		}
		*l = out
		return nil
	}
	if s := cosTaskFormRawText(b); s != "" {
		*l = []string{s}
	} else {
		*l = nil
	}
	return nil
}

func cosTaskFormRawText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		// 后端 unresolved 项形如 {token, site_code, quantity, text, reason}：
		// 拼成「原文 · 站点 · N 台 · 原因」，不丢数量/站点/原因（不是只取 text）。
		strOf := func(key string) string {
			if v, ok := m[key]; ok {
				if str, ok := v.(string); ok {
					return strings.TrimSpace(str)
				}
			}
			return ""
		}
		text := strOf("text")
		if text == "" {
			for _, k := range []string{"message", "detail", "msg", "label", "name"} {
				if v := strOf(k); v != "" {
					text = v
					break
				}
			}
		}
		code := strOf("site_code")
		if code == "" {
			code = strOf("token")
		}
		reason := strOf("reason")
		if reason == "" {
			reason = strOf("detail")
		}
		qty := 0
		switch v := m["quantity"].(type) {
		case float64:
			qty = int(v)
		case int:
			qty = v
		case string:
			qty = cosTaskFormCNOrArabInt(v)
		}
		parts := make([]string, 0, 4)
		if text != "" {
			parts = append(parts, text)
		}
		if code != "" && !strings.Contains(text, code) {
			parts = append(parts, "站点 "+code)
		}
		if qty > 0 {
			parts = append(parts, fmt.Sprintf("%d 台", qty))
		}
		if reason != "" && reason != text {
			parts = append(parts, reason)
		}
		if len(parts) > 0 {
			return strings.Join(parts, " · ")
		}
		// 没有可读键：保留紧凑 JSON，信息不丢
		if b, err := json.Marshal(m); err == nil {
			return string(b)
		}
	}
	return strings.TrimSpace(string(raw))
}

// cosTaskFormCNOrArabInt 简单数量文本 → int（用于 unresolved 的 quantity 为字符串时）。
func cosTaskFormCNOrArabInt(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n := 0
	for _, r := range v {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
			continue
		}
		switch r {
		case '一':
			n += 1
		case '二', '两':
			n += 2
		case '三':
			n += 3
		case '四':
			n += 4
		case '五':
			n += 5
		case '六':
			n += 6
		case '七':
			n += 7
		case '八':
			n += 8
		case '九':
			n += 9
		case '十':
			n += 10
		default:
			return 0
		}
	}
	return n
}

// cosTaskFormOrigin 起点/站点引用：兼容对象 {code,name,city_area} 或纯字符串编码。
type cosTaskFormOrigin struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	CityArea string `json:"city_area"`
}

func (o *cosTaskFormOrigin) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*o = cosTaskFormOrigin{}
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*o = cosTaskFormOrigin{Code: strings.TrimSpace(s)}
		return nil
	}
	type plain cosTaskFormOrigin
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*o = cosTaskFormOrigin(p)
	return nil
}

type cosTaskFormStation struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	CityArea    string   `json:"city_area"`
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	Source      string   `json:"source"`
	Aliases     []string `json:"aliases"`
	TripCount   int      `json:"trip_count"`
	CoordSource string   `json:"coord_source"`
}

func (s cosTaskFormStation) label() string { return cosTaskFormStationLabel(s.Code, s.Name) }

// cosTaskFormModel 车型（计价表档位）：兼容 code/model/key/id 与 label/name；
// fleet_count 计数；可报价标记兼容 quotable/in_fare_book/priced/billable/supported。
type cosTaskFormModel struct {
	Code       string
	Label      string
	FleetCount int
	Quotable   *bool
}

func (m *cosTaskFormModel) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' {
		return fmt.Errorf("车型项不是对象")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	pickStr := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				var s string
				if json.Unmarshal(v, &s) == nil && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
		return ""
	}
	pickInt := func(keys ...string) int {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				var n int
				if json.Unmarshal(v, &n) == nil {
					return n
				}
				var f float64
				if json.Unmarshal(v, &f) == nil {
					return int(f)
				}
			}
		}
		return 0
	}
	m.Code = pickStr("code", "model", "key", "id")
	m.Label = pickStr("label", "name", "title")
	if m.Code == "" {
		m.Code = pickStr("name", "label")
	}
	if m.Label == "" {
		m.Label = m.Code
	}
	m.FleetCount = pickInt("fleet_count", "count", "vehicles", "fleet")
	m.Quotable = nil
	for _, k := range []string{"quotable", "in_fare_book", "priced", "billable", "supported"} {
		if v, ok := raw[k]; ok {
			var bv bool
			if json.Unmarshal(v, &bv) == nil {
				cp := bv
				m.Quotable = &cp
				break
			}
		}
	}
	return nil
}

// cosTaskFormModelList 车型列表：兼容数组与对象映射（{"X6":{label,fleet_count}}）。
type cosTaskFormModelList []cosTaskFormModel

func (l *cosTaskFormModelList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*l = nil
		return nil
	}
	switch b[0] {
	case '[':
		var arr []cosTaskFormModel
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*l = arr
		return nil
	case '{':
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]cosTaskFormModel, 0, len(keys))
		for _, k := range keys {
			raw := bytes.TrimSpace(m[k])
			var item cosTaskFormModel
			if len(raw) > 0 && raw[0] == '{' {
				if err := json.Unmarshal(raw, &item); err != nil {
					continue
				}
			} else {
				var n int
				if json.Unmarshal(raw, &n) == nil {
					item.FleetCount = n
				}
			}
			if item.Code == "" {
				item.Code = k
			}
			if item.Label == "" {
				item.Label = k
			}
			out = append(out, item)
		}
		*l = out
		return nil
	}
	return fmt.Errorf("车型目录格式无法识别")
}

type cosTaskFormCatalog struct {
	OriginDefault cosTaskFormOrigin    `json:"origin_default"`
	Stations      []cosTaskFormStation `json:"stations"`
	Models        cosTaskFormModelList `json:"models"`
	Note          string               `json:"note"`
}

// ---- parse 契约 ----

type cosTaskFormParseRequest struct {
	SiteCode     string   `json:"site_code"`
	SiteName     string   `json:"site_name"`
	Quantity     int      `json:"quantity"`
	Role         string   `json:"role"`
	SourceText   string   `json:"source_text"`
	VehicleHints []string `json:"vehicle_hints"`
}

type cosTaskFormVehicleLine struct {
	Plate     string `json:"plate"`
	Extra     string `json:"extra"`
	DestToken string `json:"dest_token"`
}

type cosTaskFormParseResp struct {
	Original     string                    `json:"original"`
	Kind         string                    `json:"kind"`
	Requests     []cosTaskFormParseRequest `json:"requests"`
	Origin       cosTaskFormOrigin         `json:"origin"`
	VehicleLines []cosTaskFormVehicleLine  `json:"vehicle_lines"`
	Unresolved   cosTaskFormFlexList       `json:"unresolved"`
	Warnings     cosTaskFormFlexList       `json:"warnings"`
	Note         string                    `json:"note"`
}

// ---- plan 契约 ----

type cosTaskFormPlanReqRow struct {
	Site     string `json:"site"`
	Quantity int    `json:"quantity"`
}

type cosTaskFormPlanReq struct {
	Origin       string                  `json:"origin"`
	Rows         []cosTaskFormPlanReqRow `json:"rows"`
	VehicleModel string                  `json:"vehicle_model"`
	DepartAt     string                  `json:"depart_at,omitempty"`
	OrderType    string                  `json:"order_type,omitempty"`
	Billable     bool                    `json:"billable"`
}

type cosTaskFormPlanRow struct {
	Site           string  `json:"site"`
	SiteCode       string  `json:"site_code"`
	SiteName       string  `json:"site_name"`
	Quantity       int     `json:"quantity"`
	DistanceKM     float64 `json:"distance_km"`
	DistanceSource string  `json:"distance_source"`
	TravelMinutes  int     `json:"travel_minutes"`
	ArrivalAt      string  `json:"arrival_at"`
}

type cosTaskFormUnit struct {
	UnitNo         int     `json:"unit_no"`
	DestCode       string  `json:"dest_code"`
	DestName       string  `json:"dest_name"`
	DistanceKM     float64 `json:"distance_km"`
	DistanceSource string  `json:"distance_source"`
	HistoryTrips   int     `json:"history_trips"`
	TravelMinutes  int     `json:"travel_minutes"`
	ArrivalAt      string  `json:"arrival_at"`
	VehicleCode    string  `json:"vehicle_code"`
	PlateNo        string  `json:"plate_no"`
	Verdict        string  `json:"verdict"`
}

type cosTaskFormVehicle struct {
	VehicleCode   string `json:"vehicle_code"`
	PlateNo       string `json:"plate_no"`
	Model         string `json:"model"`
	Status        string `json:"status"`
	DBStatus      string `json:"db_status"`
	TodayTrips    int    `json:"today_trips"`
	DerivedStatus string `json:"derived_status"`
	Recommended   bool   `json:"recommended"`
	BlockedReason string `json:"blocked_reason"`
}

type cosTaskFormPlanSummary struct {
	TotalUnits  int `json:"total_units"`
	Recommended int `json:"recommended"`
	Unassigned  int `json:"unassigned"`
}

type cosTaskFormPlanResp struct {
	Origin     cosTaskFormOrigin      `json:"origin"`
	Model      string                 `json:"model"`
	DepartAt   string                 `json:"depart_at"`
	Rows       []cosTaskFormPlanRow   `json:"rows"`
	Units      []cosTaskFormUnit      `json:"units"`
	Vehicles   []cosTaskFormVehicle   `json:"vehicles"`
	Summary    cosTaskFormPlanSummary `json:"summary"`
	Notes      cosTaskFormFlexList    `json:"notes"`
	Warnings   cosTaskFormFlexList    `json:"warnings"`
	Unresolved cosTaskFormFlexList    `json:"unresolved"`
	Source     string                 `json:"source"`
}

// ---- 报价 / 建单 / 自动调车 / 回读 ----

type cosTaskFormQuoteOut struct {
	ID         string `json:"id"`
	QuoteID    string `json:"quote_id"`
	TotalCents int    `json:"total_cents"`
	Vehicle    string `json:"vehicle"`
}

func (q cosTaskFormQuoteOut) quoteID() string {
	if s := strings.TrimSpace(q.ID); s != "" {
		return s
	}
	return strings.TrimSpace(q.QuoteID)
}

type cosTaskFormCommitmentOut struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	PromisedAt     string `json:"promised_at"`
	ExternalTaskNo string `json:"external_task_no"`
	WindowStartAt  string `json:"window_start_at"`
	WindowEndAt    string `json:"window_end_at"`
}

type cosTaskFormTaskOut struct {
	ID      string         `json:"id"`
	Status  string         `json:"status"`
	Title   string         `json:"title"`
	Context map[string]any `json:"context"`
}

type cosTaskFormReceiptOut struct {
	ID          string `json:"id"`
	TripNo      int    `json:"trip_no"`
	PlateNo     string `json:"plate_no"`
	ArrivedAt   string `json:"arrived_at"`
	CompletedAt string `json:"completed_at"`
	Late        bool   `json:"late"`
	Note        string `json:"note"`
}

type cosTaskFormDispatchOut struct {
	Commitment cosTaskFormCommitmentOut `json:"commitment"`
	Task       *cosTaskFormTaskOut      `json:"task"`
	Quote      *cosTaskFormQuoteOut     `json:"quote"`
	Receipts   []cosTaskFormReceiptOut  `json:"receipts"`
	Received   int                      `json:"received"`
}

type cosTaskFormAutoDispatched struct {
	TaskID  string `json:"task_id"`
	Vehicle string `json:"vehicle"`
	PlateNo string `json:"plate_no"`
}

type cosTaskFormAutoSkipped struct {
	TaskID     string `json:"task_id"`
	Reason     string `json:"reason"`
	PlateHint  string `json:"plate_hint"`
	Detail     string `json:"detail"`
	ApprovalID string `json:"approval_id"`
	Due        string `json:"due"`
}

type cosTaskFormAutoDispatchOut struct {
	Dispatched []cosTaskFormAutoDispatched `json:"dispatched"`
	Skipped    []cosTaskFormAutoSkipped    `json:"skipped"`
	RanAt      string                      `json:"ran_at"`
	RunID      string                      `json:"run_id"`
}

// ---- 纯函数：站点/车型/距离口径/车辆/跳过原因 ----

const (
	cosTaskFormDefaultOriginCode = "316DA"
	cosTaskFormDefaultOriginName = "顺丰速运（花园道店）"
	cosTaskFormOrderTypeTemp     = "临时需求"
	cosTaskFormOrderTypePlan     = "计划需求"
)

// cosTaskFormStationLabel 站点展示/路由名："编码 名称"（与契约 route_from/route_to 示例一致）。
func cosTaskFormStationLabel(code, name string) string {
	code = strings.TrimSpace(code)
	name = strings.TrimSpace(name)
	if code == "" {
		return name
	}
	if name == "" {
		return code
	}
	if strings.HasPrefix(name, code) {
		return name
	}
	return code + " " + name
}

// cosTaskFormDistanceSourceLabel 距离来源口径：估算必须写明「非实测」，不能伪装成实测。
func cosTaskFormDistanceSourceLabel(source string, historyTrips int) string {
	switch strings.TrimSpace(source) {
	case "history_avg":
		if historyTrips > 0 {
			return fmt.Sprintf("历史均距（%d 趟）", historyTrips)
		}
		return "历史均距"
	case "coordinate_estimate":
		return "坐标估算（非实测）"
	case "":
		return "距离来源未知"
	default:
		return strings.TrimSpace(source)
	}
}

func cosTaskFormIsEstimateSource(source string) bool {
	return strings.TrimSpace(source) == "coordinate_estimate"
}

// cosTaskFormSkipReasonText 自动调车 skipped[].reason → 中文原因（沿用旧表单口径，不编成功）。
func cosTaskFormSkipReasonText(reason, plateHint string) string {
	switch strings.TrimSpace(reason) {
	case "no_vehicle":
		return "当前可派池没有合适车辆（不硬派）"
	case "over_capacity":
		return "今日趟数/里程已达上限，不硬派"
	case "not_due_yet":
		return "到达窗还没到，后台自动调度到点会派车"
	case "approval_required":
		return "派车被治理闸拦下，已留待审批"
	case "plate_hint_unavailable":
		if strings.TrimSpace(plateHint) != "" {
			return "指定车辆 " + strings.TrimSpace(plateHint) + " 当前不可派（不偷偷换车）"
		}
		return "指定车辆当前不可派（不偷偷换车）"
	case "already_auto_dispatched":
		return "这张任务已经自动派过车"
	case "daily_ramp_limit":
		return "当日自动调车额度已用完，任务保持待派"
	case "receipt_failed":
		return "调车回执失败，任务保留待派"
	case "missing_trips":
		return "任务缺少趟次信息，未自动派车"
	case "":
		return "自动调车没有返回结果"
	default:
		return "未自动派车（原因：" + strings.TrimSpace(reason) + "）"
	}
}

// cosTaskFormBlockedReasonText 候选车辆不可用原因（计划接口 vehicles[].blocked_reason）。
func cosTaskFormBlockedReasonText(reason string) string {
	switch strings.TrimSpace(reason) {
	case "offline":
		return "离线"
	case "charging":
		return "充电中"
	case "maintenance":
		return "维修中"
	case "dormant":
		return "休眠"
	case "over_trip_limit":
		return "今日已排满 3 趟（超今日趟数，仍可手动指定）"
	case "model_mismatch":
		return "车型不符"
	case "city_mismatch":
		return "城市不符"
	case "retired":
		return "已退役/停用"
	case "db_status_unavailable":
		return "台账状态不可用（无法确认是否可派）"
	case "db_not_registered":
		return "未登记在车辆档案"
	case "live_status_unknown":
		return "实时状态未知"
	case "in_transit", "executing", "on_task", "busy", "in_progress":
		return "在途/执行中"
	case "":
		return ""
	default:
		return strings.TrimSpace(reason)
	}
}

func cosTaskFormStatusText(status string) string {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case "online":
		return "在线"
	case "idle":
		return "空闲"
	case "active", "working", "in_progress", "running", "executing":
		// 建单后任务在回执未齐时后端返回 working（transport.record_receipt）；
		// 兼容其它接口的 in_progress/running/executing 同义状态，统一显示中文。
		return "执行中"
	case "charging":
		return "充电中"
	case "offline":
		return "离线"
	case "maintenance":
		return "维修中"
	case "dormant":
		return "休眠"
	case "enroute":
		return "在途"
	case "planned", "queued":
		return "待发"
	case "completed", "done", "fulfilled":
		return "已完成"
	case "cancelled", "canceled":
		return "已取消"
	case "":
		return "—"
	default:
		return status
	}
}

// cosTaskFormVehicleStatusLabel 候选车在线/可派状态：优先派生状态（derived_status），
// 再实时 status、台账 db_status；空值不编。
func cosTaskFormVehicleStatusLabel(v cosTaskFormVehicle) string {
	live := strings.TrimSpace(v.DerivedStatus)
	if live == "" {
		live = strings.TrimSpace(v.Status)
	}
	if live == "" {
		live = strings.TrimSpace(v.DBStatus)
	}
	if live == "" {
		return "状态未知"
	}
	return cosTaskFormStatusText(live)
}

// cosTaskFormModelOptionLabel 车型按钮（下拉）文案：编码 + 名称 + 车队数。
func cosTaskFormModelOptionLabel(m cosTaskFormModel) string {
	code := strings.TrimSpace(m.Code)
	if code == "" {
		return ""
	}
	lbl := code
	if l := strings.TrimSpace(m.Label); l != "" && l != code {
		lbl = code + " · " + l
	}
	return fmt.Sprintf("%s（车队 %d 台）", lbl, m.FleetCount)
}

func cosTaskFormBillableLabel(billable bool) string {
	if billable {
		return "计费：开（按计价表收费）"
	}
	return "计费：关（不计费）"
}

// cosTaskFormDefaultModel 默认选 fleet_count 最大的可报价车型（可报价=Quotable 为 nil/true；
// 显式 false 的车型不参与默认）。
func cosTaskFormDefaultModel(models []cosTaskFormModel) string {
	best, bestCount := "", -1
	for _, m := range models {
		code := strings.TrimSpace(m.Code)
		if code == "" {
			continue
		}
		if m.Quotable != nil && !*m.Quotable {
			continue
		}
		if m.FleetCount > bestCount {
			best, bestCount = code, m.FleetCount
		}
	}
	return best
}

// cosTaskFormFilterStations 按编码/名称/别名过滤（大小写不敏感）；includeOrigin=true 时把默认起点也纳入候选。
func cosTaskFormFilterStations(cat *cosTaskFormCatalog, q string, includeOrigin bool) []cosTaskFormStation {
	if cat == nil {
		return nil
	}
	q = strings.ToUpper(strings.TrimSpace(q))
	q = strings.Join(strings.Fields(q), "")
	seen := map[string]bool{}
	out := make([]cosTaskFormStation, 0, len(cat.Stations)+1)
	match := func(s cosTaskFormStation) bool {
		if q == "" {
			return true
		}
		fields := []string{s.Code, s.Name}
		fields = append(fields, s.Aliases...)
		for _, f := range fields {
			ff := strings.ToUpper(strings.Join(strings.Fields(strings.TrimSpace(f)), ""))
			if ff == "" {
				continue
			}
			if ff == q || strings.Contains(ff, q) {
				return true
			}
		}
		return false
	}
	if includeOrigin {
		o := cat.OriginDefault
		if strings.TrimSpace(o.Code) != "" {
			st := cosTaskFormStation{Code: strings.TrimSpace(o.Code), Name: strings.TrimSpace(o.Name),
				CityArea: strings.TrimSpace(o.CityArea), Source: "alias"}
			if match(st) {
				seen[strings.ToUpper(st.Code)] = true
				out = append(out, st)
			}
		}
	}
	for _, s := range cat.Stations {
		code := strings.TrimSpace(s.Code)
		if code == "" || seen[strings.ToUpper(code)] {
			continue
		}
		if match(s) {
			out = append(out, s)
		}
	}
	return out
}

// cosTaskFormFindStation 在 catalog 里按编码/名称/别名解析站点；catalog 可为空。
func cosTaskFormFindStation(cat *cosTaskFormCatalog, token string) (cosTaskFormStation, bool) {
	tok := strings.ToUpper(strings.Join(strings.Fields(strings.TrimSpace(token)), ""))
	if cat == nil || tok == "" {
		return cosTaskFormStation{}, false
	}
	eq := func(v string) bool {
		return strings.ToUpper(strings.Join(strings.Fields(strings.TrimSpace(v)), "")) == tok
	}
	aliases := func(s cosTaskFormStation) bool {
		for _, a := range s.Aliases {
			if eq(a) {
				return true
			}
		}
		return false
	}
	for _, s := range cat.Stations {
		if eq(s.Code) || eq(s.Name) || aliases(s) {
			return s, true
		}
	}
	if eq(cat.OriginDefault.Code) || eq(cat.OriginDefault.Name) {
		return cosTaskFormStation{Code: strings.TrimSpace(cat.OriginDefault.Code), Name: strings.TrimSpace(cat.OriginDefault.Name),
			CityArea: strings.TrimSpace(cat.OriginDefault.CityArea), Source: "alias"}, true
	}
	return cosTaskFormStation{}, false
}

// cosTaskFormVehicleByCode 在 plan.vehicles 里按 vehicle_code 找候选车。
func cosTaskFormVehicleByCode(plan *cosTaskFormPlanResp, code string) *cosTaskFormVehicle {
	code = strings.TrimSpace(code)
	if plan == nil || code == "" {
		return nil
	}
	for i := range plan.Vehicles {
		if strings.TrimSpace(plan.Vehicles[i].VehicleCode) == code {
			return &plan.Vehicles[i]
		}
	}
	return nil
}

// cosTaskFormVehicleOptionLabel 指定车辆候选项文案（含车牌/车型/在线状态/今日已排趟数/不可用原因）。
func cosTaskFormVehicleOptionLabel(v cosTaskFormVehicle) string {
	name := strings.TrimSpace(v.PlateNo)
	if name == "" {
		name = strings.TrimSpace(v.VehicleCode)
	}
	if name == "" {
		name = "未命名车辆"
	}
	parts := make([]string, 0, 4)
	if code := strings.TrimSpace(v.VehicleCode); code != "" && code != name {
		parts = append(parts, code)
	}
	if m := strings.TrimSpace(v.Model); m != "" {
		parts = append(parts, m)
	}
	parts = append(parts, cosTaskFormVehicleStatusLabel(v))
	parts = append(parts, fmt.Sprintf("今日已排 %d 趟", v.TodayTrips))
	if strings.TrimSpace(v.BlockedReason) != "" {
		parts = append(parts, "不可派："+cosTaskFormBlockedReasonText(v.BlockedReason))
	}
	return "选择 " + name + " · " + strings.Join(parts, " · ")
}

// cosTaskFormOrderNo 幂等单号：TMP-{yymmdd}-{batchId}-{unit:02d}，总长 ≤80。
func cosTaskFormOrderNo(now time.Time, batchID string, unitNo int) string {
	batch := strings.TrimSpace(batchID)
	// 理论批次号是短号；防御性截断，保留序号后缀不被挤掉：4+6+1+1+1+1+2 = 16 固定开销
	if len(batch) > 56 {
		batch = batch[:56]
	}
	if unitNo < 1 {
		unitNo = 1
	}
	s := fmt.Sprintf("TMP-%s-%s-%02d", now.Format("060102"), batch, unitNo)
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// cosTaskFormNewBatchID 一次 plan 一个短批次号（时间戳后 4 位 + 4 位随机，共 8 位）。
// 重试沿用同一批次号，不重新生成。
func cosTaskFormNewBatchID(now time.Time) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	var b strings.Builder
	ts := now.Unix()
	for i := 0; i < 4; i++ {
		b.WriteByte(alphabet[uint64(ts%36)])
		ts /= 36
	}
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		// 极端情况下退化为纳秒时间，仍保证不同提交批次不撞号
		n := now.UnixNano()
		for i := 0; i < 4; i++ {
			buf[i] = byte(n >> (i * 8))
		}
	}
	for _, c := range buf {
		b.WriteByte(alphabet[int(c)%len(alphabet)])
	}
	return b.String()
}

// cosTaskFormArrivalAt 到达时间 = 基准时刻 + 路程测算行程分钟（不可手填）。
func cosTaskFormArrivalAt(now time.Time, travelMinutes int) time.Time {
	if travelMinutes < 0 {
		travelMinutes = 0
	}
	return now.Add(time.Duration(travelMinutes) * time.Minute)
}

// cosTaskFormSubmitUnit 提交快照：提交/重试用的站点、里程、行程分钟、车型、车辆与幂等单号。
type cosTaskFormSubmitUnit struct {
	UnitNo         int
	OrderNo        string
	OriginCode     string
	OriginName     string
	DestCode       string
	DestName       string
	DistanceKM     float64
	DistanceSource string
	TravelMinutes  int
	VehicleModel   string
	Billable       bool
	OrderType      string
	VehicleCode    string
}

// cosTaskFormQuoteBody 报价请求体（不含 customer_id/货名；只保留真实落库字段）。
func cosTaskFormQuoteBody(u cosTaskFormSubmitUnit) map[string]any {
	return map[string]any{
		"vehicle":     strings.TrimSpace(u.VehicleModel),
		"trips":       1,
		"distance_km": u.DistanceKM,
		"route_from":  cosTaskFormStationLabel(u.OriginCode, u.OriginName),
		"route_to":    cosTaskFormStationLabel(u.DestCode, u.DestName),
		"billable":    u.Billable,
	}
}

// cosTaskFormDispatchBody 建单请求体：promised_at/window_end 用提交时刻+行程分钟重算，
// window_start 用提交时刻（让 on-demand 自动调度立即到点），不用旧预览到达时间。
func cosTaskFormDispatchBody(now time.Time, quoteID string, u cosTaskFormSubmitUnit) map[string]any {
	arrival := cosTaskFormArrivalAt(now, u.TravelMinutes)
	start := now.UTC().Format(time.RFC3339)
	end := arrival.UTC().Format(time.RFC3339)
	orderType := strings.TrimSpace(u.OrderType)
	if orderType == "" {
		orderType = cosTaskFormOrderTypeTemp
	}
	return map[string]any{
		"quote_id":     strings.TrimSpace(quoteID),
		"order_no":     u.OrderNo,
		"promised_at":  end,
		"plate_hint":   strings.TrimSpace(u.VehicleCode),
		"role":         "operations",
		"window_start": start,
		"window_end":   end,
		"boxes":        "1",
		"order_type":   orderType,
	}
}

// cosTaskFormAutoDispatchBody 自动调车请求体：未指定车辆也调用，让后端算法派。
func cosTaskFormAutoDispatchBody(taskID string) map[string]any {
	return map[string]any{"task_id": strings.TrimSpace(taskID)}
}

// cosTaskFormClock 时间展示：RFC3339 → 本地时区「15:04」，非当天带「01-02 15:04」；解析不了原样显示。
func cosTaskFormClock(raw string, now time.Time) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "—"
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		// 兼容后端省略时区/带小数秒的变体
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
			if tt, e := time.ParseInLocation(layout, s, now.Location()); e == nil {
				t, err = tt, nil
				break
			}
		}
	}
	if err != nil {
		return s
	}
	loc := now.Location()
	lt := t.In(loc)
	nt := now.In(loc)
	if lt.Year() == nt.Year() && lt.YearDay() == nt.YearDay() {
		return lt.Format("15:04")
	}
	return lt.Format("01-02 15:04")
}

// cosTaskFormKindLabel 解析类型中文名。
func cosTaskFormKindLabel(kind string) string {
	switch strings.TrimSpace(kind) {
	case "multi_station":
		return "多站叫车"
	case "single_station":
		return "单站叫车"
	case "vehicle_assignment":
		return "车号清单指派"
	case "unknown":
		return "未识别"
	case "":
		return ""
	default:
		return kind
	}
}

func cosTaskFormPlanSourceLabel(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "platform":
		return "实时平台车辆"
	case "platform_tasks":
		return "实时平台车辆"
	case "db", "database", "fallback":
		return "台账车辆（平台拉取失败回退）"
	case "":
		return "—"
	default:
		return src
	}
}

func cosTaskFormOriginLabel(code, name string) string {
	code = strings.TrimSpace(code)
	name = strings.TrimSpace(name)
	if code == "" && name == "" {
		return "未选择"
	}
	if code == "316DA" && (name == "" || name == cosTaskFormDefaultOriginName) {
		return cosTaskFormStationLabel(cosTaskFormDefaultOriginCode, cosTaskFormDefaultOriginName)
	}
	return cosTaskFormStationLabel(code, name)
}

// ---- 本地预筛（高精度，避免误伤「今天在线多少车」「316DA是什么」等普通提问）----

var (
	cosTaskFormStationAlt = `(?:316)?(?:Z036|Z070|Z065|DA|FN|BH|BE|BG)`
	cosTaskFormQtyAlt     = `(?:[1-9]\d?|[一二两三四五六七八九十])`
	// 站点 + 数量（辆/台，或「个…无人车/车」）：FN4 辆 / Z036来3辆 / DA来三个无人车 / Z036两辆大方无人车
	cosTaskFormStationQtyRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])` + cosTaskFormStationAlt +
		`\s*(?:来|要|派|安排|叫|加)?\s*` + cosTaskFormQtyAlt + `\s*(?:(?:辆|台)|个\s*(?:无人车|车))`)
	// 中文/阿拉伯数量 + 无人车（如「两辆大方无人车」「三个无人车」「来一台无人车」）
	cosTaskFormUVDQtyRe = regexp.MustCompile(`(?:[1-9]\d?|[一二两三四五六七八九十])\s*(?:辆|台|个)\s*(?:大方\s*)?(?:无人车|无人配送车|无人驾驶车)`)
	// 无人车 + 数量（反序「无人车两辆」「无人车 2 台」）
	cosTaskFormUVDQtyBeforeRe = regexp.MustCompile(`(?:无人车|无人配送车|无人驾驶车)\s*(?:来|要|派|安排|叫|加)?\s*(?:[1-9]\d?|[一二两三四五六七八九十])\s*(?:辆|台|个)`)
	// 车牌：省份简称 + 字母数字（车号清单如「冀316FN0630 316W」）
	cosTaskFormPlateRe = regexp.MustCompile(`[京津冀晋蒙辽吉黑沪苏浙皖闽赣鲁豫鄂湘粤桂琼渝川贵云藏陕甘青宁新][A-Za-z0-9]{5,12}`)
	// 单个站点 token（@行里出现站点，如「@赵希奎 FN」）
	cosTaskFormStationTokenRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])` + cosTaskFormStationAlt + `(?:[^A-Za-z0-9]|$)`)
	// 疑问/查数/状态/汇总口气（不是叫车口令）
	cosTaskFormQueryRe       = regexp.MustCompile(`(多少|几辆|几台|几个|几趟|哪些|哪个|哪家|哪里|是什么|什么时候|怎么|为什么|有没有|是否|能不能|查一下|查下|看一下|列一下|查一查|明细|详情|状态|在线|在途|剩余|还有|吗|完成|已跑|跑了|已用|用了|统计|汇总|盘点|昨天|昨日|前天)`)
	cosTaskFormBookingVerbRe = regexp.MustCompile(`(来|要|派|安排|叫|需要|加|补)`)
)

// cosTaskFormNormalizeText 归一化：全角数字/字母转半角，标点与斜杠转空格（保留换行与问号）。
func cosTaskFormNormalizeText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune(r - '０' + '0')
		case r >= 'Ａ' && r <= 'Ｚ':
			b.WriteRune(r - 'Ａ' + 'A')
		case r >= 'ａ' && r <= 'ｚ':
			b.WriteRune(r - 'ａ' + 'a')
		case r == '\n' || r == '\r':
			b.WriteByte('\n')
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case strings.ContainsRune("，,。、；;：:/／|（）()【】[]", r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cosTaskFormQueryLike(text string) bool {
	if cosTaskFormQueryRe.MatchString(text) {
		return true
	}
	return strings.ContainsAny(text, "?？")
}

// cosTaskFormAtSiteLine 任一含 @ 的行里出现站点 token（车号清单格式「@赵希奎 FN」）。
func cosTaskFormAtSiteLine(norm string) bool {
	for _, line := range strings.Split(norm, "\n") {
		i := strings.Index(line, "@")
		if i < 0 {
			continue
		}
		if cosTaskFormStationTokenRe.MatchString(line[i+1:]) {
			return true
		}
	}
	return false
}

// cosTaskFormPrefilter 高精度本地预筛：命中才异步调 /task-form/parse 并拦截本次 AI 发送；
// 不命中/解析无结果/请求失败则照旧发 AI（失败时恢复用户输入）。
// 命中口径：① 多站+数量（≥2 个站点-数量对）② 中文/阿拉伯数量+无人车 ③ 车号清单+@站点；
// 排除疑问/查数/状态/汇总口气（除非明确带到量叫车动作或≥2 个站点-数量对）。
func cosTaskFormPrefilter(text string) bool {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return false
	}
	if len([]rune(raw)) > 600 {
		return false
	}
	norm := cosTaskFormNormalizeText(raw)
	pairs := cosTaskFormStationQtyRe.FindAllString(norm, -1)
	queryLike := cosTaskFormQueryLike(norm)
	verb := cosTaskFormBookingVerbRe.MatchString(norm)
	// ① 多站 + 数量：最可靠
	if len(pairs) >= 2 {
		return true
	}
	// ③ 车号清单 + @站点（疑问/查数口气不拦截）
	if len(cosTaskFormPlateRe.FindAllString(norm, -1)) > 0 && strings.Contains(norm, "@") &&
		cosTaskFormAtSiteLine(norm) && !queryLike {
		return true
	}
	// ② 数量 + 无人车
	uvdQty := cosTaskFormUVDQtyRe.MatchString(norm) || cosTaskFormUVDQtyBeforeRe.MatchString(norm)
	// 单站 + 数量
	if len(pairs) == 1 {
		if queryLike && !verb {
			return false
		}
		return true
	}
	if uvdQty {
		if queryLike && !verb {
			return false
		}
		return true
	}
	return false
}
