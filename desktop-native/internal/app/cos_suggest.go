package app

// COS「建议调整」规则提案入口（2026-12-28 派单 A·创始人「先客户端的做了，web 端保持现状」）：
// 报警分区规则卡（R 号）右下 + 今日运营「规则卡点」行 → 小文字钮「建议调整」→ 就地
// 小表单（① 为什么 ② 改成什么）→ 提交建议 → 生成待审批（批准前不改规则）。
//
// 真值（读码 core/app/api/rules.py + services/rules.py + services/shengbao_rule_proposals.py +
// core/app/api/app_plugins.py 复核 2026-12-28；curl 实测 GET /rule-changes 两租户均 0 条）：
//
//  1) POST /v1/tenants/{t}/rule-changes  body RuleChangeIn{kind, after, reason}：
//     kind 合法值 = policy | trigger | rule_set（非法 → 422 INVALID_RULE_KIND），各必填：
//       · policy   → after 需 agent_id + action
//       · rule_set → after 需 kind ∈ billing|pricing|cost|revenue_share + code
//       · trigger  → after 需 event_type + role + task_type
//     → 生成 Approval（rule.change / rule_set.* 系列），批准才生效。
//     ⚠️ R1–R11 是盛包 waylink 插件的 rule_settings（id=R1..R11；可改 enabled/owner/
//     owner_user_id/threshold_days[仅 R3/R4/R7]/workflow_id）——不属于上面任何 kind：
//     盛包租户 GET /rule-sets 实测 count=0，硬塞 rule-changes 只会 422/语义错。
//     所以 R 卡「建议调整」走对口的既有提案端点 ↓（不新造端点，仍走审批线）。
//  2) POST /v1/tenants/{t}/app-plugins/shengbao-waylink/alerts/rules/proposals
//     body ShengbaoRuleProposalIn{rules:[{id, enabled?, owner?, owner_user_id?,
//     threshold_days?, workflow_id?}], reason(1..500 必填), evidence[]}
//     → {ok, approval_id, status:"pending", title, summary, changes[], message,
//        idempotent_replay}；空 reason → 422 INVALID_RULE_PROPOSAL；没变化 → 422
//        RULE_PROPOSAL_NO_CHANGES；只建 pending Approval（shengbao.rule_settings），
//        批准前不改任何规则。
//
// 红线：不改规则本身（只提案）；不新造端点；不猜 422。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosRuleThresholdRules 允许改 threshold_days 的规则（shengbao_alerts.rule_settings_view
// 注释：天数阈值仅 R3/R4/R7；其余可改负责人）。
var cosRuleThresholdRules = map[string]bool{"R3": true, "R4": true, "R7": true}

// cosSuggestScope 一条规则（scope=分区+规则号）的建议表单状态。Go 不能取 map 元素地址，
// 所以按 scope 存结构体指针（TextInput 绑 &sc.reason / &sc.after）。
type cosSuggestScope struct {
	open   bool
	reason string
	after  string
	busy   bool
	err    string
	res    *cosRuleProposalResult
}

type cosSuggestState struct {
	m map[string]*cosSuggestScope
}

var cosSuggestSt *cosSuggestState

func cosSuggestGet() *cosSuggestState {
	if cosSuggestSt == nil {
		cosSuggestSt = &cosSuggestState{m: map[string]*cosSuggestScope{}}
	}
	return cosSuggestSt
}

func (st *cosSuggestState) scope(key string) *cosSuggestScope {
	sc := st.m[key]
	if sc == nil {
		sc = &cosSuggestScope{}
		st.m[key] = sc
	}
	return sc
}

type cosRuleProposalResult struct {
	OK               bool   `json:"ok"`
	ApprovalID       string `json:"approval_id"`
	Status           string `json:"status"`
	Title            string `json:"title"`
	Summary          string `json:"summary"`
	Message          string `json:"message"`
	IdempotentReplay bool   `json:"idempotent_replay"`
}

// cosRuleSuggestionRule 「改成什么」文本 → 规则提案 rule 对象（纯函数，测试靶）：
//
//	· 纯数字 → threshold_days（仅 R3/R4/R7，1..365）；
//	· 其余文本 → owner（去掉「负责人：」前缀，≤60 字）。
func cosRuleSuggestionRule(ruleID, text string) (map[string]any, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, fmt.Errorf("请填「改成什么」（阈值天数如 30，或负责人姓名）")
	}
	if isAllDigits(t) {
		if !cosRuleThresholdRules[ruleID] {
			return nil, fmt.Errorf("%s 不能改阈值天数（仅 R3/R4/R7 可改天数阈值）——可填负责人姓名", ruleID)
		}
		n := 0
		for _, ch := range t {
			n = n*10 + int(ch-'0')
		}
		if n < 1 || n > 365 {
			return nil, fmt.Errorf("阈值天数要在 1..365 之间，收到 %d", n)
		}
		return map[string]any{"id": ruleID, "threshold_days": n}, nil
	}
	owner := t
	for _, p := range []string{"负责人：", "负责人:", "负责人 "} {
		owner = strings.TrimPrefix(owner, p)
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return nil, fmt.Errorf("请填负责人姓名")
	}
	if len([]rune(owner)) > 60 {
		return nil, fmt.Errorf("负责人最多 60 字")
	}
	return map[string]any{"id": ruleID, "owner": owner}, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// cosRuleProposalPayload 组装提案请求体（纯函数）：{rules:[rule], reason}。
func cosRuleProposalPayload(ruleID, afterText, reason string) (map[string]any, error) {
	r, err := cosRuleSuggestionRule(ruleID, afterText)
	if err != nil {
		return nil, err
	}
	rs := strings.TrimSpace(reason)
	if rs == "" {
		return nil, fmt.Errorf("请填「为什么」（提案理由必填）")
	}
	if len([]rune(rs)) > 500 {
		return nil, fmt.Errorf("理由最多 500 字")
	}
	return map[string]any{"rules": []map[string]any{r}, "reason": rs}, nil
}

// proposeRuleSettings POST 盛包规则参数提案（只建待批；批准前不改规则）。
func (c *cosClient) proposeRuleSettings(body map[string]any) (*cosRuleProposalResult, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	b, _ := json.Marshal(body)
	resp, err := c.do("POST", "/v1/tenants/"+tenant+"/app-plugins/"+cosAlertsPlugin+"/alerts/rules/proposals", b)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, cosIntentErr(resp.StatusCode, raw)
	}
	var out cosRuleProposalResult
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosSuggestSubmit 提交规则建议（人点按钮 → 只生成待审批）。
func (a *App) cosSuggestSubmit(s *cosPanel, scope, ruleID string) {
	st := cosSuggestGet()
	sc := st.scope(scope)
	if s.client != nil && !s.client.cosCanApprove() {
		sc.err = "当前账号角色（" + cosRoleLabel(s.client.role, false) + "）不能提交规则提案——仅所有者可提交"
		return
	}
	if sc.busy {
		return
	}
	body, err := cosRuleProposalPayload(ruleID, sc.after, sc.reason)
	if err != nil {
		sc.err = err.Error()
		return
	}
	c := s.client
	if c == nil {
		sc.err = "COS 客户端未就绪"
		return
	}
	sc.busy, sc.err, sc.res = true, "", nil
	go func() {
		res, e := c.proposeRuleSettings(body)
		a.cosMutateState(s, func() {
			sc.busy = false
			if e != nil {
				sc.err = e.Error()
				return
			}
			sc.res = res
			s.note = "已提交规则建议（待审批）" + res.ApprovalID // toast（右下）
		})
	}()
}

// cosSuggestBtn 行内「建议调整」小文字钮（报警规则卡右下 / 今日运营规则卡点行尾）。
func (a *App) cosSuggestBtn(c *ui.Context, s *cosPanel, p *theme.Palette, scope, ruleID, ruleTitle string) ui.Element {
	// 角色闸：非 owner 不显示「建议调整」（ops 只推进/催办/发消息；viewer 只读）。
	if s.client != nil && !s.client.cosCanApprove() {
		return ui.Row(c)
	}
	sc := cosSuggestGet().scope(scope)
	lbl := "建议调整"
	if sc.open {
		lbl = "收起"
	}
	b := ui.ButtonBase(c.Key(s.key("suggest-btn-" + scope))).Shrink(0).Label(lbl)
	b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
	if b.Clicked() {
		if sc.open {
			sc.open = false
		} else {
			// 不预填「改成什么」（2026-12-28 创始人截图：以前预填规则名「R1 同步
			// 状态异常（源端已无/过期）」，看着像已填好、提交又报「请填为什么」——
			// 让人以为流程断了）。空着 + 占位提示按规则给；ruleTitle 仅用于
			// 无障碍 Label，不进输入框（服务端无可读当前阈值端点，不编）。
			sc.open = true
			_ = ruleTitle
		}
	}
	return b
}

// cosSuggestForm 建议调整小表单（open 才画）：① 为什么 ② 改成什么 → 提交建议。
func (a *App) cosSuggestForm(c *ui.Context, s *cosPanel, p *theme.Palette, scope, ruleID string) {
	sc := cosSuggestGet().scope(scope)
	if !sc.open {
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
		Background(p.Muted.Alpha(0.35)).Children(func() {
		ui.Text(c, "① 为什么（理由必填）").FontSize(textXs).TextColor(p.MutedForeground)
		ui.TextInput(c.Key(s.key("suggest-reason-"+scope)), &sc.reason).FillWidth().
			Placeholder("例：超期口径太松，连续一周误报")
		hint2, ph2 := "② 改成什么（负责人姓名；本规则没有天数阈值）", "负责人姓名（如：运营履约）"
		if cosRuleThresholdRules[ruleID] {
			hint2, ph2 = "② 改成什么（阈值天数如 30；或负责人姓名）", "阈值天数（如 30）或 负责人姓名"
		}
		ui.Text(c, hint2).FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		ui.TextInput(c.Key(s.key("suggest-after-"+scope)), &sc.after).FillWidth().
			Placeholder(ph2)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			if sc.busy {
				ui.Spinner(c).FontSize(textXs)
				ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				goBtn := ui.PrimaryButton(c, "提交建议").Key(s.key("suggest-go-" + scope))
				goBtn.Shrink(0)
				if goBtn.Clicked() {
					a.cosSuggestSubmit(s, scope, ruleID)
				}
			}
			ui.Text(c, "提交只生成待审批（"+ruleID+"），批准前规则不变").FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		if e := sc.err; e != "" {
			ui.Text(c, cosHumanErrorText(e)).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		if res := sc.res; res != nil {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				g2Badge(c, "已提交建议", cosIndGreen(p), ui.Color{}, p.Border)
				ui.Text(c, orDash(res.ApprovalID)).FontSize(textXs).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1)
				if res.ApprovalID != "" {
					gb := ui.ButtonBase(c.Key(s.key("suggest-approval-" + scope))).Shrink(0).Label("去审批")
					gb.Children(func() { ui.Text(c, "去审批").FontSize(textXs).TextColor(p.Primary) })
					if gb.Clicked() {
						cosapprUI().selected = res.ApprovalID
						a.cosRefreshMain(s)
						a.cosEnterSection(s, cosSecApprovals)
					}
				}
			})
			if msg := strings.TrimSpace(res.Message); msg != "" {
				ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
	})
}
