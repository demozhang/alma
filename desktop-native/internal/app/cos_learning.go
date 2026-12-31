package app

// COS 主栏功能区 P3 · 学习闭环分区（2026-12-27，方案真源：
// Pi scratch 01a2b3d0-9c53…/P3-architect-plan.md 方案 A；字段实测钉死，全文见
// worktree 根 PROBE-learning.md）。
//
// 视图：effect hero（影子一致率 + note）→ scope 列表卡（label · 案例数 ·
// 能力版本+status_label · 回放 accuracy_pct · 影子判断数）→ 点行用该 scope 的
// eval_cases[0].features 发只读试算，展示 decision_label / signature_label /
// matched_rule / reason。
//
// 真值（2026-12-27 实测，别猜）：
//
//	GET  /v1/tenants/{t}/learning-loop/overview?scope=<可选，≤140 字符>
//	  → 16 键：generated_at, scope, scope_label, capability_name,
//	    case_status_labels, capability_status_labels, decision_labels,
//	    thresholds{min_history_cases,min_coverage_pct}, summary, effect,
//	    scopes[], cases[], eval_cases[], capabilities[], decisions[], caveats[]
//	  scopes[]: {key,label,cases_total,cases_captured,cases_confirmed,cases_excluded,
//	    eval_cases_total,capabilities_total,active_capability|null,latest_candidate|null,
//	    shadow_decisions_total}
//	  effect:   {capability|null,shadow_total,shadow_decided,agree,false_accept,
//	    over_restrict,pending_excluded,agreement_rate|null,note}
//	  capabilities[].replay 可为 null（草稿=没回放过）；
//	    replay.history{total,auto_decided,matched,mismatched,manual_routed,
//	      false_accept,false_reject,auto_coverage_pct,accuracy_pct}
//	POST /v1/tenants/{t}/learning-loop/evaluate  {scope,features}
//	  → {scope,scope_label,features,signature,signature_label,decision,decision_label,
//	     matched_rule|null,capability|null,shadow,auto_handled,reason}
//	  scope 非法 422 LEARNING_SCOPE_INVALID；features 空 422 LEARNING_FEATURES_INVALID。
//
// 只读结论（方案已证）：evaluate 的 POST 只是传输语义（body 带 features），
// 后端 evaluate_scope 只读 active capability → 匹配规则 → 拼 dict，不 append
// EventLog、不动审批、不写源端；响应恒 shadow:true, auto_handled:false。
// 本分区不新造任何写操作、不新造后端 API。
//
// 平台级端点（openapi tag 不是 app-plugins）：非盛包租户实测 200 + 空数据
// （scopes[]=[]、summary 全 0、effect.agreement_rate=null），**不是** 404
// PLUGIN_NOT_FOUND → 空态口径 = 「本租户还没有学习案例」，没有「换租户」引导分支。
//
// 状态纪律（照 P2 cosalerts）：本分区状态是本文件包级单例 coslearningSt，
// 不动 cosPanel 结构体；换租户靠单例记的 tenant 与当前租户比对判脏。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecLearning = "learning"

// 空态文案（单点定义，测试钉死；缺数据如实说，不编数）。
const (
	cosLearningEmptyText  = "本租户还没有学习案例 ✓（学习闭环按场景积累案例，尚无捕获）"
	cosLearningNoActive   = "尚无受控上线能力"
	cosLearningNoEvalCase = "无测试集，不能试算"
)

// ---- 数据模型（只声明视图用到的字段，其余交给 json 忽略）----

type cosLearningRule struct {
	Signature      string `json:"signature"`
	SignatureLabel string `json:"signature_label"`
	Then           string `json:"then"`
	ThenLabel      string `json:"then_label"`
	Support        int    `json:"support"`
}

type cosLearningReplayHistory struct {
	Total           int     `json:"total"`
	AutoDecided     int     `json:"auto_decided"`
	Matched         int     `json:"matched"`
	Mismatched      int     `json:"mismatched"`
	ManualRouted    int     `json:"manual_routed"`
	FalseAccept     int     `json:"false_accept"`
	FalseReject     int     `json:"false_reject"`
	AutoCoveragePct float64 `json:"auto_coverage_pct"`
	AccuracyPct     float64 `json:"accuracy_pct"`
}

type cosLearningReplay struct {
	ReplayID   string                    `json:"replay_id"`
	ReplayedAt string                    `json:"replayed_at"`
	RulesCount int                       `json:"rules_count"`
	History    *cosLearningReplayHistory `json:"history"`
}

type cosLearningCapability struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	// Scope 真值是对象（{"action":…,"kind":…}，2026-12-27 盛包真机实测；
	// 夹具里是字符串也能解）。UI 不渲染它，用 RawMessage 容忍两种形状，
	// 不让它炸掉整个 overview 解析。
	Scope       json.RawMessage    `json:"scope"`
	ScopeLabel  string             `json:"scope_label"`
	AutoHandle  bool               `json:"auto_handle"`
	ActivatedAt string             `json:"activated_at"`
	Rules       []cosLearningRule  `json:"rules"`
	Replay      *cosLearningReplay `json:"replay"`
}

type cosLearningScope struct {
	Key                  string                 `json:"key"`
	Label                string                 `json:"label"`
	CasesTotal           int                    `json:"cases_total"`
	CasesCaptured        int                    `json:"cases_captured"`
	CasesConfirmed       int                    `json:"cases_confirmed"`
	CasesExcluded        int                    `json:"cases_excluded"`
	EvalCasesTotal       int                    `json:"eval_cases_total"`
	CapabilitiesTotal    int                    `json:"capabilities_total"`
	ActiveCapability     *cosLearningCapability `json:"active_capability"`
	LatestCandidate      *cosLearningCapability `json:"latest_candidate"`
	ShadowDecisionsTotal int                    `json:"shadow_decisions_total"`
}

type cosLearningEffect struct {
	Capability      *cosLearningCapability `json:"capability"`
	ShadowTotal     int                    `json:"shadow_total"`
	ShadowDecided   int                    `json:"shadow_decided"`
	Agree           int                    `json:"agree"`
	FalseAccept     int                    `json:"false_accept"`
	OverRestrict    int                    `json:"over_restrict"`
	PendingExcluded int                    `json:"pending_excluded"`
	AgreementRate   *float64               `json:"agreement_rate"` // 无能力 → null，不编 0
	Note            string                 `json:"note"`
}

// cosLearningEvalCase 是测试案例（试算 features 的唯一来源）。
type cosLearningEvalCase struct {
	ID             string         `json:"id"`
	CaseID         string         `json:"case_id"`
	Capability     string         `json:"capability"`
	Signature      string         `json:"signature"`
	SignatureLabel string         `json:"signature_label"`
	Features       map[string]any `json:"features"`
	OrderNo        string         `json:"order_no"`
	Expected       string         `json:"expected"`
	ExpectedLabel  string         `json:"expected_label"`
	HumanReason    string         `json:"human_reason"`
	At             string         `json:"at"`
	Scope          string         `json:"scope"`
	ScopeLabel     string         `json:"scope_label"`
}

// cosLearningCase 是一条待人工确认/忽略的学习案例（人工判断 → 测试案例前的暂存态）。
type cosLearningCase struct {
	ID                 string         `json:"id"`
	Scope              string         `json:"scope"`
	ScopeLabel         string         `json:"scope_label"`
	SubjectRef         string         `json:"subject_ref"`
	OrderNo            string         `json:"order_no"`
	HumanDecision      string         `json:"human_decision"`
	HumanDecisionLabel string         `json:"human_decision_label"`
	HumanReason        string         `json:"human_reason"`
	RequestReason      string         `json:"request_reason"`
	Detail             string         `json:"detail"`
	SourceRef          string         `json:"source_ref"`
	DecidedBy          string         `json:"decided_by"`
	DecidedAt          string         `json:"decided_at"`
	Status             string         `json:"status"`
	StatusLabel        string         `json:"status_label"`
	Features           map[string]any `json:"features"`
}

type cosLearningSummary struct {
	CasesTotal           int                    `json:"cases_total"`
	CasesCaptured        int                    `json:"cases_captured"`
	CasesConfirmed       int                    `json:"cases_confirmed"`
	CasesExcluded        int                    `json:"cases_excluded"`
	EvalCasesTotal       int                    `json:"eval_cases_total"`
	CapabilitiesTotal    int                    `json:"capabilities_total"`
	ActiveCapability     *cosLearningCapability `json:"active_capability"`
	LatestCandidate      *cosLearningCapability `json:"latest_candidate"`
	ShadowDecisionsTotal int                    `json:"shadow_decisions_total"`
}

type cosLearningOverview struct {
	GeneratedAt            string            `json:"generated_at"`
	Scope                  string            `json:"scope"`
	ScopeLabel             string            `json:"scope_label"`
	CapabilityName         string            `json:"capability_name"`
	CaseStatusLabels       map[string]string `json:"case_status_labels"`
	CapabilityStatusLabels map[string]string `json:"capability_status_labels"`
	DecisionLabels         map[string]string `json:"decision_labels"`
	Thresholds             struct {
		MinHistoryCases int     `json:"min_history_cases"`
		MinCoveragePct  float64 `json:"min_coverage_pct"`
	} `json:"thresholds"`
	Summary      cosLearningSummary      `json:"summary"`
	Effect       cosLearningEffect       `json:"effect"`
	Scopes       []cosLearningScope      `json:"scopes"`
	Cases        []cosLearningCase       `json:"cases"`
	EvalCases    []cosLearningEvalCase   `json:"eval_cases"`
	Capabilities []cosLearningCapability `json:"capabilities"`
	Caveats      []string                `json:"caveats"`
}

// cosEvaluateRule 是试算命中的规则（未覆盖时整块为 null）。
type cosEvaluateRule struct {
	Signature      string         `json:"signature"`
	SignatureLabel string         `json:"signature_label"`
	When           map[string]any `json:"when"`
	Then           string         `json:"then"`
	ThenLabel      string         `json:"then_label"`
	Support        int            `json:"support"`
}

type cosEvaluateResult struct {
	Scope          string                 `json:"scope"`
	ScopeLabel     string                 `json:"scope_label"`
	Features       map[string]any         `json:"features"`
	Signature      string                 `json:"signature"`
	SignatureLabel string                 `json:"signature_label"`
	Decision       string                 `json:"decision"`
	DecisionLabel  string                 `json:"decision_label"`
	MatchedRule    *cosEvaluateRule       `json:"matched_rule"`
	Capability     *cosLearningCapability `json:"capability"`
	Shadow         bool                   `json:"shadow"`
	AutoHandled    bool                   `json:"auto_handled"`
	Reason         string                 `json:"reason"`
}

// ---- 客户端只读方法（挂 *cosClient，同 P1/P2 模式）----

// cosLearningBase 拼平台级端点前缀（不是 app-plugins：非盛包租户也 200）。
func (c *cosClient) cosLearningBase() (string, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return "", fmt.Errorf("未登录")
	}
	return "/v1/tenants/" + tenant + "/learning-loop", nil
}

// cosLearningError 把 4xx/5xx 的 RFC7807 体（code/title/detail）拼进 error：
// 422 LEARNING_FEATURES_INVALID 的 detail 原样展示，不粉饰。
func cosLearningError(action string, status int, body []byte) error {
	var e struct {
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &e)
	detail := strings.TrimSpace(e.Detail)
	code := strings.TrimSpace(e.Code)
	switch {
	case detail != "" && code != "":
		return cosErrf(status, "%s失败（HTTP %d %s）：%s", action, status, code, detail)
	case detail != "":
		return cosErrf(status, "%s失败（HTTP %d）：%s", action, status, detail)
	case code != "":
		return cosErrf(status, "%s失败（HTTP %d %s）", action, status, code)
	default:
		return cosErrf(status, "%s失败（HTTP %d）", action, status)
	}
}

// cosLearningOverview 拉学习闭环总览；scope=="" 不拼 query（后端默认主场景）。
func (c *cosClient) cosLearningOverview(scope string) (*cosLearningOverview, error) {
	base, err := c.cosLearningBase()
	if err != nil {
		return nil, err
	}
	path := base + "/overview"
	if sc := strings.TrimSpace(scope); sc != "" {
		path += "?scope=" + url.QueryEscape(sc)
	}
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, cosLearningError("学习闭环拉取", resp.StatusCode, b)
	}
	var out cosLearningOverview
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosLearningEvaluate 用一组特征发一次只读试算（POST 只是传输语义，后端不写库）。
// features 的值保留原类型（字符串/数字/布尔）：拍成字符串会改变签名，试算就不是
// 那次真实案例了；空 map 客户端先挡（服务端必回 422 LEARNING_FEATURES_INVALID）。
func (c *cosClient) cosLearningEvaluate(scope string, features map[string]any) (*cosEvaluateResult, error) {
	// 空 features 是调用方的错（该场景没测试案例）：先挡，别打请求。
	if len(features) == 0 {
		return nil, fmt.Errorf("试算失败：%s", cosLearningNoEvalCase)
	}
	base, err := c.cosLearningBase()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{"scope": scope, "features": features})
	if err != nil {
		return nil, err
	}
	resp, err := c.do("POST", base+"/evaluate", body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, cosLearningError("只读试算", resp.StatusCode, b)
	}
	var out cosEvaluateResult
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosLearningPost 学习闭环写动作（owner/ops 才能成功；rollout 仅 owner）。
// 只调用既有后端端点，不改审批权限、不写源端；动作结果由页面提示 + 刷新 overview 回读。
func (c *cosClient) cosLearningPost(action, path string, body any) (map[string]any, error) {
	base, err := c.cosLearningBase()
	if err != nil {
		return nil, err
	}
	var raw []byte
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	resp, err := c.doLong(http.MethodPost, base+path, raw, 120*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 400 {
		return nil, cosLearningError(action, resp.StatusCode, b)
	}
	var out map[string]any
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---- 纯函数（视图口径 + 测试钉死）----

// cosLearningPct 把可空百分比格式化：null 不编造，如实说没算。
func cosLearningPct(v *float64, none string) string {
	if v == nil {
		return none
	}
	return fmt.Sprintf("%.1f%%", *v)
}

// cosLearningRatioPct：effect.agreement_rate 是 0..1 比率（1.0=100%，
// 2026-12-27 盛包真机实测 1/1 条一致显示成 1.0%）；而 replay 的
// accuracy_pct/auto_coverage_pct 已是百分数（66.7/100.0）——两种单位
// 不能共用一个格式化函数，这里只管比率这种。
func cosLearningRatioPct(v *float64, none string) string {
	if v == nil {
		return none
	}
	return fmt.Sprintf("%.1f%%", *v*100)
}

// cosLearningAgreementHead 是 effect hero 主行：无能力时不编 0%，如实说尚无。
func cosLearningAgreementHead(ov *cosLearningOverview) string {
	if ov == nil || ov.Effect.Capability == nil {
		return cosLearningNoActive
	}
	cap := ov.Effect.Capability
	status := cosHumanCapabilityStatusText(cap.Status, cap.StatusLabel)
	return fmt.Sprintf("影子一致率 %s · %s %s 版（%s）· %d 条影子判断 / %d 条一致 / %d 条误放行",
		cosLearningRatioPct(ov.Effect.AgreementRate, "无对照数据"),
		cosHumanCapabilityName(cap.Name), cap.Version, status,
		ov.Effect.ShadowTotal, ov.Effect.Agree, ov.Effect.FalseAccept)
}

// cosLearningScopeLine 是 scope 列表卡一行：案例数 · 能力版本 · 回放分 · 影子判断数。
func cosLearningScopeLine(sc cosLearningScope) string {
	cap := "无能力"
	if ac := sc.ActiveCapability; ac != nil {
		cap = cosHumanCapabilityName(ac.Name) + " " + ac.Version + " 版 · " + cosHumanCapabilityStatusText(ac.Status, ac.StatusLabel)
	} else if lc := sc.LatestCandidate; lc != nil {
		cap = cosHumanCapabilityName(lc.Name) + " " + lc.Version + " 版 · " + cosHumanCapabilityStatusText(lc.Status, lc.StatusLabel) + "（未上线）"
	}
	// 回放分取 active 能力的；草稿 replay=null 就是没回放过，不编 0。
	var rp *cosLearningReplay
	if ac := sc.ActiveCapability; ac != nil {
		rp = ac.Replay
	}
	score := "未回放"
	if rp != nil && rp.History != nil {
		score = fmt.Sprintf("回放 %s（覆盖 %s，%d 例）",
			cosLearningPct(&rp.History.AccuracyPct, "—"),
			cosLearningPct(&rp.History.AutoCoveragePct, "—"), rp.History.Total)
	}
	return fmt.Sprintf("案例 %d（捕获 %d / 转测试集 %d）· %s · %s · 影子判断 %d",
		sc.CasesTotal, sc.CasesCaptured, sc.EvalCasesTotal, cap, score, sc.ShadowDecisionsTotal)
}

type cosLearningGuidance struct {
	Step string
	Hint string
}

func cosLearningCapTitle(cap *cosLearningCapability) string {
	if cap == nil {
		return ""
	}
	return fmt.Sprintf("%s %s 版", cosHumanCapabilityName(cap.Name), orDash(cap.Version))
}

// cosLearningNextGuidance 根据当前场景的真实案例/测试集/候选/生效能力，给出只读的下一步指引。
// 只描述状态与页面已有动作，不自动确认/生成/上线，不把“候选”说成“已上线”。
func cosLearningNextGuidance(ov *cosLearningOverview, isOwner, canOperate bool) cosLearningGuidance {
	if ov == nil {
		return cosLearningGuidance{}
	}
	if !canOperate {
		return cosLearningReadonlyGuidance(ov)
	}
	s := ov.Summary
	if s.CasesCaptured > 0 {
		return cosLearningGuidance{
			Step: fmt.Sprintf("还有 %d 条学习案例待确认", s.CasesCaptured),
			Hint: "在下方「待审案例」点「确认转测试案例」（或忽略）；确认后会进入测试集，再生成候选能力。",
		}
	}
	if s.ActiveCapability != nil {
		return cosLearningGuidance{
			Step: fmt.Sprintf("已上线 %s，下一轮 AI 研判会按它做后验校验", cosLearningCapTitle(s.ActiveCapability)),
			Hint: "当前没有待确认案例；新的人工反馈会继续积累为学习案例。源端改数/改单仍由人工处理，能力只约束本地自动调优先级。",
		}
	}
	if s.EvalCasesTotal > 0 && s.CapabilitiesTotal == 0 {
		return cosLearningGuidance{
			Step: "已有测试案例，尚未生成候选能力",
			Hint: "点「生成候选能力」，再对候选做「历史回放」；回放通过后仍需 owner 受控上线。",
		}
	}
	var cand *cosLearningCapability
	if s.LatestCandidate != nil {
		cand = s.LatestCandidate
	} else if len(ov.Capabilities) > 0 {
		cand = &ov.Capabilities[0]
	}
	if cand == nil {
		if s.CasesTotal == 0 {
			return cosLearningGuidance{
				Step: "暂无学习案例",
				Hint: "还没有已决定的人工判断可供学习；先在 Agent 改进详情采纳/驳回/人工修改，或同步已决定审批。",
			}
		}
		return cosLearningGuidance{
			Step: "已有案例，但还没有可用的测试案例",
			Hint: "在下方「待审案例」确认一条为测试案例；被忽略的案例不会进入测试集。",
		}
	}
	switch cand.Status {
	case "eval_passed":
		hint := "受控上线仅 owner 可操作；请 owner 在候选能力卡完成受控上线（需二次确认）。"
		if isOwner {
			hint = "在下方候选能力卡点「受控上线（owner）」，再点一次「确认上线」；上线后只做影子/后验校验，不改源端。"
		}
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 已通过回放，等待 owner 受控上线", cosLearningCapTitle(cand)),
			Hint: hint,
		}
	case "draft":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 尚未历史回放", cosLearningCapTitle(cand)),
			Hint: "在候选能力卡点「历史回放」，门禁通过后才可受控上线。",
		}
	case "eval_failed":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 回放未通过门禁", cosLearningCapTitle(cand)),
			Hint: "先看候选卡上的门禁失败项，补充或修正测试案例后重新生成候选/回放。",
		}
	case "rejected":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 已被驳回", cosLearningCapTitle(cand)),
			Hint: "调整案例或特征后重新生成候选。",
		}
	default:
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 当前状态：%s", cosLearningCapTitle(cand), orDash(cand.StatusLabel)),
			Hint: "按下方候选能力卡继续处理。",
		}
	}
}

// cosLearningReadonlyGuidance 只读账号只看到当前状态与“请转 owner/运营”，
// 不出现确认/生成/回放/上线等按钮名，避免看起来像自己能操作。
func cosLearningReadonlyGuidance(ov *cosLearningOverview) cosLearningGuidance {
	s := ov.Summary
	if s.CasesCaptured > 0 {
		return cosLearningGuidance{
			Step: fmt.Sprintf("还有 %d 条学习案例待确认", s.CasesCaptured),
			Hint: "当前账号只读；请 owner/运营在下方「待审案例」处理。",
		}
	}
	if s.ActiveCapability != nil {
		return cosLearningGuidance{
			Step: fmt.Sprintf("已上线 %s，下一轮 AI 研判会按它做后验校验", cosLearningCapTitle(s.ActiveCapability)),
			Hint: "当前账号只读；已上线能力只做本地后验校验，源端仍由人工处理。",
		}
	}
	if s.EvalCasesTotal > 0 && s.CapabilitiesTotal == 0 {
		return cosLearningGuidance{
			Step: "已有测试案例，等待 owner/运营继续处理",
			Hint: "当前账号只读；请 owner/运营在下方继续。",
		}
	}
	var cand *cosLearningCapability
	if s.LatestCandidate != nil {
		cand = s.LatestCandidate
	} else if len(ov.Capabilities) > 0 {
		cand = &ov.Capabilities[0]
	}
	if cand == nil {
		if s.CasesTotal == 0 {
			return cosLearningGuidance{
				Step: "暂无学习案例",
				Hint: "当前账号只读；待产生人工判断后再由 owner/运营处理。",
			}
		}
		return cosLearningGuidance{
			Step: "已有案例，等待 owner/运营确认测试案例",
			Hint: "当前账号只读；请 owner/运营在下方处理。",
		}
	}
	switch cand.Status {
	case "eval_passed":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 已通过回放，等待 owner 上线", cosLearningCapTitle(cand)),
			Hint: "当前账号只读；需 owner 完成上线。",
		}
	case "draft":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 尚未回放", cosLearningCapTitle(cand)),
			Hint: "当前账号只读；请 owner/运营继续。",
		}
	case "eval_failed":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 回放未通过门禁", cosLearningCapTitle(cand)),
			Hint: "当前账号只读；请 owner/运营继续。",
		}
	case "rejected":
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 已被驳回", cosLearningCapTitle(cand)),
			Hint: "当前账号只读；请 owner/运营继续。",
		}
	default:
		return cosLearningGuidance{
			Step: fmt.Sprintf("候选 %s 当前状态：%s", cosLearningCapTitle(cand), orDash(cand.StatusLabel)),
			Hint: "当前账号只读；请 owner/运营继续。",
		}
	}
}

// cosLearningTrialCase 取某场景的第一个测试案例做试算输入；没有测试集回 nil
// （视图据此显示「无测试集，不能试算」，不发请求）。
func cosLearningTrialCase(ov *cosLearningOverview, scopeKey string) *cosLearningEvalCase {
	if ov == nil {
		return nil
	}
	for i := range ov.EvalCases {
		if ov.EvalCases[i].Scope == scopeKey {
			return &ov.EvalCases[i]
		}
	}
	return nil
}

// cosLearningFeaturesText 把特征按 key 排序后转成中文摘要（不出现 k=v；原 JSON 放技术详情）。
func cosLearningFeaturesText(fs map[string]any) string {
	return cosHumanLearningFeaturesText(fs)
}

// cosLearningDecisionLabel 试算判断中文（decision_label 优先，否则按 decision code 映射）。
func cosLearningDecisionLabel(label, decision string) string {
	if l := strings.TrimSpace(label); l != "" && cosHumanHasHan(l) {
		return l
	}
	switch strings.ToLower(strings.TrimSpace(decision)) {
	case "approve", "approved":
		return "批准"
	case "reject", "rejected":
		return "驳回"
	case "manual":
		return "转人工"
	}
	if t := cosHumanTerm(decision); t != "" {
		return t
	}
	return "转人工"
}

// cosLearningReasonText 试算理由/说明 → 中文（能力标识用中文名，原文进技术详情）。
func cosLearningReasonText(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	names := make([]string, 0, len(cosHumanCapabilityNameDict))
	for name := range cosHumanCapabilityNameDict {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, name := range names {
		t = strings.ReplaceAll(t, name, cosHumanCapabilityNameDict[name])
	}
	t = cosLearningAtVersionRe.ReplaceAllString(t, " $1 版")
	t = cosHumanDecisionText(t)
	return strings.TrimSpace(t)
}

var cosLearningAtVersionRe = regexp.MustCompile(`@([0-9][0-9A-Za-z_.-]*)`)

// ---- 分区状态（包级单例；不动 cosPanel）----

type cosLearningTrial struct {
	Scope      string // 试算的场景 key
	ScopeLabel string
	Features   map[string]any // 发出去的原始特征（回显用）
	Running    bool
	Err        string
	Result     *cosEvaluateResult
}

type coslearningState struct {
	tenant     string // 数据属于哪个租户（换租户/退出后据此重拉）
	scope      string // 选中的学习场景（空=后端默认；Agent 改进跳转带 agent_improvement）
	loading    bool
	fetching   bool // 渲染线程同步置位，防重复起 goroutine
	gen        int  // 请求代数：切场景/切租户时旧响应不回写
	err        string
	data       *cosLearningOverview
	trial      *cosLearningTrial // 最近一次只读试算（null=还没试算）
	busy       bool
	actionMsg  string
	actionErr  string
	note       string
	confirmCap string // 二次确认上线的能力 id
}

var coslearningSt *coslearningState

func coslearningGetState() *coslearningState {
	if coslearningSt == nil {
		coslearningSt = &coslearningState{}
	}
	return coslearningSt
}

// coslearningEnsure 进入分区/发现租户变了就拉一次（幂等）。
func (a *App) coslearningEnsure(s *cosPanel) {
	st := coslearningGetState()
	if st.fetching || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.data != nil && st.err == "" && st.tenant == cur {
		return
	}
	a.coslearningFetch(s)
}

// coslearningFetch 拉 overview 写进单例（分区内「刷新」与换租户重拉共用）。
func (a *App) coslearningFetch(s *cosPanel) {
	st := coslearningGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != "" && st.tenant != cur {
		st.scope = ""
	}
	scope := st.scope
	st.gen++
	gen := st.gen
	// fetching 在渲染线程同步置位（content 渲染中调用本函数），清除走 cosMutateState；
	// gen 保证旧请求（例如刚切 scope）回来时不覆盖新场景的数据。
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		ov, err := cosFetchRetry2(func() (*cosLearningOverview, error) { return s.client.cosLearningOverview(scope) })
		if err != nil && a.cosAuthGone(s, err) {
			return // 阶段三：401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			if st.gen != gen {
				return // 已被更新的场景/租户请求取代
			}
			st.fetching, st.loading, st.tenant = false, false, cur
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err, st.trial = ov, "", nil // 换租户/刷新后旧试算不作数
		})
	}()
}

// cosLearningSetScope 切换学习场景：只读 overview 重新拉该场景的案例/能力/影子，
// 旧试算与二次确认状态一并作废；不发任何写请求。
func (a *App) cosLearningSetScope(s *cosPanel, scope string) {
	st := coslearningGetState()
	scope = strings.TrimSpace(scope)
	if st.scope == scope && st.data != nil && st.err == "" && !st.fetching {
		return
	}
	st.scope = scope
	st.trial = nil
	st.confirmCap = ""
	st.actionMsg, st.actionErr = "", ""
	st.data, st.err = nil, ""
	a.coslearningFetch(s)
}

// cosLearningOpenScope 从 Agent 改进等页面直达「分析 → 学习闭环」，并选中指定场景，
// 让 owner 能继续看案例、确认测试集、生成/回放/受控上线（仍走学习闭环页原有角色闸）。
func (a *App) cosLearningOpenScope(s *cosPanel, scope string) {
	st := coslearningGetState()
	scope = strings.TrimSpace(scope)
	cur, _ := s.client.tenantInfo()
	st.scope = scope
	st.tenant = cur
	st.trial = nil
	st.confirmCap = ""
	st.actionMsg, st.actionErr = "", ""
	st.data, st.err = nil, ""
	a.cosEnterSection(s, cosSecAnalysis)
	ia := cosIAGetState()
	cosIASyncTenant(ia, s)
	ia.analysisTab = "learning"
	a.coslearningFetch(s)
}

// coslearningTrialRun 对某场景发只读试算：输入固定取该场景 eval_cases[0].features。
// 没有测试案例就不发请求，只如实写「无测试集，不能试算」。
func (a *App) coslearningTrialRun(s *cosPanel, sc cosLearningScope, evalCase *cosLearningEvalCase) {
	st := coslearningGetState()
	if st.trial != nil && st.trial.Running {
		return
	}
	st.trial = &cosLearningTrial{
		Scope: sc.Key, ScopeLabel: sc.Label, Running: true,
	}
	if evalCase == nil || len(evalCase.Features) == 0 {
		st.trial.Err = cosLearningNoEvalCase
		return
	}
	st.trial.Features = evalCase.Features
	go func() {
		res, err := s.client.cosLearningEvaluate(sc.Key, evalCase.Features)
		a.cosMutateState(s, func() {
			if st.trial == nil || st.trial.Scope != sc.Key {
				return // 期间被刷新/换租户清掉了
			}
			st.trial.Running = false
			if err != nil {
				st.trial.Err, st.trial.Result = err.Error(), nil
				return
			}
			st.trial.Err, st.trial.Result = "", res
		})
	}()
}

// cosLearningAction 学习闭环操作统一入口：调既有后端端点，完成后刷新 overview 回读；
// 仅 owner/ops 的按钮会画出来，owner-only 的 rollout 仍由后端 require_owner 兜底。
func (a *App) cosLearningAction(s *cosPanel, actionName, path string, body any, successMsg string) {
	st := coslearningGetState()
	if st.busy || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.busy, st.actionMsg, st.actionErr = true, "", ""
	client := s.client
	go func() {
		_, err := client.cosLearningPost(actionName, path, body)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.busy = false
			st.confirmCap = ""
			if err != nil {
				st.actionErr = err.Error()
				return
			}
			st.actionMsg = successMsg
			st.note = ""
		})
		if err == nil {
			a.coslearningFetch(s)
		}
	}()
}

func (a *App) cosLearningSync(s *cosPanel) {
	a.cosLearningAction(s, "同步学习案例", "/cases/sync", nil,
		"已同步：已决定审批已捕获为学习案例（同一审批幂等，不会重复）。")
}

func (a *App) cosLearningGenerate(s *cosPanel, scope string) {
	if strings.TrimSpace(scope) == "" {
		scope = coslearningGetState().data.Scope
	}
	a.cosLearningAction(s, "生成候选能力", "/capabilities/generate?scope="+url.QueryEscape(scope), nil,
		"已从已确认测试案例生成候选能力（草案/历史回放不会自动上线）。")
}

func (a *App) cosLearningReview(s *cosPanel, caseID, action string) {
	st := coslearningGetState()
	msg := "案例已确认转测试案例；调度下次会自动生成首版候选并回放（不自动上线）。"
	if action == "exclude" {
		msg = "案例已忽略，不进入测试集。"
	}
	a.cosLearningAction(s, "审核学习案例", "/cases/"+url.PathEscape(caseID)+"/review",
		map[string]any{"action": action, "note": strings.TrimSpace(st.note)},
		msg)
}

func (a *App) cosLearningReplay(s *cosPanel, capID string) {
	a.cosLearningAction(s, "历史回放", "/capabilities/"+url.PathEscape(capID)+"/replay", nil,
		"已完成历史回放；门禁结果见能力卡，通过后仍需 owner 受控上线。")
}

func (a *App) cosLearningRollout(s *cosPanel, capID, decision string) {
	a.cosLearningAction(s, "受控上线", "/capabilities/"+url.PathEscape(capID)+"/rollout",
		map[string]any{"decision": decision, "note": strings.TrimSpace(coslearningGetState().note)},
		"已提交受控操作；能力上线只产生影子判断，不改审批状态、不写源端。")
}

// ---- 视图 ----

// coslearningContent 学习闭环分区：错误+重试 / 加载 / 空态 / hero+scope 列表+试算。
func (a *App) coslearningContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := coslearningGetState()
	cur, _ := s.client.tenantInfo()
	// 换租户/退出后不拿旧租户的账当新的看：租户不一致就重拉。
	if !st.fetching && !st.loading && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.coslearningFetch(s)
	}
	if st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("learning-retry")).Shrink(0).OnClick(func() { a.coslearningFetch(s) })
			})
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	ov := st.data
	// 平台级端点：非盛包租户也是 200 空壳 → 空态如实说没数据（没有换租户引导分支）。
	if len(ov.Scopes) == 0 {
		ui.Column(c).FillWidth().Shrink(0).Padding(12, 12, 0, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "更新于 "+cosalertsTime(ov.GeneratedAt)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MaxLines(1)
		})
		cosEmptyLine(c, p, cosLearningEmptyText)
		return
	}
	ui.Column(c.Key("cos-learning")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "学到的规矩与影子一致率（点场景卡做只读试算）").
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 0, 4, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("学习场景 %d 个 · 案例 %d · 更新于 %s",
				len(ov.Scopes), ov.Summary.CasesTotal, cosalertsTime(ov.GeneratedAt))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		// 场景切换：只改 overview 的 scope 选择（看该场景案例/候选/能力），不发写请求。
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(0, 12, 4, 12).Children(func() {
			for i := range ov.Scopes {
				sc := ov.Scopes[i]
				label := cosHumanLearningScopeTitle(sc.Label)
				if sc.CasesTotal > 0 {
					label += " · " + itoa(sc.CasesTotal)
				}
				cosOrcaChip(c, s, p, s.key("learning-scope-chip-"+sc.Key), label, sc.Key == ov.Scope, func() {
					a.cosLearningSetScope(s, sc.Key)
				})
			}
		})
		_, _, role, _, platform := s.client.myIdentity()
		canOperate := s.client.cosCanOperate()
		isOwner := role == "owner" || platform
		if g := cosLearningNextGuidance(ov, isOwner, canOperate); strings.TrimSpace(g.Step) != "" {
			cosLearningGuidanceBox(c, p, g)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Padding(12).Children(func() {
				// 1. effect hero：影子一致率 + note（原始 JSON 默认收起）
				a.cosLearningCard(c, p, func() {
					ui.Text(c, cosLearningAgreementHead(ov)).FontSize(textBody).TextColor(p.Foreground)
					if note := strings.TrimSpace(ov.Effect.Note); note != "" {
						h := cosLearningReasonText(note)
						ui.Text(c, h).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(6, 0, 0, 0).MaxLines(4).Wrap()
						if h != note {
							cosHumanTechFoldWithLabel(c, p, "learning-note-raw", "查看技术详情", note)
						}
					}
					cosHumanTechFoldWithLabel(c, p, "learning-overview-raw", "查看技术详情", cosHumanJSON(ov))
				})
				if canOperate {
					a.cosLearningActionsCard(c, s, p, ov)
				}
				// 2. scope 列表卡（点行试算）
				a.cosLearningCard(c, p, func() {
					ui.Text(c, "学习场景（点一行做只读试算）").FontSize(textSm).TextColor(p.Foreground)
					for i := range ov.Scopes {
						sc := ov.Scopes[i]
						a.cosLearningScopeRow(c, s, p, sc, i)
					}
					cosHumanTechFoldWithLabel(c, p, "learning-scopes-raw", "查看技术详情", cosHumanJSON(ov.Scopes))
				})
				if canOperate {
					a.cosLearningCasesCard(c, s, p, ov)
					a.cosLearningCapabilitiesCard(c, s, p, ov, isOwner)
				}
				// 3. 试算结果
				if tr := st.trial; tr != nil {
					a.cosLearningTrialCard(c, p, tr)
				}
				// 4. 口径说明（后端 caveats 原样，不改写）
				if len(ov.Caveats) > 0 {
					a.cosLearningCard(c, p, func() {
						ui.Text(c, fmt.Sprintf("学习口径说明 %d 条", len(ov.Caveats))).FontSize(textSm).TextColor(p.Foreground)
						for i, cv := range ov.Caveats {
							ui.Text(c, fmt.Sprintf("%d. %s", i+1, cosHumanDecisionText(cv))).
								FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
					})
				}
			})
		})
	})
}

// cosLearningGuidanceBox 下一步指引条（只读；动作仍由下方原有按钮触发）。
func cosLearningGuidanceBox(c *ui.Context, p *theme.Palette, g cosLearningGuidance) {
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 12, 4, 12).Padding(6, 8).Radius(radiusSm).
		Border(1, p.Border).Background(p.Muted.Alpha(0.18)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "下一步").FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0)
			ui.Text(c, g.Step).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
		if hint := strings.TrimSpace(g.Hint); hint != "" {
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
	})
}

// cosLearningScopeRow 一个场景一张小卡（运营 IA：场景名 + 案例数/转测试集/影子数
// 小徽标一行；点卡做只读试算）。mygo 有状态控件：Key 构造前 Context.Key 设。
func (a *App) cosLearningScopeRow(c *ui.Context, s *cosPanel, p *theme.Palette, sc cosLearningScope, idx int) {
	rowKey := fmt.Sprintf("learning-scope-%d-%s", idx, sc.Key)
	b := ui.ButtonBase(c.Key(s.key(rowKey))).FillWidth().Shrink(0).Radius(radiusSm).
		Border(1, p.Border).Padding(8).AlignItems(ui.Start).Margin(0, 0, 6, 0)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosHumanLearningScopeTitle(sc.Label)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				// 小徽标：案例数 / 转测试集 / 影子（数值为 0 时也如实标 0，不隐藏——数字口径）
				g2Badge(c, fmt.Sprintf("案例 %d", sc.CasesTotal), p.MutedForeground, ui.Color{}, p.Border)
				g2Badge(c, fmt.Sprintf("转测试 %d", sc.EvalCasesTotal), p.MutedForeground, ui.Color{}, p.Border)
				g2Badge(c, fmt.Sprintf("影子 %d", sc.ShadowDecisionsTotal), p.MutedForeground, ui.Color{}, p.Border)
			})
			ui.Text(c, cosLearningScopeLine(sc)).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		a.coslearningTrialRun(s, sc, cosLearningTrialCase(coslearningGetState().data, sc.Key))
	}
}

// cosLearningActionsCard 学习闭环的受控操作区（仅 owner/ops 渲染；后端仍有角色闸）。
func (a *App) cosLearningActionsCard(c *ui.Context, s *cosPanel, p *theme.Palette, ov *cosLearningOverview) {
	st := coslearningGetState()
	a.cosLearningCard(c, p, func() {
		ui.Text(c, "人工确认与受控上线（仅 owner/运营可操作；上线后仍只出影子判断）").
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		ui.Text(c, fmt.Sprintf("当前场景：%s", cosHumanLearningScopeTitle(ov.ScopeLabel))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			if mgBtn(c.Key(s.key("learning-sync")), p, btnOpt{
				V: btnOutline, Sm: true, Label: "同步学习案例", Disabled: st.busy,
			}).Shrink(0).Clicked() {
				a.cosLearningSync(s)
			}
			if mgBtn(c.Key(s.key("learning-generate")), p, btnOpt{
				V: btnOutline, Sm: true, Label: "生成候选能力", Disabled: st.busy,
			}).Shrink(0).Clicked() {
				a.cosLearningGenerate(s, ov.Scope)
			}
			if st.busy {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		ui.TextInput(c.Key(s.key("learning-note")), &st.note).FillWidth().Margin(6, 0, 0, 0).
			Placeholder("审核 / 上线备注（可选；仅随本次操作留审计，不外发）")
		if st.actionMsg != "" {
			ui.Text(c, st.actionMsg).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
		}
		if st.actionErr != "" {
			ui.Text(c, st.actionErr).FontSize(textXs).TextColor(p.Destructive).Margin(6, 0, 0, 0).Wrap()
		}
		ui.Text(c, "边界：确认/生成/回放/上线只写本地学习账与审计；确认测试案例后调度下次会自动生成首版候选并回放（已有候选不重复、不自动上线）；不自动执行写源端动作，不改变审批权限。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
	})
}

// cosLearningCasesCard 待审案例（captured）：确认→测试案例、忽略→不进测试集。
func (a *App) cosLearningCasesCard(c *ui.Context, s *cosPanel, p *theme.Palette, ov *cosLearningOverview) {
	st := coslearningGetState()
	captured := make([]cosLearningCase, 0)
	for _, cs := range ov.Cases {
		if cs.Status == "captured" {
			captured = append(captured, cs)
		}
	}
	if len(captured) == 0 {
		return
	}
	a.cosLearningCard(c, p, func() {
		ui.Text(c, fmt.Sprintf("待审案例 %d 条（确认→测试案例；忽略→不进测试集）", len(captured))).
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		for i, cs := range captured {
			if i >= 5 {
				ui.Text(c, fmt.Sprintf("…另有 %d 条；本页只列前 5 条", len(captured)-5)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				break
			}
			cs := cs
			ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("%s · 人工判断 %s",
					cosHumanLearningScopeTitle(cs.ScopeLabel), orDash(cs.HumanDecisionLabel))).
					FontSize(textSm).TextColor(p.Foreground).Wrap()
				reason := strings.TrimSpace(cs.HumanReason)
				if reason == "" {
					reason = strings.TrimSpace(cs.RequestReason)
				}
				if reason != "" {
					ui.Text(c, "依据："+cosHumanOrderMonitorText(reason)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					if mgBtn(c.Key(s.key("learning-case-confirm-"+cs.ID)), p, btnOpt{
						V: btnOutline, Sm: true, Label: "确认转测试案例", Disabled: st.busy,
					}).Shrink(0).Clicked() {
						a.cosLearningReview(s, cs.ID, "confirm")
					}
					if mgBtn(c.Key(s.key("learning-case-exclude-"+cs.ID)), p, btnOpt{
						V: btnOutline, Sm: true, Label: "忽略", Disabled: st.busy,
					}).Shrink(0).Clicked() {
						a.cosLearningReview(s, cs.ID, "exclude")
					}
				})
			})
		}
	})
}

// cosLearningCapabilitiesCard 能力版本：回放（owner/ops）与受控上线（仅 owner，二次确认）。
func (a *App) cosLearningCapabilitiesCard(c *ui.Context, s *cosPanel, p *theme.Palette, ov *cosLearningOverview, isOwner bool) {
	st := coslearningGetState()
	a.cosLearningCard(c, p, func() {
		ui.Text(c, "能力版本（回放通过后由 owner 受控上线；上线后仍只出影子判断）").
			FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		if len(ov.Capabilities) == 0 {
			ui.Text(c, "尚无能力候选；先确认测试案例，再生成候选/回放。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			return
		}
		for i, cap := range ov.Capabilities {
			if i >= 5 {
				break
			}
			cap := cap
			ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, fmt.Sprintf("%s %s 版 · %s", cosHumanCapabilityName(cap.Name),
						orDash(cap.Version), orDash(cap.StatusLabel))).
						FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
					if cap.Replay != nil && cap.Replay.History != nil {
						ui.Text(c, fmt.Sprintf("回放覆盖 %.1f%% · 一致 %.1f%%",
							cap.Replay.History.AutoCoveragePct, cap.Replay.History.AccuracyPct)).
							FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1).Ellipsis("…")
					}
				})
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					if cap.Status == "draft" || cap.Status == "eval_failed" || cap.Status == "eval_passed" {
						if mgBtn(c.Key(s.key("learning-replay-"+cap.ID)), p, btnOpt{
							V: btnOutline, Sm: true, Label: "历史回放", Disabled: st.busy,
						}).Shrink(0).Clicked() {
							a.cosLearningReplay(s, cap.ID)
						}
					}
					if isOwner && cap.Status == "eval_passed" {
						label := "受控上线（owner）"
						if st.confirmCap == cap.ID {
							label = "确认上线（再点一次）"
						}
						if mgBtn(c.Key(s.key("learning-rollout-"+cap.ID)), p, btnOpt{
							V: btnPrimary, Sm: true, Label: label, Disabled: st.busy,
						}).Shrink(0).Clicked() {
							if st.confirmCap != cap.ID {
								st.confirmCap = cap.ID
							} else {
								a.cosLearningRollout(s, cap.ID, "approve")
							}
						}
					}
					if cap.Status == "active" {
						ui.Text(c, "已受控上线（影子）").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
					}
				})
				if st.confirmCap == cap.ID && isOwner {
					ui.Text(c, "再次点击“确认上线”才会提交；上线后仍不自动改业务。").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
				}
			})
		}
	})
}

func (a *App) cosLearningTrialCard(c *ui.Context, p *theme.Palette, tr *cosLearningTrial) ui.Element {
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(func() {
		ui.Text(c, "只读试算 · "+cosHumanLearningScopeTitle(tr.ScopeLabel)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		if len(tr.Features) > 0 {
			ui.Text(c, "输入特征 "+cosLearningFeaturesText(tr.Features)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).MaxLines(3).Wrap()
			cosHumanTechFoldWithLabel(c, p, "learning-feat-raw", "查看技术详情", cosHumanJSON(tr.Features))
		}
		if tr.Running {
			ui.Text(c, "试算中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
			return
		}
		if tr.Err != "" {
			cosHumanErrorBlock(c, p, "learning-trial-err", tr.Err)
			return
		}
		r := tr.Result
		if r == nil {
			return
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "判断 "+cosLearningDecisionLabel(r.DecisionLabel, r.Decision)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
			// 能力可空（如场景没有生效能力），空了不编版本号。
			if r.Capability != nil {
				g2Badge(c, cosHumanCapabilityName(r.Capability.Name)+" "+r.Capability.Version+" 版", cosIndGreen(p), ui.Color{}, p.Border)
			}
		})
		if sig := strings.TrimSpace(cosHumanOrderMonitorText(r.SignatureLabel)); sig != "" {
			ui.Text(c, "命中情形 "+sig).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
		if mr := r.MatchedRule; mr != nil {
			ui.Text(c, fmt.Sprintf("命中规则 %s（%s，样本 %d）",
				cosHumanOrderMonitorText(mr.SignatureLabel), cosHumanOrderMonitorText(mr.ThenLabel), mr.Support)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, "未命中任何规则 → 转人工").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		if reason := cosLearningReasonText(r.Reason); reason != "" {
			ui.Text(c, reason).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		// 只读证据：影子判断、不动审批状态、不写源端
		ui.Text(c, fmt.Sprintf("影子判断：%s · 自动执行：%s（试算只读，不改审批状态、不写源端）",
			cosHumanBool(r.Shadow), cosHumanBool(r.AutoHandled))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		cosHumanTechFoldWithLabel(c, p, "learning-trial-raw", "查看技术详情", cosHumanJSON(r))
	})
	return card
}

func (a *App) cosLearningCard(c *ui.Context, p *theme.Palette, children func()) ui.Element {
	if cosWBEmbeddedModule {
		card := ui.Column(c).FillWidth().Padding(4, 0, 7, 0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.45))
		card.Margin(0, 0, 8, 0)
		card.Children(children)
		return card
	}
	card := cvCard(c, p)
	card.Margin(0, 0, 8, 0)
	card.Children(children)
	return card
}
