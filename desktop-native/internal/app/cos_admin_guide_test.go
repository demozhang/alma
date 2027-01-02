package app

// 系统管理「使用指南」守卫（2026-12-31）：
//   1. 结构化内容完整：7 章、关键步骤/权限矩阵/红线/标准路径都在；跳转目标都是真实 section/tab；
//   2. 平台管理员入口（系统管理 tab + 控制台侧栏）可见；点击切换章节正常；
//   3. 每个章节/步骤的跳转按钮真实切到对应页面/tab；新建数据源向导在控制台只读时隐藏并给中文说明；
//   4. 复制接入检查清单/资料模板/错误速查/文档索引有剪贴板内容 + 回执；
//   5. viewer / 非平台角色看不到指南内容与写入口（无权限文案、零请求、无假按钮）；
//   6. 源码守卫：可复制文本在非可点容器（.Selectable()）+ 复制按钮走 WriteClipboard；无租户硬分支/密钥。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosGuideReset(t *testing.T) {
	t.Helper()
	cosResetPlatformAdminState(t)
	oldGuide := cosAdminGuideSt
	cosAdminGuideSt = nil
	t.Cleanup(func() { cosAdminGuideSt = oldGuide })
	oldWiz := cosWizardSt
	cosWizardSt = nil
	t.Cleanup(func() { cosWizardSt = oldWiz })
}

func cosGuideChapterText(ch cosGuideChapter) string {
	var b strings.Builder
	b.WriteString(ch.No + " " + ch.Title + "\n" + ch.Summary + "\n")
	b.WriteString(strings.Join(ch.Intro, "\n") + "\n")
	for _, a := range ch.Actions {
		b.WriteString(a.Label + "\n")
	}
	for _, cp := range ch.Copies {
		b.WriteString(cp.Title + "\n" + cp.Button + "\n" + cp.Text + "\n")
	}
	for _, s := range ch.Steps {
		b.WriteString(s.No + " " + s.Title + "\n" + s.Body + "\n" + s.Where + "\n")
		for _, a := range s.Actions {
			b.WriteString(a.Label + "\n")
		}
	}
	for _, l := range ch.Lists {
		b.WriteString(l.Title + "\n" + strings.Join(l.Items, "\n") + "\n")
	}
	for _, tb := range ch.Tables {
		b.WriteString(tb.Title + "\n" + strings.Join(tb.Head, " | ") + "\n")
		for _, row := range tb.Rows {
			b.WriteString(strings.Join(row, " | ") + "\n")
		}
	}
	b.WriteString(strings.Join(ch.Gaps, "\n") + "\n")
	b.WriteString(strings.Join(ch.Notes, "\n") + "\n")
	return b.String()
}

func TestCosAdminGuideStructureAndContent(t *testing.T) {
	chapters := cosAdminGuideChapters()
	if len(chapters) != 7 {
		t.Fatalf("guide chapters = %d, want 7", len(chapters))
	}
	wantIDs := []string{"flow", "apps", "align", "rules", "it", "errors", "docs"}
	wantNos := []string{"①", "②", "③", "④", "⑤", "⑥", "⑦"}
	seenID := map[string]bool{}
	seenCopy := map[string]bool{}
	all := ""
	sections := map[string]bool{
		cosSecApps: true, cosSecSources: true, cosSecConfigCenter: true, cosSecCapabilities: true,
		cosSecOpsIntel: true, cosSecReconcile: true, cosSecLlmGateway: true, cosSecSettings: true,
	}
	tabs := map[string]bool{"tenants": true, "governance": true, "users": true, "llm": true}
	hasWizard := false
	for i, ch := range chapters {
		if ch.ID != wantIDs[i] || ch.No != wantNos[i] {
			t.Errorf("chapter[%d] = %s/%s, want %s/%s", i, ch.No, ch.ID, wantNos[i], wantIDs[i])
		}
		if seenID[ch.ID] {
			t.Errorf("duplicate chapter ID %q", ch.ID)
		}
		seenID[ch.ID] = true
		if strings.TrimSpace(ch.Title) == "" || strings.TrimSpace(ch.Summary) == "" {
			t.Errorf("chapter %s missing title/summary", ch.ID)
		}
		for _, cp := range ch.Copies {
			if strings.TrimSpace(cp.Key) == "" || strings.TrimSpace(cp.Button) == "" || strings.TrimSpace(cp.Text) == "" {
				t.Errorf("chapter %s has empty copy block: %+v", ch.ID, cp)
			}
			if seenCopy[cp.Key] {
				t.Errorf("duplicate copy key %q", cp.Key)
			}
			seenCopy[cp.Key] = true
		}
		checkActs := func(where string, acts []cosGuideAction) {
			for _, a := range acts {
				if strings.TrimSpace(a.Label) == "" {
					t.Errorf("%s has action with empty label", where)
				}
				switch a.Kind {
				case cosGuideActSection:
					if !sections[a.Sec] {
						t.Errorf("%s jump %q targets unknown section %q", where, a.Label, a.Sec)
					}
				case cosGuideActAdminTab:
					if !tabs[a.Tab] {
						t.Errorf("%s jump %q targets unknown admin tab %q", where, a.Label, a.Tab)
					}
				case cosGuideActWizard:
					hasWizard = true
				default:
					t.Errorf("%s jump %q has unknown kind %q", where, a.Label, a.Kind)
				}
			}
		}
		checkActs(ch.ID, ch.Actions)
		for _, s := range ch.Steps {
			if strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Body) == "" || strings.TrimSpace(s.Where) == "" {
				t.Errorf("chapter %s step %q incomplete", ch.ID, s.No)
			}
			if len(s.Actions) == 0 {
				t.Errorf("chapter %s step %q has no jump button", ch.ID, s.No)
			}
			checkActs(ch.ID+"/step "+s.No, s.Actions)
		}
		all += cosGuideChapterText(ch)
	}
	if !hasWizard {
		t.Error("guide missing 打开新建数据源向导 action")
	}

	// 关键内容存在（不编造；按客户 IT 接入指南/标准与当前前端真实按钮文案）。
	must := []string{
		// ① 一页总流程
		"一页总流程", "平台管理员", "租户所有者/运营", "租户只读账号", "客户 IT", "对接准备", "应用上架", "数据对齐六步", "规则对齐", "验收与运维",
		// ② 应用上架
		"应用上架怎么用", "＋添加应用", "app_id", "scopes", "action_scopes", "ACTION_SCOPE_REQUIRED", "治理申请", "APP_REQUEST_EXISTS",
		"安装 scope 勾选 UI 未闭环", "config_patch", "平台应用清单 catalog", "Manifest v1", "PLUGIN_MAPPING_CONFLICT", "APP_INSTALL_APPROVAL_REQUIRED",
		// ③ 数据对齐六步
		"基础信息", "连接测试（discover-fields）", "字段映射（词典 / 单位 / 转换）", "保存注册", "预览对齐（只读）", "同步与批次",
		"开始连接测试", "运行预览对齐", "手动同步", "确认同步", "source_path", "SYNC_IN_PROGRESS", "complete=false", "coverage_pct", "yuan_to_cents",
		// ④ 规则对齐与口径
		"STANDARD_OBJECT_FIELDS", "read_scope", "owner_only", "sensitive_fields", "required", "unit", "transform",
		"RULE_SETTINGS_CHANGED", "RULE_SETTINGS_READBACK_FAILED", "CONFIG_PATCH_FORBIDDEN_FIELD", "无证据不答", "LLM/Agent 只读", "semantic=false",
		// ⑤ 客户 IT 准备
		"数据源登记", "数据字典", "对象映射", "规则与口径确认", "验收清单", "复制资料模板", "missing_id_rows=0", "last_complete_scan_at",
		// ⑥ 错误/权限矩阵/红线
		"401", "403", "404", "409", "422", "SYNC_IN_PROGRESS", "INVALID_OBJECT_MAPPING", "INVALID_DATA_URL", "SSRF", "READ_ONLY_ROLE", "PURGE_REQUIRES_APPROVAL",
		"权限矩阵", "红线", "不共享管理员/个人账号", "不直连客户数据库", "不在聊天/邮件/工单/截图/文档/URL/config 里放密钥", "写回另立动作契约+审批+回读",
		// ⑦ 标准文档索引
		"标准文档索引", "docs/runbooks/客户IT数据与应用接入指南.md", "docs/runbooks/客户IT接入一页清单.md",
		"docs/specs/2026-12-31-客户IT接入标准.md", "docs/specs/2026-12-31-Orvia应用插件标准-App-Manifest-v1.md",
		"contracts/app-manifest.v1.schema.json", "docs/specs/2026-12-31-MCP应用上架数据与规则映射规范.md",
		"docs/specs/2026-12-31-OS前端模板规范（Orca源代码基线）.md", "contracts/object-registry.v1.json",
	}
	for _, want := range must {
		if !strings.Contains(all, want) {
			t.Errorf("guide content missing %q", want)
		}
	}
	// 不出现任何密钥模式（不打印密钥；本页只讲口径）。
	for _, bad := range []string{"BEGIN PRIVATE KEY", "cos_session=", "Bearer ey", "sk-live-"} {
		if strings.Contains(all, bad) {
			t.Errorf("guide content must not contain secret-like %q", bad)
		}
	}
}

func TestCosAdminGuideSourceGuards(t *testing.T) {
	renderSrc, err := os.ReadFile("cos_admin_guide.go")
	if err != nil {
		t.Fatal(err)
	}
	contentSrc, err := os.ReadFile("cos_admin_guide_content.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(renderSrc) + "\n" + string(contentSrc)
	for _, want := range []string{
		"func (a *App) cosPlatformAdminGuideTab(",
		"func (a *App) cosAdminGuideLinkButton(",
		"func (a *App) cosAdminGuideRunAction(",
		".Selectable()",
		"c.WriteClipboard(cp.Text)",
		"mgBtn(",
		"cosEnterSection(s, cosSecPlatformAdmin)",
		"cosWizardOpen(s)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("cos_admin_guide source missing %q", want)
		}
	}
	for _, bad := range []string{"cosTenantIsUnmanned", "isUVD", "TEN-72328E3AA47C47E9", "TEN-557C888A7D55476B"} {
		if strings.Contains(src, bad) {
			t.Errorf("guide must not add tenant hard-branch/real tenant id %q", bad)
		}
	}
	// 双向入口接线：相关页面必须调用 helper；控制台侧栏/系统管理必须挂使用指南。
	pages := map[string][]string{
		"cos_console.go":              {"Group: \"系统管理\"", "cosPlatformTabs()"},
		"cos_platform_admin.go":       {"cosAdminGuideLinkButton(c, s, p, \"plat-guide\")", "cosPlatformAdminGuideTab(c, s, p, st)", "{id: \"guide\", label: \"使用指南\"}"},
		"cos_apps.go":                 {"cosAdminGuideLinkButton(c, s, p, \"apps-guide\")"},
		"cos_sources.go":              {"cosAdminGuideLinkButton(c, s, p, \"sources-guide\")", "查看使用指南"},
		"cos_config_center.go":        {"cosAdminGuideLinkButton(c, s, p, \"cfg-guide\")"},
		"cos_capabilities.go":         {"cosAdminGuideLinkButton(c, s, p, \"caps-guide\")"},
		"cos_llm_gateway.go":          {"cosAdminGuideLinkButton(c, s, p, \"llm-guide\")"},
		"cos_llm_gateway_platform.go": {"查看使用指南"},
		"cos_sections.go":             {"cosAdminGuideSt = nil"},
	}
	for file, wants := range pages {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s missing %q", file, want)
			}
		}
	}
}

func TestCosAdminGuideEntryChaptersAndCopy(t *testing.T) {
	cosGuideReset(t)
	// 首个请求不应发生：state 已 loaded；给一个兜底 mock 以防 ensure 意外发请求。
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"detail":"not found"}`)
	}))
	defer srv.Close()

	panel := &cosPanel{
		client: &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-GUIDE"},
		prefix: "cosm-",
	}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab:     "tenants",
		loaded:  true,
		tenants: []cosPlatformTenant{{ID: "TEN-GUIDE", Name: "指南租户", Status: "active"}},
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1220, 2200)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"系统管理", "使用指南", "查看使用指南", "租户管理"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("platform admin entry missing %q; texts=%q", want, texts)
		}
	}
	// 点「查看使用指南」→ 进指南 tab 并渲染第①章 + 复制按钮。
	if err := tt.Click("查看使用指南"); err != nil {
		t.Fatalf("click 查看使用指南: %v", err)
	}
	tt.Frame()
	if cosPlatformAdminSt.tab != "guide" {
		t.Fatalf("after click guide tab = %q, want guide", cosPlatformAdminSt.tab)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"使用指南 · 应用上架 / 数据对齐 / 规则对齐", "一页总流程", "复制接入检查清单", "去应用市场", "去数据源", "去 LLM 网关", "去租户管理", "谁做什么（角色分工）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("guide flow chapter missing %q", want)
		}
	}

	// 逐章切换：按钮真实改状态并渲染对应关键内容。
	chapterNeedles := map[string]string{
		"apps":   "应用上架怎么用",
		"align":  "数据对齐六步向导",
		"rules":  "规则对齐与口径",
		"it":     "客户 IT 要准备什么",
		"errors": "常见错误与红线",
		"docs":   "标准文档索引",
		"flow":   "一页总流程",
	}
	for _, id := range []string{"apps", "align", "rules", "it", "errors", "docs", "flow"} {
		ch := cosAdminGuideChapters()
		var target cosGuideChapter
		for _, c := range ch {
			if c.ID == id {
				target = c
			}
		}
		btn := target.No + " " + target.Title
		if err := tt.Click(btn); err != nil {
			t.Fatalf("click chapter %q: %v", btn, err)
		}
		tt.Frame()
		if got := cosAdminGuideGetState().chapter; got != id {
			t.Fatalf("chapter state = %q, want %q", got, id)
		}
		texts = strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, chapterNeedles[id]) {
			t.Errorf("chapter %s render missing %q", id, chapterNeedles[id])
		}
	}
	if gg := hits; gg != 0 {
		t.Errorf("guide render should not hit network, hits=%d", gg)
	}
}

func TestCosAdminGuideJumpsAndCopy(t *testing.T) {
	cosGuideReset(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"detail":"not found"}`)
	}))
	defer srv.Close()
	panel := &cosPanel{
		client:  &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-GUIDE"},
		prefix:  "cosm-",
		section: cosSecPlatformAdmin,
	}
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "guide", loaded: true}
	cosAdminGuideSt = &cosAdminGuideState{chapter: "flow"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1220, 2200)

	reopenGuide := func(chapter string) {
		t.Helper()
		a.cosAdminGuideOpen(panel)
		cosAdminGuideGetState().chapter = chapter
		cosAdminGuideGetState().copyNote = ""
		tt.Frame()
	}

	// 各章节顶部跳转按钮 → 真实 section / admin tab。
	tt.Frame()
	jumps := []struct {
		label, chapter, wantSec, wantTab string
	}{
		{"去应用市场", "flow", cosSecApps, ""},
		{"去数据源", "flow", cosSecSources, ""},
		{"去映射与权限", "flow", cosSecConfigCenter, ""},
		{"去能力版本", "flow", cosSecCapabilities, ""},
		{"去 LLM 网关", "flow", cosSecPlatformAdmin, "llm"},
		{"去租户管理", "flow", cosSecPlatformAdmin, "tenants"},
		{"去平台治理（应用）", "flow", cosSecPlatformAdmin, "governance"},
		{"去账号与角色", "flow", cosSecPlatformAdmin, "users"},
		{"去数据源", "align", cosSecSources, ""},
		{"去映射与权限", "rules", cosSecConfigCenter, ""},
		{"去应用市场", "apps", cosSecApps, ""},
		{"去平台治理（应用）", "errors", cosSecPlatformAdmin, "governance"},
		{"去 LLM 网关", "docs", cosSecPlatformAdmin, "llm"},
	}
	for _, j := range jumps {
		reopenGuide(j.chapter)
		panel.section = cosSecPlatformAdmin
		cosPlatformAdminSt.tab = "guide"
		tt.Frame()
		if err := tt.Click(j.label); err != nil {
			t.Fatalf("click %q in chapter %s: %v", j.label, j.chapter, err)
		}
		if panel.section != j.wantSec {
			t.Errorf("jump %q: section = %q, want %q", j.label, panel.section, j.wantSec)
		}
		if j.wantTab != "" && cosPlatformAdminSt.tab != j.wantTab {
			t.Errorf("jump %q: admin tab = %q, want %q", j.label, cosPlatformAdminSt.tab, j.wantTab)
		}
	}

	// 新建数据源向导按钮：非控制台（平台/owner）真实打开向导并切到数据源页。
	reopenGuide("align")
	if !cosAdminGuideWizardAllowed(panel) {
		t.Fatal("non-console platform owner should allow wizard in guide")
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "打开新建数据源向导") {
		t.Fatal("align chapter missing 打开新建数据源向导 button")
	}
	if err := tt.Click("打开新建数据源向导"); err != nil {
		t.Fatalf("click 打开新建数据源向导: %v", err)
	}
	if wiz := cosWizardGetState(); !wiz.open {
		t.Error("wizard should be open after click")
	}
	if panel.section != cosSecSources {
		t.Errorf("after wizard click section = %q, want %q", panel.section, cosSecSources)
	}

	// 复制清单：剪贴板内容正确 + 回执文案 + 不跳页。
	reopenGuide("flow")
	tt.SetClipboard("")
	if err := tt.Click("复制接入检查清单"); err != nil {
		t.Fatalf("click 复制接入检查清单: %v", err)
	}
	got := tt.Clipboard()
	for _, want := range []string{"【客户 IT 接入检查清单", "一、开工前", "二、六步向导", "三、验收", "四、红线", "五、未闭环边界", "READ_ONLY_ROLE"} {
		if !strings.Contains(got, want) {
			t.Errorf("clipboard checklist missing %q", want)
		}
	}
	if panel.section != cosSecPlatformAdmin || cosPlatformAdminSt.tab != "guide" {
		t.Errorf("copy must not navigate: section=%q tab=%q", panel.section, cosPlatformAdminSt.tab)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Error("copy should show receipt (已复制)")
	}

	// 可复制文本块默认只预览 8 行，点「展开全文」能看到完整清单（仍可选中，不点按钮也能拖选）。
	reopenGuide("flow")
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "……（共 ") || strings.Contains(joined, "五、未闭环边界") {
		t.Error("copy block should default to collapsed preview")
	}
	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("click 展开全文: %v", err)
	}
	tt.Frame()
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "五、未闭环边界") || !strings.Contains(joined, "收起全文") {
		t.Error("expanded copy block should show full checklist text + 收起全文")
	}

	// 资料模板 / 错误速查与红线 / 文档索引 复制回执。
	for _, tc := range []struct {
		chapter, button string
		wants           []string
	}{
		{"it", "复制资料模板", []string{"【客户 IT 资料模板", "A 数据源登记表", "B 数据字典", "C 对象映射", "D 规则与口径确认", "E 验收清单"}},
		{"errors", "复制错误速查与红线", []string{"【客户 IT 常见错误速查", "SYNC_IN_PROGRESS", "INVALID_OBJECT_MAPPING", "【红线"}},
		{"docs", "复制文档索引", []string{"【标准文档索引", "docs/runbooks/客户IT数据与应用接入指南.md", "docs/specs/2026-12-31-客户IT接入标准.md", "contracts/app-manifest.v1.schema.json"}},
	} {
		reopenGuide(tc.chapter)
		tt.SetClipboard("")
		if err := tt.Click(tc.button); err != nil {
			t.Fatalf("click %s: %v", tc.button, err)
		}
		got := tt.Clipboard()
		for _, want := range tc.wants {
			if !strings.Contains(got, want) {
				t.Errorf("clipboard %s missing %q", tc.button, want)
			}
		}
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
			t.Errorf("%s should show receipt (已复制)", tc.button)
		}
	}
}

func TestCosAdminGuideConsoleReadOnlyAndPermissionGating(t *testing.T) {
	cosGuideReset(t)
	// 控制台模式：平台管理员钻取只读 → 向导按钮隐藏并显示中文说明（不做假按钮）。
	defer withConsoleURL("platform-admin", true)()
	plat := &cosPanel{
		client:  &cosClient{role: "owner", platform: true, tenant: "TEN-GUIDE"},
		prefix:  "cosm-",
		section: cosSecPlatformAdmin,
	}
	cosConsoleDrillSt = &cosConsoleDrillState{tenantID: "TEN-GUIDE", tenantName: "指南租户"}
	t.Cleanup(func() { cosConsoleDrillSt = nil })
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "guide", loaded: true}
	cosAdminGuideSt = &cosAdminGuideState{chapter: "align"}
	if cosAdminGuideWizardAllowed(plat) {
		t.Fatal("console mode must not allow wizard (drill-in read-only)")
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "打开新建数据源向导") {
		// 正文里有一句「当前视图不显示「打开新建数据源向导」…」的说明；这里只检查没有按钮
		// （mgBtn 的 Label 是精确的「打开新建数据源向导」）。
		for _, txt := range tt.Texts() {
			if txt == "打开新建数据源向导" {
				t.Error("console read-only guide must not render wizard button")
			}
		}
	}
	if !strings.Contains(texts, "当前视图不显示「打开新建数据源向导」") || !strings.Contains(texts, "平台控制台") {
		t.Errorf("console read-only should explain hidden wizard; texts=%q", texts)
	}
	if !strings.Contains(texts, "当前目标租户：指南租户") {
		t.Errorf("guide should show selected target tenant hint; texts=%q", texts)
	}
	if cosWizardGetState().open {
		t.Error("wizard must not open in console read-only")
	}

	// 非平台角色（owner 或 viewer）：系统管理只显示无权限；指南内容/写入口全不出现；零请求。
	_ = withConsoleURL("", false)
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	for _, role := range []string{"viewer", "owner"} {
		non := &cosPanel{
			client:  &cosClient{role: role, platform: false, base: srv.URL, hc: srv.Client(), tenant: "TEN-GUIDE"},
			prefix:  "cosm-",
			section: cosSecApps,
		}
		cosPlatformAdminSt = &cosPlatformAdminState{tab: "guide"}
		tt2 := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, non, themeLightForTest()) })
		}, 1020, 800)
		tt2.Frame()
		txt := strings.Join(tt2.Texts(), "\n")
		if !strings.Contains(txt, "无权限") {
			t.Errorf("%s: non-platform must see 无权限", role)
		}
		for _, bad := range []string{"使用指南 ·", "一页总流程", "复制接入检查清单", "打开新建数据源向导", "新建租户", "保存策略", "批准"} {
			if strings.Contains(txt, bad) {
				t.Errorf("%s: non-platform leaked %q", role, bad)
			}
		}
		// 直接调用入口/动作也是 no-op（不切页、不改 tab）。
		a.cosAdminGuideOpen(non)
		if non.section != cosSecApps {
			t.Errorf("%s: cosAdminGuideOpen must be no-op, section=%q", role, non.section)
		}
		if cosPlatformAdminSt.tab != "guide" {
			t.Errorf("%s: non-platform guide open changed tab", role)
		}
		a.cosAdminGuideRunAction(non, cosGuideTab("去租户管理", "tenants"))
		if non.section != cosSecApps {
			t.Errorf("%s: admin tab action must be no-op for non-platform", role)
		}
	}
	if hits != 0 {
		t.Errorf("non-platform render made %d requests, want 0", hits)
	}
}

func TestCosAdminGuideLinkButtonGating(t *testing.T) {
	cosGuideReset(t)
	a := &App{}
	// 非平台 owner/viewer：按钮不渲染（不出现假按钮），点击无从发生。
	for _, role := range []string{"viewer", "owner"} {
		p := &cosPanel{client: &cosClient{role: role, platform: false, tenant: "TEN-GUIDE"}, prefix: "cosm-", section: cosSecApps}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Children(func() { a.cosAdminGuideLinkButton(c, p, themeLightForTest(), "apps-guide") })
		}, 620, 200)
		tt.Frame()
		if strings.Contains(strings.Join(tt.Texts(), "\n"), "查看使用指南") {
			t.Errorf("%s: 查看使用指南 must be hidden for non-platform", role)
		}
	}
	// 平台管理员：可见且点击 → 系统管理 → 使用指南 tab。
	p := &cosPanel{client: &cosClient{role: "owner", platform: true, tenant: "TEN-GUIDE"}, prefix: "cosm-", section: cosSecApps}
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "tenants", loaded: true}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(600).Children(func() { a.cosAdminGuideLinkButton(c, p, themeLightForTest(), "apps-guide") })
	}, 620, 200)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "查看使用指南") {
		t.Fatal("platform admin should see 查看使用指南")
	}
	if err := tt.Click("查看使用指南"); err != nil {
		t.Fatalf("click 查看使用指南: %v", err)
	}
	if p.section != cosSecPlatformAdmin || cosPlatformAdminSt.tab != "guide" {
		t.Errorf("after guide link: section=%q tab=%q, want platform-admin/guide", p.section, cosPlatformAdminSt.tab)
	}
}
