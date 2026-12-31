package app

// 专有智能账原生页（2026-12-29 P1，批10）：补齐旧专业页缺口（现有决策账分区保留）。
//   GET  /proprietary-intelligence/decisions?days=&source=&limit=100
//   GET  /proprietary-intelligence/decisions/{decision_id}
//   POST /proprietary-intelligence/decisions/{decision_id}/outcomes（owner/ops；201）
//   GET  /proprietary-intelligence/object-dictionary
// 结果回写 DecisionOutcomeIn：{source:"manual", cost_cents?≥0, duration_seconds?≥0,
//   quality?{passed?,score?0..100,detail?≤500}, completed_at?, evidence_ref?≤200, note?≤1000}
//   至少提供 cost/duration/quality 之一；只追加 decision.outcome.recorded 事件，不改业务表。
// 对象字典只读；所有租户可用（非盛包返回对象字典+空决策列表）。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecProprietary = "proprietary"

type cosPropDecisionItem struct {
	DecisionID          string         `json:"decision_id"`
	CaseID              string         `json:"case_id"`
	Source              string         `json:"source"`
	Title               string         `json:"title"`
	Action              string         `json:"action"`
	AgentID             string         `json:"agent_id"`
	At                  string         `json:"at"`
	OutcomeStatus       string         `json:"outcome_status"`
	ObjectRef           string         `json:"object_ref"`
	HasOutcomeWriteback bool           `json:"has_outcome_writeback"`
	OutcomeWriteback    map[string]any `json:"outcome_writeback"`
}

type cosPropDecisionsResp struct {
	WindowDays int                   `json:"window_days"`
	Source     string                `json:"source"`
	Total      int                   `json:"total"`
	BySource   map[string]int        `json:"by_source"`
	Excluded   map[string]any        `json:"excluded"`
	Limit      int                   `json:"limit"`
	Offset     int                   `json:"offset"`
	Items      []cosPropDecisionItem `json:"items"`
}

type cosPropObject struct {
	Key             string   `json:"key"`
	Label           string   `json:"label"`
	Domain          string   `json:"domain"`
	SourceSystem    string   `json:"source_system"`
	Storage         string   `json:"storage"`
	PrimaryKey      string   `json:"primary_key"`
	BusinessKey     string   `json:"business_key"`
	DecisionLink    string   `json:"decision_link"`
	AvailableFields []string `json:"available_fields"`
	MissingFields   []string `json:"missing_fields"`
	Note            string   `json:"note"`
	TenantCount     *int     `json:"tenant_count"`
}

type cosPropDictionary struct {
	SchemaVersion   string           `json:"schema_version"`
	Version         string           `json:"version"`
	GeneratedAt     string           `json:"generated_at"`
	Note            string           `json:"note"`
	DecisionIDRules []map[string]any `json:"decision_id_rules"`
	DedupeRules     []map[string]any `json:"dedupe_rules"`
	Objects         []cosPropObject  `json:"objects"`
}

type cosPropOutcomeResp struct {
	OK         bool           `json:"ok"`
	EventID    string         `json:"event_id"`
	DecisionID string         `json:"decision_id"`
	CaseID     string         `json:"case_id"`
	SourceKind string         `json:"source_kind"`
	Outcome    map[string]any `json:"outcome"`
	RecordedAt string         `json:"recorded_at"`
}

type cosPropOutcomeForm struct {
	CostCents       string
	DurationSeconds string
	QualityPassed   string // "" | "true" | "false"
	QualityScore    string
	QualityDetail   string
	CompletedAt     string
	EvidenceRef     string
	Note            string
}

type cosProprietaryState struct {
	tenant        string
	fetching      bool
	loading       bool
	err           string
	tab           string // decisions | dictionary
	days          int
	source        string
	decisions     *cosPropDecisionsResp
	dict          *cosPropDictionary
	dictErr       string
	selected      string
	detail        map[string]any
	detailLoading bool
	detailErr     string
	formOpen      bool
	form          cosPropOutcomeForm
	busy          string
	confirm       bool
	note          string
	actErr        string
	lastOutcome   *cosPropOutcomeResp
}

var cosPropSt *cosProprietaryState

func cosProprietaryGetState() *cosProprietaryState {
	if cosPropSt == nil {
		cosPropSt = &cosProprietaryState{tab: "decisions", days: 30}
	}
	return cosPropSt
}

func (c *cosClient) cosPropDecisionsFor(tenant string, days int, source string) (*cosPropDecisionsResp, error) {
	if days <= 0 {
		days = 30
	}
	q := fmt.Sprintf("/proprietary-intelligence/decisions?days=%d&limit=100", days)
	if strings.TrimSpace(source) != "" {
		q += "&source=" + source
	}
	b, err := c.cosTenantGetBytesFor(tenant, q)
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosPropDecisionsResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosPropDictionaryFor(tenant string) (*cosPropDictionary, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/proprietary-intelligence/object-dictionary")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosPropDictionary](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosPropDecisionDetailFor(tenant, decisionID string) (map[string]any, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/proprietary-intelligence/decisions/"+decisionID)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *cosClient) cosPropRecordOutcomeFor(tenant, decisionID string, body map[string]any) (*cosPropOutcomeResp, error) {
	var out cosPropOutcomeResp
	if err := c.cosPluginPostJSONFor(tenant, "/proprietary-intelligence/decisions/"+decisionID+"/outcomes", body, &out, 30*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数 ----

func cosPropSourceLabel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "approval":
		return "审批决策"
	case "auto_dispatch":
		return "非例行自动派车"
	case "":
		return ""
	default:
		return "其他来源"
	}
}

// cosPropDecisionTitle 决策卡片标题中文化（动作/人员/内部码不裸英文）。
func cosPropDecisionTitle(it cosPropDecisionItem) string {
	actionZh := cosHumanDecisionActionLabel(it.Action)
	t := strings.TrimSpace(cosHumanDecisionText(it.Title))
	t = strings.TrimPrefix(t, actionZh+" · ")
	t = strings.TrimPrefix(t, actionZh+" ")
	t = strings.TrimSpace(t)
	if t == "" || t == actionZh {
		return actionZh
	}
	return t
}

// cosPropObjectRefText 关联对象标识中文化（order/123 → 订单 123）。
func cosPropObjectRefText(ref string) string {
	t := strings.TrimSpace(ref)
	if t == "" {
		return ""
	}
	for _, sep := range []string{"/", ":", "#"} {
		if i := strings.Index(t, sep); i > 0 {
			head, tail := strings.TrimSpace(t[:i]), strings.TrimSpace(t[i+1:])
			lbl := cosHumanObjectTypeLabel(head)
			if lbl != "" && lbl != "其他对象" && tail != "" {
				return lbl + " " + tail
			}
		}
	}
	h := cosHumanDecisionText(t)
	if cosHumanHasHan(h) || cosHumanIDLike(h) {
		return h
	}
	return "其他对象"
}

func cosPropSourceSystemLabel(s string) string {
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "":
		return ""
	case "waylink":
		return "盛包数据源"
	case "shengbao":
		return "盛包"
	case "unmanned":
		return "无人车"
	}
	if cosHumanHasHan(t) {
		return t
	}
	return "其他系统"
}

func cosPropStorageLabel(s string) string {
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "":
		return ""
	case "plugin_objects":
		return "平台对象存储"
	case "events", "event_log":
		return "事件记录"
	case "decisions":
		return "决策记录"
	case "approvals":
		return "审批记录"
	}
	if cosHumanHasHan(t) {
		return t
	}
	return "其他存储"
}

func cosPropDataPathLabel(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	parts := strings.Split(t, ".")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		switch strings.ToLower(p) {
		case "approval":
			out = append(out, "审批")
		case "payload":
			out = append(out, "内容")
		case "params":
			out = append(out, "参数")
		case "summary":
			out = append(out, "摘要")
		default:
			if lbl := cosHumanKeyLabel(p); lbl != "" {
				out = append(out, lbl)
			} else if t2 := cosHumanTerm(p); t2 != "" {
				out = append(out, t2)
			} else if cosHumanHasHan(p) {
				out = append(out, p)
			} else {
				out = append(out, "字段")
			}
		}
	}
	if len(out) == 0 {
		return "其他字段"
	}
	return strings.Join(out, " → ")
}

// cosPropFieldListText 字段列表 → 中文标签顿号串；未知英文键只计数不裸显示。
func cosPropFieldListText(fields []string) string {
	known := make([]string, 0, len(fields))
	unknown := 0
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		lbl := cosHumanDataFieldLabel(f)
		if lbl == "" || (lbl == f && !cosHumanHasHan(lbl)) {
			unknown++
			continue
		}
		if seen[lbl] {
			continue
		}
		seen[lbl] = true
		known = append(known, lbl)
	}
	if unknown > 0 {
		known = append(known, fmt.Sprintf("其他字段 %d 个", unknown))
	}
	if len(known) == 0 {
		return "—"
	}
	return strings.Join(known, "、")
}

func cosPropOutcomeSummary(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	parts := []string{}
	if v, ok := m["cost_cents"]; ok && v != nil {
		if n, ok := cosHumanCentsInt(v); ok {
			parts = append(parts, "成本："+cosMoneyCentsText(n))
		}
	}
	if v, ok := m["duration_seconds"]; ok && v != nil {
		if s := cosHumanScalarText(v); s != "" {
			parts = append(parts, "完成时长："+s+" 秒")
		}
	}
	if q, ok := m["quality"].(map[string]any); ok && len(q) > 0 {
		qparts := []string{}
		if p, ok := q["passed"].(bool); ok {
			if p {
				qparts = append(qparts, "通过")
			} else {
				qparts = append(qparts, "未通过")
			}
		}
		if sc, ok := cosHumanFloat(q["score"]); ok {
			qparts = append(qparts, fmt.Sprintf("评分 %.0f", sc))
		}
		if d := strings.TrimSpace(cosHumanScalarText(q["detail"])); d != "" {
			if h := cosHumanDecisionText(d); h != "" {
				qparts = append(qparts, "说明："+h)
			}
		}
		if len(qparts) > 0 {
			parts = append(parts, "质量："+strings.Join(qparts, " · "))
		}
	}
	if v, ok := m["writeback_count"]; ok && v != nil {
		if s := cosHumanScalarText(v); s != "" {
			parts = append(parts, "回写次数："+s)
		}
	}
	return strings.Join(parts, " · ")
}

func cosPropJSONText(v any, maxRunes int) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(raw)
	if maxRunes > 0 && len([]rune(s)) > maxRunes {
		s = string([]rune(s)[:maxRunes]) + "…"
	}
	return s
}

func cosPropOutcomeBody(f cosPropOutcomeForm) (map[string]any, error) {
	body := map[string]any{"source": "manual"}
	hasMetric := false
	if strings.TrimSpace(f.CostCents) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(f.CostCents))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("成本必须是非负整数（单位：分）")
		}
		body["cost_cents"] = n
		hasMetric = true
	}
	if strings.TrimSpace(f.DurationSeconds) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(f.DurationSeconds))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("完成时长必须是非负整数（单位：秒）")
		}
		body["duration_seconds"] = n
		hasMetric = true
	}
	qPassed := strings.TrimSpace(f.QualityPassed)
	qScore := strings.TrimSpace(f.QualityScore)
	qDetail := strings.TrimSpace(f.QualityDetail)
	if qPassed != "" || qScore != "" || qDetail != "" {
		quality := map[string]any{}
		if qPassed != "" {
			if qPassed != "true" && qPassed != "false" {
				return nil, fmt.Errorf("质量是否通过只能选择通过或未通过")
			}
			quality["passed"] = qPassed == "true"
		}
		if qScore != "" {
			sc, err := strconv.ParseFloat(qScore, 64)
			if err != nil || sc < 0 || sc > 100 {
				return nil, fmt.Errorf("质量评分必须在 0–100 之间")
			}
			quality["score"] = sc
		}
		if len([]rune(qDetail)) > 500 {
			return nil, fmt.Errorf("质量说明不超过 500 字")
		}
		if qDetail != "" {
			quality["detail"] = qDetail
		}
		if _, hasP := quality["passed"]; !hasP {
			if _, hasS := quality["score"]; !hasS {
				return nil, fmt.Errorf("质量至少填写是否通过或评分之一")
			}
		}
		body["quality"] = quality
		hasMetric = true
	}
	if !hasMetric {
		return nil, fmt.Errorf("请至少填写成本、完成时长、质量其中一项")
	}
	if ca := strings.TrimSpace(f.CompletedAt); ca != "" {
		if _, err := time.Parse(time.RFC3339, ca); err != nil {
			return nil, fmt.Errorf("完成时间格式需为 2026-12-29T10:00:00+08:00 这样的标准格式")
		}
		body["completed_at"] = ca
	}
	if ev := strings.TrimSpace(f.EvidenceRef); ev != "" {
		if len([]rune(ev)) > 200 {
			return nil, fmt.Errorf("证据引用不超过 200 字")
		}
		body["evidence_ref"] = ev
	}
	if note := strings.TrimSpace(f.Note); note != "" {
		if len([]rune(note)) > 1000 {
			return nil, fmt.Errorf("备注不超过 1000 字")
		}
		body["note"] = note
	}
	return body, nil
}

// ---- 状态/动作 ----

func (a *App) cosPropEnsure(s *cosPanel) {
	st := cosProprietaryGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.decisions != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosPropFetch(s)
}

func (a *App) cosPropFetch(s *cosPanel) {
	st := cosProprietaryGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	days, source := st.days, st.source
	go func() {
		dec, err := cosFetchRetry2(func() (*cosPropDecisionsResp, error) { return s.client.cosPropDecisionsFor(cur, days, source) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.decisions = cur, err.Error(), nil
				return
			}
			if st.tenant != cur {
				st.tab, st.days, st.source = "decisions", 30, ""
				st.dict, st.dictErr, st.selected, st.detail, st.detailErr = nil, "", "", nil, ""
				st.formOpen, st.form, st.busy, st.confirm, st.note, st.actErr, st.lastOutcome = false, cosPropOutcomeForm{}, "", false, "", "", nil
			}
			st.tenant, st.decisions, st.err = cur, dec, ""
		})
	}()
}

func (a *App) cosPropFetchDict(s *cosPanel) {
	st := cosProprietaryGetState()
	if st.dict != nil || st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	go func() {
		d, err := s.client.cosPropDictionaryFor(cur)
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.dictErr = err.Error()
				return
			}
			st.dict, st.dictErr = d, ""
		})
	}()
}

func (a *App) cosPropFetchDetail(s *cosPanel) {
	st := cosProprietaryGetState()
	id := st.selected
	if id == "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.detailLoading, st.detailErr = true, ""
	go func() {
		d, err := s.client.cosPropDecisionDetailFor(cur, id)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.detailLoading = false })
			return
		}
		a.cosMutateState(s, func() {
			if st.selected != id {
				return
			}
			st.detailLoading = false
			if err != nil {
				st.detailErr = err.Error()
				return
			}
			st.detail, st.detailErr = d, ""
		})
	}()
}

func (a *App) cosPropOutcomeSubmit(s *cosPanel) {
	st := cosProprietaryGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	body, err := cosPropOutcomeBody(st.form)
	if err != nil {
		st.actErr, st.note = "结果回写失败："+err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	id := st.selected
	st.busy, st.confirm, st.actErr, st.note = "outcome", false, "", ""
	go func() {
		resp, err := s.client.cosPropRecordOutcomeFor(cur, id, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "结果回写失败：" + err.Error()
				return
			}
			st.lastOutcome = resp
			st.formOpen, st.form = false, cosPropOutcomeForm{}
			st.note = "已回写决策真实结果（只追加记录，不改业务表；写审计）"
		})
		a.update(func() { a.cosPropFetchDetail(s); a.cosPropFetch(s) })
	}()
}

func (a *App) cosProprietaryContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosProprietaryGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.decisions == nil && st.err == "")) {
		a.cosPropFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("prop-retry")).Shrink(0).OnClick(func() { a.cosPropFetch(s) })
			})
		})
		return
	}
	if st.decisions == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-proprietary")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "专有智能账 · 决策与真实结果对应关系（只读 + 所有者或运营可回写结果）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			if !cosWBEmbeddedModule {
				ui.Button(c, "刷新").Key(s.key("prop-refresh")).Shrink(0).OnClick(func() {
					if st.tab == "dictionary" {
						st.dict = nil
						st.dictErr = ""
						a.cosPropFetchDict(s)
					}
					a.cosPropFetch(s)
				})
			}
		})
		ui.Row(c).FillWidth().Shrink(0).Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"decisions", "决策列表"}, {"dictionary", "对象字典"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("prop-tab-"+tb.id))).Shrink(0).Radius(999).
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
					if tb.id == "dictionary" {
						a.cosPropFetchDict(s)
					}
				}
			}
		})
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "prop-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if st.tab == "dictionary" {
					a.cosPropDictionaryView(c, p, st)
					return
				}
				a.cosPropDecisionsView(c, s, p, st, canWrite)
			})
		})
	})
}

func (a *App) cosPropDecisionsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosProprietaryState, canWrite bool) {
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		ui.PopoverMenuButton(c, fmt.Sprintf("近 %d 天", st.days), func(m *ui.Menu) {
			for _, dd := range []int{7, 30, 90, 365} {
				if m.Item(fmt.Sprintf("近 %d 天", dd)).Checked(st.days == dd).Chosen() {
					st.days = dd
					a.cosPropFetch(s)
				}
			}
		})
		ui.PopoverMenuButton(c, func() string {
			if st.source == "" {
				return "来源：全部"
			}
			return "来源：" + cosPropSourceLabel(st.source)
		}(), func(m *ui.Menu) {
			for _, sv := range []string{"", "approval", "auto_dispatch"} {
				label := "来源：全部"
				if sv != "" {
					label = "来源：" + cosPropSourceLabel(sv)
				}
				if m.Item(label).Checked(st.source == sv).Chosen() {
					st.source = sv
					a.cosPropFetch(s)
				}
			}
		})
		if st.decisions != nil {
			ui.Text(c, fmt.Sprintf("共 %d 条（窗口 %d 天）", st.decisions.Total, st.decisions.WindowDays)).
				FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	ui.Text(c, "决策来自审批与非例行自动派车；结果回写只追加「决策结果回写」记录，不改业务表。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 6, 0).Wrap()
	if st.decisions == nil || len(st.decisions.Items) == 0 {
		cosEmptyLine(c, p, "本租户在窗口内还没有决策记录。")
		return
	}
	for _, it := range st.decisions.Items {
		ui.Column(c.Key("cos-prop-dec-"+it.DecisionID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosHumanDecisionActionLabel(it.Action)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				g2Badge(c, cosPropSourceLabel(it.Source), p.MutedForeground, ui.Color{}, p.Border)
				if it.HasOutcomeWriteback {
					g2Badge(c, "已回写结果", cosIndGreen(p), ui.Color{}, p.Border)
				}
			})
			if title := cosPropDecisionTitle(it); title != "" && title != cosHumanDecisionActionLabel(it.Action) {
				ui.Text(c, title).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			meta := make([]string, 0, 5)
			if it.DecisionID != "" {
				meta = append(meta, "决策编号 "+it.DecisionID)
			}
			if it.AgentID != "" {
				meta = append(meta, "执行账号 "+cosHumanOperatorLabel(it.AgentID))
			}
			if it.At != "" {
				meta = append(meta, cosalertsTime(it.At))
			}
			if it.OutcomeStatus != "" {
				meta = append(meta, "状态："+cosHumanDecisionStatusLabel(it.OutcomeStatus))
			}
			if ref := cosPropObjectRefText(it.ObjectRef); ref != "" {
				meta = append(meta, "对象："+ref)
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if sum := cosPropOutcomeSummary(it.OutcomeWriteback); sum != "" {
				ui.Text(c, "结果回写："+sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				cosHumanTechFoldWithLabel(c, p, "prop-dec-raw-"+it.DecisionID, "查看技术详情", cosHumanJSON(it))
				ui.Box(c).Grow(1)
				ui.Button(c, "查看详情").Key(s.key("prop-open-" + it.DecisionID)).Shrink(0).OnClick(func() {
					st.selected = it.DecisionID
					st.detail, st.detailErr, st.formOpen, st.confirm, st.actErr, st.note, st.lastOutcome = nil, "", false, false, "", "", nil
					a.cosPropFetchDetail(s)
				})
			})
		})
	}
	if st.selected != "" {
		a.cosPropDetailPanel(c, s, p, st, canWrite)
	}
}

func (a *App) cosPropDetailPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosProprietaryState, canWrite bool) {
	ui.Column(c.Key("cos-prop-detail")).FillWidth().Padding(10).Margin(10, 0, 0, 0).Radius(radiusSm).Border(1, p.Primary.Alpha(0.5)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "决策详情 "+st.selected).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "关闭").Key(s.key("prop-detail-close")).Shrink(0).OnClick(func() {
				st.selected, st.detail, st.detailErr, st.formOpen, st.confirm, st.actErr, st.note, st.lastOutcome = "", nil, "", false, false, "", "", nil
			})
		})
		if st.detailLoading && st.detail == nil {
			ui.Text(c, "详情加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
			return
		}
		if st.detailErr != "" && st.detail == nil {
			cosErrLine(c, p, "详情读取失败："+st.detailErr)
			return
		}
		if st.detail == nil {
			return
		}
		for _, line := range cosPropDetailLines(st.detail) {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		cosHumanTechFoldWithLabel(c, p, "prop-detail-raw", "查看技术详情", cosHumanJSON(st.detail))
		if !canWrite {
			return
		}
		if st.formOpen {
			a.cosPropOutcomeFormView(c, s, p, st)
		} else {
			ui.Row(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
				ui.Box(c).Grow(1)
				ui.Button(c, "结果回写").Key(s.key("prop-outcome-open")).Shrink(0).OnClick(func() {
					st.formOpen, st.form, st.confirm, st.actErr, st.note = true, cosPropOutcomeForm{}, false, "", ""
				})
			})
		}
		if st.lastOutcome != nil {
			line := "已记录回写事件 " + st.lastOutcome.EventID
			if st.lastOutcome.RecordedAt != "" {
				line += " · " + cosalertsTime(st.lastOutcome.RecordedAt)
			}
			if sum := cosPropOutcomeSummary(st.lastOutcome.Outcome); sum != "" {
				line += " · " + sum
			}
			ui.Text(c, line).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosPropOutcomeFormView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosProprietaryState) {
	f := &st.form
	ui.Column(c.Key("cos-prop-outcome-form")).FillWidth().Padding(8).Margin(5, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "结果回写（所有者或运营可填；成本、完成时长、质量至少一项；只追加记录不改业务表）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("prop-o-cost")), &f.CostCents).Grow(1).MinWidth(0).Placeholder("成本（分，整数 ≥0，可空）")
			ui.TextInput(c.Key(s.key("prop-o-dur")), &f.DurationSeconds).Grow(1).MinWidth(0).Placeholder("完成时长（秒，整数 ≥0，可空）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, map[string]string{"": "质量未填", "true": "通过", "false": "未通过"}[f.QualityPassed], func(m *ui.Menu) {
				for _, opt := range []string{"", "true", "false"} {
					label := map[string]string{"": "质量未填", "true": "通过", "false": "未通过"}[opt]
					if m.Item(label).Checked(f.QualityPassed == opt).Chosen() {
						f.QualityPassed = opt
					}
				}
			})
			ui.TextInput(c.Key(s.key("prop-o-score")), &f.QualityScore).Width(110).Placeholder("质量评分（0-100）")
			ui.TextInput(c.Key(s.key("prop-o-qdetail")), &f.QualityDetail).Grow(1).MinWidth(0).Placeholder("质量说明（≤500 字）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("prop-o-completed")), &f.CompletedAt).Grow(1).MinWidth(0).Placeholder("完成时间（如 2026-12-29T10:00:00+08:00，可空）")
			ui.TextInput(c.Key(s.key("prop-o-evidence")), &f.EvidenceRef).Grow(1).MinWidth(0).Placeholder("证据引用（≤200 字，可空）")
		})
		ui.TextInput(c.Key(s.key("prop-o-note")), &f.Note).FillWidth().Margin(4, 0, 0, 0).Placeholder("备注（≤1000 字，可空）")
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			if st.busy == "outcome" {
				ui.Text(c, "回写中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if st.confirm {
				ui.Text(c, "确认回写真实结果？只追加记录，可多次部分回写，不改业务表。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("prop-o-cancel")).Shrink(0).OnClick(func() { st.confirm = false })
				ui.Button(c, "确认回写").Key(s.key("prop-o-ok")).Shrink(0).OnClick(func() { a.cosPropOutcomeSubmit(s) })
			} else {
				ui.Box(c).Grow(1)
				ui.Button(c, "收起").Key(s.key("prop-o-close")).Shrink(0).OnClick(func() { st.formOpen, st.confirm, st.actErr = false, false, "" })
				ui.Button(c, "下一步").Key(s.key("prop-o-next")).Shrink(0).OnClick(func() {
					if _, err := cosPropOutcomeBody(*f); err != nil {
						st.actErr, st.note = "结果回写失败："+err.Error(), ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", true
				})
			}
		})
	})
}

func (a *App) cosPropDictionaryView(c *ui.Context, p *theme.Palette, st *cosProprietaryState) {
	if st.dictErr != "" {
		cosErrLine(c, p, "对象字典读取失败："+st.dictErr)
		return
	}
	if st.dict == nil {
		cosLoadingLine(c, p)
		return
	}
	d := st.dict
	ui.Text(c, fmt.Sprintf("对象字典 · 对象 %d 个 · 决策编号规则 %d 条 · 去重规则 %d 条",
		len(d.Objects), len(d.DecisionIDRules), len(d.DedupeRules))).
		FontSize(textXs).TextColor(p.Foreground).Margin(0, 0, 4, 0).Wrap()
	if note := strings.TrimSpace(cosHumanDecisionText(d.Note)); note != "" && cosHumanHasHan(note) {
		ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
	}
	cosHumanTechFoldWithLabel(c, p, "prop-dict-raw", "查看技术详情", cosHumanJSON(d))
	for _, obj := range d.Objects {
		ui.Column(c.Key("cos-prop-obj-"+obj.Key)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			label := strings.TrimSpace(obj.Label)
			if label == "" || !cosHumanHasHan(label) {
				label = "业务对象"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				if obj.TenantCount != nil {
					g2Badge(c, fmt.Sprintf("本租户 %d", *obj.TenantCount), p.MutedForeground, ui.Color{}, p.Border)
				}
			})
			meta := []string{}
			if dom := strings.TrimSpace(cosHumanDecisionText(obj.Domain)); dom != "" && cosHumanHasHan(dom) {
				meta = append(meta, "领域："+dom)
			}
			if sys := cosPropSourceSystemLabel(obj.SourceSystem); sys != "" {
				meta = append(meta, "来源系统："+sys)
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if storage := cosPropStorageLabel(obj.Storage); storage != "" {
				ui.Text(c, "存储："+storage).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
			if pk := strings.TrimSpace(obj.PrimaryKey); pk != "" {
				ui.Text(c, "主键："+cosHumanDataFieldLabel(pk)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
			if bk := strings.TrimSpace(obj.BusinessKey); bk != "" {
				ui.Text(c, "业务键："+cosHumanDataFieldLabel(bk)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
			if link := cosPropDataPathLabel(obj.DecisionLink); link != "" {
				ui.Text(c, "决策关联："+link).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
			if len(obj.AvailableFields) > 0 {
				ui.Text(c, "可用字段："+cosPropFieldListText(obj.AvailableFields)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(obj.MissingFields) > 0 {
				ui.Text(c, "缺失字段："+cosPropFieldListText(obj.MissingFields)).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
			}
			if n := strings.TrimSpace(obj.Note); n != "" {
				if s, fold := cosHumanSourceSummary(n); s != "" && s != "详情见技术详情" {
					ui.Text(c, "说明："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					if fold {
						cosHumanTechFoldWithLabel(c, p, "prop-obj-note-"+obj.Key, "查看技术详情", n)
					}
				}
			}
			cosHumanTechFoldWithLabel(c, p, "prop-obj-raw-"+obj.Key, "查看技术详情", cosHumanJSON(obj))
		})
	}
}

// cosPropCaseIDText 案例编号前缀中文（approval:APV-1 → 审批记录 APV-1）。
func cosPropCaseIDText(id string) string {
	t := strings.TrimSpace(id)
	if t == "" {
		return ""
	}
	for _, sep := range []string{":", "/"} {
		if i := strings.Index(t, sep); i > 0 {
			switch strings.ToLower(strings.TrimSpace(t[:i])) {
			case "approval":
				return "审批记录 " + t[i+1:]
			case "auto_dispatch":
				return "派车记录 " + t[i+1:]
			case "shengbao":
				return "盛包 " + t[i+1:]
			}
		}
	}
	return cosHumanDecisionText(t)
}

// cosPropDetailLines 决策详情 → 中文摘要行（原字段/JSON 由调用方放技术详情）。
func cosPropDetailLines(detail map[string]any) []string {
	if len(detail) == 0 {
		return nil
	}
	lines := make([]string, 0, 12)
	seen := map[string]bool{}
	add := func(lbl, val string) {
		val = strings.TrimSpace(val)
		if val == "" || val == "暂无" || val == "详见技术详情" {
			return
		}
		lines = append(lines, lbl+"："+val)
	}
	get := func(k string) (string, bool) {
		v, ok := detail[k]
		if !ok || v == nil {
			return "", false
		}
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" || s == "<nil>" {
			return "", false
		}
		return s, true
	}
	if v, ok := get("decision_id"); ok {
		seen["decision_id"] = true
		add("决策编号", v)
	}
	if v, ok := get("case_id"); ok {
		seen["case_id"] = true
		add("案例编号", cosPropCaseIDText(v))
	}
	if v, ok := get("title"); ok {
		seen["title"] = true
		add("标题", cosHumanDecisionText(v))
	}
	if v, ok := get("action"); ok {
		seen["action"] = true
		add("动作", cosHumanDecisionActionLabel(v))
	}
	if v, ok := get("source"); ok {
		seen["source"] = true
		add("来源", cosPropSourceLabel(v))
	}
	if v, ok := get("source_kind"); ok {
		seen["source_kind"] = true
		add("来源类型", cosHumanKVValueText("source_kind", v))
	}
	if v, ok := get("agent_id"); ok {
		seen["agent_id"] = true
		add("执行账号", cosHumanOperatorLabel(v))
	}
	if v, ok := get("decided_by"); ok {
		seen["decided_by"] = true
		add("决定人", cosHumanOperatorLabel(v))
	}
	if v, ok := get("at"); ok {
		seen["at"] = true
		add("时间", cosalertsTime(v))
	}
	if v, ok := get("outcome_status"); ok {
		seen["outcome_status"] = true
		add("结果状态", cosHumanDecisionStatusLabel(v))
	}
	if v, ok := detail["outcome"]; ok {
		seen["outcome"] = true
		if m, ok := v.(map[string]any); ok && len(m) > 0 {
			if sum := cosPropOutcomeSummary(m); sum != "" {
				add("结果回写", sum)
			} else if has, ok := m["has_any"].(bool); ok && has {
				add("结果回写", "已有回写")
			} else {
				lines = append(lines, "结果回写：暂无")
			}
		}
	}
	// 其余已知字段（走中文化；未知英文键不铺主文案，留技术详情）
	keys := make([]string, 0, len(detail))
	for k := range detail {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		lbl := cosHumanKeyLabel(k)
		if lbl == "" || !cosHumanHasHan(lbl) {
			continue
		}
		v := detail[k]
		if m, ok := v.(map[string]any); ok {
			if s := cosHumanMapInline(m); s != "" && s != "暂无" {
				add(lbl, s)
			}
			continue
		}
		val := cosHumanKeyValueText(k, v)
		if val == "" || val == "暂无" {
			val = cosHumanDecisionText(cosHumanScalarText(v))
		}
		add(lbl, val)
	}
	if len(lines) == 0 {
		return []string{"详情见技术详情"}
	}
	return lines
}
