package app

// Alma 整体 UI 共享 P0（2027-01-02）守卫：
//   C-02 语义色 AA（浅/深/软深 + pill 色 + 链接色）
//   C-01 盛包工作台窄屏抽屉（共享 cosWBRightLayoutFor + 390/768 抽屉开合/不挤压）
//   C-03 cosOrcaHeader 窄屏溢出（560/640 折叠可点、720 完整显示、无 w=0/越界）
//   C-04 图标唯一（15 个缺省盾牌补齐、UVD 侧栏 13/右栏 11/盛包右栏 11 互不相同）

import (
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- C-02 语义色 AA ----

func TestCosSemanticContrastAA(t *testing.T) {
	check := func(tag string, p *theme.Palette) {
		sem := cosSemantic(p)
		type pair struct {
			name   string
			fg, bg ui.Color
		}
		pairs := []pair{
			{"danger/card", sem.Danger, p.Card},
			{"danger/bg", sem.Danger, p.Background},
			{"danger/dangerBg", sem.Danger, sem.DangerBg},
			{"success/card", sem.Success, p.Card},
			{"success/bg", sem.Success, p.Background},
			{"success/successBg", sem.Success, sem.SuccessBg},
			{"warning/card", sem.Warning, p.Card},
			{"warning/bg", sem.Warning, p.Background},
			{"warning/warningBg", sem.Warning, sem.WarningBg},
			{"info/card", sem.Info, p.Card},
			{"info/infoBg", sem.Info, sem.InfoBg},
			{"orange/orangeBg", sem.OrangeInk, sem.OrangeBg},
			{"neutral/card", sem.NeutralInk, p.Card},
			{"neutral/neutralBg", sem.NeutralInk, sem.NeutralBg},
			{"pillRed", sem.PillRed, sem.PillRedBg},
			{"pillAmber", sem.PillAmber, sem.PillAmberBg},
			{"pillGreen", sem.PillGreen, sem.PillGreenBg},
			{"pillBlue", sem.PillBlue, sem.PillBlueBg},
			{"pillNeutral", sem.PillNeutral, sem.PillNeutralBg},
			{"link/card", sem.Link, p.Card},
			{"link/bg", sem.Link, p.Background},
			{"onPrimary/primary", sem.OnPrimary, sem.PrimaryBg},
		}
		for _, tc := range pairs {
			if r := contrastRatio(tc.fg, tc.bg); r < 4.5 {
				t.Errorf("%s %s 对比度 %.2f < 4.5", tag, tc.name, r)
			}
		}
		for _, tone := range []string{"red", "amber", "green", "blue", "default"} {
			fg, bg := cosOrcaTone(p, tone)
			if r := contrastRatio(fg, bg); r < 4.5 {
				t.Errorf("%s cosOrcaTone(%s) 对比度 %.2f < 4.5", tag, tone, r)
			}
		}
		// 三个状态色函数都必须直接来自语义单源。
		for name, got := range map[string]ui.Color{
			"cosIndGreen": cosIndGreen(p), "cvIndAmber": cvIndAmber(p), "cvIndRed": cvIndRed(p),
			"cosWBOrangeInk": cosWBOrangeInk(p), "cosPrimaryInk": cosPrimaryInk(p),
		} {
			if r := contrastRatio(got, p.Card); r < 4.5 {
				t.Errorf("%s %s/card 对比度 %.2f < 4.5", tag, name, r)
			}
		}
		if got := cosIndGreen(p); got != sem.Success {
			t.Errorf("%s cosIndGreen 不是语义单源 %v != %v", tag, got, sem.Success)
		}
		if got := cvIndAmber(p); got != sem.Warning {
			t.Errorf("%s cvIndAmber 不是语义单源 %v != %v", tag, got, sem.Warning)
		}
		if got := cvIndRed(p); got != sem.Danger {
			t.Errorf("%s cvIndRed 不是语义单源 %v != %v", tag, got, sem.Danger)
		}
	}
	check("light", theme.Light())
	check("dark", theme.Dark())
	check("softdark", theme.SoftDark())

	if got := theme.Light().Destructive; got != (ui.Hex("#c62f2f")) {
		t.Errorf("浅色 Destructive = %v，want #c62f2f", got)
	}
	if got := cosSemantic(theme.Dark()).Link; got != (ui.Hex("#5aa2ff")) {
		t.Errorf("深色 Link = %v，want #5aa2ff", got)
	}
}

// cosP0MaybeShot 可选截图（ALMA_UI_P0_SHOT_DIR 指向项目 artifacts 目录时写出 PNG）。
func cosP0MaybeShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("ALMA_UI_P0_SHOT_DIR"))
	if dir == "" || tt == nil {
		return
	}
	img := tt.Image()
	if img == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("mkdir shot dir: %v", err)
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Logf("create shot: %v", err)
		return
	}
	_ = png.Encode(f, img)
	_ = f.Close()
}

func readAppSource(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("读 %s 失败: %v", name, err)
	}
	return string(b)
}

// C-02：共享 token 源里不再留有未达 AA 的旧状态色 hex。
func TestCosSemanticTokenSourceHasNoLegacyHex(t *testing.T) {
	files := []string{
		"cos_style.go", "chatview_indicators.go", "cos_wb_orca_frame.go", "cos_unified_workbench.go",
	}
	for _, f := range files {
		src := readAppSource(t, f)
		for _, bad := range []string{"#d64545", "#4e8f63", "#cba887", "#b37c77", "#c28e8b", "#d3bb93"} {
			if strings.Contains(strings.ToLower(src), bad) {
				t.Errorf("%s 仍残留旧状态色 %s（应读 theme.Semantic）", f, bad)
			}
		}
	}
}

// 状态语义色视觉样张（可选截图；本身也是渲染冒烟：浅/深两套 pill + 语义文字）。
func TestCosSemanticSwatchesProbe(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *theme.Palette
	}{{"light", theme.Light()}, {"dark", theme.Dark()}} {
		p := tc.p
		toneNames := []string{"红", "琥珀", "绿", "蓝", "默认"}
		tones := []string{"red", "amber", "green", "blue", "default"}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(420).Height(240).Padding(16).Gap(10).Background(p.Background).Children(func() {
				ui.Text(c, "语义色样张 · "+tc.name).FontSize(15).FontWeight(600).TextColor(p.Foreground)
				ui.Row(c).Gap(6).Children(func() {
					for i, tone := range tones {
						cosOrcaPill(c, p, toneNames[i], tone)
					}
				})
				sem := cosSemantic(p)
				ui.Row(c).Gap(12).Children(func() {
					ui.Text(c, "错误").FontSize(13).FontWeight(600).TextColor(sem.Danger)
					ui.Text(c, "成功").FontSize(13).FontWeight(600).TextColor(sem.Success)
					ui.Text(c, "警告").FontSize(13).FontWeight(600).TextColor(sem.Warning)
					ui.Text(c, "信息").FontSize(13).FontWeight(600).TextColor(sem.Info)
					ui.Text(c, "链接").FontSize(13).FontWeight(600).TextColor(sem.Link)
				})
				ui.Text(c, "页面正文 Foreground on Background").FontSize(13).TextColor(p.Foreground)
			})
		}, 420, 240)
		tt.Frame()
		cosP0MaybeShot(t, tt, "semantic-colors-"+tc.name+".png")
		if !tt.HasText("错误") || !tt.HasText("链接") || !tt.HasText("语义色样张") {
			t.Errorf("%s 语义样张缺文本：%v", tc.name, tt.Texts())
		}
	}
}

// ---- C-04 图标唯一 ----

var (
	cosIconTagRe  = regexp.MustCompile(`<([a-zA-Z]+)([^>]*)>`)
	cosIconAttrRe = regexp.MustCompile(`([a-zA-Z:_-]+)\s*=\s*"([^"]*)"`)
	cosIconTokRe  = regexp.MustCompile(`[a-zA-Z]|-?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`)
	cosIconNumRe  = regexp.MustCompile(`-?(?:\d+\.?\d*|\.\d+)`)
	cosSVGArity   = map[byte]int{'m': 2, 'l': 2, 'h': 1, 'v': 1, 'c': 6, 's': 4, 'q': 4, 't': 2, 'a': 7, 'z': 0}
)

func cosIconNum(s string) string {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s
}

// cosIconNormPath 规范化 SVG path：隐式命令展开 + 数字归一（m9 14 2 2 4-4 ≡ m9 14l2 2l4-4）。
func cosIconNormPath(d string) string {
	toks := cosIconTokRe.FindAllString(d, -1)
	var out []string
	cur := byte(0)
	i := 0
	readN := func(n int) []string {
		args := make([]string, 0, n)
		for k := 0; k < n && i < len(toks); k++ {
			if len(toks[i]) == 1 && ((toks[i][0] >= 'a' && toks[i][0] <= 'z') || (toks[i][0] >= 'A' && toks[i][0] <= 'Z')) {
				break
			}
			args = append(args, cosIconNum(toks[i]))
			i++
		}
		return args
	}
	for i < len(toks) {
		t := toks[i]
		if len(t) == 1 && ((t[0] >= 'a' && t[0] <= 'z') || (t[0] >= 'A' && t[0] <= 'Z')) {
			cur = t[0]
			i++
			if cur == 'z' || cur == 'Z' {
				out = append(out, "Z")
				cur = 0
				continue
			}
			n := cosSVGArity[byte(strings.ToLower(string(cur))[0])]
			args := readN(n)
			out = append(out, string(cur)+":"+strings.Join(args, ","))
			if cur == 'm' {
				cur = 'l'
			} else if cur == 'M' {
				cur = 'L'
			}
			continue
		}
		if cur == 0 {
			i++
			continue
		}
		n := cosSVGArity[byte(strings.ToLower(string(cur))[0])]
		args := readN(n)
		if len(args) == 0 {
			i++
			continue
		}
		out = append(out, string(cur)+":"+strings.Join(args, ","))
	}
	return strings.Join(out, "|")
}

// cosIconGeometrySig 归一化 lucide body 的几何签名（忽略表现属性、属性顺序、自闭合/成对标签、
// 空白与 path 隐式命令；rect 缺 ry 时按 SVG 语义补 ry=rx）。两枚不同变量画同一图形会得到同一签名。
func cosIconGeometrySig(body string) string {
	var els []string
	for _, m := range cosIconTagRe.FindAllStringSubmatch(body, -1) {
		tag := strings.ToLower(m[1])
		if tag == "g" || tag == "svg" {
			continue
		}
		attrs := map[string]string{}
		for _, am := range cosIconAttrRe.FindAllStringSubmatch(m[2], -1) {
			k, v := strings.ToLower(am[1]), am[2]
			switch k {
			case "fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin", "class":
				continue
			case "d":
				v = cosIconNormPath(v)
			case "points":
				nums := cosIconNumRe.FindAllString(v, -1)
				for i := range nums {
					nums[i] = cosIconNum(nums[i])
				}
				v = strings.Join(nums, ",")
			default:
				if cosIconNumRe.MatchString(v) && len(cosIconNumRe.FindAllString(v, -1)) == 1 {
					v = cosIconNum(v)
				}
			}
			attrs[k] = v
		}
		if tag == "rect" {
			if rx, ok := attrs["rx"]; ok {
				if _, ok2 := attrs["ry"]; !ok2 {
					attrs["ry"] = rx
				}
			}
		}
		keys := make([]string, 0, len(attrs))
		for k := range attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+"="+attrs[k])
		}
		els = append(els, tag+"("+strings.Join(parts, ",")+")")
	}
	return strings.Join(els, ";")
}

func cosIconSig(t *testing.T, svg *ui.SVG) string {
	t.Helper()
	if svg == nil {
		return ""
	}
	body, ok := lucideBodyOf(svg)
	if !ok {
		t.Fatalf("图标 %p 不在 lucide 注册表（无法做几何去重）", svg)
	}
	return cosIconGeometrySig(body)
}

func cosAssertIconSetUnique(t *testing.T, label string, items []struct{ sec, name string }) {
	t.Helper()
	seen := map[string]string{}
	ptr := map[*ui.SVG]string{}
	for _, it := range items {
		ic := cosSectionIcon(it.sec)
		if ic == nil || ic == cosIShield {
			t.Errorf("%s %s（%s）图标为空/默认盾牌", label, it.name, it.sec)
			continue
		}
		if prev, ok := ptr[ic]; ok {
			t.Errorf("%s %s 与 %s 共用同一图标指针", label, it.name, prev)
		}
		ptr[ic] = it.name
		sig := cosIconSig(t, ic)
		if prev, ok := seen[sig]; ok {
			t.Errorf("%s %s 与 %s 几何图形相同（不同变量同一 lucide path）", label, it.name, prev)
		}
		seen[sig] = it.name
	}
}

func TestCosIconMapUnique(t *testing.T) {
	// 此前 15 个落默认盾牌的分区必须全部有显式图标，且不得再返回 cosIShield。
	filled := []string{
		cosSecReconcile, cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps,
		cosSecWorkLedger, cosSecKanban, cosSecPlatformAdmin, cosSecInbox, cosSecTodo,
		cosSecApprovals, cosSecOrderMonitor, cosSecLearning, cosSecLedger, cosSecProprietary,
	}
	for _, sec := range filled {
		ic := cosSectionIcon(sec)
		if ic == nil {
			t.Errorf("cosSectionIcon(%s) = nil", sec)
			continue
		}
		if sec != cosSecPlatformAdmin && ic == cosIShield {
			t.Errorf("cosSectionIcon(%s) 仍落默认盾牌", sec)
		}
	}
	// 盛包侧栏（cosRoleNavEntries：我的工作/工作台/全部任务/订单/客户/库存/总览/分析/资料与规则/通知归档/AI 助手）
	// 同屏图标必须两两不同（含几何签名相等：我的工作 ≠ 工作台 inbox）。
	shenbao := make([]struct{ sec, name string }, 0, 12)
	for _, e := range cosRoleNavEntries() {
		shenbao = append(shenbao, struct{ sec, name string }{e.Sec, e.Label})
	}
	if len(shenbao) < 11 {
		t.Fatalf("盛包侧栏条目数 = %d，want ≥11", len(shenbao))
	}
	cosAssertIconSetUnique(t, "盛包侧栏", shenbao)

	// UVD 侧栏 13 行（12 项 + 协同看板）图标两两不同，无默认盾牌。
	side := make([]struct{ sec, name string }, 0, len(cosUVDNavItems)+1)
	for _, it := range cosUVDNavItems {
		side = append(side, struct{ sec, name string }{it.sec, it.label})
	}
	side = append(side, struct{ sec, name string }{cosSecKanban, "看板"})
	if len(side) != 13 {
		t.Fatalf("UVD 侧栏条目数 = %d，want 13", len(side))
	}
	cosAssertIconSetUnique(t, "UVD 侧栏", side)

	// UVD 右栏 11 tab 图标两两不同。
	uvdTabs := make([]struct{ sec, name string }, 0, len(cosUVDRightTabDefs))
	for _, td := range cosUVDRightTabDefs {
		uvdTabs = append(uvdTabs, struct{ sec, name string }{td.sec, td.label})
	}
	cosAssertIconSetUnique(t, "UVD 右栏", uvdTabs)

	// 盛包右栏 11 tab 图标也应两两不同且不落默认盾牌（含几何签名）。
	seen := map[string]string{}
	ptr := map[*ui.SVG]string{}
	for _, td := range cosWBRightTabDefs {
		if td.icon == nil || td.icon == cosIShield {
			t.Errorf("盛包右栏 %s 图标为空/默认盾牌", td.label)
			continue
		}
		if prev, ok := ptr[td.icon]; ok {
			t.Errorf("盛包右栏 %s 与 %s 共用同一图标指针", td.label, prev)
		}
		ptr[td.icon] = td.label
		sig := cosIconSig(t, td.icon)
		if prev, ok := seen[sig]; ok {
			t.Errorf("盛包右栏 %s 与 %s 几何图形相同", td.label, prev)
		}
		seen[sig] = td.label
	}

	// 全量映射级唯一：cosSectionIcon 的所有已映射分区（不同屏也尽量不复用同一图形；
	// 同屏唯一是最低线，这里是更严的映射级唯一，新增分区若复用已有图标会在此暴露）。
	all := []struct{ sec, name string }{
		{cosSecWorkbench, "工作台"}, {cosSecWork, "今日工作"}, {cosSecFollow, "跟单"}, {cosSecAI, "AI 助手"},
		{cosSecBrief, "总览"}, {cosSecPatrol, "巡检"}, {cosSecAlerts, "报警"}, {cosSecOpsAlerts, "无人车报警"},
		{cosSecNotify, "通知"}, {cosSecOrders, "订单"}, {cosSecCustomers, "客户"}, {cosSecInventory, "库存"},
		{cosSecKPI, "KPI"}, {cosSecAnalysis, "分析"}, {cosSecBoard, "全部任务"}, {cosSecMentions, "通知归档"},
		{cosSecWorkspaceFiles, "资料与规则"}, {cosSecSettings, "设置"}, {cosSecRules, "规则"},
		{cosSecApprovalCenter, "审批中心"}, {cosSecOnboarding, "引导"}, {cosSecWorkflows, "流程"},
		{cosSecAutomations, "自动化"}, {cosSecNotices, "公告"}, {cosSecSources, "数据源"},
		{cosSecConnectors, "连接器"}, {cosSecCapabilities, "能力"}, {cosSecPluginTools, "插件工具"},
		{cosSecApps, "应用"}, {cosSecConfigCenter, "配置中心"}, {cosSecSystem, "系统安全"},
		{cosSecSysExtra, "系统扩展"}, {cosSecSsoGroups, "SSO 组"}, {cosSecOpsIntel, "运维与智能"},
		{cosSecLlmGateway, "LLM 网关"}, {cosSecMembers, "成员"}, {cosSecMy2FA, "2FA"},
		{cosSecReconcile, "财务对账"}, {cosSecVehicles, "车辆"}, {cosSecPlan, "排布"},
		{cosSecBilling, "计费"}, {cosSecVehicleOps, "线路车效"}, {cosSecWorkLedger, "工作账本"},
		{cosSecKanban, "看板"}, {cosSecPlatformAdmin, "系统管理"}, {cosSecInbox, "工作台(待办)"},
		{cosSecTodo, "待办"}, {cosSecApprovals, "审批"}, {cosSecOrderMonitor, "订单监控"},
		{cosSecLearning, "学习"}, {cosSecLedger, "决策账"}, {cosSecProprietary, "专有智能"},
	}
	seenAll := map[string]string{}
	for _, it := range all {
		ic := cosSectionIcon(it.sec)
		if ic == nil {
			t.Errorf("分区 %s 返回 nil 图标", it.name)
			continue
		}
		if it.sec != cosSecPlatformAdmin && ic == cosIShield {
			t.Errorf("分区 %s 落默认盾牌", it.name)
		}
		sig := cosIconSig(t, ic)
		if prev, ok := seenAll[sig]; ok {
			t.Errorf("映射级重复：%s 与 %s 几何图形相同", it.name, prev)
		}
		seenAll[sig] = it.name
	}
	if len(seenAll) != len(all) {
		t.Errorf("映射级唯一签名字数 = %d，want %d", len(seenAll), len(all))
	}
}

// ---- C-01 断点与盛包窄屏抽屉 ----

func TestCosWBRightLayoutBreakpoints(t *testing.T) {
	for _, tc := range []struct {
		winW, side float32
		want       cosWBRightLayoutMode
	}{
		{1440, 0, cosWBRightLayoutDocked},
		{1440, 286, cosWBRightLayoutDocked},
		{1024, 0, cosWBRightLayoutDocked},
		{1024, 286, cosWBRightLayoutDrawer},
		{768, 0, cosWBRightLayoutDrawer},
		{768, 260, cosWBRightLayoutDrawer},
		{390, 0, cosWBRightLayoutDrawer},
		{0, 0, cosWBRightLayoutDocked},
	} {
		if got := cosWBRightLayoutFor(tc.winW, tc.side); got != tc.want {
			t.Errorf("cosWBRightLayoutFor(%v,%v) = %v, want %v", tc.winW, tc.side, got, tc.want)
		}
		// 无人车旧函数委托同一断点，旧行为不变。
		if got := cosUVDLayoutFor(tc.winW, tc.side); got != tc.want {
			t.Errorf("cosUVDLayoutFor(%v,%v) = %v, want %v", tc.winW, tc.side, got, tc.want)
		}
	}
}

func cosWBSharedRenderAt(t *testing.T, a *App, panel *cosPanel, width, height int) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(width)).Height(float32(height)).Children(func() {
			a.cosUnifiedWorkbenchContent(c, panel, themeLightForTest())
		})
	}, width, height)
	tt.Frame()
	return tt
}

func cosWBSharedSetup(t *testing.T, width int) (*App, *cosPanel, *cosWorkInboxState, *cosWBState) {
	t.Helper()
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbp0-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(8))
	_ = width
	return &App{}, panel, wi, wb
}

func TestCosWorkbenchNarrowDrawer(t *testing.T) {
	const itemTitle = "10720 申请改期到 12-31"
	for _, width := range []int{390, 768} {
		a, panel, _, wb := cosWBSharedSetup(t, width)
		if width == 768 {
			// 模拟 768 含 Alma 侧栏（250 + 10 占用）：更窄，仍必须走抽屉。
			a.sidebarShown = true
			a.sb.inited = true
			a.sb.width = 250
		}
		tt := cosWBSharedRenderAt(t, a, panel, width, 900)
		cosP0MaybeShot(t, tt, "shengbao-workbench-"+itoa(width)+".png")
		texts := strings.Join(tt.Texts(), "\n")
		if strings.Contains(texts, itemTitle) {
			t.Fatalf("width %d: 窄屏右栏不应默认并排（待办项不应出现）\n%s", width, texts)
		}
		// 中栏宽度 ≥300：会话主列在抽屉形态下占满，摘要/正文文本宽度应达到 300+。
		maxMainW := float32(0)
		for _, probe := range []string{
			"有 1 件事需要你拍板；另外 7 件正在处理，1 件在等结果。今天已关闭 2 件。",
			"清单已经在右侧按进度分好；点一条就能处理。",
		} {
			for _, r := range tt.FindAll(probe) {
				if r.W > maxMainW {
					maxMainW = r.W
				}
			}
		}
		if maxMainW < 300 {
			t.Errorf("width %d: 中栏可用宽 %.1f < 300（会话列仍被挤压）", width, maxMainW)
		}
		if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
			t.Errorf("width %d: 关闭态文本横向溢出：%v", width, over)
		}
		// 标题带抽屉入口：H ≥44。
		maxH := float32(0)
		for _, r := range tt.FindAll("待办") {
			if r.H > maxH {
				maxH = r.H
			}
		}
		if maxH < 44 {
			t.Errorf("width %d: 标题带「待办」抽屉按钮高度 %.1f < 44", width, maxH)
		}
		if err := tt.Click("待办"); err != nil {
			t.Fatalf("width %d: 点标题带抽屉入口失败: %v", width, err)
		}
		tt.Frame()
		cosP0MaybeShot(t, tt, "shengbao-workbench-"+itoa(width)+"-drawer.png")
		open := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"模块 · 待办", itemTitle, "关闭"} {
			if !strings.Contains(open, want) {
				t.Errorf("width %d: 抽屉打开缺 %q\n%s", width, want, open)
			}
		}
		if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
			t.Errorf("width %d: 抽屉打开时文本横向溢出：%v", width, over)
		}
		if !wb.rightDrawerOpen {
			t.Errorf("width %d: rightDrawerOpen = false, want true", width)
		}
		// Esc 关闭抽屉并回到会话。
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		closed := strings.Join(tt.Texts(), "\n")
		if strings.Contains(closed, "模块 · 待办") || strings.Contains(closed, itemTitle) {
			t.Errorf("width %d: Esc 应关闭抽屉\n%s", width, closed)
		}
		if wb.rightDrawerOpen {
			t.Errorf("width %d: Esc 后 rightDrawerOpen 仍为 true", width)
		}
		// 再打开用「关闭」按钮关。
		if err := tt.Click("待办"); err != nil {
			t.Fatalf("width %d: 二次点抽屉入口失败: %v", width, err)
		}
		tt.Frame()
		if err := tt.Click("关闭"); err != nil {
			t.Fatalf("width %d: 点抽屉关闭失败: %v", width, err)
		}
		tt.Frame()
		if strings.Contains(strings.Join(tt.Texts(), "\n"), "模块 · 待办") {
			t.Errorf("width %d: 点「关闭」应关抽屉", width)
		}
		// 遮罩点击也能关。
		if err := tt.Click("待办"); err != nil {
			t.Fatalf("width %d: 三次点抽屉入口失败: %v", width, err)
		}
		tt.Frame()
		tt.ClickAt(4, 450)
		tt.Frame()
		if strings.Contains(strings.Join(tt.Texts(), "\n"), "模块 · 待办") {
			t.Errorf("width %d: 点遮罩应关抽屉", width)
		}
	}
}

func TestCosWorkbenchDrawerAt1024WithSidebar(t *testing.T) {
	// 1024 窗口含侧栏 286（占用 296）：1024-296=728 < 780 → 抽屉（与 UVD 1024/286 同口径）。
	a, panel, _, _ := cosWBSharedSetup(t, 1024)
	a.sidebarShown = true
	a.sb.inited = true
	a.sb.width = 286
	tt := cosWBSharedRenderAt(t, a, panel, 1024, 900)
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "10720 申请改期到 12-31") {
		t.Fatalf("1024+侧栏 286: 右栏不应并排（应改抽屉）")
	}
	maxH := float32(0)
	for _, r := range tt.FindAll("待办") {
		if r.H > maxH {
			maxH = r.H
		}
	}
	if maxH < 44 {
		t.Errorf("1024+侧栏 286: 标题带「待办」抽屉按钮高度 %.1f < 44", maxH)
	}
	if over := cosUXOverflowTexts(tt, 1024); len(over) > 0 {
		t.Errorf("1024+侧栏 286: 文本溢出：%v", over)
	}
}

func TestCosWorkbenchWideStillDocked(t *testing.T) {
	a, panel, _, wb := cosWBSharedSetup(t, 1440)
	tt := cosWBSharedRenderAt(t, a, panel, 1440, 900)
	cosP0MaybeShot(t, tt, "shengbao-workbench-1440.png")
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "10720 申请改期到 12-31") {
		t.Errorf("1440 宽屏右栏应并排显示待办\n%s", texts)
	}
	if strings.Contains(texts, "模块 · 待办") || wb.rightDrawerOpen {
		t.Errorf("1440 宽屏不应走抽屉")
	}
	if over := cosUXOverflowTexts(tt, 1440); len(over) > 0 {
		t.Errorf("1440 宽屏文本溢出：%v", over)
	}
}

// ---- C-03 标题带窄屏溢出 ----

func TestCosHeaderNarrowNoClip(t *testing.T) {
	tabs := []cosIATab{
		{"tenants", "租户管理"},
		{"governance", "平台治理（应用）"},
		{"users", "账号与角色"},
		{"llm", "LLM 网关"},
		{"guide", "使用指南"},
	}
	oldMenus := cosOrcaHeaderMenuOpen
	t.Cleanup(func() { cosOrcaHeaderMenuOpen = oldMenus; cosOrcaHeaderFrameW = 0 })
	for _, width := range []int{560, 640, 720, 1020} {
		cosOrcaHeaderMenuOpen = map[string]bool{}
		p := themeLightForTest()
		s := &cosPanel{prefix: "hdrp0-" + itoa(width) + "-"}
		active := "tenants"
		switched, refresh, guide := 0, 0, 0
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(float32(width)).Height(700).Children(func() {
				cosOrcaHeader(c, s, p, "plat", "系统管理", "仅平台管理员 · 写操作均二次确认并写审计", "", nil,
					tabs, active, func(id string) {
						active = id
						switched++
					}, func() {
						if mgBtn(c.Key(s.key("hdrp0-guide")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "查看使用指南"}).Shrink(0).Clicked() {
							guide++
						}
						if mgBtn(c.Key(s.key("hdrp0-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
							refresh++
						}
					})
			})
		}, width, 700)
		tt.Frame()
		cosP0MaybeShot(t, tt, "orca-header-"+itoa(width)+".png")
		if over := cosUXOverflowTexts(tt, float32(width)); len(over) > 0 {
			t.Fatalf("width %d: 页头文本越界：%v", width, over)
		}
		for _, txt := range tt.Texts() {
			if strings.TrimSpace(txt) == "" {
				continue
			}
			for _, r := range tt.FindAll(txt) {
				if r.W <= 0 || r.H <= 0 {
					t.Errorf("width %d: 文本 %q 被裁成 w=%.1f h=%.1f", width, txt, r.W, r.H)
				}
				if r.X+r.W > float32(width)+1 {
					t.Errorf("width %d: 文本 %q 越界 x=%.1f w=%.1f", width, txt, r.X, r.W)
				}
			}
		}
		if width < 720 {
			// 页签折叠：经「切换页签」下拉可点全部 5 个页签。
			if r, ok := tt.Find("切换页签"); !ok {
				t.Fatalf("width %d: 缺「切换页签」下拉入口\n%s", width, strings.Join(tt.Texts(), " | "))
			} else if r.H < 44 {
				t.Errorf("width %d: 页签下拉触发按钮高 %.1f < 44", width, r.H)
			}
			if err := tt.Click("切换页签"); err != nil {
				t.Fatalf("width %d: 点切换页签失败: %v", width, err)
			}
			tt.Frame()
			cosP0MaybeShot(t, tt, "orca-header-"+itoa(width)+"-tabs-menu.png")
			menu := strings.Join(tt.Texts(), "\n")
			for _, tb := range tabs {
				if !strings.Contains(menu, tb.label) {
					t.Errorf("width %d: 页签菜单缺 %q\n%s", width, tb.label, menu)
				}
				rects := tt.FindAll(tb.label)
				if len(rects) == 0 {
					t.Errorf("width %d: 页签 %q 无矩形", width, tb.label)
					continue
				}
				// 菜单行高 44（取最后出现 = 菜单行，当前页签同文案在触发按钮上出现一次）。
				okH := false
				for _, r := range rects {
					if r.H >= 44 {
						okH = true
					}
				}
				if !okH {
					t.Errorf("width %d: 页签菜单行 %q 高度 <44：%v", width, tb.label, rects)
				}
			}
			// 点菜单里的「平台治理（应用）」真正切换 active。
			if err := tt.Click("平台治理（应用）"); err != nil {
				t.Fatalf("width %d: 点菜单页签失败: %v", width, err)
			}
			tt.Frame()
			if switched != 1 || active != "governance" {
				t.Errorf("width %d: 菜单页签未切换 switched=%d active=%q", width, switched, active)
			}
			if strings.Contains(strings.Join(tt.Texts(), "\n"), "账号与角色") {
				t.Errorf("width %d: 切换后菜单应关闭", width)
			}
			// 动作：560/640 收进「更多操作」菜单，可点真回调。
			if r, ok := tt.Find("更多操作"); !ok {
				t.Fatalf("width %d: 缺「更多操作」菜单入口", width)
			} else if r.H < 44 || r.W < 44 {
				t.Errorf("width %d: 更多操作触发按钮 %.1fx%.1f < 44x44", width, r.W, r.H)
			}
			if err := tt.Click("更多操作"); err != nil {
				t.Fatalf("width %d: 点更多操作失败: %v", width, err)
			}
			tt.Frame()
			cosP0MaybeShot(t, tt, "orca-header-"+itoa(width)+"-actions-menu.png")
			actMenu := strings.Join(tt.Texts(), "\n")
			for _, want := range []string{"查看使用指南", "刷新"} {
				if !strings.Contains(actMenu, want) {
					t.Errorf("width %d: 更多操作菜单缺 %q\n%s", width, want, actMenu)
				}
				rs := tt.FindAll(want)
				okH := false
				for _, r := range rs {
					if r.H >= 44 {
						okH = true
					}
				}
				if !okH {
					t.Errorf("width %d: 更多操作菜单行 %q 高度 <44：%v", width, want, rs)
				}
			}
			if err := tt.Click("刷新"); err != nil {
				t.Fatalf("width %d: 点菜单刷新失败: %v", width, err)
			}
			tt.Frame()
			if refresh != 1 {
				t.Errorf("width %d: 菜单「刷新」未触发回调 refresh=%d", width, refresh)
			}
			// P2：点菜单动作后自动关闭菜单（页签菜单同口径）。
			if strings.Contains(strings.Join(tt.Texts(), "\n"), "查看使用指南") {
				t.Errorf("width %d: 点菜单动作后菜单应自动关闭", width)
			}
			if err := tt.Click("更多操作"); err != nil {
				t.Fatalf("width %d: 二次点更多操作失败: %v", width, err)
			}
			tt.Frame()
			if err := tt.Click("查看使用指南"); err != nil {
				t.Fatalf("width %d: 点菜单指南失败: %v", width, err)
			}
			tt.Frame()
			if guide != 1 {
				t.Errorf("width %d: 菜单「查看使用指南」未触发回调 guide=%d", width, guide)
			}
			if strings.Contains(strings.Join(tt.Texts(), "\n"), "查看使用指南") {
				t.Errorf("width %d: 点「查看使用指南」后菜单应自动关闭", width)
			}
		} else {
			// 720/1020：完整显示 5 页签 + 2 动作。
			for _, tb := range tabs {
				rs := tt.FindAll(tb.label)
				if len(rs) == 0 {
					t.Errorf("width %d: 应完整显示页签 %q", width, tb.label)
					continue
				}
				if rs[0].W <= 0 || rs[0].X+rs[0].W > float32(width)+1 {
					t.Errorf("width %d: 页签 %q 被裁 %v", width, tb.label, rs[0])
				}
			}
			for _, want := range []string{"查看使用指南", "刷新"} {
				rs := tt.FindAll(want)
				if len(rs) == 0 || rs[0].W <= 0 || rs[0].X+rs[0].W > float32(width)+1 {
					t.Errorf("width %d: 动作 %q 不可见/被裁 %v", width, want, rs)
				}
			}
			for _, gone := range []string{"切换页签", "更多操作"} {
				if _, ok := tt.Find(gone); ok {
					t.Errorf("width %d: 宽屏不应出现折叠入口 %q", width, gone)
				}
			}
		}
	}
	cosOrcaHeaderFrameW = 0
}
