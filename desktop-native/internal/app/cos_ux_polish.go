package app

// UP0-11 工作台体验共用件（2027-01-01）：四态标识、错误追踪号、复制回执、窄屏断点。
//
// 口径（V1.0 §6 / OS 前端模板规范）：
//   · 复制：可点容器内文字不可拖选（mygo 语义），复制走按钮 + 可见回执；失败/无值不放假按钮。
//   · 错误：主文案走 cosHumanErrorText（中文人话）；RFC7807/JSON 里的 request_id / trace_id
//     单独行展示并可复制（保留原文在技术详情，不混进主文案）。
//   · 四态：加载骨架 / 有数据+来源与读取时间 / 空态（区分真困难与筛选无结果）/ 错误+重试；
//     数据过期、部分失败、无权限作为额外标识，不归为正常空态。
//   · 响应式：宽屏右栏固定，窄窗（390/768）右栏改抽屉，会话列不再被挤没。

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	cosUXTraceJSONRe = regexp.MustCompile(`"(?:request_id|requestId|trace_id|traceId)"\s*:\s*"([^"]+)"`)
	cosUXTraceKVRe   = regexp.MustCompile(`(?i)(?:request_id|requestid|trace_id|traceid)[=:：]\s*([A-Za-z0-9._:-]{4,})`)
)

// cosHumanTraceID 从错误原文（RFC7807 JSON / 文本）提取 request_id 或 trace_id；没有返回空串。
// 只认显式字段名，不猜短随机串。
func cosHumanTraceID(raw string) string {
	if m := cosUXTraceJSONRe.FindStringSubmatch(raw); len(m) > 1 {
		if v := strings.TrimSpace(m[1]); v != "" {
			return v
		}
	}
	if m := cosUXTraceKVRe.FindStringSubmatch(raw); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// cosHumanHTTPStatusOf 从错误文案里取 HTTP 状态码（"HTTP 403" / "alma api 403"）；没有返回 0。
func cosHumanHTTPStatusOf(raw string) int {
	if m := cosHumanHTTPStatusRe.FindStringSubmatch(raw); len(m) > 1 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	if m := cosHumanAlmaAPIStatusRe.FindStringSubmatch(raw); len(m) > 1 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

// cosErrRefLine 错误诊断标识行：HTTP 状态 / RFC7807 错误码 / 追踪号（保留原文，可复制）。
// 没有标识返回空串（不放假行）。
func cosErrRefLine(raw string) string {
	parts := make([]string, 0, 3)
	if st := cosHumanHTTPStatusOf(raw); st > 0 {
		parts = append(parts, "HTTP "+strconv.Itoa(st))
	}
	if code, _ := cosHumanParseRFC7807(raw); code != "" {
		parts = append(parts, "错误码 "+code)
	}
	if tid := cosHumanTraceID(raw); tid != "" {
		parts = append(parts, "追踪号 "+tid)
	}
	return strings.Join(parts, " · ")
}

// cosUXErrRetryable 错误是否值得给「重试」：4xx（除 408/429）重试无意义（401/403/404 按钮不出现）。
func cosUXErrRetryable(raw string) bool {
	st := cosHumanHTTPStatusOf(raw)
	if st == 0 {
		return true
	}
	if st >= 500 || st == 408 || st == 425 || st == 429 {
		return true
	}
	return false
}

// cosUXCopyReset 清空复制回执（测试与分区导航用；避免跨用例/跨页面串状态）。
func cosUXCopyReset() { cosUXCopyNote = "" }

// cosUXCopyNote 无状态组件（如 cosErrLine）的最近一次复制回执；有状态页面用自己的 note。
// 值按具体错误/条目加 key（如「已复制诊断信息:<hash>」），不同错误行互不串「已复制」；
// cosEnterSection 切分区时也会重置。
var cosUXCopyNote string

// cosUXCopyButton 统一「复制」小按钮：写入剪贴板并给出可见回执（点击后由调用方/本函数显示）。
// 返回是否点击；value 为空时不渲染按钮（不放假入口）。按钮走 mgBtn（不绕按钮守卫）。
func cosUXCopyButton(c *ui.Context, key string, p *theme.Palette, label, value, receipt string, onCopied func()) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	b := mgBtn(c.Key(key), p, btnOpt{V: btnGhost, Sm: true, Label: label})
	b.Shrink(0)
	b.Tooltip("复制到剪贴板：" + value)
	if !b.Clicked() {
		return false
	}
	c.WriteClipboard(value)
	if onCopied != nil {
		onCopied()
	} else {
		cosUXCopyNote = receipt
	}
	return true
}

// cosUXCopyReceiptLine 复制回执行（非按钮普通文本，可被读屏/测试看到；不是仅靠颜色的提示）。
func cosUXCopyReceiptLine(c *ui.Context, p *theme.Palette, note string) {
	note = strings.TrimSpace(note)
	if note == "" {
		return
	}
	ui.Text(c, note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
}

// cosUXStaleAfter 数据读取超过该时长提示「可能过期」（只提示，不隐藏数据、不归为空态）。
const cosUXStaleAfter = 10 * time.Minute

// cosUXFetchedAtLabel 读取时间（本地 HH:MM）；零值返回空串（不编时间）。
func cosUXFetchedAtLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04")
}

// cosUXFreshnessLabel 数据新鲜度提示：仅在读取时间已知且超过阈值时返回「数据可能过期…」。
func cosUXFreshnessLabel(fetchedAt, now time.Time) string {
	if fetchedAt.IsZero() || now.IsZero() {
		return ""
	}
	age := now.Sub(fetchedAt)
	if age < 0 {
		age = 0
	}
	if age <= cosUXStaleAfter {
		return ""
	}
	return "数据可能过期（读取于 " + cosUXFetchedAtLabel(fetchedAt) + "，已过 " + strconv.Itoa(int(age.Minutes())) + " 分钟）"
}

// ---- 窄屏断点（共享：盛包 + 无人车工作台，C-01）----

// 共享断点：主区会话至少 480 且右栏至少 300（合计 780）才固定并排；否则右栏改抽屉。
// 无人车旧口径是 420 + 360 = 780，数值一致；cosUVDLayoutFor 保留并委托同一函数，
// 既有 TestCosUVDResponsiveLayoutAndDrawer 的行为不变。
const (
	cosWBMinChatW        = 480
	cosWBRightDockedMinW = 300
	// 保留旧常量名（外部测试/注释引用）：无人车会话最小宽（右栏最小宽 cosUVDRightMinW 在 cos_uvd_workbench.go）。
	cosUVDMinChatW = 420
)

type cosUVDLayoutMode int

const (
	// cosUVDLayoutDocked 宽屏：主区会话 + 右栏固定并排（右栏可收起）。
	cosUVDLayoutDocked cosUVDLayoutMode = iota
	// cosUVDLayoutDrawer 中/窄屏：主区会话占满，右栏通过标题带按钮以抽屉打开。
	cosUVDLayoutDrawer
)

// cosWBRightLayoutMode / cosWBRightLayoutFor 是盛包与无人车共用的右栏断点：
// 按窗口宽与左侧栏实际占用（sbLaidW+10）决定并排还是抽屉。
type cosWBRightLayoutMode = cosUVDLayoutMode

const (
	cosWBRightLayoutDocked = cosUVDLayoutDocked
	cosWBRightLayoutDrawer = cosUVDLayoutDrawer
)

func cosWBRightLayoutFor(winW, sidebarOcc float32) cosWBRightLayoutMode {
	if winW <= 0 {
		return cosWBRightLayoutDocked
	}
	if winW-sidebarOcc >= cosWBMinChatW+cosWBRightDockedMinW {
		return cosWBRightLayoutDocked
	}
	return cosWBRightLayoutDrawer
}

// cosUVDLayoutFor 无人车右栏形态（委托共享断点，行为与旧 420+360 一致）。
func cosUVDLayoutFor(winW, sidebarOcc float32) cosUVDLayoutMode {
	return cosWBRightLayoutFor(winW, sidebarOcc)
}
