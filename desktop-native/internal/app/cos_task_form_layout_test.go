package app

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"reflect"
	"strings"
	"testing"
)

// cosTaskFormLayoutTestState 覆盖：已派车（实际车号）、跳过未派车（读回窗口时间）、
// 已建单但未自动派车（空车号）、仅回执带车号（回退）、失败/冲突（不列入）。
func cosTaskFormLayoutTestState() *cosTaskFormState {
	return &cosTaskFormState{
		origin:       "316DA",
		vehicleModel: "X6",
		resultOrder:  []string{"ORD-1", "ORD-3", "ORD-2", "ORD-4", "ORD-5", "ORD-6"},
		submission:   []cosTaskFormSubmitUnit{{OrderNo: "ORD-5", OriginCode: "316W"}},
		results: map[string]*cosTaskFormUnitResult{
			"ORD-1": {
				UnitNo: 1, OrderNo: "ORD-1", OriginCode: "316W", DestCode: "316Z065", VehicleModel: "X6",
				CommitmentID: "C1", TaskID: "T1", Status: cosTaskFormStatusDispatched,
				WindowStart: "2026-12-31T22:40:00Z",
				Dispatched:  &cosTaskFormAutoDispatched{TaskID: "T1", Vehicle: "LSFAM3507TD602872", PlateNo: "X6T2B07"},
			},
			"ORD-2": {
				UnitNo: 2, OrderNo: "ORD-2", OriginCode: "316W", DestCode: "316DSA", VehicleModel: "X6",
				CommitmentID: "C2", TaskID: "T2", Status: cosTaskFormStatusSkipped,
				WindowStart: "2026-12-31T22:40:00Z",
				Skipped:     &cosTaskFormAutoSkipped{TaskID: "T2", Reason: "no_vehicle"},
				Readback:    &cosTaskFormDispatchOut{Commitment: cosTaskFormCommitmentOut{WindowStartAt: "2027-01-01T06:30:00+08:00"}},
			},
			"ORD-3": {
				UnitNo: 3, OrderNo: "ORD-3", OriginCode: "316W", DestCode: "316G", VehicleModel: "X6",
				Status: cosTaskFormStatusFailed, Err: "报价失败", WindowStart: "2026-12-31T22:40:00Z",
			},
			"ORD-4": {
				UnitNo: 4, OrderNo: "ORD-4", OriginCode: "316W", DestCode: "316Z070", VehicleModel: "X6",
				Status: cosTaskFormStatusConflict, Conflict: true, WindowStart: "2026-12-31T22:40:00Z",
			},
			"ORD-5": {
				// OriginCode 留空：应从 submission 快照取 316W；未自动派车 → 空车号。
				UnitNo: 5, OrderNo: "ORD-5", DestCode: "316G", VehicleModel: "X6",
				CommitmentID: "C5", TaskID: "T5", Status: cosTaskFormStatusCreated,
				WindowStart: "2026-12-31T22:30:00Z",
			},
			"ORD-6": {
				// Dispatched.PlateNo 空：应从回读回执取 X6T360E；VehicleModel 空：从 Quote 取 X6。
				UnitNo: 6, OrderNo: "ORD-6", OriginCode: "316W", DestCode: "316Z036",
				CommitmentID: "C6", TaskID: "T6", Status: cosTaskFormStatusDispatched,
				WindowStart: "2026-12-31T22:40:00Z",
				Dispatched:  &cosTaskFormAutoDispatched{TaskID: "T6", Vehicle: "LSFAM3503TD603517"},
				Readback: &cosTaskFormDispatchOut{
					Receipts: []cosTaskFormReceiptOut{{PlateNo: "X6T360E"}},
					Quote:    &cosTaskFormQuoteOut{Vehicle: "X6"},
				},
			},
		},
	}
}

func TestCosTaskFormLayoutRowsMapping(t *testing.T) {
	st := cosTaskFormLayoutTestState()
	got := cosTaskFormLayoutRows(st)
	want := []cosTaskFormLayoutRow{
		{PlateNo: "X6T2B07", VehicleModel: "X6", RouteCode: "316W316Z0650640", OriginCode: "316W", DestCode: "316Z065", DepartTime: "0640"},
		{PlateNo: "", VehicleModel: "X6", RouteCode: "316W316DSA0630", OriginCode: "316W", DestCode: "316DSA", DepartTime: "0630"},
		{PlateNo: "", VehicleModel: "X6", RouteCode: "316W316G0630", OriginCode: "316W", DestCode: "316G", DepartTime: "0630"},
		{PlateNo: "X6T360E", VehicleModel: "X6", RouteCode: "316W316Z0360640", OriginCode: "316W", DestCode: "316Z036", DepartTime: "0640"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("排布表行不符合预期\n got=%+v\nwant=%+v", got, want)
	}
	if excluded := len(st.resultOrder) - len(got); excluded != 2 {
		t.Errorf("未列入排布表的失败/冲突行 = %d，want 2", excluded)
	}
}

func cosTaskFormLayoutTestZipFile(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("xlsx 不是合法 zip：%v", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("打开 %s 失败：%v", name, err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", name, err)
		}
		return b
	}
	t.Fatalf("xlsx 缺少部件 %s", name)
	return nil
}

type cosTaskFormLayoutTestSheet struct {
	Rows []struct {
		R     int `xml:"r,attr"`
		Cells []struct {
			Ref  string `xml:"r,attr"`
			Type string `xml:"t,attr"`
			Text string `xml:"is>t"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

func cosTaskFormLayoutTestSheetRows(t *testing.T, data []byte) [][]string {
	t.Helper()
	raw := cosTaskFormLayoutTestZipFile(t, data, "xl/worksheets/sheet1.xml")
	var ws cosTaskFormLayoutTestSheet
	if err := xml.Unmarshal(raw, &ws); err != nil {
		t.Fatalf("解析 sheet1.xml 失败：%v", err)
	}
	out := make([][]string, 0, len(ws.Rows))
	for _, row := range ws.Rows {
		cells := make([]string, 0, len(row.Cells))
		for _, c := range row.Cells {
			cells = append(cells, c.Text)
		}
		out = append(out, cells)
	}
	return out
}

func TestCosTaskFormLayoutXLSX(t *testing.T) {
	rows := []cosTaskFormLayoutRow{
		{PlateNo: "X6T2B07", VehicleModel: "X6", RouteCode: "316W316Z0650640", OriginCode: "316W", DestCode: "316Z065", DepartTime: "0640"},
		{PlateNo: "", VehicleModel: "X6", RouteCode: "316W316DSA0630", OriginCode: "316W", DestCode: "316DSA", DepartTime: "0630"},
		{PlateNo: "X6T360E", VehicleModel: "X6", RouteCode: "316W316Z0360640", OriginCode: "316W", DestCode: "316Z036", DepartTime: "0640"},
	}
	data, err := cosTaskFormLayoutXLSX(rows)
	if err != nil {
		t.Fatalf("生成 xlsx 失败：%v", err)
	}
	if !bytes.HasPrefix(data, []byte("PK")) {
		t.Fatal("xlsx 缺少 zip 魔数")
	}
	for _, name := range []string{
		"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml",
		"xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml",
	} {
		if len(cosTaskFormLayoutTestZipFile(t, data, name)) == 0 {
			t.Errorf("xlsx 部件 %s 为空", name)
		}
	}
	workbook := string(cosTaskFormLayoutTestZipFile(t, data, "xl/workbook.xml"))
	if !strings.Contains(workbook, `name="车辆排布表"`) {
		t.Errorf("sheet 名不是车辆排布表：%s", workbook)
	}
	sheet := cosTaskFormLayoutTestSheetRows(t, data)
	want := [][]string{
		{"车号", "车型", "线路", "始发网点代码", "目的地网点代码", "发车时间"},
		{"X6T2B07", "X6", "316W316Z0650640", "316W", "316Z065", "0640"},
		{"", "X6", "316W316DSA0630", "316W", "316DSA", "0630"},
		{"X6T360E", "X6", "316W316Z0360640", "316W", "316Z036", "0640"},
	}
	if !reflect.DeepEqual(sheet, want) {
		t.Fatalf("工作表内容不符合预期\n got=%#v\nwant=%#v", sheet, want)
	}
	// 发车时间 0640 必须是文本（inlineStr），不能被 Excel 当数字丢掉前导 0。
	raw := string(cosTaskFormLayoutTestZipFile(t, data, "xl/worksheets/sheet1.xml"))
	if !strings.Contains(raw, `t="inlineStr"><is><t xml:space="preserve">0640</t></is></c>`) {
		t.Errorf("发车时间 0640 未按文本单元格写出")
	}
	// XML 特殊字符转义后应原样读回。
	special, err := cosTaskFormLayoutXLSX([]cosTaskFormLayoutRow{{PlateNo: "X6T&<A>", VehicleModel: "X6", RouteCode: "O&D", OriginCode: "O", DestCode: "D", DepartTime: "0001"}})
	if err != nil {
		t.Fatalf("特殊字符 xlsx 生成失败：%v", err)
	}
	gotSpecial := cosTaskFormLayoutTestSheetRows(t, special)
	if len(gotSpecial) != 2 || gotSpecial[1][0] != "X6T&<A>" || gotSpecial[1][2] != "O&D" || gotSpecial[1][5] != "0001" {
		t.Errorf("特殊字符转义/前导 0 不正确：%#v", gotSpecial)
	}
}

func TestCosTaskFormLayoutTableUIShowsAndExports(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, nil)
	st.open = true
	fixture := cosTaskFormLayoutTestState()
	st.origin = fixture.origin
	st.vehicleModel = fixture.vehicleModel
	st.results = fixture.results
	st.resultOrder = fixture.resultOrder
	st.submission = fixture.submission

	oldHook := webDownloadURLHook
	var gotURL, gotName string
	webDownloadURLHook = func(u, name string) {
		gotURL, gotName = u, name
	}
	t.Cleanup(func() { webDownloadURLHook = oldHook })

	tt := cosTaskFormTestTester(t, a, panel, 1300, 5000)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"建单结果", "车辆排布表", "导出 Excel", "已建单 4 行",
		"2 台失败/冲突未列入", "未派车保留空车号",
		"车号", "车型", "线路", "始发网点代码", "目的地网点代码", "发车时间",
		"316W316Z0650640", "316W316DSA0630", "316W316G0630", "316W316Z0360640",
		"X6T2B07", "X6T360E",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("结果区排布表缺 %q\n%s", want, texts)
		}
	}
	for _, notWant := range []string{"316W316G0640", "316W316Z0700640"} {
		if strings.Contains(texts, notWant) {
			t.Errorf("失败/冲突行不应进入排布表：出现 %q", notWant)
		}
	}
	if err := tt.Click("导出 Excel"); err != nil {
		t.Fatalf("点击导出 Excel 失败：%v", err)
	}
	if !strings.HasPrefix(gotName, "车辆排布表-") || !strings.HasSuffix(gotName, ".xlsx") {
		t.Errorf("下载文件名 = %q，want 车辆排布表-*.xlsx", gotName)
	}
	prefix := "data:" + cosTaskFormLayoutMIME + ";base64,"
	if !strings.HasPrefix(gotURL, prefix) {
		t.Fatalf("下载 URL 前缀不对：%q", gotURL[:min(len(gotURL), 120)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotURL, prefix))
	if err != nil {
		t.Fatalf("下载数据不是 base64：%v", err)
	}
	sheet := cosTaskFormLayoutTestSheetRows(t, raw)
	if len(sheet) != 5 || len(sheet[0]) != 6 {
		t.Fatalf("导出行/列数不对：rows=%d first_cols=%d", len(sheet), len(sheet[0]))
	}
	if !reflect.DeepEqual(sheet[0], []string{"车号", "车型", "线路", "始发网点代码", "目的地网点代码", "发车时间"}) {
		t.Errorf("导出表头 = %#v", sheet[0])
	}
	if sheet[2][0] != "" || sheet[2][2] != "316W316DSA0630" {
		t.Errorf("未派车行应保留空车号且线路完整：%#v", sheet[2])
	}
	if sheet[1][0] != "X6T2B07" || sheet[1][5] != "0640" {
		t.Errorf("已派车行数据不对：%#v", sheet[1])
	}
	if st.layoutErr != "" {
		t.Errorf("导出不应有错误：%q", st.layoutErr)
	}
}

func TestCosTaskFormLayoutTableHiddenWhenNoTaskCreated(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormSeedForm(t, a, panel, nil)
	st.open = true
	st.results = map[string]*cosTaskFormUnitResult{
		"ORD-F": {UnitNo: 1, OrderNo: "ORD-F", OriginCode: "316W", DestCode: "316G", VehicleModel: "X6", Status: cosTaskFormStatusFailed, Err: "报价失败"},
	}
	st.resultOrder = []string{"ORD-F"}
	oldHook := webDownloadURLHook
	webDownloadURLHook = func(u, name string) { t.Errorf("无已建单任务时不应触发导出：%s %s", name, u) }
	t.Cleanup(func() { webDownloadURLHook = oldHook })
	tt := cosTaskFormTestTester(t, a, panel, 1300, 3000)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "车辆排布表") || strings.Contains(texts, "导出 Excel") {
		t.Errorf("全部失败/无已建单时不应显示排布表/导出按钮\n%s", texts)
	}
}
