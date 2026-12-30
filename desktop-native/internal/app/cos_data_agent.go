package app

// 数据对齐/同步运维助手（应用内智能体 MVP，2026-12-30；架构见
// commitment-os/docs/plans/2026-12-30-应用内智能体-架构与路线.md）。
//
// 定位：数据源页内的「智能体面板」——用已拉到的只读快照回答「哪些数据源异常、
// 为什么、怎么处理」。三层回答，全部只读、零新增后端：
//   ① 确定性诊断（cosDataAgentDiagnose）：纯函数按快照给结论，永远可用，不依赖模型；
//   ② 快捷问题 chips + 自由输入：走 COS 只读数据助手 POST /v1/tenants/{t}/chat
//      （mode=ledger，带台账工具/溯源），提问内嵌脱敏快照，保证回答带真值；
//   ③ AI 失败/超时 → 中文错误+重试；确定性卡片不受影响（不阻塞数据源页）。
//
// 红线（设计文档 §2）：viewer 只读问诊（写建议只是文字，写闸在服务端不变）；
// 智能体不执行任何写——「去处理」只做真实跳转，写动作由人在原页面两步确认；
// 快照/prompt 全程脱敏（apiKey/secret/token/password/Bearer/长随机串→已脱敏），
// 凭据值本来就不出前端（credential-state 只回配没配），脱敏是第二道闸（守卫测试）。

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 快照（从 cosSourceData 构造；只取白名单字段，config 本来就不解析）----

// cosDataAgentSnapPlugin 单插件的助手视图（已脱敏、已人话化）。
type cosDataAgentSnapPlugin struct {
	ID          string
	Name        string
	Active      bool
	AuthKnown   bool
	AuthOK      bool
	AuthDetail  string // 人话摘要（已脱敏）
	Credential  *bool  // 凭据配没配（nil=读取失败，不展示前缀）
	LastSyncAt  string
	DataFresh   bool
	Frozen      bool // 完整水位冻结
	Placeholder bool // 数据地址为空/占位
	StateErr    string
	// 对象同步不完整（最多列 3 个，其余给数量）。
	IncompleteObjects []string // 「对象名：原因（人话）」
	MoreObjects       int
	// 最近批次结论。
	BadBatch   string // 最近批次失败/覆盖不足/未映射/缺 ID 的中文结论（""=无异常）
	BadBatchLv string // bad | warn
}

type cosDataAgentSnapJob struct {
	Label    string
	Failed24 int
	OK24     int
	LastErr  string // 已脱敏人话摘要
}

// cosDataAgentSnap 助手快照：插件 + 调度 + 生成时间（只读数据，可安全进 prompt/页面）。
type cosDataAgentSnap struct {
	Plugins   []cosDataAgentSnapPlugin
	Jobs      []cosDataAgentSnapJob
	HealthErr string
	Generated string // 调度健康 generated_at（""=没有）
	WindowHrs int
	FetchErrs int // 有状态读取失败的插件数（供总结行）
}

// cosDataAgentScrub 脱敏：把可能带凭据的片段替换成「已脱敏」。
// 覆盖 key=value / 冒号赋值（含 engine_token/access_token 等前缀形式的 api_key/secret/
// token/password/authorization/cookie/credential 及中文 密钥/令牌/密码）、Bearer 头、
// sk- 前缀、32+ 位连续字母数字串（token/hash）。纯函数，测试靶。
var (
	cosDataAgentScrubBearer = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-+/=]+`)
	cosDataAgentScrubSK     = regexp.MustCompile(`\bsk-[A-Za-z0-9\-_]{8,}`)
	// key=value：key 允许 engine_token / access_token / api-key 等前缀形式。
	cosDataAgentScrubKVRe = regexp.MustCompile(`(?i)([A-Za-z0-9_-]*(?:secret|token|passwd|password|api[_-]?key|apikey|authorization|cookie|credential)[A-Za-z0-9_-]*)(\s*[:=]\s*)\S+`)
	// 中文 key 无 \b（Go 里 \b 对汉字边界不成立），单独一条。
	cosDataAgentScrubKVHan = regexp.MustCompile(`(密钥|令牌|密码)(\s*[:=]\s*)\S+`)
	cosDataAgentScrubLong  = regexp.MustCompile(`\b[A-Za-z0-9+/]{32,}={0,2}\b`)
)

func cosDataAgentScrub(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	// 顺序：先整段替换 Bearer/令牌、sk-，再按 key=value 洗（否则 "Authorization: Bearer xx"
	// 的 KV 只会吃掉 "Bearer"、漏掉后面的 JWT）。
	t = cosDataAgentScrubBearer.ReplaceAllString(t, "Bearer 已脱敏")
	t = cosDataAgentScrubSK.ReplaceAllString(t, "sk-已脱敏")
	t = cosDataAgentScrubKVRe.ReplaceAllString(t, "$1$2已脱敏")
	t = cosDataAgentScrubKVHan.ReplaceAllString(t, "$1$2已脱敏")
	t = cosDataAgentScrubLong.ReplaceAllString(t, "已脱敏")
	return t
}

// cosDataAgentHuman 详情→人话摘要（复用数据源页口径），并脱敏。
func cosDataAgentHuman(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	if s, _ := cosHumanSourceSummary(t); s != "" && s != "详情见技术详情" {
		t = s
	}
	return cosDataAgentScrub(t)
}

// cosDataAgentSnapshot 从数据源页数据构造助手快照（纯函数，测试靶）。
func cosDataAgentSnapshot(d *cosSourceData) *cosDataAgentSnap {
	if d == nil {
		return &cosDataAgentSnap{}
	}
	snap := &cosDataAgentSnap{}
	if d.Health != nil {
		snap.Generated = strings.TrimSpace(d.Health.GeneratedAt)
		snap.WindowHrs = d.Health.WindowHours
		for _, j := range d.Health.Jobs {
			if j.Failed24h > 0 || (strings.TrimSpace(j.LastStatus) != "" && !cosSourceJobOK(j)) {
				snap.Jobs = append(snap.Jobs, cosDataAgentSnapJob{
					Label:    orDash(strings.TrimSpace(j.Label)),
					Failed24: j.Failed24h,
					OK24:     j.OK24h,
					LastErr:  cosDataAgentHuman(j.LastError),
				})
			}
		}
	}
	snap.HealthErr = strings.TrimSpace(d.HealthErr)
	for _, pl := range d.Plugins {
		sp := cosDataAgentSnapPlugin{
			ID: pl.ID, Name: cosHumanSourcePluginName(pl.ID, pl.Name), Active: strings.EqualFold(pl.Status, "active"),
			Placeholder: isPlaceholderDataURL(pl.DataURL),
		}
		if ps := d.Per[pl.ID]; ps != nil {
			sp.StateErr = strings.TrimSpace(ps.Err)
			if ps.Status != nil {
				st := ps.Status
				sp.AuthKnown, sp.DataFresh, sp.Frozen = st.Auth.Known, st.DataFresh, st.CompleteWatermarkFrozen
				sp.AuthOK = st.Auth.OK != nil && *st.Auth.OK
				sp.AuthDetail = cosDataAgentHuman(st.Auth.Detail)
				sp.LastSyncAt = strings.TrimSpace(st.LastSyncAt)
			}
			if ps.Credential != nil {
				v := ps.Credential.Configured
				sp.Credential = &v
			}
			if ps.Sync != nil {
				added := 0
				for _, ob := range ps.Sync.Objects {
					if strings.TrimSpace(ob.IncompleteReason) == "" {
						continue
					}
					line := cosSourceObjectLabel(ob.ObjectType) + "：" + cosDataAgentHuman(ob.IncompleteReason)
					if added < 3 {
						sp.IncompleteObjects = append(sp.IncompleteObjects, line)
						added++
					} else {
						sp.MoreObjects++
					}
				}
				if len(sp.IncompleteObjects) == 0 && strings.TrimSpace(ps.Sync.LastIncompleteReason) != "" {
					sp.IncompleteObjects = append(sp.IncompleteObjects, "最近同步："+cosDataAgentHuman(ps.Sync.LastIncompleteReason))
				}
			}
			if ps.Batches != nil && len(ps.Batches.Batches) > 0 {
				sp.BadBatch, sp.BadBatchLv = cosDataAgentBatchVerdict(ps.Batches.Batches[0])
			}
		}
		if sp.StateErr != "" {
			snap.FetchErrs++
		}
		snap.Plugins = append(snap.Plugins, sp)
	}
	return snap
}

// cosSourceJobOK 调度任务最近状态是否成功（与页面徽标口径一致）。
func cosSourceJobOK(j cosDataJob) bool {
	st := strings.TrimSpace(j.LastStatus)
	return strings.EqualFold(st, "ok") || strings.EqualFold(st, "success") || strings.EqualFold(st, "succeeded")
}

// cosDataAgentBatchVerdict 最近批次的异常结论（bad=失败；warn=覆盖不足/未映射/缺 ID）。
func cosDataAgentBatchVerdict(b cosDataBatch) (verdict, level string) {
	st := strings.ToLower(strings.TrimSpace(b.Status))
	if st == "failed" || st == "error" {
		r := ""
		if s := strings.TrimSpace(b.IncompleteReason); s != "" {
			r = "（" + cosDataAgentHuman(s) + "）"
		}
		return "最近同步批次失败" + r, "bad"
	}
	if rep := b.Report; rep != nil {
		if rep.TotalRows > 0 && rep.CoveragePct < 100 {
			return fmt.Sprintf("最近批次对齐覆盖 %.1f%%（%d/%d 行未对齐）", rep.CoveragePct, rep.TotalRows-rep.AlignedRows, rep.TotalRows), "warn"
		}
		if rep.UnmappedCount > 0 {
			return fmt.Sprintf("最近批次有 %d 条未映射记录", rep.UnmappedCount), "warn"
		}
		if rep.MissingIDRows > 0 {
			return fmt.Sprintf("最近批次有 %d 行缺源端 ID", rep.MissingIDRows), "warn"
		}
	}
	return "", ""
}

// ---- 确定性诊断（纯函数；快照 → 结构化结论）----

// cosDataAgentFinding 一条诊断结论：问题→证据→怎么处理→去哪。
type cosDataAgentFinding struct {
	Level    string // bad=异常 warn=注意 info=信息
	Plugin   string // 插件显示名（空=全局结论）
	Issue    string
	Evidence string
	Fix      string
	GoTo     string // 跳转分区 key（""=不跳；本页面内处理则留空）
	GoLabel  string
}

// cosDataAgentDiagnose 按快照给全部结论（bad→warn→info 排序；纯函数，测试靶）。
func cosDataAgentDiagnose(snap *cosDataAgentSnap) []cosDataAgentFinding {
	var out []cosDataAgentFinding
	if snap == nil {
		return out
	}
	if len(snap.Plugins) == 0 {
		out = append(out, cosDataAgentFinding{Level: "info", Issue: "本租户未安装应用插件",
			Fix:  "需要接数据时去应用管理安装插件，或到映射与权限配置数据源。",
			GoTo: cosSecApps, GoLabel: "去应用管理"})
	}
	for _, sp := range snap.Plugins {
		if !sp.Active {
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "插件已停用",
				Fix: "停用期间不会同步数据；确认是否应启用。", GoTo: ""})
			continue // 停用的插件不再叠加状态类结论（避免误报刷屏）
		}
		if sp.Placeholder {
			out = append(out, cosDataAgentFinding{Level: "bad", Plugin: sp.Name, Issue: "数据地址为空或为示例占位地址",
				Fix: "认证探测会一直失败；先在插件配置里填真实数据地址。"})
		}
		if sp.Credential != nil && !*sp.Credential {
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "凭据未配置",
				Fix: "在该插件的凭据区配置认证信息后再做认证探测。"})
		}
		if sp.AuthKnown && !sp.AuthOK {
			ev := "最近探测失败"
			if sp.AuthDetail != "" {
				ev += "：" + sp.AuthDetail
			}
			out = append(out, cosDataAgentFinding{Level: "bad", Plugin: sp.Name, Issue: "认证失败",
				Evidence: ev, Fix: "核对凭据后点下方该插件的「认证探测」重试；令牌过期先更新凭据。"})
		}
		if sp.Frozen {
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "完整水位冻结",
				Fix:  "增量同步的水位被冻结，新数据可能进不来；排查后到映射与权限查看口径。",
				GoTo: cosSecConfigCenter, GoLabel: "去映射与权限"})
		}
		if !sp.DataFresh {
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "数据不新鲜",
				Evidence: "最近同步 " + orDash(cosalertsTime(sp.LastSyncAt)),
				Fix:      "先解决上面的认证/地址问题，再点「手动同步」拉一次。"})
		}
		if len(sp.IncompleteObjects) > 0 {
			ev := strings.Join(sp.IncompleteObjects, "；")
			if sp.MoreObjects > 0 {
				ev += fmt.Sprintf("；另有 %d 个对象不完整", sp.MoreObjects)
			}
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "对象同步不完整",
				Evidence: ev, Fix: "按原因修复源端或映射后重试同步；缺字段映射的去映射页补齐。",
				GoTo: cosSecConfigCenter, GoLabel: "去映射与权限"})
		}
		if sp.BadBatch != "" {
			lv := sp.BadBatchLv
			if lv == "" {
				lv = "warn"
			}
			out = append(out, cosDataAgentFinding{Level: lv, Plugin: sp.Name, Issue: "同步批次异常",
				Evidence: sp.BadBatch, Fix: "到映射与权限核对字段映射与必填 ID，再手动同步一次。",
				GoTo: cosSecConfigCenter, GoLabel: "去映射与权限"})
		}
		if sp.StateErr != "" {
			out = append(out, cosDataAgentFinding{Level: "warn", Plugin: sp.Name, Issue: "部分状态读取失败",
				Evidence: cosDataAgentHuman(sp.StateErr), Fix: "稍后点「重新读取快照」重试。"})
		}
	}
	for _, j := range snap.Jobs {
		ev := fmt.Sprintf("24 小时运行失败 %d 次（成功 %d 次）", j.Failed24, j.OK24)
		if j.LastErr != "" {
			ev += "；最近错误：" + j.LastErr
		}
		out = append(out, cosDataAgentFinding{Level: "bad", Issue: "定时任务「" + j.Label + "」最近失败",
			Evidence: ev, Fix: "先确认相关数据源的认证与地址；修复后手动同步验证，调度会自行恢复。"})
	}
	if snap.HealthErr != "" {
		out = append(out, cosDataAgentFinding{Level: "warn", Issue: "调度健康读取失败",
			Evidence: cosDataAgentHuman(snap.HealthErr), Fix: "稍后点「重新读取快照」重试。"})
	}
	rank := func(f cosDataAgentFinding) int {
		switch f.Level {
		case "bad":
			return 0
		case "warn":
			return 1
		default:
			return 2
		}
	}
	// 稳定排序：bad→warn→info，同级保持插件原顺序。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank(out[j]) < rank(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// cosDataAgentSummaryLine 面板顶部总结行（纯函数，测试靶）。
func cosDataAgentSummaryLine(snap *cosDataAgentSnap, findings []cosDataAgentFinding) string {
	if snap == nil {
		snap = &cosDataAgentSnap{}
	}
	bad, warn := 0, 0
	for _, f := range findings {
		switch f.Level {
		case "bad":
			bad++
		case "warn":
			warn++
		}
	}
	head := fmt.Sprintf("共 %d 个数据源", len(snap.Plugins))
	switch {
	case bad > 0:
		head += fmt.Sprintf(" · 异常 %d 条 · 注意 %d 条", bad, warn)
	case warn > 0:
		head += fmt.Sprintf(" · 未见异常 · 注意 %d 条", warn)
	default:
		head += " · 全部正常"
	}
	if snap.Generated != "" {
		head += " · 快照时间 " + cosalertsTime(snap.Generated)
	}
	return head
}

// ---- 快问快答（chips + prompt 快照）----

// cosDataAgentChips 快捷问题（纯函数，测试靶）。
func cosDataAgentChips() []string {
	return []string{"哪些数据源异常？", "同步失败怎么处理？", "认证失败怎么办？", "哪些对象没对齐？", "定时任务为什么失败？"}
}

// cosDataAgentSnapText 快照→进 prompt 的紧凑文本（只含白名单字段，全部已脱敏；纯函数，测试靶）。
func cosDataAgentSnapText(snap *cosDataAgentSnap) string {
	if snap == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("【数据对齐助手 · 现场快照（只读，时间为源端/平台记录）】\n")
	if len(snap.Plugins) == 0 {
		b.WriteString("本租户未安装应用插件。\n")
	}
	for _, sp := range snap.Plugins {
		line := "插件 " + sp.Name + "："
		if !sp.Active {
			b.WriteString(line + "已停用。\n")
			continue
		}
		auth := "认证未探测"
		if sp.AuthKnown {
			if sp.AuthOK {
				auth = "认证正常"
			} else {
				auth = "认证失败"
				if sp.AuthDetail != "" {
					auth += "（" + sp.AuthDetail + "）"
				}
			}
		}
		fresh := "数据不新鲜"
		if sp.DataFresh {
			fresh = "数据新鲜"
		}
		b.WriteString(line + auth + " · " + fresh)
		b.WriteString(" · 最近同步 " + orDash(cosalertsTime(sp.LastSyncAt)))
		if sp.Credential != nil && !*sp.Credential {
			b.WriteString(" · 凭据未配置")
		}
		if sp.Placeholder {
			b.WriteString(" · 数据地址为占位")
		}
		if sp.Frozen {
			b.WriteString(" · 完整水位冻结")
		}
		if len(sp.IncompleteObjects) > 0 {
			b.WriteString(" · 不完整对象：" + strings.Join(sp.IncompleteObjects, "；"))
			if sp.MoreObjects > 0 {
				b.WriteString(fmt.Sprintf(" 等 +%d", sp.MoreObjects))
			}
		}
		if sp.BadBatch != "" {
			b.WriteString(" · " + sp.BadBatch)
		}
		if sp.StateErr != "" {
			b.WriteString(" · 状态读取失败：" + sp.StateErr)
		}
		b.WriteString("\n")
	}
	for _, j := range snap.Jobs {
		b.WriteString("定时任务 " + j.Label + fmt.Sprintf("：24h 失败 %d 次（成功 %d）", j.Failed24, j.OK24))
		if j.LastErr != "" {
			b.WriteString("，最近错误：" + j.LastErr)
		}
		b.WriteString("\n")
	}
	if snap.HealthErr != "" {
		b.WriteString("调度健康读取失败：" + snap.HealthErr + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// cosDataAgentAskQuestion 提问组装：用户问题 + 现场快照（模型按快照回答，不编造）。
// 纯函数，测试靶。
func cosDataAgentAskQuestion(text string, snap *cosDataAgentSnap) string {
	q := strings.TrimSpace(text)
	snapText := cosDataAgentSnapText(snap)
	if snapText == "" {
		return q
	}
	return q + "\n\n" + snapText + "\n\n请只依据上面的现场快照与 COS 台账回答；快照里没有的信息如实说没有，不要编造；给出具体的下一步与页面入口。"
}

// cosDataAgentAskError AI 问答失败的中文提示（不露 raw；纯函数，测试靶）。
func cosDataAgentAskError(err error) string {
	if err == nil {
		return ""
	}
	msg := cosHumanErrorText(err.Error())
	msg = cosDataAgentScrub(msg)
	if msg == "" || msg == err.Error() {
		return "COS 助手查询失败，请稍后重试（确定性诊断卡片不受影响）。"
	}
	return "COS 助手查询失败：" + msg + "（确定性诊断卡片不受影响，可稍后重试）"
}

// ---- 状态（每租户一份对话；换租户清空，防串数据）----

type cosDataAgentState struct {
	open   bool
	input  string
	busy   bool
	err    string
	tenant string
	msgs   []cosDataAskMsg
	gen    int
}

var cosDataAgentSt *cosDataAgentState

func cosDataAgentGet() *cosDataAgentState {
	if cosDataAgentSt == nil {
		cosDataAgentSt = &cosDataAgentState{}
	}
	return cosDataAgentSt
}

func (st *cosDataAgentState) forTenant(tenant string) {
	if st.tenant != tenant {
		st.tenant, st.msgs, st.err, st.input, st.busy = tenant, nil, "", "", false
		st.gen++
	}
}

// ---- 动作 ----

// cosDataAgentToggle 开/关面板。
func (a *App) cosDataAgentToggle(s *cosPanel) {
	st := cosDataAgentGet()
	st.open = !st.open
	if st.open {
		tenant := ""
		if s != nil {
			tenant, _ = cosConsoleDrillTenant(s)
		}
		st.forTenant(tenant)
	}
}

// cosDataAgentAsk chips/输入框提问：走 COS 只读数据助手（快照内嵌）；失败中文+重试。
func (a *App) cosDataAgentAsk(s *cosPanel, text string) {
	st := cosDataAgentGet()
	text = strings.TrimSpace(text)
	if text == "" || st.busy {
		return
	}
	if s == nil || s.client == nil {
		st.err = "COS 服务未就绪，稍后再试"
		return
	}
	st.err = ""
	client := s.client
	tenant, _ := cosConsoleDrillTenant(s)
	st.forTenant(tenant)
	st.gen++
	gen := st.gen
	snap := cosDataAgentSnapshot(cossourceGetState().data)
	history := cosDataAskHistory(st.msgs)
	st.msgs = append(st.msgs, cosDataAskMsg{Role: "user", Text: text})
	st.busy = true
	question := cosDataAgentAskQuestion(text, snap)
	go func() {
		resp, err := client.aiChatContext("", "数据对齐", question, history, map[string]any{
			"screen":      cosSecSources,
			"screen_name": "数据源与同步 · 数据对齐助手",
			"agent":       "data-align-ops",
		})
		a.cosMutateState(s, func() {
			st := cosDataAgentGet()
			if st.gen != gen {
				return
			}
			st.busy = false
			if err != nil {
				st.err = cosDataAgentAskError(err)
				return
			}
			if resp == nil || strings.TrimSpace(resp.Answer) == "" {
				st.err = "COS 助手没有返回正文，请重试。"
				return
			}
			st.msgs = append(st.msgs, cosDataAskMsg{
				Role: "assistant", Text: cosDataAskDisplayText(resp.Answer),
				Model: resp.Model, TraceID: resp.TraceID, Tools: resp.ToolTrace,
			})
		})
	}()
}

// ---- 视图 ----

// cosDataAgentPanel 数据源页内的助手面板（入口按钮打开；只读问诊 + 真实跳转）。
func (a *App) cosDataAgentPanel(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosSourceData) {
	st := cosDataAgentGet()
	tenant, _ := cosConsoleDrillTenant(s)
	st.forTenant(tenant)
	snap := cosDataAgentSnapshot(d)
	findings := cosDataAgentDiagnose(snap)
	canWrite := cosRoleCanManageConsole(s)

	ui.Column(c.Key(s.key("data-agent"))).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusMd).Border(1, p.Border).Children(func() {
		// 头行：标题 + 总结 + 收起。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "🤝 数据对齐助手").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, cosDataAgentSummaryLine(snap, findings)).FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			re := ui.ButtonBase(c.Key(s.key("data-agent-refresh"))).Shrink(0).Label("重新读取快照")
			re.Children(func() { ui.Text(c, "重新读取快照").FontSize(textXs).TextColor(p.MutedForeground) })
			if re.Clicked() {
				a.cossourcesFetch(s)
			}
			cl := ui.ButtonBase(c.Key(s.key("data-agent-close"))).Shrink(0).Label("收起")
			cl.Children(func() { ui.Text(c, "收起").FontSize(textXs).TextColor(p.MutedForeground) })
			if cl.Clicked() {
				st.open = false
			}
		})
		if !canWrite {
			ui.Text(c, "只读成员：助手只做只读问诊；认证探测/手动同步等写操作仍由所有者或运营在页内确认。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		// 确定性诊断结论（永远显示，不依赖模型）。
		ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
			shown := findings
			if len(shown) > 8 {
				shown = shown[:8]
			}
			for i, f := range shown {
				a.cosDataAgentFindingCard(c, s, p, i, f)
			}
			if len(findings) > 8 {
				ui.Text(c, fmt.Sprintf("其余 %d 条结论见下方数据源列表。", len(findings)-8)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			}
		})
		// 快捷问题 chips。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
			for ci, chip := range cosDataAgentChips() {
				b := ui.ButtonBase(c.Key(fmt.Sprintf("%s-data-agent-chip-%d", s.prefix, ci))).Shrink(0).Label(chip)
				b.Children(func() { ui.Text(c, chip).FontSize(textXs).TextColor(p.Primary) })
				if b.Clicked() && !st.busy {
					a.cosDataAgentAsk(s, chip)
				}
			}
		})
		// AI 问答记录（助手回答带工具/溯源 meta）。
		if len(st.msgs) > 0 {
			ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
				for _, m := range st.msgs {
					a.cosAskBubble(c, p, m.Role == "user", m.Text)
					if m.Role == "assistant" {
						ui.Text(c, cosDataAskMeta(m)).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 2).Wrap()
					}
				}
			})
		}
		if st.busy {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(4, 0, 0, 0).Children(func() {
				ui.Spinner(c).FontSize(textXs)
				ui.Text(c, "COS 助手正在按现场快照回答…（可收起，回答保留）").FontSize(textXs).
					TextColor(p.MutedForeground)
			})
		}
		if st.err != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				rt := ui.ButtonBase(c.Key(s.key("data-agent-retry"))).Shrink(0).Label("重试")
				rt.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.MutedForeground) })
				if rt.Clicked() {
					last := ""
					for i := len(st.msgs) - 1; i >= 0; i-- {
						if st.msgs[i].Role == "user" {
							last = st.msgs[i].Text
							break
						}
					}
					st.err = ""
					if last != "" {
						a.cosDataAgentAsk(s, last)
					}
				}
			})
		}
		// 自由输入。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ta := ui.TextInput(c.Key(s.key("data-agent-in")), &st.input)
			ta.Grow(1).MinWidth(0).Placeholder("问数据对齐助手…（只读问诊，按现场快照回答）")
			ui.Button(c.Key(s.key("data-agent-send")), "发送").Shrink(0).OnClick(func() {
				if text := strings.TrimSpace(st.input); text != "" && !st.busy {
					st.input = ""
					a.cosDataAgentAsk(s, text)
				}
			})
		})
	})
}

// cosDataAgentFindingCard 一条结论卡：级别图标 + 插件 + 问题；证据；处理；跳转。
func (a *App) cosDataAgentFindingCard(c *ui.Context, s *cosPanel, p *theme.Palette, idx int, f cosDataAgentFinding) {
	icon, ink := "ℹ️", p.MutedForeground
	switch f.Level {
	case "bad":
		icon, ink = "⛔", p.Destructive
	case "warn":
		icon, ink = "⚠️", cvIndAmber(p)
	}
	title := f.Issue
	if f.Plugin != "" {
		title = f.Plugin + " · " + f.Issue
	}
	ui.Column(c.Key(s.prefix+fmt.Sprintf("-data-agent-f-%d", idx))).FillWidth().Padding(8).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, icon+" "+title).FontSize(textXs).FontWeight(600).TextColor(ink).
				Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if f.GoTo != "" {
				gotoSec := f.GoTo
				b := ui.ButtonBase(c.Key(fmt.Sprintf("%s-data-agent-go-%d", s.prefix, idx))).Shrink(0).Label(f.GoLabel)
				b.Children(func() { ui.Text(c, "→ "+f.GoLabel).FontSize(textXs).TextColor(p.Primary) })
				if b.Clicked() {
					a.cosMutateState(s, func() { s.section = gotoSec })
				}
			}
		})
		if f.Evidence != "" {
			ui.Text(c, "证据："+f.Evidence).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).Wrap()
		}
		if f.Fix != "" {
			ui.Text(c, "怎么处理："+f.Fix).FontSize(textXs).TextColor(p.Foreground).
				Margin(3, 0, 0, 0).Wrap()
		}
	})
}
