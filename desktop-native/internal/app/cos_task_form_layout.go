package app

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 车辆排布表（任务生成单结果）：按运营真实表格的六列口径输出。
// 车号用实际派车的 plate_no（如 X6T3603），不是内部车辆码（如 LSFAM...）；
// 发车时间取回读承诺 window_start_at，缺失时回退提交时窗口开始；东八区 HHMM。
// 未派车/待派行保留空车号（与运营示例的空白待配车行一致）；未建单的失败/冲突行不列入。

const cosTaskFormLayoutMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

var cosTaskFormLayoutHeaders = [6]string{
	"车号", "车型", "线路", "始发网点代码", "目的地网点代码", "发车时间",
}

// 表格列宽权重，与六列表头一一对应。
var cosTaskFormLayoutWeights = [6]float32{1.15, 0.55, 1.85, 1.0, 1.1, 0.65}

var cosTaskFormLayoutCST = time.FixedZone("CST", 8*3600)

type cosTaskFormLayoutRow struct {
	PlateNo      string
	VehicleModel string
	RouteCode    string
	OriginCode   string
	DestCode     string
	DepartTime   string
}

// cosTaskFormLayoutRows 从当前任务生成单结果生成排布表行（保持结果台账顺序）。
func cosTaskFormLayoutRows(st *cosTaskFormState) []cosTaskFormLayoutRow {
	if st == nil || len(st.resultOrder) == 0 {
		return nil
	}
	out := make([]cosTaskFormLayoutRow, 0, len(st.resultOrder))
	for _, no := range st.resultOrder {
		r := st.results[no]
		if !cosTaskFormLayoutIncluded(r) {
			continue
		}
		origin := cosTaskFormLayoutOriginCode(st, r)
		dest := strings.TrimSpace(r.DestCode)
		depart := cosTaskFormLayoutDepartHHMM(r)
		out = append(out, cosTaskFormLayoutRow{
			PlateNo:      cosTaskFormLayoutPlateNo(r),
			VehicleModel: cosTaskFormLayoutVehicleModel(st, r),
			RouteCode:    origin + dest + depart,
			OriginCode:   origin,
			DestCode:     dest,
			DepartTime:   depart,
		})
	}
	return out
}

// cosTaskFormLayoutIncluded 只有已建单（或已有明确建单终态）的任务才进入排布表。
func cosTaskFormLayoutIncluded(r *cosTaskFormUnitResult) bool {
	if r == nil {
		return false
	}
	if strings.TrimSpace(r.CommitmentID) != "" || strings.TrimSpace(r.TaskID) != "" {
		return true
	}
	switch r.Status {
	case cosTaskFormStatusDispatched, cosTaskFormStatusSkipped, cosTaskFormStatusCreated:
		return true
	default:
		return false
	}
}

func cosTaskFormLayoutOriginCode(st *cosTaskFormState, r *cosTaskFormUnitResult) string {
	if r == nil {
		return ""
	}
	if s := strings.TrimSpace(r.OriginCode); s != "" {
		return s
	}
	if st != nil {
		for _, u := range st.submission {
			if u.OrderNo == r.OrderNo {
				if s := strings.TrimSpace(u.OriginCode); s != "" {
					return s
				}
			}
		}
		if s := strings.TrimSpace(st.origin); s != "" {
			return s
		}
	}
	return ""
}

// cosTaskFormLayoutPlateNo 实际车号：优先自动调车结果的车牌（plate_no），
// 其次回读回执的实际车牌，最后才回退调车结果里的车辆标识；未派车返回空。
func cosTaskFormLayoutPlateNo(r *cosTaskFormUnitResult) string {
	if r == nil {
		return ""
	}
	if r.Dispatched != nil {
		if s := strings.TrimSpace(r.Dispatched.PlateNo); s != "" {
			return s
		}
	}
	if s := cosTaskFormDispatchPlate(r.Readback); s != "" {
		return s
	}
	if r.Dispatched != nil {
		if s := strings.TrimSpace(r.Dispatched.Vehicle); s != "" {
			return s
		}
	}
	return ""
}

func cosTaskFormLayoutVehicleModel(st *cosTaskFormState, r *cosTaskFormUnitResult) string {
	if r == nil {
		return ""
	}
	if s := strings.TrimSpace(r.VehicleModel); s != "" {
		return s
	}
	if r.Readback != nil {
		if r.Readback.Quote != nil {
			if s := strings.TrimSpace(r.Readback.Quote.Vehicle); s != "" {
				return s
			}
		}
		if r.Readback.Task != nil && r.Readback.Task.Context != nil {
			if s, ok := r.Readback.Task.Context["vehicle"].(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					return s
				}
			}
		}
	}
	if st != nil {
		return strings.TrimSpace(st.vehicleModel)
	}
	return ""
}

func cosTaskFormLayoutDepartHHMM(r *cosTaskFormUnitResult) string {
	if r == nil {
		return ""
	}
	raw := strings.TrimSpace(r.WindowStart)
	if r.Readback != nil {
		if s := strings.TrimSpace(r.Readback.Commitment.WindowStartAt); s != "" {
			raw = s
		}
	}
	if t, ok := cosTaskFormLayoutParseTime(raw); ok {
		return t.In(cosTaskFormLayoutCST).Format("1504")
	}
	return ""
}

func cosTaskFormLayoutParseTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	// 平台本地时间（无时区）按东八区解释；不猜 UTC。
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, cosTaskFormLayoutCST); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func cosTaskFormLayoutFilename(now time.Time) string {
	return "车辆排布表-" + now.In(cosTaskFormLayoutCST).Format("20060102-1504") + ".xlsx"
}

// cosTaskFormLayoutExportAvailable Web 构建始终可下载；桌面端暂不提供（测试可用
// webDownloadURLHook 触发同一导出路径验证）。
func cosTaskFormLayoutExportAvailable() bool {
	return webBuild || webDownloadURLHook != nil
}

// cosTaskFormExportLayout 生成六列 .xlsx 并通过浏览器下载。文件字节只在本地生成，
// 不经过后端，不改变任何任务/订单。
func (a *App) cosTaskFormExportLayout(st *cosTaskFormState) error {
	rows := cosTaskFormLayoutRows(st)
	if len(rows) == 0 {
		return fmt.Errorf("暂无可导出的已建单任务")
	}
	data, err := cosTaskFormLayoutXLSX(rows)
	if err != nil {
		return err
	}
	if !webBuild && webDownloadURLHook == nil {
		return fmt.Errorf("当前客户端不支持浏览器下载；请在网页版导出")
	}
	url := "data:" + cosTaskFormLayoutMIME + ";base64," + base64.StdEncoding.EncodeToString(data)
	webDownloadURL(url, cosTaskFormLayoutFilename(time.Now()))
	return nil
}

// cosTaskFormLayoutXLSX 生成最小、标准的 Excel 工作簿：单 sheet「车辆排布表」，
// 第一行六列表头，其后一行一车；全部用 inlineStr，保证 0640 等前导 0 不被当数字。
func cosTaskFormLayoutXLSX(rows []cosTaskFormLayoutRow) ([]byte, error) {
	sheet, err := cosTaskFormLayoutSheetXML(rows)
	if err != nil {
		return nil, err
	}
	parts := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", cosTaskFormLayoutContentTypes},
		{"_rels/.rels", cosTaskFormLayoutRootRels},
		{"xl/workbook.xml", cosTaskFormLayoutWorkbook},
		{"xl/_rels/workbook.xml.rels", cosTaskFormLayoutWorkbookRels},
		{"xl/styles.xml", cosTaskFormLayoutStyles},
		{"xl/worksheets/sheet1.xml", sheet},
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

func cosTaskFormLayoutSheetXML(rows []cosTaskFormLayoutRow) (string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	b.WriteString(fmt.Sprintf(`<dimension ref="A1:F%d"/>`, len(rows)+1))
	b.WriteString(`<sheetViews><sheetView workbookViewId="0"/></sheetViews>`)
	b.WriteString(`<sheetFormatPr defaultRowHeight="18"/>`)
	b.WriteString(`<cols>`)
	for i, width := range []int{14, 8, 22, 15, 17, 11} {
		b.WriteString(fmt.Sprintf(`<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, width))
	}
	b.WriteString(`</cols>`)
	b.WriteString(`<sheetData>`)
	b.WriteString(`<row r="1" ht="22" customHeight="1">`)
	for i, h := range cosTaskFormLayoutHeaders {
		b.WriteString(cosTaskFormLayoutCellXML(cosTaskFormLayoutCol(i)+"1", 1, h))
	}
	b.WriteString(`</row>`)
	for ri, row := range rows {
		rowNo := ri + 2
		b.WriteString(fmt.Sprintf(`<row r="%d" ht="20" customHeight="1">`, rowNo))
		vals := [6]string{row.PlateNo, row.VehicleModel, row.RouteCode, row.OriginCode, row.DestCode, row.DepartTime}
		for i, v := range vals {
			b.WriteString(cosTaskFormLayoutCellXML(cosTaskFormLayoutCol(i)+strconv.Itoa(rowNo), 2, v))
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.String(), nil
}

func cosTaskFormLayoutCol(i int) string {
	return string(rune('A' + i))
}

func cosTaskFormLayoutCellXML(ref string, style int, value string) string {
	open := `<c r="` + ref + `" s="` + strconv.Itoa(style) + `"`
	if value == "" {
		// 空车号保留有效单元格（带边框样式），不写伪造占位。
		return open + `/>`
	}
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, []byte(value))
	return open + ` t="inlineStr"><is><t xml:space="preserve">` + esc.String() + `</t></is></c>`
}

const cosTaskFormLayoutContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>
</Types>`

const cosTaskFormLayoutRootRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

const cosTaskFormLayoutWorkbook = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="车辆排布表" sheetId="1" r:id="rId1"/></sheets>
</workbook>`

const cosTaskFormLayoutWorkbookRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

const cosTaskFormLayoutStyles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<fonts count="2">
<font><sz val="11"/><color theme="1"/><name val="Arial"/><family val="2"/></font>
<font><b/><sz val="11"/><color theme="1"/><name val="Arial"/><family val="2"/></font>
</fonts>
<fills count="3">
<fill><patternFill patternType="none"/></fill>
<fill><patternFill patternType="gray125"/></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FFF2F2F2"/><bgColor indexed="64"/></patternFill></fill>
</fills>
<borders count="2">
<border><left/><right/><top/><bottom/><diagonal/></border>
<border><left style="thin"><color rgb="FFBFBFBF"/></left><right style="thin"><color rgb="FFBFBFBF"/></right><top style="thin"><color rgb="FFBFBFBF"/></top><bottom style="thin"><color rgb="FFBFBFBF"/></bottom><diagonal/></border>
</borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="3">
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="1" fillId="2" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>
<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>
</cellXfs>
<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>
<dxfs count="0"/>
<tableStyles count="0" defaultTableStyle="TableStyleMedium2" defaultPivotStyle="PivotStyleLight16"/>
</styleSheet>`
