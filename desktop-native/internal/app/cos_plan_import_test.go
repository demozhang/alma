package app

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosPlanImportResetState(t *testing.T, st *cosPlanImportState) {
	t.Helper()
	old := cosPlanImportSt
	cosPlanImportSt = st
	t.Cleanup(func() { cosPlanImportSt = old })
}

func cosPlanImportResetPlanState(t *testing.T, st *cosplanState) {
	t.Helper()
	old := cosplanSt
	cosplanSt = st
	t.Cleanup(func() { cosplanSt = old })
}

func TestCosPlanImportPayloadFieldsAndValidation(t *testing.T) {
	// 默认值与旧控制台/平台一致：严格模式开、覆盖重传开、强制覆盖关。
	oldState := cosPlanImportSt
	cosPlanImportSt = nil
	if def := cosPlanImportGetState(); !def.strictNoSkip || !def.overwrite || def.forceOverwrite {
		t.Errorf("默认开关 = strict:%v overwrite:%v force:%v, want true/true/false",
			def.strictNoSkip, def.overwrite, def.forceOverwrite)
	}
	cosPlanImportSt = oldState
	st := &cosPlanImportState{
		filename: "排布表.xlsx", content: []byte("xlsx-bytes"),
		taskDate: "2026-12-31", uploadCity: "青岛",
		strictNoSkip: true, overwrite: true, forceOverwrite: false,
	}
	body, err := cosPlanImportPayload(st)
	if err != nil {
		t.Fatalf("payload: %v", err)
	}
	if body["filename"] != "排布表.xlsx" {
		t.Errorf("filename = %v", body["filename"])
	}
	if got := body["content_base64"]; got != base64.StdEncoding.EncodeToString([]byte("xlsx-bytes")) {
		t.Errorf("content_base64 = %v", got)
	}
	if body["task_date"] != "2026-12-31" || body["upload_city"] != "青岛" {
		t.Errorf("date/city = %v / %v", body["task_date"], body["upload_city"])
	}
	if body["strict_no_skip"] != true || body["overwrite"] != true || body["force_overwrite"] != false {
		t.Errorf("toggle fields = %v / %v / %v", body["strict_no_skip"], body["overwrite"], body["force_overwrite"])
	}
	if body["confirm_duplicates"] != false {
		t.Errorf("confirm_duplicates = %v, want false", body["confirm_duplicates"])
	}

	bad := []struct {
		name string
		st   *cosPlanImportState
		want string
	}{
		{"无文件", &cosPlanImportState{taskDate: "2026-12-31", uploadCity: "青岛"}, "请先选择"},
		{"扩展名", &cosPlanImportState{filename: "排布.csv", content: []byte("x"), taskDate: "2026-12-31", uploadCity: "青岛"}, "只支持"},
		{"空文件", &cosPlanImportState{filename: "排布.xlsx", content: []byte{}, taskDate: "2026-12-31", uploadCity: "青岛"}, "文件为空"},
		{"日期", &cosPlanImportState{filename: "排布.xlsx", content: []byte("x"), taskDate: "2026/12/31", uploadCity: "青岛"}, "排布日期"},
		{"城市", &cosPlanImportState{filename: "排布.xlsx", content: []byte("x"), taskDate: "2026-12-31", uploadCity: "  "}, "上传城市"},
		{"8MB", &cosPlanImportState{filename: "排布.xlsx", content: make([]byte, cosPlanImportMaxBytes+1), taskDate: "2026-12-31", uploadCity: "青岛"}, "超过 8MB"},
	}
	for _, tc := range bad {
		if _, err := cosPlanImportPayload(tc.st); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want contains %q", tc.name, err, tc.want)
		}
	}

	// 文件接收：格式/空/8MB 边界（恰好 8MB 允许，8MB+1 拒绝）。
	for _, ext := range []string{"xlsx", "xls", "xlsm", "XLSX"} {
		if !cosPlanImportAllowedExt("排布." + ext) {
			t.Errorf("扩展名 %s 应允许", ext)
		}
	}
	if cosPlanImportAllowedExt("排布.csv") {
		t.Error("csv 不应允许")
	}
	acc := &cosPlanImportState{}
	if err := cosPlanImportAcceptFile(acc, "排布.xlsm", []byte("abc")); err != nil || acc.filename != "排布.xlsm" {
		t.Fatalf("accept ok: err=%v st=%+v", err, acc)
	}
	if err := cosPlanImportAcceptFile(acc, "排布.csv", []byte("abc")); err == nil {
		t.Error("错误扩展名应拒绝")
	}
	if err := cosPlanImportAcceptFile(acc, "排布.xlsx", nil); err == nil {
		t.Error("空文件应拒绝")
	}
	if err := cosPlanImportAcceptFile(acc, "排布.xlsx", make([]byte, cosPlanImportMaxBytes)); err != nil {
		t.Errorf("恰好 8MB 应允许：%v", err)
	}
	if err := cosPlanImportAcceptFile(acc, "排布.xlsx", make([]byte, cosPlanImportMaxBytes+1)); err == nil || !strings.Contains(err.Error(), "超过 8MB") {
		t.Errorf("8MB+1 应拒绝：%v", err)
	}
}

func TestCosPlanImportPreviewClientPostsJSON(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotMethod, gotCT string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath, gotMethod, gotCT = r.URL.Path, r.Method, r.Header.Get("Content-Type")
		_ = json.Unmarshal(b, &gotBody)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"source":"platform-preview","dry_run":true,
			"preview":{"created_tasks":3,"reused_updated":2,"skipped_count":1,"skipped_rows":[],"duplicate_row_warnings":[],"fake_plan_gate":{}},
			"file_stats":{"available":true,"total_rows":20,"blocks_total":8,"merged_blocks":3,"distinct_plates":12,"blank_plate_rows":2,"missing_columns":["车型"]},
			"assignment_preview":{"available":false,"reason":"平台导入预览不执行 suggest_fill"}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	body := map[string]any{
		"filename": "排布表.xlsx", "content_base64": base64.StdEncoding.EncodeToString([]byte("abc")),
		"task_date": "2026-12-31", "upload_city": "青岛", "strict_no_skip": true,
		"overwrite": true, "force_overwrite": false, "confirm_duplicates": false,
	}
	res, err := c.cosPlanImportPreviewFor("TEN-U", body)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if gotMethod != "POST" || gotPath != "/v1/tenants/TEN-U/platform/plan/import-preview" || !strings.Contains(gotCT, "application/json") {
		t.Fatalf("request = %s %s CT=%q", gotMethod, gotPath, gotCT)
	}
	mu.Lock()
	for _, k := range []string{"filename", "content_base64", "task_date", "upload_city", "strict_no_skip", "overwrite", "force_overwrite", "confirm_duplicates"} {
		if _, ok := gotBody[k]; !ok {
			t.Errorf("JSON 请求缺字段 %q：%v", k, gotBody)
		}
	}
	mu.Unlock()
	if !res.OK || !res.DryRun || res.Source != "platform-preview" {
		t.Fatalf("resp meta = %+v", res)
	}
	if n, ok := cosPlanImportPreviewInt(res.Preview, "created_tasks"); !ok || n != 3 {
		t.Errorf("created_tasks = %d ok=%v", n, ok)
	}
	if !res.FileStats.Available || res.FileStats.TotalRows != 20 || res.FileStats.MergedBlocks != 3 ||
		res.FileStats.DistinctPlates != 12 || res.FileStats.BlankPlateRows != 2 || len(res.FileStats.MissingColumns) != 1 {
		t.Errorf("file_stats = %+v", res.FileStats)
	}
	if res.AssignmentPreview.Available || !strings.Contains(res.AssignmentPreview.Reason, "suggest_fill") {
		t.Errorf("assignment_preview = %+v", res.AssignmentPreview)
	}

	// 平台 4xx 的 detail 原样透传（不吞缺列/权限/格式错误）。
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"缺列：车牌号、车型"}`)
	}))
	defer srvErr.Close()
	c2 := &cosClient{base: srvErr.URL, hc: srvErr.Client(), tenant: "TEN-U"}
	if _, err := c2.cosPlanImportPreviewFor("TEN-U", body); err == nil || !strings.Contains(err.Error(), "缺列：车牌号、车型") {
		t.Fatalf("4xx detail 未透传：%v", err)
	}
}

func cosPlanImportTestResult() *cosPlanImportPreviewResp {
	return &cosPlanImportPreviewResp{
		OK: true, Source: "platform-preview", DryRun: true,
		Preview: map[string]any{
			"created_tasks": float64(3), "new_routes": float64(1), "reused_updated": float64(2),
			"reused_kept": float64(4), "removed_trashed": float64(1), "skipped_count": float64(5),
			"skipped_cancelled": float64(1), "total_rows": float64(20), "warning_count": float64(2),
			"confirm_required":       true,
			"skipped_rows":           []any{map[string]any{"row": float64(7), "plate": "", "reason": "空车牌待派"}},
			"duplicate_row_warnings": []any{"第 9 行与第 8 行重复"},
			"warnings":               []any{map[string]any{"message": "车型列缺失"}},
			"fake_plan_gate":         map[string]any{"blocked": false, "note": "未触发"},
		},
		FileStats: cosPlanImportFileStats{
			Available: true, TotalRows: 20, BlocksTotal: 8, MergedBlocks: 3, DistinctPlates: 12,
			BlankPlateRows: 2, MissingColumns: []string{"车型"},
		},
		AssignmentPreview: cosPlanImportAssignmentPreview{
			Available: false, Reason: "平台导入预览不执行 suggest_fill；确认导入后才有任务，可在落库后运行配车预览。",
		},
	}
}

func cosPlanImportWantMetric(t *testing.T, texts, label, value string) {
	t.Helper()
	if !strings.Contains(texts, label+"\n"+value) {
		t.Errorf("预览结果缺指标 %s=%s\n%s", label, value, texts)
	}
}

func cosPlanImportNoMetric(t *testing.T, texts, label string) {
	t.Helper()
	if strings.Contains(texts, label+"\n") {
		t.Errorf("不应显示缺失/伪造的指标 %s\n%s", label, texts)
	}
}

func cosPlanImportTestPlanData() *cosplanState {
	return &cosplanState{
		tenant: "TEN-U",
		data: &cosPlanTasksResp{
			Source: "platform", Day: "2026-12-31", Date: "2026-12-31",
			Counts: cosPlanCounts{Total: 1, LatestBatchID: 1, LatestDpCount: 1},
			Rows: []cosPlanTaskRow{{
				TaskID: 1, TaskNo: "DP-261231-001", OriginName: "小橘充电站", DestName: "台湾花园营业店",
				VehiclePlate: "鲁B20132T", SurfaceStatusLabel: "待发", Matched: true, VehicleOK: true,
				CoordsOK: true, BatchID: 1,
			}},
		},
	}
}

// ⑤ 排布页入口权限 + 展开表单：owner 可见可点；viewer 不显示入口/表单；无确认导入按钮。
func TestCosPlanImportEntryPermissionAndForm(t *testing.T) {
	cosPlanImportResetPlanState(t, cosPlanImportTestPlanData())
	cosPlanImportResetState(t, &cosPlanImportState{strictNoSkip: true, taskDate: "2026-12-31"})

	renderPlan := func(role string) (*ui.Tester, string) {
		c := &cosClient{tenant: "TEN-U", tenantName: "无人车运营台账", role: role}
		panel := &cosPanel{client: c, prefix: "t-"}
		a := &App{}
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(720).Height(2200).Children(func() {
				a.cosplanContent(ctx, panel, themeLightForTest())
			})
		}, 740, 2220)
		tt.Frame()
		return tt, strings.Join(tt.Texts(), "\n")
	}

	tt, texts := renderPlan("owner")
	if _, ok := tt.Find("上传 Excel 预览"); !ok {
		t.Fatalf("owner 排布页缺「上传 Excel 预览」入口\n%s", texts)
	}
	if !strings.Contains(texts, "只读预览平台将做的改动，不会写入平台") {
		t.Errorf("排布页缺只读边界提示\n%s", texts)
	}
	for _, leak := range []string{"apply=false", "import-daily-plan", "suggest_fill", "platform-preview", "dry_run=true", "ok=true"} {
		if strings.Contains(texts, leak) {
			t.Errorf("排布页主视图不应露出技术词 %q\n%s", leak, texts)
		}
	}
	if err := tt.Click("上传 Excel 预览"); err != nil {
		t.Fatalf("click entry: %v", err)
	}
	tt.Frame()
	form := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"上传 Excel 预览", "只读预览",
		"先看清平台会怎么改与文件本身，确认前不会写入平台。",
		"仅预览，未写入平台；确认导入并生成任务后，才可由平台做配车预览（本页不提供导入/写平台按钮）。",
		"支持 .xlsx / .xls / .xlsm，单文件 ≤8MB。",
		"选择文件", "未选择文件",
		"排布日期", "上传城市",
		"严格模式", "覆盖重传", "强制覆盖", "开始预览", "只读，不写平台",
	} {
		if !strings.Contains(form, want) {
			t.Errorf("Excel 预览表单缺 %q\n%s", want, form)
		}
	}
	for _, leak := range []string{"apply=false", "import-daily-plan", "suggest_fill", "platform-preview", "dry_run=true", "ok=true", "查看技术信息"} {
		if strings.Contains(form, leak) {
			t.Errorf("表单首屏不应露出技术词/折叠内容 %q\n%s", leak, form)
		}
	}
	for _, forbid := range []string{"确认导入", "确认落库", "确认上传", "写平台", "导入并写平台"} {
		if _, ok := tt.Find(forbid); ok {
			t.Errorf("表单不应出现确认导入/写平台按钮 %q\n%s", forbid, form)
		}
	}

	// 入口可收起/展开，收起后表单消失。
	if err := tt.Click("收起 Excel 预览"); err != nil {
		t.Fatalf("click collapse: %v", err)
	}
	tt.Frame()
	collapsed := strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("开始预览"); ok {
		t.Errorf("收起后不应保留预览表单\n%s", collapsed)
	}
	if strings.Contains(collapsed, "排布日期") {
		t.Errorf("收起后不应保留日期标签\n%s", collapsed)
	}
	if _, ok := tt.Find("上传 Excel 预览"); !ok {
		t.Errorf("收起后入口按钮应恢复为「上传 Excel 预览」\n%s", collapsed)
	}
	if err := tt.Click("上传 Excel 预览"); err != nil {
		t.Fatalf("click expand: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("开始预览"); !ok {
		t.Errorf("再次展开后应显示预览表单\n%s", strings.Join(tt.Texts(), "\n"))
	}

	cosPlanImportSt = &cosPlanImportState{strictNoSkip: true, taskDate: "2026-12-31"}
	tt2, viewerTexts := renderPlan("viewer")
	if _, ok := tt2.Find("上传 Excel 预览"); ok {
		t.Errorf("viewer 不应看到 Excel 预览入口\n%s", viewerTexts)
	}
	if _, ok := tt2.Find("开始预览"); ok {
		t.Errorf("viewer 不应看到预览提交按钮\n%s", viewerTexts)
	}
	if !strings.Contains(viewerTexts, "当前角色只读：上传 Excel 预览仅负责人或运营可用") {
		t.Errorf("viewer 应看到只读提示\n%s", viewerTexts)
	}
	if strings.Contains(viewerTexts, "(card writer)") || strings.Contains(viewerTexts, "card writer") {
		t.Errorf("viewer 只读提示不应带技术词 card writer\n%s", viewerTexts)
	}
	for _, leak := range []string{"apply=false", "import-daily-plan", "suggest_fill", "platform-preview"} {
		if strings.Contains(viewerTexts, leak) {
			t.Errorf("viewer 视图不应露出技术词 %q\n%s", leak, viewerTexts)
		}
	}
}

// ⑥ 真实预览渲染：计数/跳过/重复/警告/闸门/file_stats/仅预览说明；不显示伪造预计配车数。
func TestCosPlanImportResultRendersRealPreview(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	st := &cosPlanImportState{
		tenant: "TEN-U", open: true, filename: "排布表.xlsx", content: []byte("abc"),
		taskDate: "2026-12-31", uploadCity: "青岛", strictNoSkip: true, overwrite: true,
		result: cosPlanImportTestResult(),
	}
	cosPlanImportResetState(t, st)
	c := &cosClient{tenant: "TEN-U", tenantName: "无人车运营台账", role: "owner"}
	panel := &cosPanel{client: c, prefix: "t-"}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(720).Height(1600).Children(func() {
			a.cosPlanImportSection(ctx, panel, themeLightForTest())
		})
	}, 740, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已选：排布表.xlsx（3 B）",
		"平台预览结果（只读）",
		"平台警告 2 条", "平台要求二次确认（涉及取消/改站）；本轮只读预览未执行落库。",
		"跳过明细（1）", "空车牌待派",
		"重复行警告（1）", "第 9 行与第 8 行重复",
		"警告（1）", "车型列缺失",
		"文件统计（本机只读解析）",
		"缺列：车型",
		"配车预览：当前只读导入预览不生成任务，也没有平台配车结果；确认导入并生成任务后才由平台做配车预览。",
		"查看技术信息",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("预览结果缺 %q\n%s", want, texts)
		}
	}
	for label, value := range map[string]string{
		"将新增": "3", "新路线": "1", "更新": "2", "保持": "4",
		"移除": "1", "跳过": "5", "已取消未复活": "1", "平台总行": "20",
		"总行": "20", "合并块": "3", "总块": "8", "车辆数": "12", "空车牌待派行": "2",
	} {
		cosPlanImportWantMetric(t, texts, label, value)
	}
	for _, forbid := range []string{"确认导入", "确认落库", "写平台", "导入并写平台", "确认上传"} {
		if _, ok := tt.Find(forbid); ok {
			t.Errorf("预览结果不应有按钮/伪造字段 %q\n%s", forbid, texts)
		}
	}
	if strings.Contains(texts, "预计配车数") || strings.Contains(texts, "预计配车 3") ||
		strings.Contains(texts, "预计配车：3") || strings.Contains(texts, "预计配车 0 台") {
		t.Errorf("不得显示伪造的预计配车数\n%s", texts)
	}
	// 技术信息默认收起：不露出原始 reason / 技术串。
	for _, hidden := range []string{"apply=false", "import-daily-plan", "suggest_fill", "platform-preview", "dry_run=true", "ok=true", "assignment_preview.reason"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("技术信息折叠默认收起，不应在首屏露出 %q\n%s", hidden, texts)
		}
	}
	// 展开技术信息后，原始 reason、闸门、来源与开关都可见（可追溯）。
	if err := tt.Click("查看技术信息"); err != nil {
		t.Fatalf("click tech fold: %v", err)
	}
	tt.Frame()
	techTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"平台固定：apply=false · import-daily-plan 只读预览；suggest_fill 导入预览不执行",
		"assignment_preview.available=false",
		"assignment_preview.reason：平台导入预览不执行 suggest_fill；确认导入后才有任务，可在落库后运行配车预览。",
		"平台闸门提示：",
		"备注：未触发",
		"来源 platform-preview · dry_run=true · ok=true",
		"preview 原始返回：",
		`"fake_plan_gate"`, `"created_tasks": 3`,
	} {
		if !strings.Contains(techTexts, want) {
			t.Errorf("技术信息折叠缺 %q\n%s", want, techTexts)
		}
	}
	if err := tt.Click("收起技术详情"); err != nil {
		t.Fatalf("collapse tech fold: %v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "assignment_preview.reason") {
		t.Errorf("收起技术信息后原始 reason 应隐藏")
	}

	// file_stats 不可用：显示真实失败原因，仍展示平台 preview（不阻断）。
	st.result = &cosPlanImportPreviewResp{
		OK: true, Source: "platform-preview", DryRun: true,
		Preview:   map[string]any{"created_tasks": float64(0), "skipped_count": float64(0)},
		FileStats: cosPlanImportFileStats{Available: false, Reason: "xls 无法解析（请另存为 xlsx）"},
	}
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"平台预览结果（只读）",
		"文件统计不可用：xls 无法解析（请另存为 xlsx）",
		"平台未报告警告、重复行或跳过",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("文件统计失败退化缺 %q\n%s", want, texts2)
		}
	}
	cosPlanImportWantMetric(t, texts2, "将新增", "0")
	cosPlanImportWantMetric(t, texts2, "跳过", "0")
	if strings.Contains(texts2, "列齐全") {
		t.Errorf("文件统计不可用时不应显示「列齐全」\n%s", texts2)
	}
	// preview 缺失时不显示 0 假数据。
	st.result = &cosPlanImportPreviewResp{OK: true, FileStats: cosPlanImportFileStats{Available: true}}
	tt.Frame()
	texts3 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts3, "平台未返回 preview 预览计数（不显示 0 假数据）") {
		t.Errorf("缺 preview 时应如实说明\n%s", texts3)
	}
	for _, label := range []string{"将新增", "新路线", "更新", "保持", "移除", "跳过", "已取消未复活", "平台总行"} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("缺 preview 时不应渲染计数项 %q\n%s", label, texts3)
		}
	}

	// 部分字段缺失：只显示真实返回的计数，缺的列明且不补 0；数量型明细也如实展示。
	st.result = &cosPlanImportPreviewResp{
		OK: true, Source: "platform-preview", DryRun: true,
		Preview: map[string]any{
			"created_tasks":          float64(3),
			"warning_count":          float64(1),
			"warnings":               []any{},
			"duplicate_row_warnings": float64(2),
			"skipped_rows":           float64(3),
		},
		FileStats: cosPlanImportFileStats{Available: true},
	}
	tt.Frame()
	texts4 := strings.Join(tt.Texts(), "\n")
	cosPlanImportWantMetric(t, texts4, "将新增", "3")
	for _, want := range []string{
		"平台未返回：新路线、更新、保持、移除、跳过、已取消未复活、平台总行（不填 0）",
		"平台警告 1 条（平台未返回逐条明细）",
		"重复行警告：2 条（未返回逐条明细）",
		"跳过明细：3 条（未返回逐条明细）",
		"列齐全",
	} {
		if !strings.Contains(texts4, want) {
			t.Errorf("部分缺失/数量型明细渲染缺 %q\n%s", want, texts4)
		}
	}
	for _, label := range []string{"新路线", "更新", "保持", "移除", "跳过", "已取消未复活", "平台总行"} {
		cosPlanImportNoMetric(t, texts4, label)
	}
	if strings.Contains(texts4, "平台未报告警告、重复行或跳过") {
		t.Errorf("平台已报告警告/跳过时不应显示「未报告」\n%s", texts4)
	}
}

// ⑦ 提交：8MB 上限本地拦截；POST JSON 字段真实；4xx detail 显示；成功结果落 state。
func TestCosPlanImportSubmitValidationAndDetail(t *testing.T) {
	oldState := cosPlanImportSt
	t.Cleanup(func() { cosPlanImportSt = oldState })
	a := &App{}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-U", role: "owner"}, prefix: "t-"}

	// 超 8MB：本地拦截，不发请求。
	cosPlanImportResetState(t, &cosPlanImportState{
		tenant: "TEN-U", filename: "大文件.xlsx", content: make([]byte, cosPlanImportMaxBytes+1),
		taskDate: "2026-12-31", uploadCity: "青岛", strictNoSkip: true,
	})
	a.cosPlanImportSubmit(panel)
	st := cosPlanImportGetState()
	if !strings.Contains(st.err, "超过 8MB") || st.result != nil || st.busy {
		t.Fatalf("8MB 限制未本地拦截：err=%q result=%v busy=%v", st.err, st.result, st.busy)
	}

	// 平台 4xx detail 真实落 state。
	var mu sync.Mutex
	var reqs []string
	var gotBody map[string]any
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.Path)
		_ = json.Unmarshal(b, &gotBody)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"缺列：车牌号"}`)
	}))
	defer srvErr.Close()
	cosPlanImportSt = &cosPlanImportState{
		tenant: "TEN-U", filename: "排布表.xlsx", content: []byte("abc"),
		taskDate: "2026-12-31", uploadCity: "青岛", strictNoSkip: true, overwrite: true,
	}
	panel2 := &cosPanel{client: &cosClient{base: srvErr.URL, hc: srvErr.Client(), tenant: "TEN-U", role: "owner"}, prefix: "t-"}
	a.cosPlanImportSubmit(panel2)
	st2 := cosPlanImportGetState()
	cosWaitFor(t, "import preview 422", func() bool { return !st2.busy && st2.err != "" })
	if !strings.Contains(st2.err, "缺列：车牌号") || st2.result != nil {
		t.Fatalf("4xx detail 未真实显示：err=%q result=%v", st2.err, st2.result)
	}
	// 4xx 错误在界面里以错误块呈现，文案保持 st.err 原文。
	st2.open = true
	ttErr := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(720).Height(900).Children(func() {
			a.cosPlanImportSection(ctx, panel2, themeLightForTest())
		})
	}, 740, 920)
	ttErr.Frame()
	errTexts := strings.Join(ttErr.Texts(), "\n")
	if !strings.Contains(errTexts, "预览未完成") || !strings.Contains(errTexts, st2.err) {
		t.Errorf("4xx detail 未在错误块中显示：want %q\n%s", st2.err, errTexts)
	}
	if !strings.Contains(errTexts, "缺列：车牌号") {
		t.Errorf("错误块吞掉了后端 detail\n%s", errTexts)
	}
	mu.Lock()
	if len(reqs) != 1 || reqs[0] != "POST /v1/tenants/TEN-U/platform/plan/import-preview" {
		t.Errorf("预览请求路径 = %v", reqs)
	}
	if gotBody["filename"] != "排布表.xlsx" || gotBody["task_date"] != "2026-12-31" ||
		gotBody["upload_city"] != "青岛" || gotBody["strict_no_skip"] != true ||
		gotBody["overwrite"] != true || gotBody["force_overwrite"] != false ||
		gotBody["confirm_duplicates"] != false ||
		gotBody["content_base64"] != base64.StdEncoding.EncodeToString([]byte("abc")) {
		t.Errorf("提交 JSON 字段不符：%v", gotBody)
	}
	mu.Unlock()

	// 成功：state 落真实结果，不伪造配车。
	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"source":"platform-preview","dry_run":true,
			"preview":{"created_tasks":3,"reused_updated":2,"skipped_count":1,"skipped_rows":[],"duplicate_row_warnings":[],"fake_plan_gate":{}},
			"file_stats":{"available":true,"total_rows":20,"blocks_total":8,"merged_blocks":3,"distinct_plates":12,"blank_plate_rows":2,"missing_columns":[]},
			"assignment_preview":{"available":false,"reason":"平台导入预览不执行 suggest_fill"}}`)
	}))
	defer srvOK.Close()
	cosPlanImportSt = &cosPlanImportState{
		tenant: "TEN-U", filename: "排布表.xlsx", content: []byte("abc"),
		taskDate: "2026-12-31", uploadCity: "青岛", strictNoSkip: true,
	}
	panel3 := &cosPanel{client: &cosClient{base: srvOK.URL, hc: srvOK.Client(), tenant: "TEN-U", role: "owner"}, prefix: "t-"}
	a.cosPlanImportSubmit(panel3)
	st3 := cosPlanImportGetState()
	cosWaitFor(t, "import preview ok", func() bool { return !st3.busy && st3.result != nil })
	if st3.err != "" {
		t.Fatalf("成功预览不应有错误：%q", st3.err)
	}
	if n, ok := cosPlanImportPreviewInt(st3.result.Preview, "created_tasks"); !ok || n != 3 {
		t.Errorf("成功结果 created_tasks = %d ok=%v", n, ok)
	}
	if st3.result.AssignmentPreview.Available {
		t.Error("平台 apply=false 不应返回自动配车可用结果")
	}
	// 成功响应经真实提交路径落到界面：计数/文件统计/缺失字段说明都来自响应。
	st3.open = true
	ttOK := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(720).Height(1600).Children(func() {
			a.cosPlanImportSection(ctx, panel3, themeLightForTest())
		})
	}, 740, 1620)
	ttOK.Frame()
	okTexts := strings.Join(ttOK.Texts(), "\n")
	for _, want := range []string{
		"平台预览结果（只读）",
		"平台未返回：新路线、保持、移除、已取消未复活、平台总行（不填 0）",
		"跳过明细未返回（平台仅返回跳过计数）。",
		"文件统计（本机只读解析）",
		"列齐全",
	} {
		if !strings.Contains(okTexts, want) {
			t.Errorf("提交成功后的界面缺 %q\n%s", want, okTexts)
		}
	}
	cosPlanImportWantMetric(t, okTexts, "将新增", "3")
	cosPlanImportWantMetric(t, okTexts, "更新", "2")
	cosPlanImportWantMetric(t, okTexts, "跳过", "1")
	cosPlanImportWantMetric(t, okTexts, "总行", "20")
	if _, ok := ttOK.Find("确认导入"); ok {
		t.Errorf("提交成功后的界面不应出现确认导入按钮")
	}
}

// ⑧ 460px 右栏（嵌入态）：忙碌禁用/预览中文案与窄列不横向溢出。
func TestCosPlanImportNarrowColumnAndBusy(t *testing.T) {
	oldEmbedded := cosWBEmbeddedModule
	cosWBEmbeddedModule = true
	t.Cleanup(func() { cosWBEmbeddedModule = oldEmbedded })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	st := &cosPlanImportState{
		tenant: "TEN-U", open: true, filename: "排布表.xlsx", content: []byte("abc"),
		taskDate: "2026-12-31", uploadCity: "青岛", strictNoSkip: true, overwrite: true,
		busy: true, result: cosPlanImportTestResult(),
	}
	cosPlanImportResetState(t, st)
	c := &cosClient{tenant: "TEN-U", tenantName: "无人车运营台账", role: "owner"}
	panel := &cosPanel{client: c, prefix: "t-"}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(460).Height(1600).Padding(12).Children(func() {
			a.cosPlanImportSection(ctx, panel, themeLightForTest())
		})
	}, 460, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"上传 Excel 预览", "只读预览", "已选：排布表.xlsx（3 B）",
		"预览中…", "只读，不写平台", "平台预览结果（只读）", "查看技术信息",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("460px 忙碌态缺 %q\n%s", want, texts)
		}
	}
	if _, ok := tt.Find("开始预览"); ok {
		t.Errorf("预览中不应仍可点「开始预览」\n%s", texts)
	}
	for _, label := range []string{
		"上传 Excel 预览", "只读预览", "选择文件", "排布日期", "上传城市",
		"预览中…", "平台预览结果（只读）", "文件统计（本机只读解析）", "查看技术信息",
	} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("460px 找不到 %q", label)
			continue
		}
		if r.X < 0 || r.X+r.W > 460.5 {
			t.Errorf("460px 元素 %q 横向溢出：x=%v w=%v", label, r.X, r.W)
		}
	}
	// 空闲态恢复「开始预览」，并仍不出确认导入/写平台按钮。
	st.busy = false
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("开始预览"); !ok {
		t.Errorf("空闲态应显示开始预览\n%s", texts)
	}
	if strings.Contains(texts, "预览中…") {
		t.Errorf("空闲态不应显示预览中\n%s", texts)
	}
	for _, forbid := range []string{"确认导入", "确认落库", "确认上传", "写平台", "导入并写平台"} {
		if _, ok := tt.Find(forbid); ok {
			t.Errorf("窄列不应出现写操作按钮 %q\n%s", forbid, texts)
		}
	}
}
