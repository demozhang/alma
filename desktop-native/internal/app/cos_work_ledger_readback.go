package app

// 源端回读核销（人工确认）界面：流程看板 / 工作账本共用。
//
// 背景：盛包流程里「源端已不再命中、但人工验收还没做」的实例，会被工作账本的
// 人工验收契约留在进行中；流程页原本没有对应入口。这里补一个只给 owner/ops
// 真人使用的预览确认弹窗：先只读预览，由人勾选、填写确认说明并显式确认，
// 再调后端批量关单。系统不会替人自动通过验收；所有写操作与审计都在后端。

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosWLReadbackCounts struct {
	ManualOpen         int            `json:"manual_open"`
	StillHit           int            `json:"still_hit"`
	StaleManual        int            `json:"stale_manual"`
	Eligible           int            `json:"eligible"`
	Ineligible         int            `json:"ineligible"`
	ByRule             map[string]int `json:"by_rule"`
	StillHitByRule     map[string]int `json:"still_hit_by_rule"`
	IneligibleByReason map[string]int `json:"ineligible_by_reason"`
}

type cosWLReadbackItem struct {
	WorkflowInstanceID       string         `json:"workflow_instance_id"`
	PluginID                 string         `json:"plugin_id"`
	RuleID                   string         `json:"rule_id"`
	RuleTitle                string         `json:"rule_title"`
	WorkflowID               string         `json:"workflow_id"`
	WorkflowName             string         `json:"workflow_name"`
	WorkflowVersion          string         `json:"workflow_version"`
	RuleVersion              string         `json:"rule_version"`
	RuleVersionNow           string         `json:"rule_version_now"`
	ThresholdDays            *int           `json:"threshold_days"`
	ObjectType               string         `json:"object_type"`
	ObjectID                 string         `json:"object_id"`
	Owner                    string         `json:"owner"`
	CurrentStep              string         `json:"current_step"`
	CurrentStepName          string         `json:"current_step_name"`
	Order                    map[string]any `json:"order"`
	RowStatus                string         `json:"row_status"`
	SourceRuleHit            bool           `json:"source_rule_hit"`
	ExpectedCloseReason      string         `json:"expected_close_reason"`
	ExpectedCloseReasonLabel string         `json:"expected_close_reason_label"`
	CloseReason              string         `json:"close_reason"`
	CloseReasonLabel         string         `json:"close_reason_label"`
	LedgerItemID             string         `json:"ledger_item_id"`
	LedgerItemStatus         string         `json:"ledger_item_status"`
	LedgerMode               string         `json:"ledger_mode"`
	ContractVersion          int            `json:"contract_version"`
	Eligible                 bool           `json:"eligible"`
	Reason                   string         `json:"reason"`
	ReasonLabel              string         `json:"reason_label"`
	RuleActive               bool           `json:"rule_active"`
	RuleVersionSame          bool           `json:"rule_version_same"`
	ThresholdSame            bool           `json:"threshold_same"`
	RowActive                bool           `json:"row_active"`
}

type cosWLReadbackPreview struct {
	OK           bool                `json:"ok"`
	GeneratedAt  string              `json:"generated_at"`
	PluginID     string              `json:"plugin_id"`
	SnapshotHash string              `json:"snapshot_hash"`
	MaxBatch     int                 `json:"max_batch"`
	Counts       cosWLReadbackCounts `json:"counts"`
	Eligible     []cosWLReadbackItem `json:"eligible"`
	Ineligible   []cosWLReadbackItem `json:"ineligible"`
	Notice       string              `json:"notice"`
}

type cosWLReadbackResult struct {
	WorkflowInstanceID string   `json:"workflow_instance_id"`
	RuleID             string   `json:"rule_id"`
	ObjectID           string   `json:"object_id"`
	PluginID           string   `json:"plugin_id"`
	WorkflowID         string   `json:"workflow_id"`
	LedgerItemID       string   `json:"ledger_item_id"`
	CloseReason        string   `json:"close_reason"`
	CloseReasonLabel   string   `json:"close_reason_label"`
	Status             string   `json:"status"`
	Reason             string   `json:"reason"`
	ReasonLabel        string   `json:"reason_label"`
	Message            string   `json:"message"`
	Code               string   `json:"code"`
	WorkflowStatus     string   `json:"workflow_status"`
	LedgerStatus       string   `json:"ledger_status"`
	ResultID           string   `json:"result_id"`
	AcceptanceID       string   `json:"acceptance_id"`
	DeliveryIDs        []string `json:"delivery_ids"`
	EventID            string   `json:"event_id"`
	OK                 *bool    `json:"ok"`
}

type cosWLReadbackApplyResp struct {
	OK           bool   `json:"ok"`
	Actor        string `json:"actor"`
	Note         string `json:"note"`
	SnapshotHash string `json:"snapshot_hash"`
	BatchEventID string `json:"batch_event_id"`
	Counts       struct {
		Requested     int            `json:"requested"`
		OK            int            `json:"ok"`
		Skipped       int            `json:"skipped"`
		Error         int            `json:"error"`
		ByRule        map[string]int `json:"by_rule"`
		ByRuleSkipped map[string]int `json:"by_rule_skipped"`
	} `json:"counts"`
	Results []cosWLReadbackResult `json:"results"`
}

// cosWLReadbackState 是流程页与工作账本页共用的弹窗状态（包级单例，测试可替换）。
type cosWLReadbackState struct {
	Open     bool
	Tenant   string
	Loading  bool
	Applying bool
	Done     bool
	Preview  *cosWLReadbackPreview
	Result   *cosWLReadbackApplyResp
	Err      string
	Note     string
	Confirm  bool
	Sel      map[string]bool
}

var cosWLReadbackSt *cosWLReadbackState

func cosWLReadbackGetState() *cosWLReadbackState {
	if cosWLReadbackSt == nil {
		cosWLReadbackSt = &cosWLReadbackState{Sel: map[string]bool{}}
	}
	if cosWLReadbackSt.Sel == nil {
		cosWLReadbackSt.Sel = map[string]bool{}
	}
	return cosWLReadbackSt
}

func cosWLReadbackClose(st *cosWLReadbackState) {
	if st == nil {
		return
	}
	*st = cosWLReadbackState{Sel: map[string]bool{}}
}

// cosWLReadbackVisible 只有 owner/ops 真人显示入口；viewer、平台管理员不显示（后端仍兜底拒绝）。
func cosWLReadbackVisible(s *cosPanel) bool {
	return cosRoleCanWriteCard(s)
}

func (c *cosClient) cosWLReadbackPreviewFor(tenant, pluginID string) (*cosWLReadbackPreview, error) {
	path := "/work-ledger/stale-readback/preview"
	if q := strings.TrimSpace(pluginID); q != "" {
		path += "?plugin_id=" + url.QueryEscape(q)
	}
	b, err := c.cosTenantGetBytesFor(tenant, path)
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosWLReadbackPreview](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosWLReadbackApplyFor(tenant string, body map[string]any) (*cosWLReadbackApplyResp, error) {
	var out cosWLReadbackApplyResp
	if err := c.cosPluginPostJSONFor(tenant, "/work-ledger/stale-readback/apply", body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（单测直接覆盖，不依赖 UI/网络） ----

func cosWLReadbackMaxBatch(pv *cosWLReadbackPreview) int {
	if pv == nil {
		return 0
	}
	if pv.MaxBatch > 0 {
		return pv.MaxBatch
	}
	return 100
}

func cosWLReadbackEligibleCount(pv *cosWLReadbackPreview) int {
	if pv == nil {
		return 0
	}
	if pv.Counts.Eligible > 0 {
		return pv.Counts.Eligible
	}
	return len(pv.Eligible)
}

func cosWLReadbackDefaultSelection(pv *cosWLReadbackPreview) map[string]bool {
	sel := map[string]bool{}
	if pv == nil {
		return sel
	}
	limit := cosWLReadbackMaxBatch(pv)
	if limit <= 0 {
		return sel
	}
	n := 0
	for _, it := range pv.Eligible {
		id := strings.TrimSpace(it.WorkflowInstanceID)
		if id == "" || sel[id] {
			continue
		}
		sel[id] = true
		n++
		if n >= limit {
			break
		}
	}
	return sel
}

// cosWLReadbackSelectedIDs 按后端返回顺序整理已选流程，保证同一快照下请求稳定。
func cosWLReadbackSelectedIDs(pv *cosWLReadbackPreview, sel map[string]bool) []string {
	if pv == nil {
		return nil
	}
	out := make([]string, 0, len(sel))
	for _, it := range pv.Eligible {
		id := strings.TrimSpace(it.WorkflowInstanceID)
		if id != "" && sel[id] {
			out = append(out, id)
		}
	}
	return out
}

func cosWLReadbackSelectBatch(pv *cosWLReadbackPreview) map[string]bool {
	return cosWLReadbackDefaultSelection(pv)
}

func cosWLReadbackValidate(pv *cosWLReadbackPreview, sel map[string]bool, confirm bool, note string) string {
	if pv == nil {
		return "还没有可确认的预览，请先重新预览。"
	}
	ids := cosWLReadbackSelectedIDs(pv, sel)
	if len(ids) == 0 {
		return "请至少选择 1 条要核销的流程。"
	}
	if max := cosWLReadbackMaxBatch(pv); len(ids) > max {
		return fmt.Sprintf("单次最多确认 %d 条，请减少勾选后重试。", max)
	}
	if !confirm {
		return "请先勾选人工确认：确认由本人承担本次人工验收并写入操作记录。"
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return "请填写确认说明（例如已核对源端订单状态与不命中情况）。"
	}
	if utf8.RuneCountInString(note) > 500 {
		return "确认说明不超过 500 字。"
	}
	return ""
}

func cosWLReadbackApplyBody(pv *cosWLReadbackPreview, ids []string, note string, confirm bool) map[string]any {
	hash := ""
	if pv != nil {
		hash = strings.TrimSpace(pv.SnapshotHash)
	}
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{
		"workflow_ids":  ids,
		"snapshot_hash": hash,
		"confirm":       confirm,
		"note":          strings.TrimSpace(note),
	}
}

func cosWLReadbackApplyErrorText(err error) string {
	if err == nil {
		return ""
	}
	raw := err.Error()
	up := strings.ToUpper(raw)
	switch {
	case strings.Contains(up, "STALE_READBACK_SNAPSHOT_CHANGED") ||
		strings.Contains(raw, "预览后源端") || strings.Contains(raw, "请重新预览并核对"):
		return "源端或流程状态已变化，本批未执行；请重新预览核对后再确认。"
	case strings.Contains(up, "OPS_WRITE_ONLY") || strings.Contains(raw, "只有租户 owner 或 ops"):
		return "当前账号没有确认权限：仅租户 owner / ops 真人可以确认。"
	case strings.Contains(up, "STALE_READBACK_HUMAN_REQUIRED") || strings.Contains(raw, "人工确认人"):
		return "无法识别已登录的人工确认人，请重新登录后再确认。"
	default:
		return "回读核销失败：" + cosHumanError(err)
	}
}

// 快照冲突后旧预览已不可再提交：把“确认”换成“重新预览”，避免反复撞 409。
func cosWLReadbackErrNeedsRepreview(msg string) bool {
	return strings.Contains(msg, "已变化") && strings.Contains(msg, "重新预览")
}

func cosWLReadbackResultLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ok":
		return "已核销"
	case "skipped":
		return "未执行"
	case "error":
		return "失败"
	default:
		return status
	}
}

func cosWLReadbackResultHeadline(out *cosWLReadbackApplyResp) string {
	if out == nil {
		return "本批处理完成"
	}
	if out.Counts.Error > 0 {
		if out.Counts.OK == 0 {
			return fmt.Sprintf("本批未完成（%d 条失败，失败条目已回滚）", out.Counts.Error)
		}
		return fmt.Sprintf("本批部分完成（%d 条失败，失败条目已回滚）", out.Counts.Error)
	}
	if out.Counts.Skipped > 0 {
		return fmt.Sprintf("本批处理完成（%d 条未执行）", out.Counts.Skipped)
	}
	return "本批已完成"
}

func cosWLReadbackOrderField(order map[string]any, key string) string {
	if order == nil {
		return ""
	}
	v, ok := order[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func cosWLReadbackFirst(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func cosWLReadbackItemTitle(it cosWLReadbackItem) string {
	rule := strings.TrimSpace(it.RuleID)
	if rule == "" {
		rule = "流程"
	}
	obj := cosWLReadbackFirst(it.ObjectID, cosWLReadbackOrderField(it.Order, "external_id"), cosWLReadbackOrderField(it.Order, "order_no"))
	if obj == "" {
		obj = "—"
	}
	title := rule + " · 订单 " + obj
	if no := cosWLReadbackOrderField(it.Order, "order_no"); no != "" && no != obj {
		title += "（源单 " + no + "）"
	}
	return title
}

func cosWLReadbackItemMeta(it cosWLReadbackItem) string {
	var parts []string
	if id := strings.TrimSpace(it.WorkflowInstanceID); id != "" {
		parts = append(parts, "流程 "+id)
	}
	if step := cosWLReadbackFirst(it.CurrentStepName, it.CurrentStep); step != "" {
		parts = append(parts, "当前步骤 "+step)
	}
	if customer := cosWLReadbackOrderField(it.Order, "customer"); customer != "" {
		parts = append(parts, "客户 "+customer)
	}
	if goods := cosWLReadbackOrderField(it.Order, "goods"); goods != "" {
		parts = append(parts, "货品 "+goods)
	}
	return strings.Join(parts, " · ")
}

func cosWLReadbackItemBasis(it cosWLReadbackItem) string {
	var parts []string
	if fs := cosWLReadbackOrderField(it.Order, "fulfillment_status"); fs != "" {
		parts = append(parts, "源订单状态 "+fs)
	}
	if reason := cosWLReadbackFirst(it.CloseReasonLabel, it.ExpectedCloseReasonLabel, it.CloseReason, it.ExpectedCloseReason); reason != "" {
		parts = append(parts, "关单依据 "+reason)
	}
	if id := strings.TrimSpace(it.LedgerItemID); id != "" {
		parts = append(parts, "工作账本 "+id)
	}
	return strings.Join(parts, " · ")
}

type cosWLReadbackRuleStat struct {
	RuleID string
	Count  int
}

func cosWLReadbackRuleIndex(rule string) int {
	r := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(rule)), "R")
	n, err := strconv.Atoi(r)
	if err != nil {
		return 1 << 20
	}
	return n
}

func cosWLReadbackRuleBreakdown(pv *cosWLReadbackPreview) []cosWLReadbackRuleStat {
	if pv == nil {
		return nil
	}
	counts := pv.Counts.ByRule
	if len(counts) == 0 {
		counts = map[string]int{}
		for _, it := range pv.Eligible {
			r := strings.TrimSpace(it.RuleID)
			if r != "" {
				counts[r]++
			}
		}
	}
	out := make([]cosWLReadbackRuleStat, 0, len(counts))
	for r, n := range counts {
		if strings.TrimSpace(r) == "" || n <= 0 {
			continue
		}
		out = append(out, cosWLReadbackRuleStat{RuleID: r, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		ai, aj := cosWLReadbackRuleIndex(out[i].RuleID), cosWLReadbackRuleIndex(out[j].RuleID)
		if ai != aj {
			return ai < aj
		}
		return out[i].RuleID < out[j].RuleID
	})
	return out
}

func cosWLReadbackIneligibleSummary(pv *cosWLReadbackPreview) string {
	if pv == nil {
		return ""
	}
	type kv struct {
		label string
		n     int
	}
	by := map[string]int{}
	for _, it := range pv.Ineligible {
		label := cosWLReadbackFirst(it.ReasonLabel, it.Reason)
		if label == "" {
			label = "暂不满足条件"
		}
		by[label]++
	}
	if len(by) == 0 {
		return ""
	}
	rows := make([]kv, 0, len(by))
	for label, n := range by {
		rows = append(rows, kv{label, n})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].n != rows[j].n {
			return rows[i].n > rows[j].n
		}
		return rows[i].label < rows[j].label
	})
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, fmt.Sprintf("%s %d 条", r.label, r.n))
	}
	return strings.Join(parts, "、")
}

// ---- 交互/异步 ----

func (a *App) cosWLReadbackOpen(s *cosPanel) {
	if !cosWLReadbackVisible(s) {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		return
	}
	st := cosWLReadbackGetState()
	cosWLReadbackClose(st)
	st.Open = true
	st.Tenant = cur
	a.cosWLReadbackFetch(s)
}

func (a *App) cosWLReadbackFetch(s *cosPanel) {
	st := cosWLReadbackGetState()
	if st == nil || !st.Open || st.Loading || st.Applying {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.Err = "未登录或没有可用租户"
		return
	}
	st.Tenant = cur
	st.Loading, st.Err = true, ""
	st.Preview, st.Result, st.Done = nil, nil, false
	st.Confirm, st.Note = false, ""
	st.Sel = map[string]bool{}
	go func() {
		pv, err := s.client.cosWLReadbackPreviewFor(cur, "")
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				st.Loading = false
				st.Applying = false
			})
			return
		}
		a.cosMutateState(s, func() {
			st.Loading = false
			if !st.Open || st.Tenant != cur {
				return
			}
			if cur2, _ := s.client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.Err = "读取可核销预览失败：" + cosHumanError(err)
				return
			}
			if pv == nil {
				st.Err = "可核销预览为空，请重试。"
				return
			}
			st.Preview = pv
			st.Err = ""
			st.Sel = cosWLReadbackDefaultSelection(pv)
		})
	}()
}

func (a *App) cosWLReadbackApply(s *cosPanel, onDone func()) {
	st := cosWLReadbackGetState()
	if st == nil || !st.Open || st.Loading || st.Applying || st.Done || st.Preview == nil {
		return
	}
	if msg := cosWLReadbackValidate(st.Preview, st.Sel, st.Confirm, st.Note); msg != "" {
		st.Err = msg
		return
	}
	ids := cosWLReadbackSelectedIDs(st.Preview, st.Sel)
	body := cosWLReadbackApplyBody(st.Preview, ids, st.Note, st.Confirm)
	cur := st.Tenant
	if strings.TrimSpace(cur) == "" {
		cur, _ = s.client.tenantInfo()
	}
	st.Applying, st.Err = true, ""
	go func() {
		out, err := s.client.cosWLReadbackApplyFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				st.Applying = false
			})
			return
		}
		a.cosMutateState(s, func() {
			st.Applying = false
			if !st.Open || st.Tenant != cur {
				return
			}
			if cur2, _ := s.client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.Err = cosWLReadbackApplyErrorText(err)
				return
			}
			if out == nil {
				out = &cosWLReadbackApplyResp{}
			}
			st.Result = out
			st.Done = true
			st.Err = ""
			st.Confirm = false
			st.Note = ""
			if onDone != nil {
				onDone()
			}
		})
	}()
}

// ---- 渲染 ----

func (a *App) cosWLReadbackOverlay(c *ui.Context, s *cosPanel, p *theme.Palette, onDone func()) {
	if c == nil || s == nil || s.client == nil {
		return
	}
	st := cosWLReadbackGetState()
	if !st.Open {
		return
	}
	if cur, _ := s.client.tenantInfo(); strings.TrimSpace(cur) != "" && st.Tenant != "" && cur != st.Tenant {
		cosWLReadbackClose(st)
		return
	}
	curW, curH := c.Size()
	width := float32(760)
	if curW < 800 {
		width = curW - 24
	}
	if width < 380 {
		width = 380
	}
	scrollH := curH - 300
	if scrollH < 220 {
		scrollH = 220
	}
	if scrollH > 520 {
		scrollH = 520
	}
	open := st.Open
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Foreground.Alpha(0.18))
		panel.Children(func() {
			a.cosWLReadbackPanel(c, s, p, st, width, scrollH, onDone)
		})
	})
	if !open {
		if st.Applying {
			st.Open = true // 确认请求在途：不让遮罩/Esc 把进行中的状态清掉
		} else {
			cosWLReadbackClose(st)
		}
	}
}

func (a *App) cosWLReadbackPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState, width, scrollH float32, onDone func()) {
	panel := mgMaterialPanel(ui.Column(c.Key(s.key("wl-rb-panel"))).Width(width), p, mgMatModal)
	panel.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14, 8, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "人工回读核销").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "源端已不命中 · 仅 owner / ops 真人确认").FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if st.Applying {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else {
				ui.Text(c, "Esc 关闭").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				if mgBtn(c.Key(s.key("wl-rb-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
					cosWLReadbackClose(st)
					return
				}
			}
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
		ui.Scroll(c).FillWidth().MaxHeight(scrollH).Children(func() {
			ui.Column(c).FillWidth().Padding(14, 16, 14, 16).Gap(10).Children(func() {
				a.cosWLReadbackBody(c, s, p, st)
			})
		})
		// 底部操作区固定在滚动区外：窄屏/多条目时“确认回读核销”“完成”
		// 不能跟着结果列表滚出视口。
		if !st.Applying {
			if st.Done && st.Result != nil {
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
				a.cosWLReadbackResultFooter(c, s, p, st)
			} else if !st.Done && st.Preview != nil && st.Result == nil {
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
				a.cosWLReadbackFooter(c, s, p, st, onDone)
			}
		}
	})
}

func (a *App) cosWLReadbackBody(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState) {
	if st.Loading {
		cosLoadingLine(c, p)
		ui.Text(c, "正在读取源端与流程状态…").FontSize(cosTypeLabel).TextColor(p.MutedForeground)
		return
	}
	if st.Result != nil {
		a.cosWLReadbackResultView(c, s, p, st)
		return
	}
	if st.Preview == nil {
		ui.Text(c, cosWLReadbackFirst(st.Err, "还没有可核销数据，请重试。")).FontSize(cosTypeBody).TextColor(p.Destructive).Wrap()
		if mgBtn(c.Key(s.key("wl-rb-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
			a.cosWLReadbackFetch(s)
		}
		return
	}
	pv := st.Preview
	ui.Text(c, "这里只处理盛包流程里「源端已不再命中、但仍在人工验收中」的事项。系统不会自动通过人工验收；请核对后由你本人勾选确认，确认将写入操作记录并按流程关单。").FontSize(cosTypeLabel).TextColor(p.MutedForeground).Wrap()
	if strings.TrimSpace(pv.Notice) != "" {
		ui.Text(c, pv.Notice).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
	}
	// 计数卡：真实预览数字。
	ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
		cosWLReadbackStat(c, p, "可核销", cosWLReadbackEligibleCount(pv), true)
		cosWLReadbackStat(c, p, "人工验收在办", pv.Counts.ManualOpen, false)
		cosWLReadbackStat(c, p, "源端仍命中", pv.Counts.StillHit, false)
		if pv.Counts.Ineligible > 0 {
			cosWLReadbackStat(c, p, "暂不可办理", pv.Counts.Ineligible, false)
		}
	})
	if br := cosWLReadbackRuleBreakdown(pv); len(br) > 0 {
		parts := make([]string, 0, len(br))
		for _, r := range br {
			parts = append(parts, fmt.Sprintf("%s %d 条", r.RuleID, r.Count))
		}
		ui.Text(c, "按规则："+strings.Join(parts, " · ")).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
	}
	if sum := cosWLReadbackIneligibleSummary(pv); sum != "" {
		ui.Text(c, "另有事项暂不满足本次人工回读核销条件（不会处理）："+sum).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
	}
	if len(pv.Eligible) == 0 {
		cosEmptyLine(c, p, "当前没有可由人工确认回读核销的流程。")
		if mgBtn(c.Key(s.key("wl-rb-refresh-empty")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重新预览"}).Shrink(0).Clicked() {
			a.cosWLReadbackFetch(s)
		}
		return
	}
	max := cosWLReadbackMaxBatch(pv)
	chosen := len(cosWLReadbackSelectedIDs(pv, st.Sel))
	eligible := len(pv.Eligible)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, fmt.Sprintf("已选 %d / 可核销 %d 条（单次最多 %d 条）", chosen, eligible, max)).
			FontSize(cosTypeLabel).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(160)
		if mgBtn(c.Key(s.key("wl-rb-select-all")), p, btnOpt{V: btnGhost, Sm: true, Label: "全选本批"}).Shrink(0).Clicked() {
			st.Sel = cosWLReadbackSelectBatch(pv)
			st.Err = ""
		}
		if mgBtn(c.Key(s.key("wl-rb-select-none")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消全选"}).Shrink(0).Clicked() {
			st.Sel = map[string]bool{}
			st.Err = ""
		}
	})
	if eligible > max {
		ui.Text(c, fmt.Sprintf("还有 %d 条超过单次上限，本次确认后可重新预览继续处理。", eligible-max)).
			FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
	}
	ui.Column(c).FillWidth().Children(func() {
		for _, it := range pv.Eligible {
			a.cosWLReadbackSelectRow(c, s, p, st, it)
		}
	})
}

func cosWLReadbackStat(c *ui.Context, p *theme.Palette, label string, n int, accent bool) {
	ink, bg := p.Foreground, p.Muted.Alpha(0.45)
	if accent {
		ink, bg = p.Primary, p.Primary.Alpha(0.10)
	}
	ui.Column(c).Shrink(0).Padding(6, 10).Radius(radiusMd).Background(bg).Children(func() {
		ui.Text(c, label).FontSize(cosTypeCaption).TextColor(p.MutedForeground).MaxLines(1)
		ui.Text(c, strconv.Itoa(n)).FontSize(cosTypeDisplay).FontWeight(600).TextColor(ink).MaxLines(1)
	})
}

// cosWLReadbackCheckBox 画一个看得见的勾选框：CheckboxBase 只负责点击与状态，
// 不画外观；手写的“已知晓”若没有勾选框，操作人无法判断是否已勾选。
func cosWLReadbackCheckBox(c *ui.Context, p *theme.Palette, on bool) {
	box := ui.Box(c).Size(16, 16).Radius(4).Shrink(0).AlignItems(ui.Center).Justify(ui.Center)
	if on {
		box.Background(p.Primary).Children(func() {
			ui.Icon(c, luCheck).Size(11, 11).TextColor(p.PrimaryForeground).Shrink(0)
		})
		return
	}
	box.Background(p.Popover).Border(1, p.Border.Mix(p.Foreground, 0.25))
}

func (a *App) cosWLReadbackSelectRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState, it cosWLReadbackItem) {
	id := strings.TrimSpace(it.WorkflowInstanceID)
	if id == "" {
		return
	}
	on := st.Sel[id]
	was := on
	cb := ui.CheckboxBase(c.Key(s.key("wl-rb-sel-"+id)), &on).Gap(8).AlignItems(ui.Start).
		Cursor(ui.CursorPointer).FocusRing(false).Label("选择 " + id)
	cb.Children(func() {
		cosWLReadbackCheckBox(c, p, on)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, cosWLReadbackItemTitle(it)).FontSize(cosTypeBody).FontWeight(600).TextColor(p.Foreground).Wrap()
			if meta := cosWLReadbackItemMeta(it); meta != "" {
				ui.Text(c, meta).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
			}
			if basis := cosWLReadbackItemBasis(it); basis != "" {
				ui.Text(c, basis).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
			}
		})
	})
	if on != was && !st.Applying && !st.Done {
		if on {
			if len(cosWLReadbackSelectedIDs(st.Preview, st.Sel)) < cosWLReadbackMaxBatch(st.Preview) {
				st.Sel[id] = true
				st.Err = ""
			}
		} else {
			delete(st.Sel, id)
			st.Err = ""
		}
	}
}

func (a *App) cosWLReadbackFooter(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState, onDone func()) {
	ui.Column(c).FillWidth().Padding(8, 16, 12, 16).Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("单次最多 %d 条；确认后逐条写入审计，失败条目会单独回滚，其余条目仍可成功。", cosWLReadbackMaxBatch(st.Preview))).
				FontSize(cosTypeCaption).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			ui.Text(c, fmt.Sprintf("%d / 500 字", utf8.RuneCountInString(strings.TrimSpace(st.Note)))).
				FontSize(cosTypeCaption).TextColor(p.MutedForeground).Shrink(0)
		})
		ui.TextInput(c.Key(s.key("wl-rb-note")), &st.Note).
			Placeholder("确认说明（必填）：例如已核对源端订单状态与不命中情况").FillWidth()
		confirm := st.Confirm
		was := confirm
		cb := ui.CheckboxBase(c.Key(s.key("wl-rb-confirm")), &confirm).Gap(6).AlignItems(ui.Start).
			Cursor(ui.CursorPointer).FocusRing(false).Label("确认人工验收")
		cb.Children(func() {
			cosWLReadbackCheckBox(c, p, confirm)
			ui.Text(c, fmt.Sprintf("我已知晓并确认：本次对已选的 %d 条流程由本人承担人工验收，系统将按回读结果核销并写入操作记录。", len(cosWLReadbackSelectedIDs(st.Preview, st.Sel)))).
				FontSize(cosTypeLabel).TextColor(p.Foreground).Wrap()
		})
		if confirm != was && !st.Applying {
			st.Confirm = confirm
			if confirm {
				st.Err = ""
			}
		}
		if st.Err != "" {
			cosErrLine(c, p, st.Err)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "系统只核对服务端实时状态，不使用过期快照。").FontSize(cosTypeCaption).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if mgBtn(c.Key(s.key("wl-rb-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
				cosWLReadbackClose(st)
				return
			}
			if cosWLReadbackErrNeedsRepreview(st.Err) {
				if mgBtn(c.Key(s.key("wl-rb-repreview-err")), p, btnOpt{V: btnPrimary, Sm: true, Label: "重新预览"}).Shrink(0).Clicked() {
					a.cosWLReadbackFetch(s)
				}
			} else if mgBtn(c.Key(s.key("wl-rb-apply")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认回读核销"}).Shrink(0).Clicked() {
				a.cosWLReadbackApply(s, onDone)
			}
		})
	})
}

func (a *App) cosWLReadbackResultView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState) {
	out := st.Result
	titleInk := cosIndGreen(p)
	if out.Counts.Error > 0 {
		titleInk = p.Destructive
	}
	ui.Text(c, cosWLReadbackResultHeadline(out)).FontSize(cosTypeTitle).FontWeight(600).TextColor(titleInk).Wrap()
	ui.Text(c, fmt.Sprintf("提交 %d 条 · 成功 %d · 跳过 %d · 失败 %d", out.Counts.Requested, out.Counts.OK, out.Counts.Skipped, out.Counts.Error)).
		FontSize(cosTypeLabel).TextColor(p.Foreground).Wrap()
	var meta []string
	if strings.TrimSpace(out.Actor) != "" {
		meta = append(meta, "确认人 "+out.Actor)
	}
	if strings.TrimSpace(out.BatchEventID) != "" {
		meta = append(meta, "批次审计 "+out.BatchEventID)
	}
	if len(meta) > 0 {
		ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
	}
	for _, r := range out.Results {
		r := r
		ink := cosIndGreen(p)
		status := strings.ToLower(strings.TrimSpace(r.Status))
		if status == "skipped" {
			ink = p.MutedForeground
		} else if status == "error" {
			ink = p.Destructive
		}
		label := fmt.Sprintf("%s · 订单 %s", cosWLReadbackFirst(r.RuleID, "流程"), cosWLReadbackFirst(r.ObjectID, "—"))
		ui.Column(c).FillWidth().Padding(5, 0, 5, 0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosWLReadbackResultLabel(r.Status)).FontSize(cosTypeCaption).FontWeight(600).TextColor(ink).Shrink(0)
				ui.Text(c, label).FontSize(cosTypeBody).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
			detail := cosWLReadbackFirst(r.Message, r.ReasonLabel, r.Reason)
			if status == "ok" {
				var ids []string
				if r.LedgerItemID != "" {
					ids = append(ids, "工作账本 "+r.LedgerItemID)
				}
				if r.AcceptanceID != "" {
					ids = append(ids, "验收 "+r.AcceptanceID)
				}
				if r.EventID != "" {
					ids = append(ids, "事件 "+r.EventID)
				}
				if len(ids) > 0 {
					detail = strings.Join(ids, " · ")
				}
			}
			if detail != "" {
				ui.Text(c, detail).FontSize(cosTypeCaption).TextColor(p.MutedForeground).Wrap()
			}
		})
	}
}

// cosWLReadbackResultFooter 是成功/部分成功结果页的固定底栏。
func (a *App) cosWLReadbackResultFooter(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLReadbackState) {
	ui.Row(c).FillWidth().Padding(8, 16, 10, 16).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "已刷新当前页面；可重新预览剩余可处理事项，或点完成关闭。").FontSize(cosTypeCaption).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		if mgBtn(c.Key(s.key("wl-rb-again")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重新预览"}).Shrink(0).Clicked() {
			a.cosWLReadbackFetch(s)
		}
		if mgBtn(c.Key(s.key("wl-rb-finish")), p, btnOpt{V: btnPrimary, Sm: true, Label: "完成"}).Shrink(0).Clicked() {
			cosWLReadbackClose(st)
		}
	})
}
