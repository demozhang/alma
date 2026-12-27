package app

// COS「AI 诊断」（运营问题处理 × Alma Agent 融合·最高优先，2026-12-28 派单）：
// 每张问题卡（待办/审批）右下一个小文字钮「诊断」——带对象的一次诊断，不是聊天
// 入口：点击→复用底部常驻对话框 + COS 助手 bot（cosAsk 的每分区线程）自动带入该卡
// 上下文提问 → 回复解析成卡上一行诊断结论：「诊断：建议批准 · 依据：…」
// +[采纳][看依据]；状态徽标：未诊断 / 诊断中… / 已诊断·建议 X；失败红字+重试。
//
// 红线：Agent 永远只是建议——「采纳」调既有动作 handler（cosDecide /
// cosInboxDoAction），两步确认照旧，写动作永远是人点的。不新造 API。
// 解析稳健：模型不按「建议：/依据：」格式回 → 原文首行摘要兜底，不编「建议」二字。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosDiagTimeout 一次诊断等的上限（设计文档：诊断要快；SOUL 纪律 30 秒给结论）。
const cosDiagTimeout = 90 * time.Second

// cosDiagState 诊断状态（包级单例）。key = 卡片键（如 "ap-"+id / "todo-"+refID）。
type cosDiagState struct {
	status   map[string]string // "" 未诊断 | "running" | "done" | "error"
	verdict  map[string]string // 建议 X（已去掉「建议」前缀的 X；空=模型没给格式）
	evidence map[string]string // 依据一句话
	full     map[string]string // 完整回复（看依据展开用）
	err      map[string]string
	open     map[string]bool // 看依据展开态
}

var cosDiagSt *cosDiagState

func cosDiagGet() *cosDiagState {
	if cosDiagSt == nil {
		cosDiagSt = &cosDiagState{
			status: map[string]string{}, verdict: map[string]string{},
			evidence: map[string]string{}, full: map[string]string{},
			err: map[string]string{}, open: map[string]bool{},
		}
	}
	return cosDiagSt
}

// cosDiagStart 点卡片「诊断」：设 running，复用底部常驻对话框线程（cosAskOpenFor
// 自带建线程/发送/乐观气泡），起 watch 等回复。
func (a *App) cosDiagStart(s *cosPanel, section, key, prompt string) {
	d := cosDiagGet()
	if d.status[key] == "running" {
		return
	}
	d.status[key], d.err[key] = "running", ""
	d.verdict[key], d.evidence[key], d.full[key] = "", "", ""
	a.cosAskOpenFor(s, section, prompt) // 复用 cos_agent.go 的线程+发送（带上下文提问）
	go a.cosDiagWatch(s, section, key, prompt)
}

// cosDiagWatch 等回复：轮询同一线程（不依赖抽屉开着——用户关了抽屉诊断照样落卡）。
func (a *App) cosDiagWatch(s *cosPanel, section, key, prompt string) {
	c := a.client
	if c == nil {
		a.cosMutateState(s, func() {
			d := cosDiagGet()
			d.status[key], d.err[key] = "error", "Alma 服务未就绪"
		})
		return
	}
	deadline := time.Now().Add(cosDiagTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(cosAskPollInterval)
		tid := cosAskGet().thr[section]
		if tid == "" {
			continue // 线程还在异步创建中
		}
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
		twm, err := c.Thread(ctx, tid)
		cancel()
		if err != nil {
			continue
		}
		if reply, ok := cosDiagFindReply(twm.Messages, prompt); ok {
			v, ev := cosDiagParse(reply)
			a.cosMutateState(s, func() {
				d := cosDiagGet()
				d.status[key], d.verdict[key], d.evidence[key], d.full[key] = "done", v, ev, reply
			})
			return
		}
	}
	a.cosMutateState(s, func() {
		d := cosDiagGet()
		if d.status[key] == "running" {
			d.status[key], d.err[key] = "error", "诊断超时（90 秒无结论）"
		}
	})
}

// cosDiagFindReply 在线程消息里找「我们那条提问之后的第一条助手正文」。
// 纯函数，测试靶。
func cosDiagFindReply(msgs []api.Message, prompt string) (string, bool) {
	want := strings.TrimSpace(prompt)
	idx := -1
	for i, m := range msgs {
		if m.Message.Role == "user" && strings.TrimSpace(cosAskTextOf(m)) == want {
			idx = i
		}
	}
	if idx < 0 {
		return "", false
	}
	for i := idx + 1; i < len(msgs); i++ {
		if msgs[i].Message.Role == "assistant" {
			if txt := strings.TrimSpace(cosAskTextOf(msgs[i])); txt != "" {
				return txt, true
			}
		}
	}
	return "", false
}

// cosDiagParse 解析诊断回复（稳健）：行首「建议：X」「依据：Y」（容忍 markdown 粗体/
// 列表符）；没有格式就原文首行摘要兜底，不编「建议」。
func cosDiagParse(reply string) (verdict, evidence string) {
	var first, verdictLine string
	for _, ln := range strings.Split(reply, "\n") {
		t := strings.TrimSpace(strings.ReplaceAll(ln, "**", ""))
		t = strings.TrimLeft(t, "*#>-–—•· \t")
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if first == "" {
			first = t
		}
		if verdict == "" && strings.HasPrefix(t, "建议") && verdictLine == "" {
			rest := strings.TrimLeft(strings.TrimPrefix(t, "建议"), "：: ")
			if rest != "" {
				verdict, verdictLine = cosDiagClip(rest, 40), t
				continue
			}
		}
		if evidence == "" {
			for _, p := range []string{"依据", "理由", "根据"} {
				if strings.HasPrefix(t, p) {
					rest := strings.TrimLeft(strings.TrimPrefix(t, p), "：: ")
					if rest != "" {
						evidence = cosDiagClip(rest, 120)
					}
					break
				}
			}
		}
	}
	if verdict == "" {
		// 没按格式回：原文首行兜底（不编「建议」）。
		return "", cosDiagClip(first, 120)
	}
	if evidence == "" {
		// 有建议没依据行：取首行非建议行的文字（没有就空）。
		if first != verdictLine {
			evidence = cosDiagClip(first, 120)
		}
	}
	return verdict, evidence
}

// cosDiagClip 按 rune 截断加省略号。
func cosDiagClip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// cosDiagBucket 诊断结论分组（② AI 分诊条的计数桶）：
// auto=可直接批（建议明确：批准/驳回/验收…）；check=需核对；judge=要你判断；""=未诊断。
func cosDiagBucket(status, verdict string) string {
	if status != "done" {
		return ""
	}
	switch {
	case strings.Contains(verdict, "批准") || strings.Contains(verdict, "驳回") ||
		strings.Contains(verdict, "验收") || strings.Contains(verdict, "通过") ||
		strings.Contains(verdict, "同意"):
		return "auto"
	case strings.Contains(verdict, "核对") || strings.Contains(verdict, "核实") ||
		strings.Contains(verdict, "查") || strings.Contains(verdict, "补") || strings.Contains(verdict, "催"):
		return "check"
	}
	return "judge"
}

// cosDiagBtn 未诊断时的小文字钮「诊断」（区别于已删的全局「问助手」：带对象诊断）。
func (a *App) cosDiagBtn(c *ui.Context, s *cosPanel, p *theme.Palette, section, key, prompt string) ui.Element {
	b := ui.ButtonBase(c.Key(s.key("diag-" + key))).Shrink(0).Label("诊断")
	b.Children(func() {
		ui.Text(c, "诊断").FontSize(textXs).TextColor(p.MutedForeground)
	})
	if b.Clicked() {
		a.cosDiagStart(s, section, key, prompt)
	}
	return b
}

// cosDiagLine 卡片上的诊断行（已诊断/进行中/失败时渲染并返回 true；未诊断 false，
// 由调用方决定把「诊断」钮放哪——hover 出或常显）。
// accept 非 nil 且 verdict 非空时给「采纳」（两步确认后调 accept，写动作永远人点）。
// acceptLabel 是确认语里的动作名（批准/验收/…）。
func (a *App) cosDiagLine(c *ui.Context, s *cosPanel, p *theme.Palette, section, key, prompt, acceptLabel string, accept func()) bool {
	d := cosDiagGet()
	switch d.status[key] {
	case "running":
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(4, 0, 0, 0).Children(func() {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "诊断中…").FontSize(textXs).TextColor(p.MutedForeground)
		})
		return true
	case "error":
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "诊断失败："+d.err[key]).FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).MaxLines(1)
			retry := ui.ButtonBase(c.Key(s.key("diag-retry-" + key))).Shrink(0).Label("重试")
			retry.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.MutedForeground) })
			if retry.Clicked() {
				a.cosDiagStart(s, section, key, prompt)
			}
		})
		return true
	case "done":
		// 诊断：建议 X · 依据：…
		line := "诊断："
		if d.verdict[key] != "" {
			line += "建议" + d.verdict[key]
			if d.evidence[key] != "" {
				line += " · 依据：" + d.evidence[key]
			}
		} else {
			line += d.evidence[key] // 没格式：原文摘要兜底（不编「建议」）
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			// 结论色：建议类=绿（一致），其余灰。
			ink := p.MutedForeground
			if d.verdict[key] != "" {
				ink = p.Foreground
			}
			// 结论行过长截断：首行 + 省略号（看依据展开全文已有）。
			ui.Text(c, firstLine(line)).FontSize(textXs).TextColor(ink).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…")
		})
		// 操作行：采纳（两步确认）· 看依据（展开该卡诊断对话全文）· 重新诊断
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			confirmKey := "diag-ok-" + key
			// 采纳只在诊断结论是具体可执行动作时出；需核对/要你判断/信息不足 → 不出
			// （语义：没有可执行动作就没有可采纳的）。
			if accept != nil && d.verdict[key] != "" && cosDiagActionable(d.verdict[key]) {
				if cosapprUI().expanded[confirmKey] {
					lbl := acceptLabel
					if lbl == "" {
						lbl = "建议"
					}
					ui.PrimaryButton(c, "确认"+lbl).Key(s.key(confirmKey + "-go")).Shrink(0).OnClick(func() {
						delete(cosapprUI().expanded, confirmKey)
						accept()
					})
					cancel := ui.ButtonBase(c.Key(s.key(confirmKey + "-no"))).Shrink(0).Label("取消")
					cancel.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
					if cancel.Clicked() {
						delete(cosapprUI().expanded, confirmKey)
					}
				} else {
					acc := ui.ButtonBase(c.Key(s.key("diag-accept-" + key))).Shrink(0).Label("采纳")
					acc.Children(func() { ui.Text(c, "采纳").FontSize(textXs).TextColor(p.Primary) })
					if acc.Clicked() {
						cosapprUI().expanded[confirmKey] = true // 第一步：进入确认态（Agent 只是建议）
					}
				}
			}
			lbl := "看依据"
			if d.open[key] {
				lbl = "收起依据"
			}
			basis := ui.ButtonBase(c.Key(s.key("diag-basis-" + key))).Shrink(0).Label(lbl)
			basis.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
			if basis.Clicked() {
				d.open[key] = !d.open[key]
			}
			again := ui.ButtonBase(c.Key(s.key("diag-again-" + key))).Shrink(0).Label("重新诊断")
			again.Children(func() { ui.Text(c, "重新诊断").FontSize(textXs).TextColor(p.MutedForeground) })
			if again.Clicked() {
				a.cosDiagStart(s, section, key, prompt)
			}
		})
		if d.open[key] {
			// 看依据 = 展开该卡的诊断对话全文（问答留痕）。
			ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8).Radius(radiusMd).
				Background(p.Muted.Alpha(0.35)).Children(func() {
				ui.Text(c, "问："+prompt).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
				ui.Text(c, "答："+d.full[key]).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			})
		}
		return true
	}
	return false
}

// ---- 诊断提问（带对象上下文；只拼内存数据，零新请求）----

// cosDiagPromptTodo 待办卡的诊断提问：对象/桶/优先级/摘要/可用动作 + 两行格式要求。
func cosDiagPromptTodo(it cosInboxItem) string {
	lines := []string{
		"【AI 诊断】待办对象：" + it.Title,
		fmt.Sprintf("桶：%s · 优先级 %d · 已等 %s", cosTodoBucketLabel(it.Bucket), it.Priority, cosAgeLabel(it.AgeMinutes)),
	}
	if s := strings.TrimSpace(it.Summary); s != "" {
		lines = append(lines, "摘要："+cosDiagClip(s, 200))
	}
	var acts []string
	for _, act := range it.Actions {
		if act.Label != "" {
			acts = append(acts, act.Label)
		}
	}
	if len(acts) > 0 {
		lines = append(lines, "可用动作："+strings.Join(acts, " / "))
	}
	lines = append(lines, "请按两行给结论：第一行「建议：<批准|驳回|验收|返工|需核对…>」，第二行「依据：<一句话事实>」。不要执行任何操作，只给建议。")
	return strings.Join(lines, "\n")
}

// cosDiagPromptApproval 审批卡的诊断提问：action/摘要/风险/金额/过期/车牌。
func cosDiagPromptApproval(ap cosApproval) string {
	lines := []string{"【AI 诊断】审批对象：" + ap.Action}
	if d := strings.TrimSpace(ap.describe()); d != "" {
		lines = append(lines, "摘要："+cosDiagClip(d, 200))
	}
	if r := ap.risk(); r != "" {
		lines = append(lines, "风险："+riskLabel(r))
	}
	if cents := ap.amountCents(); cents > 0 {
		lines = append(lines, fmt.Sprintf("金额：¥%.2f", float64(cents)/100))
	}
	if p := cosApprPlateLine(ap); p != "" {
		lines = append(lines, "车牌："+p)
	}
	if ts := strings.TrimSpace(ap.ExpiresAt); ts != "" {
		lines = append(lines, "过期："+cosApprTime(ts))
	}
	// payload 关键明细（对账补漏：汇总 + 候选前 5 条——让诊断能判断重复/真实，而不是
	// 只看到「对账补漏，待确认」+ 金额就说信息不足）。
	if strings.Contains(ap.Action, "reconcile") || strings.Contains(ap.Action, "backfill") {
		if line := cosReconcileSummaryLine(ap); line != "" {
			lines = append(lines, "明细汇总："+line)
		}
		if cs, ok := ap.Payload["candidates"].([]any); ok && len(cs) > 0 {
			n := len(cs)
			show := n
			if show > 5 {
				show = 5
			}
			lines = append(lines, fmt.Sprintf("候选明细（共 %d 条，列前 %d 条）：", n, show))
			for i := 0; i < show; i++ {
				if m, ok := cs[i].(map[string]any); ok {
					lines = append(lines, "- "+cosReconcileCandLine(m))
				}
			}
		}
	}
	lines = append(lines, "请按两行给结论：第一行「建议：<批准|驳回|需核对…>」，第二行「依据：<一句话事实>」。不要执行任何操作，只给建议。")
	return strings.Join(lines, "\n")
}

// cosDiagActionable 诊断结论是否「具体可执行动作」——只有这类才显示「采纳」：
// 批准/驳回/验收/返工/同意/通过 → true；需核对/需人判断/信息不足（含 核对/核实/
// 判断/不足 等词，否定优先）或解析不出动作/空 → false（只留 看依据·重新诊断）。
// 纯函数，测试靶。
func cosDiagActionable(verdict string) bool {
	v := strings.TrimSpace(verdict)
	if v == "" {
		return false
	}
	for _, w := range []string{"核对", "核实", "判断", "不足", "补充", "不确定", "人工", "缺"} {
		if strings.Contains(v, w) {
			return false
		}
	}
	for _, w := range []string{"批准", "驳回", "验收", "返工", "同意", "通过"} {
		if strings.Contains(v, w) {
			return true
		}
	}
	return false
}

// cosTodoDiagAccept 待办「采纳」对应的动作：优先 verdict 里点名的（返工/验收…），
// 否则第一个可执行动作；没有可用动作 → ok=false（不给采纳钮）。
func cosTodoDiagAccept(it cosInboxItem, verdict string) (cosInboxAction, bool) {
	for _, act := range it.Actions {
		if act.Endpoint == "" || act.Method == "" {
			continue
		}
		if verdict != "" && strings.Contains(verdict, act.Label) {
			return act, true
		}
	}
	for _, act := range it.Actions {
		if act.Endpoint != "" && act.Method != "" {
			return act, true
		}
	}
	return cosInboxAction{}, false
}

// cosApprDiagAccept 审批「采纳」：verdict 提驳回→驳回，否则批准；已过期 → 无。
func cosApprDiagAccept(s *cosPanel, ap cosApproval, verdict string) (label string, ok bool) {
	if cosApprExpired(ap, time.Now()) {
		return "", false
	}
	if strings.Contains(verdict, "驳回") {
		return "驳回", true
	}
	return "批准", true
}
