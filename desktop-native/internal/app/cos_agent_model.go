package app

// COS 助手底部模型选择器（2026-12-29 创始人截图：对话框底部把线程模型
// 原始串 deepseek-harness-acp:["deepseek-official","deepseek-v4-flash"] 当
// 只读文本裸摆，反馈「对话框下面不能换模型」）。
//
// 契约（只读核对真值，2026-12-29）：
//   - GET /api/models：每行 {providerId, providerName, id, name, ...}；
//     Key() = "providerId:id"。deepseek-harness 的模型 id 本身是 JSON 数组
//     字符串 ["deepseek-official","deepseek-v4-flash"]（ACP 多后端），
//     name 是人读名「deepseek-v4-flash (DeepSeek API)」。
//   - 线程 window 的 model 字段就是这个原始 Key 串（`prov:["…"]`）。
//   - PUT /api/threads/:id {"model": key}（client.UpdateThread）后端
//     threadshttp.update 按 chat_threads 列通用接受（updateSet），实测
//     23301 PUT 后 window 回读即新模型——线程级切换可行。
//   - generate_response 帧体也可带 model（server.ts「Resolve model: prefer
//     payload, fallback to thread model」；主 composer cmpPayload 同带）。
//     所以「线程级 PATCH + 发送帧兜底」双保险。
//
// 显示规则：绝不裸摆 JSON 数组/引号——优先用 Models 列表的 provider/模型名，
// 未命中则解析原始串兜底（JSON 数组首个元素当厂商、末个元素当模型名）。
// 技术原文只进悬停 tooltip。守卫测试见 cos_agent_model_test.go。

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosAskModelTokenNames 分词美化用的已知词表：全小写 token → 品牌/常用写法
// （未命中且全小写的词只做首字母大写）。
var cosAskModelTokenNames = map[string]string{
	"deepseek": "DeepSeek",
	"qwen":     "Qwen",
	"gpt":      "GPT",
	"omlx":     "oMLX",
	"strata":   "Strata",
	"official": "官方",
}

// cosAskModelShown 当前生效模型 key：用户选了用所选（切换中/切换完都优先，
// 轮询带回的旧值覆盖不了它），没选则跟随轮询真值（机器人默认）。纯函数，
// 测试靶：钉死「旧轮询不覆盖新选择」的显示优先级。
func cosAskModelShown(st *cosAskState, section string) string {
	if st == nil {
		return ""
	}
	if k := st.modelSel[section]; k != "" {
		return k
	}
	return st.model
}

// cosAskModelLabel 把原始线程模型串转成友好「厂商 · 模型」主文案：
// 先按 Key() 在 Models 列表里精确匹配用官方名；未命中走 cosAskModelLabelFromRaw。
// 任何分支都不裸露 JSON 数组/引号（测试钉死）。
func cosAskModelLabel(raw string, models []api.Model) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for i := range models {
		m := &models[i]
		if m.Key() == raw {
			return cosAskModelLabelFrom(m)
		}
	}
	return cosAskModelLabelFromRaw(raw)
}

// cosAskModelLabelFrom 列表命中：provider 清理名（去「(ACP)」尾巴）+ 模型友好名。
func cosAskModelLabelFrom(m *api.Model) string {
	prov := cosAskCleanProvider(m.ProviderName)
	if prov == "" {
		prov = cosAskPrettyProvider(m.ProviderID)
	}
	mdl := cosAskPrettyModelName(m.Name, m.ID)
	if prov == "" {
		return mdl
	}
	if mdl == "" {
		return prov
	}
	return prov + " · " + mdl
}

// cosAskModelLabelFromRaw 列表未命中：解析 "provider:modelid" 兜底。
// modelid 是 JSON 数组（如 ["deepseek-official","deepseek-v4-flash"]）时，
// 首个元素当厂商名、末个元素当模型名（→「DeepSeek 官方 · DeepSeek V4 Flash」）。
func cosAskModelLabelFromRaw(raw string) string {
	pid, id, has := strings.Cut(raw, ":")
	if !has {
		return cosAskPrettyTokens(raw)
	}
	var vendor string
	if elems, ok := cosAskJSONElems(id); ok {
		if len(elems) >= 2 {
			vendor = elems[0]
		}
		id = elems[len(elems)-1]
	}
	prov := cosAskPrettyProvider(pid)
	if vendor != "" {
		prov = cosAskPrettyTokens(vendor)
	}
	mdl := cosAskPrettyModelID(id)
	if prov == "" {
		return mdl
	}
	if mdl == "" {
		return prov
	}
	return prov + " · " + mdl
}

// cosAskJSONElems 解析 JSON 字符串数组（模型 id 形如 ["a","b"]）。
// 不是数组或解析失败原样返回、ok=false。
func cosAskJSONElems(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return []string{s}, false
	}
	var elems []string
	if err := json.Unmarshal([]byte(s), &elems); err != nil || len(elems) == 0 {
		return []string{s}, false
	}
	return elems, true
}

// cosAskNameJunk 列表里的 name 不可直接展示（空/等于 id/含 JSON 引号方括号）。
func cosAskNameJunk(name, id string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == id {
		return true
	}
	return strings.ContainsAny(name, "[]\"")
}

// cosAskPrettyModelName 列表命中的模型名美化：去掉与 id 同前缀的
// 「provider/」路径段；括号注释前做分词美化，「(…)」原样接回。
// name 不可用时回落 cosAskPrettyModelID(id)。
func cosAskPrettyModelName(name, id string) string {
	n := strings.TrimSpace(name)
	if n == "" || cosAskNameJunk(n, id) {
		return cosAskPrettyModelID(id)
	}
	if slash := strings.Index(n, "/"); slash > 0 {
		head, tail := n[:slash], n[slash+1:]
		if id == "" || strings.HasPrefix(id, head+"/") {
			n = tail
		}
	}
	head, paren, has := strings.Cut(n, "(")
	head = cosAskPrettyTokens(head)
	if has {
		return head + " (" + paren
	}
	return head
}

// cosAskPrettyModelID 把模型 id 变短名：JSON 数组取末个元素、去资源路径、
// 分词美化。未知格式兜底为可读短名，不裸露引号/方括号。
func cosAskPrettyModelID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if last, ok := cosAskJSONLast(id); ok {
		id = last
	}
	if slash := strings.LastIndex(id, "/"); slash >= 0 && slash < len(id)-1 {
		id = id[slash+1:]
	}
	return cosAskPrettyTokens(id)
}

// cosAskJSONLast 是 cosAskJSONElems 的单元素便利版：JSON 数组取末个元素。
func cosAskJSONLast(s string) (string, bool) {
	elems, ok := cosAskJSONElems(s)
	if !ok {
		return s, false
	}
	return elems[len(elems)-1], true
}

// cosAskPrettyProvider provider id → 友好厂商名：去 "-acp" 尾巴再分词。
func cosAskPrettyProvider(pid string) string {
	pid = strings.TrimSpace(pid)
	if pid == "" {
		return ""
	}
	pid = strings.TrimSuffix(pid, "-acp")
	return cosAskPrettyTokens(pid)
}

// cosAskCleanProvider provider 显示名清理：去「 (…)」尾巴（"Pi (ACP)" → "Pi"）。
func cosAskCleanProvider(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.Index(name, " ("); i > 0 {
		name = strings.TrimSpace(name[:i])
	}
	return name
}

// cosAskPrettyTokens 按 -/_/空格 分词并美化：词表命中用品牌写法（deepseek →
// DeepSeek、official → 官方），其余纯小写 ASCII 词首字母大写，已驼峰/含中文
// 的 token 原样保留（「自动切换（DeepSeek → 本地 Qwen4）」这类名不拆坏）。
func cosAskPrettyTokens(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == ' ' || r == '/' })
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f == "" {
			continue
		}
		if v, ok := cosAskModelTokenNames[strings.ToLower(f)]; ok {
			out = append(out, v)
			continue
		}
		if isASCIIToken(f) && f == strings.ToLower(f) {
			f = strings.ToUpper(f[:1]) + f[1:]
		}
		out = append(out, f)
	}
	return strings.Join(out, " ")
}

// isASCIIToken 全是 ASCII 字母/数字/点（版本号 "v4.1" 原样；含中文的 token
// 不走首字母大写，防止「自动切换（DeepSeek」这类词被截坏）。
func isASCIIToken(s string) bool {
	for _, r := range s {
		if r > 0x7f {
			return false
		}
	}
	return true
}

// cosAskModelLoad 菜单首次打开时拉一次模型列表（缓存进 cosAskSt，不每帧/
// 不每次打开重复请求）；失败记 modelsErr，菜单里给中文错误+重试。
func (a *App) cosAskModelLoad(s *cosPanel) {
	st := cosAskGet()
	c := a.client
	if c == nil || st.modelsAsking {
		return
	}
	// 主界面的模型缓存（a.models）同源可复用，有就不用再请求。
	if len(a.models) > 0 {
		a.cosMutateState(s, func() {
			st.models = a.models
			st.modelsErr = ""
		})
		return
	}
	st.modelsAsking = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
		ms, err := c.Models(ctx)
		cancel()
		a.cosMutateState(s, func() {
			cur := cosAskGet()
			cur.modelsAsking = false
			if err != nil {
				cur.modelsErr = err.Error()
				return
			}
			cur.models, cur.modelsErr = ms, ""
		})
	}()
}

// cosAskPickModel 菜单点选：记下本分区偏好（modelSel；""=跟随机器人默认）、
// 关菜单，再 cosAskApplyModel 线程级 PATCH。线程还没建好时只记偏好，
// cosAskEnsureThreadEx 建好后会应用、发送帧也会带 model（双保险）。
func (a *App) cosAskPickModel(s *cosPanel, section, key string) {
	st := cosAskGet()
	if st.modelSel[section] == key {
		a.cosMutateState(s, func() {
			cosAskGet().modelMenuOpen = false
		})
		return
	}
	a.cosMutateState(s, func() {
		cur := cosAskGet()
		cur.modelSel[section] = key
		cur.modelSeq[section]++
		cur.modelMenuOpen = false
		cur.err = ""
	})
	a.cosAskApplyModel(s, section)
}

// cosAskApplyModel 把本分区当前偏好 PATCH 到线程模型（线程级切换）。
// 最新值优先：选择又变时外循环取最新再 PATCH，旧响应不落地；
// 失败且无更新选择时回滚 modelSel（显示回轮询真值）并中文报错，不静默。
// 选「默认」（modelSel=""）时 PATCH 回首次轮询捕获的机器人默认 modelOrig。
func (a *App) cosAskApplyModel(s *cosPanel, section string) {
	st := cosAskGet()
	c := a.client
	tid := st.thr[section]
	if c == nil || tid == "" {
		return // 线程尚未创建：偏好已记，建线程后（cosAskEnsureThreadEx）再应用
	}
	go func() {
		for {
			var seq int
			want := ""
			a.cosMutateState(s, func() {
				cur := cosAskGet()
				seq = cur.modelSeq[section]
				want = cur.modelSel[section]
				if want == "" {
					want = cur.modelOrig[section] // 「默认」= 还原机器人默认模型
				}
			})
			if want == "" {
				return // 无偏好也无默认可还原：不动
			}
			ctx, cancel := context.WithTimeout(a.ctxOrBg(), cosAskHTTPTimeout)
			_, err := c.UpdateThread(ctx, tid, map[string]any{"model": want})
			cancel()
			again := false
			a.cosMutateState(s, func() {
				cur := cosAskGet()
				if cur.modelSeq[section] != seq {
					again = true // 用户又选了新的：外循环取最新
					return
				}
				if err != nil {
					cur.modelSel[section] = "" // 失败回滚：显示回到轮询真值
					cur.err = "切换模型失败：" + err.Error()
				}
			})
			if !again {
				return
			}
		}
	}()
}

// cosAskModelPicker 底部模型按钮 + 弹出菜单。按钮显示友好名（cosAskModelLabel），
// 悬停 tooltip 给技术原文（原始 Key，只在与显示名不同时出现）；点击弹出菜单：
// 「默认（跟随机器人）」+ 模型列表（按 provider 分组、当前项打勾），
// 加载中/加载失败中文提示+重试，选中即 PATCH 线程模型并关菜单。
// 四个分区共用 cos_agent.go 这一处底部栏，改这里全部生效。
func (a *App) cosAskModelPicker(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAskGet()
	section := st.section
	eff := cosAskModelShown(st, section)
	label := "默认模型"
	if eff != "" {
		label = cosAskModelLabel(eff, st.models)
	}
	open := st.modelMenuOpen
	trig := ui.ButtonBase(c.Key("cos-ask-model")).Shrink(0).AlignItems(ui.Center).Gap(3.25).
		Padding(3.25, 6.5).Radius(radiusMd).Label(label + "，切换模型")
	hov := trig.Hovered()
	bg := ui.Color{}
	if hov || open {
		bg = p.Muted.Alpha(0.5)
	}
	fg := p.MutedForeground
	if hov || open {
		fg = p.Foreground
	}
	trig.Background(fadeColor(trig, "bg", bg, hoverDuration))
	trig.Children(func() {
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(fg).
			MaxLines(1).Ellipsis("…").MaxWidth(170)
		ui.Icon(c, luChevronDown).Size(9.75, 9.75).Shrink(0).TextColor(fg).Opacity(0.55)
	})
	if trig.Clicked() {
		open = !open
		st.modelMenuOpen = open
		if open {
			a.cosAskModelLoad(s)
		}
	}
	// 技术原文 tooltip：只有显示名与原始 Key 不同才值得挂（不重复啰嗦）。
	if eff != "" && label != eff {
		mrTipBase(c, trig, "cos-ask-model:"+eff, 0.5, 1, 0, slide, func(tip ui.Element) { // mr_tips.go
			tipShadow(tip.AttachTo(trig, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 6, 0).
				Padding(4.875, 9.75).Radius(radiusMd).Background(p.Popover).Border(1, p.Border), p)
			tip.Children(func() {
				ui.Text(c, eff).Font(theme.FontMono).FontSize(13 * 2 / 3.0).LineHeight(1.3).
					TextColor(p.PopoverForeground).NoWrap()
			})
		})
	}
	ui.PopoverBase(c, trig, &open, func(panel ui.Element) {
		panel.Margin(sgMenuGap, 0, 0, 0)
		popShadow(panel.Width(272).Radius(radiusMd).Clip().Background(p.Popover).Border(1, p.Border), p)
		panel.Children(func() {
			ui.Column(c).Padding(3.25).Children(func() {
				a.cosAskModelRow(c, p, s, section, "", "默认（跟随机器人）", true)
				ui.Row(c).FillWidth().Shrink(0).Height(1).Margin(3.25, 0).Background(p.Border)
				switch {
				case st.modelsAsking:
					ui.Text(c, "加载模型中…").FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).
						Padding(sgMenuItemPadY, sgMenuItemPadX)
				case st.modelsErr != "":
					ui.Text(c, "模型列表加载失败："+cosHumanErrorText(st.modelsErr)).
						FontSize(textSm).LineHeight(lhSm).TextColor(p.Destructive).
						Padding(sgMenuItemPadY, sgMenuItemPadX).Wrap()
					retry := ui.ButtonBase(c.Key("cos-ask-model-retry")).Padding(sgMenuItemPadY, sgMenuItemPadX).
						Radius(radiusSm).Label("重试")
					retry.Children(func() {
						ui.Text(c, "重试").FontSize(textSm).LineHeight(lhSm).TextColor(p.Primary)
					})
					if retry.Clicked() {
						a.cosAskModelLoad(s)
					}
				case len(st.models) == 0:
					ui.Text(c, "暂无可用模型").FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).
						Padding(sgMenuItemPadY, sgMenuItemPadX)
				default:
					a.cosAskModelList(c, p, s, section, eff)
				}
			})
		})
	})
	// 菜单被外点/Esc 关掉（PopoverBase 会把 &open 翻成 false）：同步回状态。
	if !open && st.modelMenuOpen {
		st.modelMenuOpen = false
	}
}

// cosAskModelList 菜单模型列表：按 provider 分组（选中模型所在组排最前），
// 每行友好名+打勾当前项；点选即 cosAskPickModel（PATCH 线程模型）。
func (a *App) cosAskModelList(c *ui.Context, p *theme.Palette, s *cosPanel, section, eff string) {
	st := cosAskGet()
	var order []string
	groups := map[string][]*api.Model{}
	for i := range st.models {
		m := &st.models[i]
		prov := cosAskCleanProvider(m.ProviderName)
		if prov == "" {
			prov = cosAskPrettyProvider(m.ProviderID)
		}
		if _, ok := groups[prov]; !ok {
			order = append(order, prov)
		}
		groups[prov] = append(groups[prov], m)
	}
	// 选中模型所在的组排最前（稳定序，其余保持 API 顺序）。
	selProv := ""
	for i := range st.models {
		if st.models[i].Key() == eff {
			selProv = cosAskCleanProvider(st.models[i].ProviderName)
			if selProv == "" {
				selProv = cosAskPrettyProvider(st.models[i].ProviderID)
			}
			break
		}
	}
	if selProv != "" {
		for i, g := range order {
			if g == selProv && i > 0 {
				copy(order[1:i+1], order[:i])
				order[0] = g
				break
			}
		}
	}
	ui.Scroll(c.Key("cos-ask-model-list")).MaxHeight(300).Children(func() {
		ui.Column(c).Padding(0, 0, 0, 0).Children(func() {
			for _, prov := range order {
				ui.Text(c, prov).FontSize(textXs).FontWeight(500).LineHeight(lhXs).
					TextColor(p.MutedForeground).Padding(sgMenuItemPadY+1, sgMenuItemPadX)
				for _, m := range groups[prov] {
					a.cosAskModelRow(c, p, s, section, m.Key(), cosAskPrettyModelName(m.Name, m.ID), false)
				}
			}
		})
	})
}

// cosAskModelRow 菜单一行：defaultRow 是「默认（跟随机器人）」，否则是模型行。
// 当前项打勾（luCheck），点选走 cosAskPickModel。
func (a *App) cosAskModelRow(c *ui.Context, p *theme.Palette, s *cosPanel, section, key, label string, defaultRow bool) {
	st := cosAskGet()
	var checked bool
	if defaultRow {
		checked = st.modelSel[section] == ""
	} else {
		checked = key == cosAskModelShown(st, section)
	}
	it := ui.ButtonBase(c.Key("cos-ask-model-row-"+key+"-"+label)).Padding(sgMenuItemPadY, sgMenuItemPadX).
		Gap(sgIconX).Radius(radiusSm).AlignItems(ui.Center).Justify(ui.Start).Label(label)
	if it.Hovered() {
		it.Background(hoverFill(p))
	}
	it.Children(func() {
		op := float32(0)
		if checked {
			op = 1
		}
		ui.Icon(c, luCheck).Size(13, 13).Shrink(0).TextColor(p.PopoverForeground).Opacity(op)
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).TextColor(p.PopoverForeground).
			MaxLines(1).Ellipsis("…").Shrink(1)
	})
	if it.Clicked() {
		a.cosAskPickModel(s, section, key)
	}
}
