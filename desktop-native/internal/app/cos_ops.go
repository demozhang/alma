package app

// COS 无人车运营作业（2026-12-28 创始人「在客户端实现排车、派车、换车和装卸确认」）。
//
// 数据入口（全部走 OS 服务端代理；cookie 会话；写口 owner/ops 鉴权 + 审计）：
//   GET  /v1/tenants/{t}/platform/plan-tasks?day=              今日排班（rows + by_vehicle）
//   GET  /v1/tenants/{t}/platform/tasks/{id}/candidates?task_no= 候选车（平台 match-candidates）
//   POST /v1/tenants/{t}/platform/tasks/{id}/set-vehicle       派车/改车（409 HOLD_… → 填理由再确认）
//   POST /v1/tenants/{t}/platform/tasks/{id}/dispatch          立即发车（仅 source 平台 status=planned 且已配车）
//   POST /v1/tenants/{t}/platform/tasks/{id}/confirm-unload    卸货确认（走服务端代理，代点由后端判）
//   POST /v1/tenants/{t}/agent-intents/preview|                整组换车：只读预览 → 提交待审批
//   GET  /v1/tenants/{t}/platform/vehicles                     换车新车候选（只读）
//   GET  /v1/tenants/{t}/platform/realtime/orders?limit=       实时单（装货确认）
//   POST /v1/tenants/{t}/platform/realtime/orders/{id}/confirm-load  装货确认
//
// 红线：所有写操作都由人点按钮 + 二次确认；不新造写口（平台状态机/校验保留）；
// 缺数据/失败如实显示，不编不装成功。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

type cosOpsPlanRow struct {
	TaskID               int    `json:"task_id"`
	TaskNo               string `json:"task_no"`
	Origin               string `json:"origin"`
	Dest                 string `json:"dest"`
	OriginName           string `json:"origin_name"`
	DestName             string `json:"dest_name"`
	PlannedDepartAt      string `json:"planned_depart_at"`
	DispatchedAt         string `json:"dispatched_at"`
	ArrivedAt            string `json:"arrived_at"`
	Status               string `json:"status"`
	SurfaceStatus        string `json:"surface_status"`
	SurfaceStatusLabel   string `json:"surface_status_label"`
	VehicleCode          string `json:"vehicle_code"`
	VehiclePlate         string `json:"vehicle_plate"`
	RequiredCabin        string `json:"required_cabin"`
	RequiredCabinDisplay string `json:"required_cabin_display"`
	ConflictWith         string `json:"conflict_with"`
	Changed              bool   `json:"changed"`
	BillingWarn          bool   `json:"billing_warn"`
}

type cosOpsPlanVehicle struct {
	VehicleCode   string   `json:"vehicle_code"`
	VehiclePlate  string   `json:"vehicle_plate"`
	VehicleStatus string   `json:"vehicle_status"`
	BatteryPct    *float64 `json:"battery_pct"`
	TaskIDs       []int    `json:"task_ids"`
}

type cosOpsPlanBoard struct {
	Source    string              `json:"source"`
	Day       string              `json:"day"`
	Date      string              `json:"date"`
	Counts    map[string]any      `json:"counts"`
	Rows      []cosOpsPlanRow     `json:"rows"`
	ByVehicle []cosOpsPlanVehicle `json:"by_vehicle"`
}

type cosOpsGroup struct {
	VehicleCode   string
	VehiclePlate  string
	VehicleStatus string
	BatteryPct    *float64
	Tasks         []cosOpsPlanRow
	Unassigned    bool
}

type cosOpsCandidate struct {
	VIN           string   `json:"vin"`
	PlateNo       string   `json:"plate_no"`
	VehicleStatus string   `json:"vehicle_status"`
	BatteryPct    *float64 `json:"battery_pct"`
	DistanceKM    *float64 `json:"distance_km"`
	OnSite        bool     `json:"on_site"`
	ConflictWith  any      `json:"conflict_with"`
	Current       bool     `json:"current"`
}

type cosOpsVehicle struct {
	Code           string   `json:"code"`
	PlateNo        string   `json:"plate_no"`
	Status         string   `json:"status"`
	DisplayStatus  string   `json:"display_status"`
	BatteryPercent *float64 `json:"battery_percent"`
	ModelName      string   `json:"model_name"`
	InMaintenance  bool     `json:"in_maintenance"`
}

type cosOpsRealtimeOrder struct {
	ID           int      `json:"id"`
	OrderNo      string   `json:"order_no"`
	Status       string   `json:"status"`
	PickupName   string   `json:"pickup_name"`
	DropoffName  string   `json:"dropoff_name"`
	MatchedPlate string   `json:"matched_plate"`
	MatchedVIN   string   `json:"matched_vin"`
	CreatedAt    string   `json:"created_at"`
	Fare         *float64 `json:"fare"`
}

type cosSwapPreviewSummary struct {
	TaskCount        int      `json:"task_count"`
	OldVehicleCode   string   `json:"old_vehicle_code"`
	OldVehiclePlate  string   `json:"old_vehicle_plate"`
	NewVehicleCode   string   `json:"new_vehicle_code"`
	NewVehiclePlate  string   `json:"new_vehicle_plate"`
	NewVehicleStatus string   `json:"new_vehicle_status"`
	BatteryPct       *float64 `json:"battery_pct"`
	ConflictCount    int      `json:"conflict_count"`
	ConflictTaskNos  []string `json:"conflict_task_nos"`
	AssignGate       string   `json:"assign_gate"`
	BillingWarn      bool     `json:"billing_warn"`
	Eligible         bool     `json:"eligible"`
}

type cosSwapPreviewOut struct {
	IntentType string                `json:"intent_type"`
	DryRun     bool                  `json:"dry_run"`
	Eligible   bool                  `json:"eligible"`
	Summary    cosSwapPreviewSummary `json:"summary"`
	Warnings   []string              `json:"warnings"`
	Note       string                `json:"note"`
}

type cosSwapSubmitOut struct {
	IntentType       string `json:"intent_type"`
	ApprovalID       string `json:"approval_id"`
	Status           string `json:"status"`
	Message          string `json:"message"`
	IdempotentReplay bool   `json:"idempotent_replay"`
}

// ---- 客户端方法（全走租户路径 + cookie 会话）----

func (c *cosClient) opsTenant() (string, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return "", fmt.Errorf("未登录")
	}
	return tenant, nil
}

func (c *cosClient) opsGet(path string, out any) error {
	tenant, err := c.opsTenant()
	if err != nil {
		return err
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return cosIntentErr(resp.StatusCode, raw)
	}
	if out != nil {
		return decodeJSONBody(resp.Body, out)
	}
	return nil
}

func (c *cosClient) opsPost(path string, body map[string]any, out any) error {
	tenant, err := c.opsTenant()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(body)
	resp, err := c.do("POST", "/v1/tenants/"+tenant+path, b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return cosIntentErr(resp.StatusCode, raw)
	}
	if out != nil {
		return decodeJSONBody(resp.Body, out)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (c *cosClient) platformPlanTasks(day string) (*cosOpsPlanBoard, error) {
	var out cosOpsPlanBoard
	if err := c.opsGet("/platform/plan-tasks?day="+url.QueryEscape(day), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) platformTaskCandidates(taskID int, taskNo string) ([]cosOpsCandidate, error) {
	var out struct {
		Candidates []cosOpsCandidate `json:"candidates"`
	}
	path := fmt.Sprintf("/platform/tasks/%d/candidates?task_no=%s", taskID, url.QueryEscape(taskNo))
	if err := c.opsGet(path, &out); err != nil {
		return nil, err
	}
	return out.Candidates, nil
}

func (c *cosClient) platformSetVehicle(taskID int, taskNo, vehicleCode, bypassReason string) error {
	body := map[string]any{"vehicle_code": vehicleCode, "task_no": taskNo}
	if strings.TrimSpace(bypassReason) != "" {
		body["bypass_reason"] = strings.TrimSpace(bypassReason)
	}
	return c.opsPost(fmt.Sprintf("/platform/tasks/%d/set-vehicle", taskID), body, nil)
}

// platformDispatchTask 立即发车：POST /platform/tasks/{id}/dispatch {immediate:true}。
// 服务端只允许 owner/ops（require_card_writer + 写审计）；平台状态机校验保留，不绕过。
func (c *cosClient) platformDispatchTask(taskID int, immediate bool) error {
	return c.opsPost(fmt.Sprintf("/platform/tasks/%d/dispatch", taskID), map[string]any{"immediate": immediate}, nil)
}

func (c *cosClient) platformConfirmUnloadTask(taskID int) error {
	return c.platformConfirmUnload(taskID, false)
}

// cosPlatformConfirmUnloadResp 写口真实回执（服务端代理透传平台结果；already_unloaded=幂等回读成功）。
type cosPlatformConfirmUnloadResp struct {
	OK              bool   `json:"ok"`
	AlreadyUnloaded bool   `json:"already_unloaded"`
	UnloadedAt      string `json:"unloaded_at"`
	PlatformStatus  int    `json:"platform_status"`
}

// platformConfirmUnload 卸货确认（写口服务端代理）：proxy=true 时有货单代点确认。
// 返回错误已是人话（cosIntentErr）；需读取幂等回执的调用方用 platformConfirmUnloadResult。
func (c *cosClient) platformConfirmUnload(taskID int, proxy bool) error {
	_, err := c.platformConfirmUnloadResult(taskID, proxy)
	return err
}

// platformConfirmUnloadResult 调服务端代理 confirm-unload，并保留「有货单 400 代点重试一次」旧规则：
// 平台 400「有货单只认网点小程序确认卸货 / Web 不代点」且本次 proxy=false 时，自动 proxy=true 重试一次
// （新版服务端代理已内置同一重试；这里兼容旧后端/直连场景，仍只重试一次，其它 4xx 不重试）。
// 其余错误原样中文透传（含服务端回读已卸货的幂等成功）。
func (c *cosClient) platformConfirmUnloadResult(taskID int, proxy bool) (*cosPlatformConfirmUnloadResp, error) {
	var out cosPlatformConfirmUnloadResp
	path := fmt.Sprintf("/platform/tasks/%d/confirm-unload", taskID)
	err := c.opsPost(path, map[string]any{"proxy": proxy}, &out)
	if err == nil {
		return &out, nil
	}
	var he *cosHTTPError
	if !proxy && errors.As(err, &he) && he.Status == 400 &&
		(strings.Contains(err.Error(), "有货单只认网点小程序确认卸货") || strings.Contains(err.Error(), "Web 不代点")) {
		var retry cosPlatformConfirmUnloadResp
		if err2 := c.opsPost(path, map[string]any{"proxy": true}, &retry); err2 == nil {
			return &retry, nil
		} else {
			return nil, err2
		}
	}
	return nil, err
}

// platformTasksForDay 读平台指定日（东八日）任务快照（只读；空 day 由服务端取今日）。
// 与 platformTasks 同一端点，仅显式带 day=，供工作台贴图卸货按今日任务定位待卸任务。
func (c *cosClient) platformTasksForDay(day string) (*cosPlatformTasks, error) {
	var out cosPlatformTasks
	path := "/platform/tasks"
	if strings.TrimSpace(day) != "" {
		path += "?day=" + url.QueryEscape(strings.TrimSpace(day))
	}
	if err := c.getTenantJSON(path, &out, "平台任务"); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) platformVehicles() ([]cosOpsVehicle, error) {
	var out struct {
		Items []cosOpsVehicle `json:"items"`
	}
	if err := c.opsGet("/platform/vehicles", &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *cosClient) platformRealtimeOrders(limit int) ([]cosOpsRealtimeOrder, error) {
	if limit < 1 || limit > 100 {
		limit = 30
	}
	var out struct {
		Items []cosOpsRealtimeOrder `json:"items"`
	}
	if err := c.opsGet(fmt.Sprintf("/platform/realtime/orders?limit=%d", limit), &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *cosClient) platformRealtimeConfirmLoad(orderID int) error {
	return c.opsPost(fmt.Sprintf("/platform/realtime/orders/%d/confirm-load", orderID), map[string]any{}, nil)
}

func (c *cosClient) groupSwapPreview(day, oldV, newV string, allowConflict bool) (*cosSwapPreviewOut, error) {
	var out cosSwapPreviewOut
	if err := c.intentPost("/agent-intents/preview", map[string]any{
		"type": "platform.group_swap",
		"params": map[string]any{
			"day": day, "old_vehicle": oldV, "new_vehicle": newV,
			"allow_conflict": allowConflict, "source": "console",
		},
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) groupSwapSubmit(day, oldV, newV string, allowConflict bool) (*cosSwapSubmitOut, error) {
	var out cosSwapSubmitOut
	if err := c.intentPost("/agent-intents", map[string]any{
		"type": "platform.group_swap",
		"params": map[string]any{
			"day": day, "old_vehicle": oldV, "new_vehicle": newV,
			"allow_conflict": allowConflict, "source": "console",
		},
		"requested_by": "console",
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（测试靶）----

func cosOpsToday() string {
	return time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
}

// cosOpsGroupBoard 把排班 rows 按车分组：by_vehicle 给车牌/电量/状态，未派车的归「待派」放最后；
// 每组任务按计划发车时间升序；有车组按车牌排序。
func cosOpsGroupBoard(board *cosOpsPlanBoard) []cosOpsGroup {
	if board == nil {
		return nil
	}
	meta := map[string]cosOpsPlanVehicle{}
	for _, v := range board.ByVehicle {
		meta[v.VehicleCode] = v
	}
	byCode := map[string]*cosOpsGroup{}
	var order []string
	for _, r := range board.Rows {
		code := strings.TrimSpace(r.VehicleCode)
		g, ok := byCode[code]
		if !ok {
			g = &cosOpsGroup{VehicleCode: code, Unassigned: code == ""}
			if v, ok2 := meta[code]; ok2 {
				g.VehiclePlate = v.VehiclePlate
				g.VehicleStatus = v.VehicleStatus
				g.BatteryPct = v.BatteryPct
			}
			if g.VehiclePlate == "" {
				g.VehiclePlate = r.VehiclePlate
			}
			byCode[code] = g
			order = append(order, code)
		}
		g.Tasks = append(g.Tasks, r)
	}
	out := make([]cosOpsGroup, 0, len(order))
	for _, code := range order {
		g := byCode[code]
		sort.SliceStable(g.Tasks, func(i, j int) bool {
			if g.Tasks[i].PlannedDepartAt != g.Tasks[j].PlannedDepartAt {
				return g.Tasks[i].PlannedDepartAt < g.Tasks[j].PlannedDepartAt
			}
			return g.Tasks[i].TaskNo < g.Tasks[j].TaskNo
		})
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Unassigned != out[j].Unassigned {
			return !out[i].Unassigned // 有车在前，待派在后
		}
		return cosOpsPlateOf(out[i]) < cosOpsPlateOf(out[j])
	})
	return out
}

func cosOpsPlateOf(g cosOpsGroup) string {
	if g.VehiclePlate != "" {
		return g.VehiclePlate
	}
	return g.VehicleCode
}

// cosOpsUnloadTargets 到站待卸/待补卸货确认任务，与后端 pending_unload_candidate 同口径。
// 2026-12-29 实测：平台 raw status=arrived 的任务 effective_status 可能是 completed/enroute
// （车已到站但 DP 侧把任务算完成/在途），旧实现先用 effective_status 会把全部待卸滤成 0，
// 用户看到「到站待卸 0 条」，以为确认卸货没实现。这里以 raw status 为准：
//   - unloaded_at 非空 / task_id<=0 → 排除；
//   - can_proxy_unload=true → 候选（有货单代点）；
//   - unload_target_can_proxy_unload=true 且有 unload_target_task_id → 候选（代点目标）；
//   - status=arrived → 候选；status=completed 且非「OP- 空车」（task_no 前缀 OP- 且 billing=0）→ 候选。
func cosOpsUnloadTargets(items []cosPlatformTask) []cosPlatformTask {
	var out []cosPlatformTask
	for _, t := range items {
		if t.UnloadedAt != "" || t.TaskID <= 0 {
			continue
		}
		proxy := t.CanProxyUnload != nil && *t.CanProxyUnload
		targetProxy := t.UnloadTargetCanProxyUnload != nil && *t.UnloadTargetCanProxyUnload && t.UnloadTargetTaskID > 0
		if !proxy && !targetProxy {
			switch strings.ToLower(t.Status) {
			case "arrived":
			case "completed":
				if strings.HasPrefix(t.TaskNo, "OP-") && t.Billing == 0 {
					continue
				}
			default:
				continue
			}
		}
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PlannedDepartAt < out[j].PlannedDepartAt })
	return out
}

// cosOpsUnloadConfirmTarget 待卸任务的确认目标与代点标记（与后端 pending_unload_candidate 同口径）：
// 有 unload_target_can_proxy_unload 且有目标任务 id → 确认目标任务（proxy=true）；
// can_proxy_unload → 确认自身（proxy=true）；否则确认自身（proxy=false）。
// 后端写口对 proxy=false 收到「有货单只认网点小程序确认卸货」400 会自动 proxy=true 重试一次，
// 这里直接按后端给的标记传，目标 id 不传错才是关键。
func cosOpsUnloadConfirmTarget(t cosPlatformTask) (taskID int, proxy bool) {
	if t.UnloadTargetCanProxyUnload != nil && *t.UnloadTargetCanProxyUnload && t.UnloadTargetTaskID > 0 {
		return t.UnloadTargetTaskID, true
	}
	if t.CanProxyUnload != nil && *t.CanProxyUnload {
		return t.TaskID, true
	}
	return t.TaskID, false
}

// cosOpsCanDispatchTask 立即发车只对源平台「待发车（planned）」且已配车的任务开放；
// 其它状态不渲染写入口（平台状态机会拒，不先给可点入口再靠报错兜底）。
func cosOpsCanDispatchTask(status, vehicleCode, vehiclePlate string, taskID int) bool {
	if taskID <= 0 {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(status), "planned") {
		return false
	}
	return strings.TrimSpace(vehicleCode) != "" || strings.TrimSpace(vehiclePlate) != ""
}

// cosOpsShouldAutoOpenCard 有待卸任务且用户从没手动收起过时，卡片默认展开让「确认卸货」一眼可见。
func cosOpsShouldAutoOpenCard(openSet, open bool, unloadN int) bool {
	return !openSet && !open && unloadN > 0
}

// cosOpsMatchedRealtime 待装货的实时单（平台状态 matched：已匹配车、未装货发车）。
func cosOpsMatchedRealtime(orders []cosOpsRealtimeOrder) []cosOpsRealtimeOrder {
	var out []cosOpsRealtimeOrder
	for _, o := range orders {
		if strings.EqualFold(o.Status, "matched") {
			out = append(out, o)
		}
	}
	return out
}

// cosOpsSwapVehicles 整组换车的新车候选：在线、未维修、不是旧车/同车；按电量降序、车牌升序。
func cosOpsSwapVehicles(vs []cosOpsVehicle, oldCode, oldPlate string) []cosOpsVehicle {
	var out []cosOpsVehicle
	for _, v := range vs {
		if v.InMaintenance || strings.EqualFold(v.Status, "offline") {
			continue
		}
		if v.Code != "" && (v.Code == oldCode || v.PlateNo == oldPlate) {
			continue
		}
		if v.Status != "" && !strings.EqualFold(v.Status, "online") {
			continue
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		bi, bj := -1.0, -1.0
		if out[i].BatteryPercent != nil {
			bi = *out[i].BatteryPercent
		}
		if out[j].BatteryPercent != nil {
			bj = *out[j].BatteryPercent
		}
		if bi != bj {
			return bi > bj
		}
		return cosOpsVehicleLabel(out[i]) < cosOpsVehicleLabel(out[j])
	})
	return out
}

// cosOpsPlanTaskCopyText 排班任务行复制文案：任务号 + 任务ID + 落库状态(raw) +
// 平台汇总视图标签（若有）。raw 状态与 ID 都可复制，未知态原样保留。
func cosOpsPlanTaskCopyText(r cosOpsPlanRow) string {
	parts := make([]string, 0, 4)
	if no := strings.TrimSpace(r.TaskNo); no != "" {
		parts = append(parts, "任务号 "+no)
	}
	if r.TaskID > 0 {
		parts = append(parts, "任务ID "+itoa(r.TaskID))
	}
	parts = append(parts, "源平台落库状态 "+cosUVDTaskStatusLabelWithRaw(r.Status))
	if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" {
		parts = append(parts, "平台汇总视图 "+s)
	} else if s := strings.TrimSpace(r.SurfaceStatus); s != "" {
		parts = append(parts, "平台汇总视图 "+cosPlanSurfaceStatusLabel(s))
	}
	return strings.Join(parts, " · ")
}

func cosOpsVehicleLabel(v cosOpsVehicle) string {
	if v.PlateNo != "" {
		return v.PlateNo
	}
	if v.Code != "" {
		return v.Code
	}
	return "—"
}

func cosOpsPct(v *float64) string {
	if v == nil {
		return "—"
	}
	if *v == float64(int(*v)) {
		return fmt.Sprintf("%.0f%%", *v)
	}
	return fmt.Sprintf("%.1f%%", *v)
}

func cosOpsCountInt(counts map[string]any, key string) int {
	if counts == nil {
		return 0
	}
	switch n := counts[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// ---- 状态（包级单例；按租户归零）----

type cosOpsState struct {
	tenant string
	open   bool
	// openSet=true 表示用户手动点过「打开/收起」；未点过时若有到站待卸任务则默认展开（自动开一次）。
	openSet bool
	day     string

	loading bool
	err     string
	board   *cosOpsPlanBoard

	filter        string // all / unassigned
	showAllGroups bool

	// 派车/改车候选
	pickTaskID   int
	pickTaskNo   string
	pickCur      string
	candLoading  bool
	candErr      string
	cands        []cosOpsCandidate
	pickCand     *cosOpsCandidate
	pickBusy     bool
	pickErr      string
	bypassNeeded bool
	bypassReason string

	// 整组换车
	swapOldCode     string
	swapOldPlate    string
	swapNewCode     string
	swapNewPlate    string
	vehicles        []cosOpsVehicle
	vehiclesLoading bool
	vehiclesErr     string
	swapBusy        bool
	swapErr         string
	swapAllow       bool
	swapPreview     *cosSwapPreviewOut
	swapMsg         string
	swapApprovalID  string

	// 到站卸货确认（两击确认）
	unloadConfirmID int
	unloadBusy      int

	// 立即发车（两击确认）：source=board（排班任务行）| suggest（换车建议卡）
	dispatchConfirmID int
	dispatchTaskNo    string
	dispatchSource    string
	dispatchBusy      int

	// 实时单装货确认
	rtOrders    []cosOpsRealtimeOrder
	rtLoaded    bool
	rtErr       string
	rtConfirmID int
	rtBusy      int

	msg string
}

var cosOpsSt *cosOpsState

func cosOpsGet() *cosOpsState {
	if cosOpsSt == nil {
		cosOpsSt = &cosOpsState{}
	}
	return cosOpsSt
}

func (st *cosOpsState) resetFor(tenant string) {
	*st = cosOpsState{tenant: tenant, day: cosOpsToday(), filter: "all"}
}

// ---- 加载 / 动作 ----

func (a *App) cosOpsLoad(s *cosPanel) {
	st := cosOpsGet()
	if st.loading || s.client == nil {
		return
	}
	c := s.client
	cur, _ := c.tenantInfo()
	if cur == "" {
		return
	}
	day := st.day
	if day == "" {
		day = cosOpsToday()
		st.day = day
	}
	st.loading, st.err = true, ""
	go func() {
		board, err := c.platformPlanTasks(day)
		var rt []cosOpsRealtimeOrder
		rtErr := ""
		if err == nil {
			if rts, e := c.platformRealtimeOrders(30); e != nil {
				rtErr = e.Error()
			} else {
				rt = rts
			}
		}
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur || st.tenant != cur {
				return
			}
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.board = board
			if rtErr == "" {
				st.rtOrders, st.rtLoaded, st.rtErr = rt, true, ""
			} else {
				st.rtErr = rtErr
			}
		})
	}()
}

func (a *App) cosOpsReload(s *cosPanel) {
	st := cosOpsGet()
	a.cosMutateState(s, func() {
		st.board, st.err, st.loading = nil, "", false
		st.rtOrders, st.rtLoaded, st.rtErr = nil, false, ""
	})
	a.cosOpsLoad(s)
}

func (a *App) cosOpsOpenPicker(s *cosPanel, taskID int, taskNo, curPlate string) {
	st := cosOpsGet()
	st.pickTaskID, st.pickTaskNo, st.pickCur = taskID, taskNo, curPlate
	st.cands, st.candErr, st.pickCand, st.pickErr = nil, "", nil, ""
	st.bypassNeeded, st.bypassReason = false, ""
	if s.client == nil {
		return
	}
	c := s.client
	cur, _ := c.tenantInfo()
	st.candLoading = true
	go func() {
		cands, err := c.platformTaskCandidates(taskID, taskNo)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur || st.pickTaskID != taskID {
				return
			}
			st.candLoading = false
			if err != nil {
				st.candErr = err.Error()
				return
			}
			st.cands = cands
		})
	}()
}

func (a *App) cosOpsConfirmPick(s *cosPanel, cand cosOpsCandidate, bypass string) {
	st := cosOpsGet()
	if st.pickBusy || s.client == nil {
		return
	}
	taskID, taskNo := st.pickTaskID, st.pickTaskNo
	st.pickBusy, st.pickErr = true, ""
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		err := c.platformSetVehicle(taskID, taskNo, cand.VIN, bypass)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.pickBusy = false
			if err != nil {
				st.bypassNeeded = strings.Contains(err.Error(), "HOLD_A_NO_CONFIRM_SAME_VEHICLE_PRIOR_DP")
				st.pickErr = err.Error()
				return
			}
			plate := cand.PlateNo
			if plate == "" {
				plate = cand.VIN
			}
			st.msg = fmt.Sprintf("已派车/改车：%s → %s", taskNo, plate)
			st.pickTaskID, st.pickTaskNo, st.pickCur, st.pickCand = 0, "", "", nil
			st.cands, st.pickErr, st.bypassNeeded, st.bypassReason = nil, "", false, ""
			a.cosOpsReload(s)
			a.cosUnmannedReload(s)
		})
	}()
}

func (a *App) cosOpsConfirmUnload(s *cosPanel, tk cosPlatformTask) {
	st := cosOpsGet()
	if st.unloadBusy != 0 || s.client == nil {
		return
	}
	confirmID, proxy := cosOpsUnloadConfirmTarget(tk)
	if confirmID <= 0 {
		st.msg = "没能确认已卸货：缺少任务编号，请刷新后再试。"
		return
	}
	st.unloadBusy = confirmID
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		// 写口服务端代理：proxy 按后端 pending_unload 给的代点标记；
		// proxy=false 遇到「有货单只认网点小程序确认卸货」400 时后端自动 proxy=true 重试一次。
		err := c.platformConfirmUnload(confirmID, proxy)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.unloadBusy = 0
			st.unloadConfirmID = 0
			if err != nil {
				st.msg = "没能确认已卸货：" + cosHumanError(err)
				return
			}
			st.msg = "已确认卸货：" + tk.TaskNo
			a.cosUnmannedReload(s)
			a.cosOpsReload(s)
		})
	}()
}

func (a *App) cosOpsConfirmDispatch(s *cosPanel, taskID int, taskNo string) {
	st := cosOpsGet()
	if st.dispatchBusy != 0 || s.client == nil {
		return
	}
	if taskID <= 0 {
		st.msg = "没能发车：缺少任务编号，请刷新后再试。"
		return
	}
	st.dispatchBusy = taskID
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		err := c.platformDispatchTask(taskID, true)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.dispatchBusy = 0
			st.dispatchConfirmID, st.dispatchTaskNo, st.dispatchSource = 0, "", ""
			if err != nil {
				st.msg = "没能发车：" + cosHumanError(err)
				return
			}
			st.msg = "已下发发车：" + taskNo
			a.cosUnmannedReload(s)
			a.cosOpsReload(s)
		})
	}()
}

func (a *App) cosOpsConfirmLoad(s *cosPanel, orderID int, orderNo string) {
	st := cosOpsGet()
	if st.rtBusy != 0 || s.client == nil {
		return
	}
	st.rtBusy = orderID
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		err := c.platformRealtimeConfirmLoad(orderID)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.rtBusy = 0
			st.rtConfirmID = 0
			if err != nil {
				st.msg = "装货确认失败：" + err.Error()
				return
			}
			st.msg = "已装货确认：" + orderNo
			a.cosOpsReload(s)
		})
	}()
}

func (a *App) cosOpsLoadVehicles(s *cosPanel) {
	st := cosOpsGet()
	if st.vehiclesLoading || s.client == nil {
		return
	}
	st.vehiclesLoading, st.vehiclesErr = true, ""
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		vs, err := c.platformVehicles()
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.vehiclesLoading = false
			if err != nil {
				st.vehiclesErr = err.Error()
				return
			}
			st.vehicles = vs
		})
	}()
}

func (a *App) cosOpsStartSwap(s *cosPanel, g cosOpsGroup) {
	st := cosOpsGet()
	st.swapOldCode, st.swapOldPlate = g.VehicleCode, g.VehiclePlate
	st.swapNewCode, st.swapNewPlate = "", ""
	st.swapPreview, st.swapErr, st.swapMsg, st.swapApprovalID, st.swapAllow = nil, "", "", "", false
	if len(st.vehicles) == 0 {
		a.cosOpsLoadVehicles(s)
	}
}

func (a *App) cosOpsPreviewSwap(s *cosPanel, allowConflict bool) {
	st := cosOpsGet()
	if st.swapBusy || s.client == nil || st.swapOldCode == "" || st.swapNewCode == "" {
		return
	}
	st.swapBusy, st.swapErr = true, ""
	day, oldV, newV := st.day, st.swapOldCode, st.swapNewCode
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		pv, err := c.groupSwapPreview(day, oldV, newV, allowConflict)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.swapBusy = false
			if err != nil {
				st.swapErr = err.Error()
				return
			}
			st.swapPreview, st.swapAllow = pv, allowConflict
		})
	}()
}

func (a *App) cosOpsSubmitSwap(s *cosPanel) {
	st := cosOpsGet()
	if st.swapBusy || s.client == nil || st.swapPreview == nil || !st.swapPreview.Eligible {
		return
	}
	st.swapBusy, st.swapErr = true, ""
	day, oldV, newV, allow := st.day, st.swapOldCode, st.swapNewCode, st.swapAllow
	c := s.client
	cur, _ := c.tenantInfo()
	go func() {
		out, err := c.groupSwapSubmit(day, oldV, newV, allow)
		a.cosMutateState(s, func() {
			if cur2, _ := c.tenantInfo(); cur2 != cur {
				return
			}
			st.swapBusy = false
			if err != nil {
				st.swapErr = err.Error()
				return
			}
			st.swapApprovalID = out.ApprovalID
			st.swapMsg = out.Message
			if st.swapMsg == "" {
				st.swapMsg = "已生成换车待审批"
			}
			a.cosRefreshMain(s)
		})
	}()
}

// ---- 视图 ----

// cosOpsCard 今日运营（无人车）里的「排车 / 派车 / 换车 / 装卸确认」卡。
func (a *App) cosOpsCard(c *ui.Context, s *cosPanel, p *theme.Palette, t *cosPlatformTasks) {
	st := cosOpsGet()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.resetFor(cur)
	}
	if st.open && st.board == nil && !st.loading && st.err == "" {
		a.cosOpsLoad(s)
	}
	unloadN := 0
	if t != nil {
		unloadN = len(cosOpsUnloadTargets(t.Items))
	}
	canWrite := cosRoleCanWriteCard(s)
	// 有待卸任务且用户从没手动收起过 → 默认展开，让「确认卸货」一眼可见（2026-12-29 创始人
	// 反馈「确认卸货功能没有实现」：卡默认收起且打开后 0 条，看不到入口）。
	if cosOpsShouldAutoOpenCard(st.openSet, st.open, unloadN) {
		st.open = true
	}
	cosUVDCard(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "排车 / 派车 / 换车 / 装卸确认").FontSize(textBody).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if st.open {
				if mgBtn(c.Key(s.key("ops-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					st.pickTaskID, st.pickCand, st.cands = 0, nil, nil
					st.swapOldCode, st.swapPreview = "", nil
					a.cosOpsReload(s)
				}
			}
			lbl := "打开"
			if st.open {
				lbl = "收起"
			}
			if mgBtn(c.Key(s.key("ops-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Shrink(0).Clicked() {
				st.open = !st.open
				st.openSet = true
				if st.open && st.board == nil && !st.loading && st.err == "" {
					a.cosOpsLoad(s)
				}
			}
		})
		if unloadN > 0 {
			ui.Row(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
				g2Badge(c, fmt.Sprintf("到站待卸 %d 条 · 待确认", unloadN), cvIndAmber(p), ui.Color{}, p.Border)
			})
		}
		sub := "按车分组排班；派车 / 改车 / 整组换车 / 确认卸货都要二次确认。"
		if unloadN > 0 && canWrite {
			sub = fmt.Sprintf("有 %d 单已到站或已完成，但还没确认卸货；核对后点下方「确认已卸货」，写入前会请你再确认一次。", unloadN)
		} else if unloadN > 0 {
			sub = fmt.Sprintf("有 %d 单已到站或已完成，但还没确认卸货。确认卸货需要负责人或运营来操作；当前账号只能查看。", unloadN)
		}
		ui.Text(c, sub).
			FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		if !st.open {
			return
		}
		if st.msg != "" {
			ui.Text(c, st.msg).FontSize(cosTextMeta).TextColor(cosIndGreen(p)).Margin(8, 0, 0, 0).Wrap()
		}
		a.cosOpsUnloadSection(c, s, p, t)
		a.cosOpsReplaceSection(c, s, p)
		a.cosOpsBoardSection(c, s, p)
		if st.swapOldCode != "" {
			a.cosOpsSwapSection(c, s, p)
		}
		a.cosOpsRealtimeSection(c, s, p)
	})
}

// ① 到站待卸 / 待补卸货确认 · 确认卸货（与后端 pending_unload_candidate 同口径）
func (a *App) cosOpsUnloadSection(c *ui.Context, s *cosPanel, p *theme.Palette, t *cosPlatformTasks) {
	st := cosOpsGet()
	if t == nil {
		ui.Text(c, "任务数据未加载").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	ts := cosOpsUnloadTargets(t.Items)
	countInk := p.MutedForeground
	if len(ts) > 0 {
		countInk = cvIndAmber(p)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(16, 0, 6, 0).Children(func() {
		ui.Text(c, "① 装卸确认 · 到站待卸").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
		ui.Text(c, fmt.Sprintf("%d 条", len(ts))).FontSize(cosTextMeta).FontWeight(600).TextColor(countInk).
			Padding(2, 8).Radius(999).Border(1, p.Border.Alpha(0.75)).Background(p.Muted.Alpha(0.3))
	})
	if len(ts) == 0 {
		ui.Text(c, "当前没有到站待卸或待补卸货确认的任务（已卸货的不显示）").FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		return
	}
	unloadHelp := "这些车已经到站，或任务已被平台标记完成，但还没确认卸货。核对车牌后点「确认已卸货」；为避免误点需要点两次，确认结果以车辆平台为准。"
	if !cosRoleCanWriteCard(s) {
		unloadHelp = "这些车已经到站，或任务已被平台标记完成，但还没确认卸货。确认卸货需要负责人或运营来操作；当前账号只能查看。"
	}
	ui.Text(c, unloadHelp).
		FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(2, 0, 8, 0).Wrap()
	for _, tk := range ts[:min(len(ts), 12)] {
		tk := tk
		confirmID, proxy := cosOpsUnloadConfirmTarget(tk)
		ui.Column(c.Key(s.key(fmt.Sprintf("ops-unload-row-%d", tk.TaskID)))).FillWidth().Padding(10, 12).Margin(0, 0, 8, 0).
			Radius(radiusMd).Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
						ui.Text(c, orDash(tk.TaskNo)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
						if (ghostIcon{w: 22, radius: radiusMd, icon: 12, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制任务号/ID/状态").Clicked() {
							c.WriteClipboard(cosUVDTaskCopyText(tk))
						}
						cosUVDTaskStatusBadge(c, p, tk.Status)
						if cosUVDTaskStatusMetaOf(tk.Status).Key == "completed" {
							// completed 只是源平台任务完成，不等于已卸货；缺卸货钟要单独说清。
							g2Badge(c, cosUVDTaskUnloadBadge(tk.Status), p.MutedForeground, ui.Color{}, p.Border)
						}
						ui.Text(c, orDash(tk.PlateNo)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
							Padding(1, 6).Radius(999).Border(1, p.Border.Alpha(0.7)).Shrink(0).MaxLines(1)
						if proxy {
							g2Badge(c, "有货单代点确认", cvIndAmber(p), ui.Color{}, p.Border)
						}
					})
					route := orDash(tk.Origin) + " → " + orDash(tk.Dest)
					if tk.ArrivedAt != "" {
						route += " · 到站 " + cosalertsTime(tk.ArrivedAt)
					}
					ui.Text(c, route).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				})
				if cosRoleCanWriteCard(s) {
					if st.unloadBusy == confirmID {
						ui.Spinner(c).FontSize(textXs)
						return
					}
					if st.unloadConfirmID == confirmID {
						if mgBtn(c.Key(s.key(fmt.Sprintf("ops-unload-cancel-top-%d", confirmID))), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
							st.unloadConfirmID = 0
							st.msg = ""
						}
					} else {
						if mgBtn(c.Key(s.key(fmt.Sprintf("ops-unload-%d", confirmID))), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "确认已卸货"}).Shrink(0).Clicked() {
							st.msg = ""
							st.unloadConfirmID = confirmID
						}
					}
				}
			})
			if cosRoleCanWriteCard(s) && st.unloadConfirmID == confirmID && st.unloadBusy != confirmID {
				ui.Column(c).FillWidth().Padding(10, 12).Margin(8, 0, 0, 0).Radius(radiusMd).
					Border(1, p.Primary.Alpha(0.35)).Background(p.Primary.Alpha(0.06)).Gap(4).Children(func() {
					ui.Text(c, "确认这单已经卸完了吗？").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Wrap()
					ui.Text(c, "确认后会记下你的名字，并立刻向车辆平台核对结果；核对失败不算完成。").
						FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Wrap()
					ui.Row(c).Gap(6).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
						if mgBtn(c.Key(s.key(fmt.Sprintf("ops-unload-confirm-%d", confirmID))), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认已卸货"}).Shrink(0).Clicked() {
							a.cosOpsConfirmUnload(s, tk)
						}
						if mgBtn(c.Key(s.key(fmt.Sprintf("ops-unload-cancel-%d", confirmID))), p, btnOpt{V: btnGhost, Sm: true, Label: "先不确认"}).Shrink(0).Clicked() {
							st.unloadConfirmID = 0
							st.msg = ""
						}
					})
				})
			}
		})
	}
	if len(ts) > 12 {
		ui.Text(c, fmt.Sprintf("（仅列前 12 条，共 %d 条待卸）", len(ts))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
}

// ② 排车 / 派车（今日排班）
func (a *App) cosOpsBoardSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOpsGet()
	if st.loading {
		ui.Spinner(c).FontSize(textXs)
		ui.Text(c, "读取今日排班…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	if st.err != "" {
		ui.Text(c, "排班读取失败："+st.err).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		return
	}
	bd := st.board
	if bd == nil {
		return
	}
	groups := cosOpsGroupBoard(bd)
	unassigned := 0
	unassignedGroup := -1
	for i, g := range groups {
		if g.Unassigned {
			unassigned = len(g.Tasks)
			unassignedGroup = i
		}
	}
	total := len(bd.Rows)
	if v := cosOpsCountInt(bd.Counts, "total"); v > 0 {
		total = v
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(14, 0, 6, 0).Children(func() {
		ui.Text(c, "② 排车 / 派车 · 今日排班").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
		lbl := "只看待派"
		if st.filter == "unassigned" {
			lbl = "看全部"
		}
		fb := ui.ButtonBase(c.Key(s.key("ops-filter"))).Shrink(0).Height(28).Radius(6).Padding(0, 10).
			Border(1, p.Border.Alpha(0.7)).Label(lbl)
		if fb.Hovered() {
			fb.Background(rowHover(p))
		}
		fb.Children(func() { ui.Text(c, lbl).FontSize(cosTextMeta).TextColor(p.Primary).MaxLines(1) })
		if fb.Clicked() {
			if st.filter == "unassigned" {
				st.filter = "all"
			} else {
				st.filter = "unassigned"
			}
			st.showAllGroups = false
		}
	})
	ui.Row(c).FillWidth().Wrap().Gap(8).Margin(0, 0, 4, 0).Children(func() {
		cosStatTile(c, p, "今日排班", fmt.Sprintf("%d 趟", total), ui.Color{})
		cosStatTile(c, p, "未派车", fmt.Sprintf("%d 趟", unassigned), func() ui.Color {
			if unassigned > 0 {
				return cvIndAmber(p)
			}
			return ui.Color{}
		}())
		cosStatTile(c, p, "有车", fmt.Sprintf("%d 台", len(groups)-boolInt(unassignedGroup >= 0)), ui.Color{})
	})
	if st.day == "" && bd.Day != "" {
		st.day = bd.Day
	}
	if !cosRoleCanWriteCard(s) {
		ui.Text(c, "只读账号：只能查看今日排班；派车、改车、发车需负责人或运营处理。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0).Wrap()
	}
	if st.pickTaskID != 0 {
		a.cosOpsPickerBlock(c, s, p)
	}
	if len(groups) == 0 {
		ui.Text(c, "今日没有排班任务").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	shown := 0
	for i, g := range groups {
		if st.filter == "unassigned" && i != unassignedGroup {
			continue
		}
		if st.filter == "all" && !st.showAllGroups && shown >= 8 {
			break
		}
		shown++
		a.cosOpsGroupBlock(c, s, p, g)
	}
	if st.filter == "all" && !st.showAllGroups && len(groups) > shown {
		more := ui.ButtonBase(c.Key(s.key("ops-more-groups"))).Shrink(0).Label(fmt.Sprintf("显示全部 %d 台车 ▾", len(groups)))
		more.Children(func() {
			ui.Text(c, fmt.Sprintf("显示全部 %d 台车 ▾", len(groups))).FontSize(textXs).TextColor(p.Primary)
		})
		if more.Clicked() {
			st.showAllGroups = true
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *App) cosOpsGroupBlock(c *ui.Context, s *cosPanel, p *theme.Palette, g cosOpsGroup) {
	plate := g.VehiclePlate
	if plate == "" {
		plate = g.VehicleCode
	}
	unassigned := g.Unassigned || plate == ""
	if unassigned {
		plate = "待派（未排车）"
	}
	ui.Column(c.Key(s.key("ops-group-"+g.VehicleCode+plate))).FillWidth().Padding(12).Margin(0, 0, 10, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			ui.Text(c, "🚚 "+plate).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			ui.Text(c, fmt.Sprintf("%d 趟", len(g.Tasks))).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).
				Padding(1, 7).Radius(999).Border(1, p.Border.Alpha(0.7)).Shrink(0)
			if g.BatteryPct != nil {
				ink := p.MutedForeground
				if *g.BatteryPct < 20 {
					ink = p.Destructive
				}
				ui.Text(c, "电量 "+cosOpsPct(g.BatteryPct)).FontSize(textXs).TextColor(ink).Shrink(0)
			}
			if g.VehicleStatus != "" {
				g2Badge(c, cosVehiclePlatformStatusText(g.VehicleStatus), p.MutedForeground, ui.Color{}, p.Border)
			}
			ui.Box(c).Grow(1)
			if cosRoleCanWriteCard(s) && !unassigned && g.VehicleCode != "" {
				sb := ui.ButtonBase(c.Key(s.key("ops-swap-start-"+g.VehicleCode))).Shrink(0).Height(26).Radius(6).
					Padding(0, 9).Border(1, p.Border.Alpha(0.7)).Label("整组换车")
				if sb.Hovered() {
					sb.Background(rowHover(p))
				}
				sb.Children(func() { ui.Text(c, "整组换车").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
				if sb.Clicked() {
					a.cosOpsStartSwap(s, g)
				}
			}
		})
		for _, r := range g.Tasks {
			r := r
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(8, 0, 0, 0).Padding(8, 10).
				Radius(radiusSm).Background(p.Muted.Alpha(0.28)).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
						ui.Text(c, orDash(r.TaskNo)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						if (ghostIcon{w: 22, radius: radiusMd, icon: 12, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制任务号/ID/状态").Clicked() {
							c.WriteClipboard(cosOpsPlanTaskCopyText(r))
						}
						if s := strings.TrimSpace(r.Status); s != "" {
							cosUVDTaskStatusBadge(c, p, s)
						} else if s := strings.TrimSpace(r.SurfaceStatusLabel); s != "" {
							g2Badge(c, s, p.MutedForeground, ui.Color{}, p.Border)
						}
					})
					line := orDash(r.OriginName)
					if line == "—" {
						line = orDash(r.Origin)
					}
					dest := orDash(r.DestName)
					if dest == "—" {
						dest = orDash(r.Dest)
					}
					if r.PlannedDepartAt != "" {
						ui.Text(c, line+" → "+dest+" · "+cosOpsAlertTime(r.PlannedDepartAt)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
							MaxLines(1).Ellipsis("…")
					} else {
						ui.Text(c, line+" → "+dest).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					}
					chain := cosDepartChainLine(cosDepartClock{
						PlannedAt: r.PlannedDepartAt, DispatchedAt: r.DispatchedAt, ArrivedAt: r.ArrivedAt,
						Status: strings.TrimSpace(r.Status),
					}, time.Now())
					ui.Text(c, chain).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
				})
				if cosRoleCanWriteCard(s) {
					if cosOpsCanDispatchTask(r.Status, r.VehicleCode, r.VehiclePlate, r.TaskID) {
						if mgBtn(c.Key(s.key(fmt.Sprintf("ops-dispatch-%d", r.TaskID))), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "立即发车"}).Shrink(0).Clicked() {
							st := cosOpsGet()
							st.msg = ""
							st.dispatchConfirmID, st.dispatchTaskNo, st.dispatchSource = r.TaskID, r.TaskNo, "board"
						}
					}
					lbl := "派车"
					if strings.TrimSpace(r.VehicleCode) != "" {
						lbl = "改车"
					}
					pb := ui.ButtonBase(c.Key(s.key(fmt.Sprintf("ops-pick-%d", r.TaskID)))).Shrink(0).Height(26).Radius(6).
						Padding(0, 9).Border(1, p.Border.Alpha(0.7)).Label(lbl)
					if pb.Hovered() {
						pb.Background(rowHover(p))
					}
					pb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
					if pb.Clicked() {
						st := cosOpsGet()
						if st.pickTaskID == r.TaskID {
							st.pickTaskID, st.pickTaskNo, st.pickCand, st.cands = 0, "", nil, nil
						} else {
							curPlate := r.VehiclePlate
							if curPlate == "" {
								curPlate = r.VehicleCode
							}
							a.cosOpsOpenPicker(s, r.TaskID, r.TaskNo, curPlate)
						}
					}
				}
			})
			a.cosOpsDispatchConfirmBlock(c, s, p, "board", r.TaskID, r.TaskNo)
		}
	})
}

// cosOpsDispatchConfirmBlock 立即发车的两击确认块：第一次点只展开说明，第二次点「确认发车」才写平台。
// source 区分排班任务行（board）与换车建议卡（suggest），避免两处同时展开同一个确认块。
func (a *App) cosOpsDispatchConfirmBlock(c *ui.Context, s *cosPanel, p *theme.Palette, source string, taskID int, taskNo string) {
	st := cosOpsGet()
	if taskID <= 0 || !cosRoleCanWriteCard(s) {
		return
	}
	if st.dispatchSource != source || st.dispatchConfirmID != taskID {
		return
	}
	if st.dispatchBusy == taskID {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "正在向车辆平台下发发车…").FontSize(textXs).TextColor(p.MutedForeground)
		})
		return
	}
	ui.Column(c).FillWidth().Padding(10, 12).Margin(6, 0, 0, 0).Radius(radiusMd).
		Border(1, p.Primary.Alpha(0.35)).Background(p.Primary.Alpha(0.06)).Gap(4).Children(func() {
		ui.Text(c, fmt.Sprintf("确认现在让 %s 发车吗？", orDash(taskNo))).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Text(c, "确认后会立刻向车辆平台下发发车指令，并记下你的名字；平台状态机校验不通过会如实返回，不会假装已发车。").
			FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Wrap()
		ui.Row(c).Gap(6).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
			if mgBtn(c.Key(s.key(fmt.Sprintf("ops-dispatch-%s-ok-%d", source, taskID))), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认发车"}).Shrink(0).Clicked() {
				a.cosOpsConfirmDispatch(s, taskID, taskNo)
			}
			if mgBtn(c.Key(s.key(fmt.Sprintf("ops-dispatch-%s-no-%d", source, taskID))), p, btnOpt{V: btnGhost, Sm: true, Label: "先不发车"}).Shrink(0).Clicked() {
				st.dispatchConfirmID, st.dispatchTaskNo, st.dispatchSource = 0, "", ""
				st.msg = ""
			}
		})
	})
}

// cosOpsCandStatusTone 候选车状态 → 胶囊色：在线绿、充电蓝、离线等中性（红只留给错误）。
func cosOpsCandStatusTone(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "online":
		return "green"
	case "charging":
		return "blue"
	default:
		return "default"
	}
}

// cosOpsCandRow 一张候选车选择卡：车牌/状态/电量/距离/在场/冲突/当前车分胶囊展示，点「选它」再确认。
func (a *App) cosOpsCandRow(c *ui.Context, p *theme.Palette, cd cosOpsCandidate, key string, onPick func()) {
	plate := strings.TrimSpace(cd.PlateNo)
	if plate == "" {
		plate = strings.TrimSpace(cd.VIN)
	}
	status := cosVehiclePlatformStatusText(cd.VehicleStatus)
	if strings.TrimSpace(status) == "" {
		status = "状态未知"
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(3, 0, 0, 0).Padding(6, 8).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.7)).Gap(3).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(plate)).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			ui.Text(c, orDash(cd.VIN)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if mgBtn(c.Key(key), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "选它"}).Shrink(0).Clicked() && onPick != nil {
				onPick()
			}
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			cosOrcaPill(c, p, status, cosOpsCandStatusTone(cd.VehicleStatus))
			if cd.BatteryPct != nil {
				tone := "default"
				if *cd.BatteryPct < 20 {
					tone = "amber"
				}
				cosOrcaPill(c, p, "电量 "+cosOpsPct(cd.BatteryPct), tone)
			}
			if cd.DistanceKM != nil {
				ui.Text(c, fmt.Sprintf("距 %.1fkm", *cd.DistanceKM)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			if cd.OnSite {
				cosOrcaPill(c, p, "在场", "green")
			}
			if cd.ConflictWith != nil && fmt.Sprint(cd.ConflictWith) != "" && fmt.Sprint(cd.ConflictWith) != "<nil>" {
				cosOrcaPill(c, p, "冲突", "amber")
			}
			if cd.Current {
				cosOrcaPill(c, p, "当前车", "blue")
			}
		})
	})
}

// 派车 / 改车候选车选择块（内联在排班区上方）
func (a *App) cosOpsPickerBlock(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOpsGet()
	ui.Column(c).FillWidth().Shrink(0).Margin(6, 0, 0, 0).Padding(8).Radius(radiusXs).
		Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := fmt.Sprintf("给 %s 派车/改车（当前：%s）", orDash(st.pickTaskNo), orDash(st.pickCur))
			ui.Text(c, title).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			if mgBtn(c.Key(s.key("ops-pick-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
				st.pickTaskID, st.pickTaskNo, st.pickCand, st.cands, st.pickErr = 0, "", nil, nil, ""
				st.bypassNeeded, st.bypassReason = false, ""
			}
		})
		if st.pickErr != "" {
			ui.Text(c, st.pickErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
		}
		if st.bypassNeeded {
			ui.Text(c, "平台提示：同车上一笔 DP 未卸货。要强制改派需填理由（≥4 字，写进 task_event 留痕）：").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("ops-bypass-in")), &st.bypassReason).Grow(1).MinWidth(0).
					Placeholder("强制改派理由（≥4 字）")
			})
			if st.pickCand != nil {
				if mgBtn(c.Key(s.key("ops-bypass-go")), p, btnOpt{V: btnPrimary, Sm: true, Label: "带理由强制改派"}).Shrink(0).Clicked() {
					if len([]rune(strings.TrimSpace(st.bypassReason))) < 4 {
						st.pickErr = "强制改派须填理由（≥4 字）"
					} else if st.pickBusy {
						// 等返回
					} else {
						a.cosOpsConfirmPick(s, *st.pickCand, st.bypassReason)
					}
				}
			}
		}
		if st.pickCand != nil && !st.bypassNeeded {
			cc := *st.pickCand
			plate := cc.PlateNo
			if plate == "" {
				plate = cc.VIN
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("确认把 %s 派给 %s（%s）？", orDash(st.pickTaskNo), plate, cc.VIN)).
					FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2)
				if st.pickBusy {
					ui.Spinner(c).FontSize(textXs)
				} else {
					if mgBtn(c.Key(s.key("ops-pick-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认派车"}).Shrink(0).Clicked() {
						a.cosOpsConfirmPick(s, cc, "")
					}
					if mgBtn(c.Key(s.key("ops-pick-no")), p, btnOpt{V: btnGhost, Sm: true, Label: "换一台"}).Shrink(0).Clicked() {
						st.pickCand = nil
					}
				}
			})
			return
		}
		if st.candLoading {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "读取候选车…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
			return
		}
		if st.candErr != "" {
			ui.Text(c, "候选车读取失败："+st.candErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.Text(c, fmt.Sprintf("候选车 %d 台", len(st.cands))).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			ui.Text(c, "按平台推荐排序：在场优先 → 无冲突 → 非当前车；选一台再确认").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		limit := len(st.cands)
		if limit > 10 {
			limit = 10
		}
		for i := 0; i < limit; i++ {
			cd := st.cands[i]
			key := s.key(fmt.Sprintf("ops-cand-%d-%d", st.pickTaskID, i))
			a.cosOpsCandRow(c, p, cd, key, func() {
				st.pickCand, st.pickErr, st.bypassNeeded = &cd, "", false
			})
		}
		if len(st.cands) > limit {
			ui.Text(c, fmt.Sprintf("（仅列前 %d 台，共 %d 台候选）", limit, len(st.cands))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

// ③ 整组换车（走 platform.group_swap：预览 → 提交待审批 → 审批里批准后执行+回读）
func (a *App) cosOpsSwapSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOpsGet()
	oldLabel := st.swapOldPlate
	if oldLabel == "" {
		oldLabel = st.swapOldCode
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(12, 0, 0, 0).Padding(12).Radius(radiusMd).
		Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "③ 换车 · 整组换车（旧车 "+oldLabel+"）").FontSize(textBody).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			cl := ui.ButtonBase(c.Key(s.key("ops-swap-close"))).Shrink(0).Label("收起")
			cl.Children(func() { ui.Text(c, "收起").FontSize(textXs).TextColor(p.MutedForeground) })
			if cl.Clicked() {
				st.swapOldCode, st.swapNewCode, st.swapPreview, st.swapErr, st.swapMsg, st.swapApprovalID = "", "", nil, "", "", ""
			}
		})
		ui.Text(c, "流程：选新车 → 只读预览（任务数/冲突/电量/配牌闸）→ 提交待审批 → 到「工作台/审批」批准后才调平台整组换车并回读验证。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		if st.swapMsg != "" {
			ui.Text(c, st.swapMsg).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
		}
		if st.swapApprovalID != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, "待审批 "+st.swapApprovalID).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				goBtn := ui.PrimaryButton(c, "去审批").Key(s.key("ops-swap-goappr")).Shrink(0)
				if goBtn.Clicked() {
					a.cosEnterSection(s, cosSecApprovals)
				}
			})
		}
		if st.swapErr != "" {
			ui.Text(c, st.swapErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
		}
		if st.vehiclesLoading {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "读取车辆…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		} else if st.vehiclesErr != "" {
			ui.Text(c, "车辆读取失败："+st.vehiclesErr).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		} else {
			cands := cosOpsSwapVehicles(st.vehicles, st.swapOldCode, st.swapOldPlate)
			if len(cands) == 0 && len(st.vehicles) == 0 {
				ui.Text(c, "还没有车辆候选").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			} else {
				ui.Text(c, fmt.Sprintf("可选新车 %d 台（在线、按电量降序，列前 10）：", len(cands))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
				limit := len(cands)
				if limit > 10 {
					limit = 10
				}
				for i := 0; i < limit; i++ {
					v := cands[i]
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
						ui.Text(c, cosOpsVehicleLabel(v)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
						ui.Text(c, fmt.Sprintf("电量 %s · %s", cosOpsPct(v.BatteryPercent), orDash(v.Code))).
							FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						lbl := "选它"
						if st.swapNewCode == v.Code {
							lbl = "已选"
						}
						pb := ui.ButtonBase(c.Key(s.key(fmt.Sprintf("ops-swap-new-%d", i)))).Shrink(0).Label(lbl)
						pb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
						if pb.Clicked() {
							st.swapNewCode, st.swapNewPlate = v.Code, cosOpsVehicleLabel(v)
							if st.swapOldCode == "" || st.swapNewCode == "" {
								return
							}
							st.swapPreview, st.swapErr, st.swapMsg, st.swapApprovalID = nil, "", "", ""
							a.cosOpsPreviewSwap(s, false)
						}
					})
				}
			}
		}
		pv := st.swapPreview
		if pv == nil {
			return
		}
		sm := pv.Summary
		ui.Text(c, fmt.Sprintf("预览：%s 名下 %d 趟未发车 → %s（%s · 电量 %s）→ %s",
			orDash(sm.OldVehiclePlate), sm.TaskCount, orDash(sm.NewVehiclePlate), orDash(cosVehiclePlatformStatusText(sm.NewVehicleStatus)),
			cosOpsPct(sm.BatteryPct), orDash(sm.OldVehicleCode))).
			FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if sm.ConflictCount > 0 {
			ui.Text(c, fmt.Sprintf("冲突 %d 单：%s", sm.ConflictCount, strings.Join(sm.ConflictTaskNos, ", "))).
				FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if sm.AssignGate != "" {
			ui.Text(c, "配牌闸："+sm.AssignGate).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if sm.BillingWarn {
			ui.Text(c, "新车是 X6 但未绑计费规则（平台仅告警不拦）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		for _, w := range pv.Warnings {
			ui.Text(c, "⚠ "+w).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if pv.Eligible {
				if st.swapBusy {
					ui.Spinner(c).FontSize(textXs)
				} else {
					sb := ui.PrimaryButton(c, "提交换车审批").Key(s.key("ops-swap-submit")).Shrink(0)
					if sb.Clicked() {
						a.cosOpsSubmitSwap(s)
					}
				}
			} else if sm.ConflictCount > 0 && !st.swapAllow {
				if st.swapBusy {
					ui.Spinner(c).FontSize(textXs)
				} else {
					fb := ui.ButtonBase(c.Key(s.key("ops-swap-force"))).Shrink(0).Label("承认冲突重新预览")
					fb.Children(func() { ui.Text(c, "承认冲突重新预览").FontSize(textXs).TextColor(p.Destructive) })
					if fb.Clicked() {
						a.cosOpsPreviewSwap(s, true)
					}
				}
			} else {
				ui.Text(c, "当前不可提交（看上面原因）").FontSize(textXs).TextColor(p.MutedForeground)
			}
		})
	})
}

// ④ 实时单 · 装货确认
func (a *App) cosOpsRealtimeSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOpsGet()
	if st.rtErr != "" {
		ui.Text(c, "实时单读取失败："+st.rtErr).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		return
	}
	ms := cosOpsMatchedRealtime(st.rtOrders)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(16, 0, 6, 0).Children(func() {
		ui.Text(c, "④ 装卸确认 · 实时单装货确认").FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
		if st.rtLoaded {
			ui.Text(c, fmt.Sprintf("%d 条", len(ms))).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).
				Padding(2, 8).Radius(999).Border(1, p.Border.Alpha(0.75)).Background(p.Muted.Alpha(0.3))
		}
	})
	if !st.rtLoaded {
		ui.Text(c, "（未读取到实时单）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	if len(ms) == 0 {
		ui.Text(c, fmt.Sprintf("当前没有待装货的实时单（最近 %d 单里已匹配待装货 = 0）", len(st.rtOrders))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	for _, o := range ms[:min(len(ms), 8)] {
		o := o
		ui.Column(c.Key(s.key(fmt.Sprintf("ops-load-row-%d", o.ID)))).FillWidth().Padding(10, 12).Margin(0, 0, 8, 0).
			Radius(radiusMd).Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
						ui.Text(c, orDash(o.OrderNo)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
						ui.Text(c, orDash(o.MatchedPlate)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
							Padding(1, 6).Radius(999).Border(1, p.Border.Alpha(0.7)).Shrink(0).MaxLines(1)
					})
					ui.Text(c, orDash(o.PickupName)+" → "+orDash(o.DropoffName)).FontSize(cosTextMeta).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…")
				})
				if st.rtBusy == o.ID {
					ui.Spinner(c).FontSize(textXs)
					return
				}
				lbl := "确认装货"
				if st.rtConfirmID == o.ID {
					lbl = "再点确认"
				}
				b := ui.PrimaryButton(c, lbl).Key(s.key(fmt.Sprintf("ops-load-%d", o.ID))).Shrink(0).Height(28).Radius(6).Padding(0, 10)
				if b.Clicked() {
					st.msg = ""
					if st.rtConfirmID == o.ID {
						a.cosOpsConfirmLoad(s, o.ID, o.OrderNo)
					} else {
						st.rtConfirmID = o.ID
					}
				}
			})
		})
	}
}
