package app

// 聊天回答表格下载：解析助手回答里的 GFM Markdown 表格，在浏览器本地生成 .xlsx。
// 只导出这条回答里实际显示的表格（多表分工作表），不重新查询、不写后端、不写业务数据。

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/markdown/parser"
)

const cosWBChatTableMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

var cosWBChatTableCST = time.FixedZone("CST", 8*3600)

type cosWBChatTable struct {
	Header []string
	Rows   [][]string
}

// cosWBChatTablesFromMarkdown 按回答中的顺序抽取表格；只有表头没有数据、单列表或空表不导出。
// 单元格只取纯文本（粗体/链接等保留文字），前导 0 原样保留。
func cosWBChatTablesFromMarkdown(src string) []cosWBChatTable {
	doc := parser.Parse(src)
	if doc == nil {
		return nil
	}
	var out []cosWBChatTable
	for i := 0; i < doc.Len(); i++ {
		b := doc.Block(i)
		if b == nil || b.Kind != parser.Table {
			continue
		}
		var rows [][]string
		for ri := i + 1; ri < b.Next && ri < doc.Len(); ri++ {
			rb := doc.Block(ri)
			if rb == nil || rb.Kind != parser.TableRow {
				continue
			}
			var cells []string
			for ci := ri + 1; ci < rb.Next && ci < doc.Len(); ci++ {
				cb := doc.Block(ci)
				if cb == nil || cb.Kind != parser.TableCell {
					continue
				}
				cells = append(cells, strings.TrimSpace(parser.PlainText(doc.Inlines(ci))))
			}
			rows = append(rows, cells)
		}
		if len(rows) < 2 || len(rows[0]) < 2 {
			continue
		}
		cols := len(rows[0])
		header := append([]string(nil), rows[0]...)
		nonEmpty := false
		for _, h := range header {
			if h != "" {
				nonEmpty = true
				break
			}
		}
		if !nonEmpty {
			continue
		}
		body := make([][]string, 0, len(rows)-1)
		for _, r := range rows[1:] {
			if len(r) < cols {
				r = append(r, make([]string, cols-len(r))...)
			} else if len(r) > cols {
				r = r[:cols]
			}
			body = append(body, append([]string(nil), r...))
		}
		if len(body) == 0 {
			continue
		}
		// 数据行至少有一行实际给出两列内容，避免把误识别的单列竖线行当表格导出。
		hasMulti := false
		for _, r := range body {
			n := 0
			for _, c := range r {
				if c != "" {
					n++
				}
			}
			if n >= 2 {
				hasMulti = true
				break
			}
		}
		if !hasMulti {
			continue
		}
		out = append(out, cosWBChatTable{Header: header, Rows: body})
	}
	return out
}

func cosWBChatTableFilename(now time.Time) string {
	return "聊天表格-" + now.In(cosWBChatTableCST).Format("20060102-1504") + ".xlsx"
}

// cosWBChatTableExportAvailable Web 构建始终可下载；桌面端暂不提供（测试可用 webDownloadURLHook 走同一路径）。
func cosWBChatTableExportAvailable() bool {
	return webBuild || webDownloadURLHook != nil
}

// cosWBChatExportTable 生成 .xlsx 并通过浏览器下载；文件字节只在本地生成，不经过后端。
func (a *App) cosWBChatExportTable(markdown string) error {
	tables := cosWBChatTablesFromMarkdown(markdown)
	if len(tables) == 0 {
		return fmt.Errorf("这条回答里没有可下载的表格")
	}
	data, err := cosWBChatTableXLSX(tables)
	if err != nil {
		return err
	}
	if !cosWBChatTableExportAvailable() {
		return fmt.Errorf("当前客户端不支持浏览器下载；请在网页版导出")
	}
	url := "data:" + cosWBChatTableMIME + ";base64," + base64.StdEncoding.EncodeToString(data)
	webDownloadURL(url, cosWBChatTableFilename(time.Now()))
	return nil
}

// cosWBChatTableXLSX 生成标准最小 xlsx：每个表格一个工作表（表格1、表格2…），
// 表头加粗灰底，正文带边框；所有单元格用 inlineStr，0640 等前导 0 不会被当数字。
func cosWBChatTableXLSX(tables []cosWBChatTable) ([]byte, error) {
	valid := make([]cosWBChatTable, 0, len(tables))
	for _, tb := range tables {
		if len(tb.Header) == 0 || len(tb.Rows) == 0 {
			continue
		}
		valid = append(valid, tb)
	}
	if len(valid) == 0 {
		return nil, fmt.Errorf("没有可导出的表格")
	}
	var ct strings.Builder
	ct.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	ct.WriteString("<Types xmlns=\"http://schemas.openxmlformats.org/package/2006/content-types\">\n")
	ct.WriteString("<Default Extension=\"rels\" ContentType=\"application/vnd.openxmlformats-package.relationships+xml\"/>\n")
	ct.WriteString("<Default Extension=\"xml\" ContentType=\"application/xml\"/>\n")
	ct.WriteString("<Override PartName=\"/xl/workbook.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml\"/>\n")
	for i := range valid {
		ct.WriteString("<Override PartName=\"/xl/worksheets/sheet" + strconv.Itoa(i+1) + ".xml\" ContentType=\"application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml\"/>\n")
	}
	ct.WriteString("<Override PartName=\"/xl/styles.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml\"/>\n")
	ct.WriteString("</Types>")

	var wb strings.Builder
	wb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	wb.WriteString("<workbook xmlns=\"http://schemas.openxmlformats.org/spreadsheetml/2006/main\" xmlns:r=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships\">\n<sheets>")
	for i := range valid {
		name := fmt.Sprintf("表格%d", i+1)
		wb.WriteString("<sheet name=\"" + xmlEscape(name) + "\" sheetId=\"" + strconv.Itoa(i+1) + "\" r:id=\"rId" + strconv.Itoa(i+1) + "\"/>")
	}
	wb.WriteString("</sheets>\n</workbook>")

	var rels strings.Builder
	rels.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	rels.WriteString("<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\">\n")
	for i := range valid {
		id := strconv.Itoa(i + 1)
		rels.WriteString("<Relationship Id=\"rId" + id + "\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet\" Target=\"worksheets/sheet" + id + ".xml\"/>\n")
	}
	rels.WriteString("<Relationship Id=\"rId" + strconv.Itoa(len(valid)+1) + "\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles\" Target=\"styles.xml\"/>\n")
	rels.WriteString("</Relationships>")

	parts := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", ct.String()},
		{"_rels/.rels", cosWBChatTableRootRels},
		{"xl/workbook.xml", wb.String()},
		{"xl/_rels/workbook.xml.rels", rels.String()},
		{"xl/styles.xml", cosWBChatTableStyles},
	}
	for i, tb := range valid {
		parts = append(parts, struct {
			name string
			body string
		}{fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1), cosWBChatTableSheetXML(tb)})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, part := range parts {
		w, err := zw.Create(part.name)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("写入 %s 失败：%w", part.name, err)
		}
		if _, err := w.Write([]byte(part.body)); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("写入 %s 失败：%w", part.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("打包 Excel 失败：%w", err)
	}
	return buf.Bytes(), nil
}

func cosWBChatTableSheetXML(tb cosWBChatTable) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	b.WriteString("<worksheet xmlns=\"http://schemas.openxmlformats.org/spreadsheetml/2006/main\">")
	lastCol := cosWBChatTableCol(len(tb.Header) - 1)
	b.WriteString(fmt.Sprintf("<dimension ref=\"A1:%s%d\"/>", lastCol, len(tb.Rows)+1))
	b.WriteString("<sheetViews><sheetView workbookViewId=\"0\"/></sheetViews>")
	b.WriteString("<sheetFormatPr defaultRowHeight=\"18\"/>")
	b.WriteString("<cols>")
	for i := range tb.Header {
		b.WriteString(fmt.Sprintf("<col min=\"%d\" max=\"%d\" width=\"16\" customWidth=\"1\"/>", i+1, i+1))
	}
	b.WriteString("</cols><sheetData>")
	b.WriteString("<row r=\"1\" ht=\"22\" customHeight=\"1\">")
	for i, h := range tb.Header {
		b.WriteString(cosWBChatTableCellXML(cosWBChatTableCol(i)+"1", 1, h))
	}
	b.WriteString("</row>")
	for ri, row := range tb.Rows {
		rowNo := ri + 2
		b.WriteString(fmt.Sprintf("<row r=\"%d\" ht=\"20\" customHeight=\"1\">", rowNo))
		for i := range tb.Header {
			v := ""
			if i < len(row) {
				v = row[i]
			}
			b.WriteString(cosWBChatTableCellXML(cosWBChatTableCol(i)+strconv.Itoa(rowNo), 2, v))
		}
		b.WriteString("</row>")
	}
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

// cosWBChatTableCol 0→A、25→Z、26→AA，支持超过 26 列的表格。
func cosWBChatTableCol(i int) string {
	if i < 0 {
		i = 0
	}
	s := ""
	for {
		s = string(rune('A'+i%26)) + s
		i = i/26 - 1
		if i < 0 {
			break
		}
	}
	return s
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func cosWBChatTableCellXML(ref string, style int, value string) string {
	open := "<c r=\"" + ref + "\" s=\"" + strconv.Itoa(style) + "\""
	if value == "" {
		return open + "/>"
	}
	return open + " t=\"inlineStr\"><is><t xml:space=\"preserve\">" + xmlEscape(value) + "</t></is></c>"
}

const cosWBChatTableRootRels = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\">\n<Relationship Id=\"rId1\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument\" Target=\"xl/workbook.xml\"/>\n</Relationships>"

const cosWBChatTableStyles = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<styleSheet xmlns=\"http://schemas.openxmlformats.org/spreadsheetml/2006/main\">\n<fonts count=\"2\">\n<font><sz val=\"11\"/><color theme=\"1\"/><name val=\"Arial\"/><family val=\"2\"/></font>\n<font><b/><sz val=\"11\"/><color theme=\"1\"/><name val=\"Arial\"/><family val=\"2\"/></font>\n</fonts>\n<fills count=\"3\">\n<fill><patternFill patternType=\"none\"/></fill>\n<fill><patternFill patternType=\"gray125\"/></fill>\n<fill><patternFill patternType=\"solid\"><fgColor rgb=\"FFF2F2F2\"/><bgColor indexed=\"64\"/></patternFill></fill>\n</fills>\n<borders count=\"2\">\n<border><left/><right/><top/><bottom/><diagonal/></border>\n<border><left style=\"thin\"><color rgb=\"FFBFBFBF\"/></left><right style=\"thin\"><color rgb=\"FFBFBFBF\"/></right><top style=\"thin\"><color rgb=\"FFBFBFBF\"/></top><bottom style=\"thin\"><color rgb=\"FFBFBFBF\"/></bottom><diagonal/></border>\n</borders>\n<cellStyleXfs count=\"1\"><xf numFmtId=\"0\" fontId=\"0\" fillId=\"0\" borderId=\"0\"/></cellStyleXfs>\n<cellXfs count=\"3\">\n<xf numFmtId=\"0\" fontId=\"0\" fillId=\"0\" borderId=\"0\" xfId=\"0\"/>\n<xf numFmtId=\"0\" fontId=\"1\" fillId=\"2\" borderId=\"1\" xfId=\"0\" applyFont=\"1\" applyFill=\"1\" applyBorder=\"1\" applyAlignment=\"1\"><alignment horizontal=\"center\" vertical=\"center\"/></xf>\n<xf numFmtId=\"0\" fontId=\"0\" fillId=\"0\" borderId=\"1\" xfId=\"0\" applyBorder=\"1\" applyAlignment=\"1\"><alignment vertical=\"center\"/></xf>\n</cellXfs>\n<cellStyles count=\"1\"><cellStyle name=\"Normal\" xfId=\"0\" builtinId=\"0\"/></cellStyles>\n<dxfs count=\"0\"/>\n<tableStyles count=\"0\" defaultTableStyle=\"TableStyleMedium2\" defaultPivotStyle=\"PivotStyleLight16\"/>\n</styleSheet>"
