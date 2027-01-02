package app

// 助手回答里的 Markdown 表格 → 一键下载成 .xlsx（本地生成，不经过后端、不写业务数据）。
// 只导出当前回答里实际显示的表格；多个表格各占一个工作表。

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type cosWBChatTableTestSheet struct {
	Rows []struct {
		R     int `xml:"r,attr"`
		Cells []struct {
			Ref  string `xml:"r,attr"`
			Type string `xml:"t,attr"`
			Text string `xml:"is>t"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

func cosWBChatTableTestZipFile(t *testing.T, data []byte, name string) []byte {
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

func cosWBChatTableTestSheetRows(t *testing.T, data []byte, sheet string) [][]string {
	t.Helper()
	raw := cosWBChatTableTestZipFile(t, data, sheet)
	var ws cosWBChatTableTestSheet
	if err := xml.Unmarshal(raw, &ws); err != nil {
		t.Fatalf("解析 %s 失败：%v", sheet, err)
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

func TestCosWBChatTablesFromMarkdown(t *testing.T) {
	src := "今天排布如下：\n\n" +
		"| 城市 | 趟次 | 状态 |\n" +
		"|:---|:---:|---:|\n" +
		"| 廊坊 | 118 | **已完成 36** |\n" +
		"| 青岛 | 92 | 在途 2 |\n" +
		"| 汇总 | 210 | [详情](https://example.com) |\n\n" +
		"另一个表：\n\n" +
		"| 车牌 | 站点 |\n" +
		"| --- | --- |\n" +
		"| 冀A10001 | 0640 |\n\n" +
		"| 带转义 | 值 |\n" +
		"| --- | --- |\n" +
		"| A \\| B | 2 |\n"
	got := cosWBChatTablesFromMarkdown(src)
	want := []cosWBChatTable{
		{
			Header: []string{"城市", "趟次", "状态"},
			Rows:   [][]string{{"廊坊", "118", "已完成 36"}, {"青岛", "92", "在途 2"}, {"汇总", "210", "详情"}},
		},
		{
			Header: []string{"车牌", "站点"},
			Rows:   [][]string{{"冀A10001", "0640"}},
		},
		{
			Header: []string{"带转义", "值"},
			Rows:   [][]string{{"A | B", "2"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("解析 Markdown 表格不对\n got=%#v\nwant=%#v", got, want)
	}
	for _, plain := range []string{
		"",
		"只有文字，没有表格。",
		"| 只有表头 | 没有数据行 |\n| --- | --- |\n",
		"| 列 | 值 |\n| --- | --- |\n| 单列内容 |",
	} {
		if tables := cosWBChatTablesFromMarkdown(plain); len(tables) != 0 {
			t.Errorf("不应从 %q 解析出表格：%#v", plain, tables)
		}
	}
}

func TestCosWBChatTableXLSXMultiSheet(t *testing.T) {
	tables := []cosWBChatTable{
		{
			Header: []string{"城市", "趟次", "备注"},
			Rows:   [][]string{{"廊坊", "118", "已完成 & 36"}, {"青岛", "00092", "<在途>"}},
		},
		{
			Header: []string{"车牌", "站点"},
			Rows:   [][]string{{"冀A10001", "0640"}},
		},
	}
	data, err := cosWBChatTableXLSX(tables)
	if err != nil {
		t.Fatalf("生成 xlsx 失败：%v", err)
	}
	workbook := string(cosWBChatTableTestZipFile(t, data, "xl/workbook.xml"))
	for _, want := range []string{"name=\"表格1\" sheetId=\"1\"", "name=\"表格2\" sheetId=\"2\""} {
		if !strings.Contains(workbook, want) {
			t.Errorf("workbook 缺少 %q：%s", want, workbook)
		}
	}
	if n := strings.Count(workbook, "<sheet "); n != 2 {
		t.Errorf("工作表数 = %d，want 2", n)
	}
	rels := string(cosWBChatTableTestZipFile(t, data, "xl/_rels/workbook.xml.rels"))
	for _, want := range []string{"Target=\"worksheets/sheet1.xml\"", "Target=\"worksheets/sheet2.xml\"", "Target=\"styles.xml\""} {
		if !strings.Contains(rels, want) {
			t.Errorf("workbook rels 缺少 %q：%s", want, rels)
		}
	}
	ct := string(cosWBChatTableTestZipFile(t, data, "[Content_Types].xml"))
	for _, want := range []string{"/xl/worksheets/sheet1.xml", "/xl/worksheets/sheet2.xml"} {
		if !strings.Contains(ct, want) {
			t.Errorf("Content_Types 缺少 %q", want)
		}
	}
	got1 := cosWBChatTableTestSheetRows(t, data, "xl/worksheets/sheet1.xml")
	want1 := [][]string{
		{"城市", "趟次", "备注"},
		{"廊坊", "118", "已完成 & 36"},
		{"青岛", "00092", "<在途>"},
	}
	if !reflect.DeepEqual(got1, want1) {
		t.Errorf("表格1 内容不对\n got=%#v\nwant=%#v", got1, want1)
	}
	raw1 := string(cosWBChatTableTestZipFile(t, data, "xl/worksheets/sheet1.xml"))
	for _, want := range []string{"&amp;", "&lt;在途&gt;", "t=\"inlineStr\"><is><t xml:space=\"preserve\">00092</t></is></c>"} {
		if !strings.Contains(raw1, want) {
			t.Errorf("sheet1.xml 缺少 %q", want)
		}
	}
	got2 := cosWBChatTableTestSheetRows(t, data, "xl/worksheets/sheet2.xml")
	want2 := [][]string{{"车牌", "站点"}, {"冀A10001", "0640"}}
	if !reflect.DeepEqual(got2, want2) {
		t.Errorf("表格2 内容不对\n got=%#v\nwant=%#v", got2, want2)
	}
	if _, err := cosWBChatTableXLSX(nil); err == nil {
		t.Error("没有表格时应返回错误，不应生成空工作簿")
	}
}

func TestCosWBChatExportTableBuildsXLSXDataURL(t *testing.T) {
	oldHook := webDownloadURLHook
	var gotURL, gotName string
	webDownloadURLHook = func(u, name string) { gotURL, gotName = u, name }
	t.Cleanup(func() { webDownloadURLHook = oldHook })

	if err := (&App{}).cosWBChatExportTable("| 列 | 值 |\n| --- | --- |\n| 站点 | 0640 |"); err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	if !strings.HasPrefix(gotName, "聊天表格-") || !strings.HasSuffix(gotName, ".xlsx") {
		t.Errorf("文件名 = %q，want 聊天表格-*.xlsx", gotName)
	}
	prefix := "data:" + cosWBChatTableMIME + ";base64,"
	if !strings.HasPrefix(gotURL, prefix) {
		t.Fatalf("下载 URL 前缀不对：%q", gotURL[:min(len(gotURL), 120)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotURL, prefix))
	if err != nil {
		t.Fatalf("下载数据不是 base64：%v", err)
	}
	got := cosWBChatTableTestSheetRows(t, raw, "xl/worksheets/sheet1.xml")
	want := [][]string{{"列", "值"}, {"站点", "0640"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("导出表格内容不对\n got=%#v\nwant=%#v", got, want)
	}
	if err := (&App{}).cosWBChatExportTable("没有表格的回答"); err == nil {
		t.Error("没有表格时应返回错误，不触发下载")
	}
}

func TestCosWBChatTableDownloadButtonRendersAndExports(t *testing.T) {
	answer := "今天排布：\n\n" +
		"| 城市 | 趟次 | 状态 |\n" +
		"| --- | --- | --- |\n" +
		"| 廊坊 | 118 | 已完成 36 |\n" +
		"| 青岛 | 92 | 在途 2 |\n\n" +
		"另一个表：\n\n" +
		"| 车牌 | 站点 |\n" +
		"| --- | --- |\n" +
		"| 冀A10001 | 0640 |"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		delta, _ := json.Marshal(map[string]any{"type": "delta", "text": "今天排布"})
		_, _ = io.WriteString(w, "data: "+string(delta)+"\n\n")
		done, _ := json.Marshal(map[string]any{
			"type": "done", "response": map[string]any{"answer": answer, "model": "test-table"},
		})
		_, _ = io.WriteString(w, "data: "+string(done)+"\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "table-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	a.cosWBSend(panel, "给我详细的表格")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(wb.chat[wi.role]) != 2 || !strings.Contains(wb.chat[wi.role][1].Text, "廊坊") {
		t.Fatalf("会话未收到表格回答：%+v", wb.chat[wi.role])
	}
	tableMsgs := append([]cosWorkChatMsg(nil), wb.chat[wi.role]...)

	oldHook := webDownloadURLHook
	var gotURL, gotName string
	webDownloadURLHook = func(u, name string) { gotURL, gotName = u, name }
	t.Cleanup(func() { webDownloadURLHook = oldHook })

	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"下载表格", "廊坊", "118", "冀A10001", "0640"} {
		if !strings.Contains(texts, want) {
			t.Errorf("助手消息缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("下载表格"); err != nil {
		t.Fatalf("点击 下载表格 失败：%v", err)
	}
	if !strings.HasPrefix(gotName, "聊天表格-") || !strings.HasSuffix(gotName, ".xlsx") {
		t.Errorf("文件名 = %q，want 聊天表格-*.xlsx", gotName)
	}
	prefix := "data:" + cosWBChatTableMIME + ";base64,"
	if !strings.HasPrefix(gotURL, prefix) {
		t.Fatalf("下载 URL 前缀不对：%q", gotURL[:min(len(gotURL), 120)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotURL, prefix))
	if err != nil {
		t.Fatalf("下载数据不是 base64：%v", err)
	}
	if got := cosWBChatTableTestSheetRows(t, raw, "xl/worksheets/sheet1.xml"); !reflect.DeepEqual(got, [][]string{
		{"城市", "趟次", "状态"}, {"廊坊", "118", "已完成 36"}, {"青岛", "92", "在途 2"},
	}) {
		t.Errorf("第一个工作表不对：%#v", got)
	}
	if got := cosWBChatTableTestSheetRows(t, raw, "xl/worksheets/sheet2.xml"); !reflect.DeepEqual(got, [][]string{
		{"车牌", "站点"}, {"冀A10001", "0640"},
	}) {
		t.Errorf("第二个工作表不对：%#v", got)
	}

	// 没有表格的回答不应出现下载按钮。
	wb.chat[wi.role] = []cosWorkChatMsg{{
		Role: "assistant", Text: "只有文字，没有表格。", StartedAt: time.Now().Add(-3 * time.Second).UnixMilli(), WorkedSeconds: 3,
	}}
	ttPlain := cosWBRenderTester(t, a, panel)
	if strings.Contains(strings.Join(ttPlain.Texts(), "\n"), "下载表格") {
		t.Error("没有表格的回答不应显示下载表格按钮")
	}
	// 桌面端当前不支持浏览器下载时同样不显示（避免假按钮）。
	if !webBuild {
		webDownloadURLHook = nil
		wb.chat[wi.role] = tableMsgs
		ttNoDownload := cosWBRenderTester(t, a, panel)
		if strings.Contains(strings.Join(ttNoDownload.Texts(), "\n"), "下载表格") {
			t.Error("当前客户端不支持下载时不应显示下载表格按钮")
		}
	}
}
