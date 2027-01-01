package app

// COS ↔ 看板状态回写（2026-12-28 创始人「把今日工作的重点订单/无人车异常一键交看板，
// 并按看板列自动区分 待跟进/进行中/待验收/完成 状态回写」）：
// - 卡片正文写入 [[cos-link:<kind>:<ref>]] 关联标记；同一关联重复点交看板复用原卡不重复建；
// - 看板列映射：todo→待跟进、doing→进行中、review→待验收、done→完成；
// - 客户端从「承诺 OS 跟进」看板读取卡片列并缓存状态；看板发生 board_changed 或进入
//   今日工作/跟单时自动刷新；今日工作重点订单与无人车异常、跟单卡显示看板状态；
// - 只读看板状态，不改 COS 业务表；写动作仍由人/审批。

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosBoardRef struct {
	Kind  string
	RefID string
}

func (r cosBoardRef) Key() string {
	return strings.TrimSpace(r.Kind) + ":" + strings.TrimSpace(r.RefID)
}

func (r cosBoardRef) Empty() bool {
	return strings.TrimSpace(r.Kind) == "" || strings.TrimSpace(r.RefID) == ""
}

const cosBoardRefTagPrefix = "COS 关联：[[cos-link:"
const cosBoardRefTagSuffix = "]]"

func cosBoardRefMarker(r cosBoardRef) string {
	if r.Empty() {
		return ""
	}
	return cosBoardRefTagPrefix + r.Kind + ":" + r.RefID + cosBoardRefTagSuffix
}

func cosParseBoardRef(body string) (cosBoardRef, bool) {
	idx := strings.Index(body, "[[cos-link:")
	if idx < 0 {
		return cosBoardRef{}, false
	}
	rest := body[idx+len("[[cos-link:"):]
	end := strings.Index(rest, "]]")
	if end < 0 {
		return cosBoardRef{}, false
	}
	inner := strings.TrimSpace(rest[:end])
	parts := strings.SplitN(inner, ":", 2)
	if len(parts) != 2 {
		return cosBoardRef{}, false
	}
	kind, ref := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if kind == "" || ref == "" {
		return cosBoardRef{}, false
	}
	return cosBoardRef{Kind: kind, RefID: ref}, true
}

// cosBoardColumnStatus 按看板列自动区分四个状态（未知列按待跟进，不编状态）。
func cosBoardColumnStatus(col string) string {
	switch strings.ToLower(strings.TrimSpace(col)) {
	case "doing":
		return "进行中"
	case "review":
		return "待验收"
	case "done":
		return "完成"
	case "todo", "":
		return "待跟进"
	}
	return "待跟进"
}

type cosBoardLinkInfo struct {
	BoardID   string
	BoardName string
	CardID    string
	Title     string
	Column    string
	Status    string
}

type cosBoardSyncState struct {
	mu      sync.Mutex
	tenant  string
	loading bool
	err     string
	links   map[string]cosBoardLinkInfo
	at      time.Time
}

var cosBoardSyncSt = &cosBoardSyncState{links: map[string]cosBoardLinkInfo{}}

func cosBoardSyncGet(ref cosBoardRef) (cosBoardLinkInfo, bool) {
	if ref.Empty() {
		return cosBoardLinkInfo{}, false
	}
	cosBoardSyncSt.mu.Lock()
	defer cosBoardSyncSt.mu.Unlock()
	v, ok := cosBoardSyncSt.links[ref.Key()]
	return v, ok
}

func cosBoardSyncSummary(refs []cosBoardRef) string {
	counts := map[string]int{}
	linked := 0
	for _, r := range refs {
		if info, ok := cosBoardSyncGet(r); ok {
			counts[info.Status]++
			linked++
		}
	}
	if linked == 0 {
		return ""
	}
	return fmt.Sprintf("看板联动：待跟进 %d · 进行中 %d · 待验收 %d · 完成 %d（按看板列自动回写）",
		counts["待跟进"], counts["进行中"], counts["待验收"], counts["完成"])
}

// cosBoardRefFromCard 从卡片解析 COS 关联：优先正文 marker；兼容历史卡片标题
// 「跟进订单 <external_id> · 客户」/「无人车异常 · <标题>」（旧卡没有 marker 也能联动状态）。
func cosBoardRefFromCard(cd bdCard) (cosBoardRef, bool) {
	if ref, ok := cosParseBoardRef(cd.Body); ok {
		return ref, true
	}
	title := strings.TrimSpace(cd.Title)
	if strings.HasPrefix(title, "跟进订单 ") {
		rest := strings.TrimSpace(strings.TrimPrefix(title, "跟进订单 "))
		if i := strings.Index(rest, " · "); i >= 0 {
			rest = rest[:i]
		}
		rest = strings.TrimSpace(rest)
		if rest != "" {
			return cosBoardRef{Kind: "order", RefID: rest}, true
		}
	}
	if strings.HasPrefix(title, "无人车异常 · ") {
		name := strings.TrimSpace(strings.TrimPrefix(title, "无人车异常 · "))
		if name != "" {
			return cosBoardRef{Kind: "unmanned", RefID: cosBoardUnmannedSlug(name)}, true
		}
	}
	return cosBoardRef{}, false
}

// cosBoardParseCards 解析看板卡片中的 COS 关联与状态（纯函数，测试靶）。
func cosBoardParseCards(board bdBoard, cards []bdCard) map[string]cosBoardLinkInfo {
	out := map[string]cosBoardLinkInfo{}
	for _, cd := range cards {
		ref, ok := cosBoardRefFromCard(cd)
		if !ok {
			continue
		}
		info := cosBoardLinkInfo{
			BoardID: board.ID, BoardName: board.Name, CardID: cd.ID, Title: cd.Title,
			Column: strings.ToLower(strings.TrimSpace(cd.Column)), Status: cosBoardColumnStatus(cd.Column),
		}
		out[ref.Key()] = info
	}
	return out
}

func (a *App) cosBoardSyncReplace(tenant string, links map[string]cosBoardLinkInfo, err error) {
	cosBoardSyncSt.mu.Lock()
	if tenant != "" {
		cosBoardSyncSt.tenant = tenant
	}
	cosBoardSyncSt.loading = false
	cosBoardSyncSt.at = time.Now()
	if err != nil {
		cosBoardSyncSt.err = err.Error()
	} else {
		cosBoardSyncSt.err = ""
		if links != nil {
			cosBoardSyncSt.links = links
		}
	}
	cosBoardSyncSt.mu.Unlock()
}

func (a *App) cosBoardSyncSetOne(tenant string, ref cosBoardRef, info cosBoardLinkInfo) {
	if ref.Empty() {
		return
	}
	cosBoardSyncSt.mu.Lock()
	if tenant != "" {
		cosBoardSyncSt.tenant = tenant
	}
	if cosBoardSyncSt.links == nil {
		cosBoardSyncSt.links = map[string]cosBoardLinkInfo{}
	}
	cosBoardSyncSt.links[ref.Key()] = info
	cosBoardSyncSt.at = time.Now()
	cosBoardSyncSt.mu.Unlock()
}

// cosBoardSyncEnsure 从 Alma 看板刷新 COS 关联卡片状态（节流 3s；force 忽略节流）。
func (a *App) cosBoardSyncEnsure(s *cosPanel, force bool) {
	if s == nil || s.client == nil {
		return
	}
	cur, tname := s.client.tenantInfo()
	if cur == "" {
		return
	}
	cosBoardSyncSt.mu.Lock()
	if cosBoardSyncSt.loading {
		cosBoardSyncSt.mu.Unlock()
		return
	}
	if cosBoardSyncSt.tenant != "" && cosBoardSyncSt.tenant != cur {
		// 换租户：清掉上一租户的看板状态，避免把别家订单状态显示到本租户。
		cosBoardSyncSt.links = map[string]cosBoardLinkInfo{}
		cosBoardSyncSt.err = ""
		cosBoardSyncSt.at = time.Time{}
	}
	if !force && cosBoardSyncSt.tenant == cur && !cosBoardSyncSt.at.IsZero() && time.Since(cosBoardSyncSt.at) < 3*time.Second {
		cosBoardSyncSt.mu.Unlock()
		return
	}
	cosBoardSyncSt.loading = true
	cosBoardSyncSt.mu.Unlock()

	bd := a.bdSt()
	if bd.be == nil {
		bd.be = a.bdBackend(bd)
	}
	if bd.be == nil {
		a.cosBoardSyncReplace(cur, nil, fmt.Errorf("看板服务未连接"))
		return
	}
	go func() {
		board, err := a.cosBoardFindTenantBoard(bd, cur, tname)
		if err != nil {
			a.cosBoardSyncReplace(cur, nil, err)
			return
		}
		if board == nil {
			a.cosBoardSyncReplace(cur, map[string]cosBoardLinkInfo{}, nil)
			return
		}
		var detail struct {
			Board bdBoard  `json:"board"`
			Cards []bdCard `json:"cards"`
		}
		if err := a.bdCall(bd, http.MethodGet, bdPath(board.ID), nil, &detail); err != nil {
			a.cosBoardSyncReplace(cur, nil, err)
			return
		}
		links := cosBoardParseCards(detail.Board, detail.Cards)
		a.cosBoardSyncReplace(cur, links, nil)
		a.update(func() {
			if cosMainSt != nil {
				a.cosBoardSyncRepaint()
			}
		})
	}()
}

// cosBoardSyncEnsureIfAvailable 在页面渲染时刷新看板关联，但本地看板后端尚未就绪时
// （如桌面 Herdr 未启动/单元测试）静默跳过，避免把「看板服务未连接」写进全局错误状态。
func (a *App) cosBoardSyncEnsureIfAvailable(s *cosPanel, force bool) {
	if a == nil || s == nil || s.client == nil {
		return
	}
	bd := a.bdSt()
	if bd == nil || a.bdBackend(bd) == nil {
		return
	}
	a.cosBoardSyncEnsure(s, force)
}

func (a *App) cosBoardSyncRefresh(s *cosPanel) {
	if s == nil {
		return
	}
	a.cosBoardSyncEnsure(s, true)
}

func (a *App) cosBoardSyncRepaint() {
	// 触发主窗口重画，让今日工作/跟单卡上的看板状态实时更新（不改业务状态）。
	if a.win != nil {
		a.win.Invalidate()
	}
}

// cosBoardStatusBadge 在行内显示看板状态小徽标（若有链接）。
func (a *App) cosBoardStatusBadge(c *ui.Context, p *theme.Palette, ref cosBoardRef) bool {
	info, ok := cosBoardSyncGet(ref)
	if !ok {
		return false
	}
	fg := p.MutedForeground
	switch info.Status {
	case "进行中":
		fg = p.Primary
	case "待验收":
		fg = cvIndAmber(p)
	case "完成":
		fg = cosIndGreen(p)
	}
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(3).Children(func() {
		ui.Text(c, "看板·"+info.Status).FontSize(10).TextColor(fg).MaxLines(1)
	})
	return true
}

// cosBoardSendStart / Finish / Fail 写看板动作的行内反馈（经 cosMutateState，只在 UI 线程改）。
func (a *App) cosBoardSendStart(s *cosPanel, ref cosBoardRef) {
	if s == nil {
		return
	}
	a.cosMutateState(s, func() {
		if s.boardBusy == nil {
			s.boardBusy = map[string]bool{}
		}
		if s.boardErrs == nil {
			s.boardErrs = map[string]string{}
		}
		key := ref.Key()
		s.boardBusy[key] = true
		delete(s.boardErrs, key)
		s.boardNote = "正在交给看板…"
		s.boardNoteTone = "pending"
		s.note = s.boardNote
	})
}

func (a *App) cosBoardSendFinish(s *cosPanel, ref cosBoardRef, note, tone string) {
	if s == nil {
		return
	}
	a.cosMutateState(s, func() {
		key := ref.Key()
		if s.boardBusy != nil {
			delete(s.boardBusy, key)
		}
		if s.boardErrs != nil {
			delete(s.boardErrs, key)
		}
		s.boardNote = note
		s.boardNoteTone = tone
		s.note = note
	})
}

func (a *App) cosBoardSendFail(s *cosPanel, ref cosBoardRef, msg string) {
	if s == nil {
		return
	}
	a.cosMutateState(s, func() {
		if s.boardBusy == nil {
			s.boardBusy = map[string]bool{}
		}
		if s.boardErrs == nil {
			s.boardErrs = map[string]string{}
		}
		key := ref.Key()
		delete(s.boardBusy, key)
		s.boardErrs[key] = msg
		s.boardNote = msg
		s.boardNoteTone = "err"
		s.note = msg
	})
}

// cosSendToBoardRef 带 COS 关联的一键交看板：已有同关联卡片则复用并提示当前状态，不重复建卡。
// 点击后立刻显示「交看板中…」，成功/失败都写回 s.boardNote 供报警卡行内显示（不只靠底部 toast）。
func (a *App) cosSendToBoardRef(s *cosPanel, title, detail, link string, ref cosBoardRef, kindLabel string) {
	if s == nil {
		return
	}
	if ref.Empty() {
		a.cosSendToBoard(s, title, detail, link)
		return
	}
	key := ref.Key()
	if s.boardBusy != nil && s.boardBusy[key] {
		return
	}
	bd := a.bdSt()
	if bd.be == nil {
		bd.be = a.bdBackend(bd)
	}
	if bd.be == nil {
		a.cosBoardSendFail(s, ref, "交看板失败：看板服务未连接（Herdr 未就绪）")
		return
	}
	tenant, tname := "", ""
	if s.client != nil {
		tenant, tname = s.client.tenantInfo()
	}
	who, role := "", ""
	if s.client != nil {
		who, _, _ = s.client.cosWhoAmI()
		role = s.client.cosRoleDisplay()
	}
	title = strings.TrimSpace(title)
	if len([]rune(title)) > 80 {
		title = string([]rune(title)[:80]) + "…"
	}
	body := cosBoardCardText(tname, who, role, detail, link)
	if marker := cosBoardRefMarker(ref); marker != "" {
		body += "\n\n" + marker
	}
	a.cosBoardSendStart(s, ref)
	go func() {
		board, err := a.cosBoardEnsureTenantBoard(bd, tenant, tname)
		if err != nil {
			a.cosBoardSendFail(s, ref, "交看板失败："+err.Error())
			return
		}
		if board == nil || board.ID == "" {
			a.cosBoardSendFail(s, ref, "交看板失败：未找到/创建租户看板")
			return
		}
		// 同关联已有卡片：不重复建；把当前看板状态回写本地缓存并提示。
		var detailOut struct {
			Board bdBoard  `json:"board"`
			Cards []bdCard `json:"cards"`
		}
		if err := a.bdCall(bd, http.MethodGet, bdPath(board.ID), nil, &detailOut); err == nil {
			for _, cd := range detailOut.Cards {
				if got, ok := cosBoardRefFromCard(cd); ok && got.Key() == ref.Key() {
					info := cosBoardLinkInfo{
						BoardID: board.ID, BoardName: board.Name, CardID: cd.ID, Title: cd.Title,
						Column: strings.ToLower(strings.TrimSpace(cd.Column)), Status: cosBoardColumnStatus(cd.Column),
					}
					a.cosBoardSyncSetOne(tenant, ref, info)
					a.cosBoardSendFinish(s, ref, "已在看板「"+board.Name+"」："+info.Status+" · "+cd.Title, "ok")
					return
				}
			}
		}
		var out struct {
			Card  *bdCard `json:"card"`
			Error any     `json:"error"`
		}
		if err := a.bdCall(bd, http.MethodPost, bdPath(board.ID, "cards"), map[string]any{
			"title": title, "body": body, "column": "todo",
		}, &out); err != nil {
			a.cosBoardSendFail(s, ref, "交看板失败："+err.Error())
			return
		}
		if out.Error != nil {
			a.cosBoardSendFail(s, ref, fmt.Sprintf("交看板失败：%v", out.Error))
			return
		}
		cardID := ""
		if out.Card != nil {
			cardID = out.Card.ID
		}
		info := cosBoardLinkInfo{BoardID: board.ID, BoardName: board.Name, CardID: cardID, Title: title,
			Column: "todo", Status: cosBoardColumnStatus("todo")}
		a.cosBoardSyncSetOne(tenant, ref, info)
		a.update(func() {
			a.bdFetchBoardOf(bd)
			a.bdRefreshListOf(bd)
			if cosMainSt != nil {
				a.cosBoardSyncRepaint()
			}
		})
		label := strings.TrimSpace(kindLabel)
		if label != "" {
			label = "（" + label + "）"
		}
		a.cosBoardSendFinish(s, ref, "已放到看板「"+board.Name+"」待跟进"+label+"："+title, "ok")
	}()
}

// cosBoardUnmannedSlug 无人车异常标题 → 稳定关联 key（同一类异常复用同一张卡）。
func cosBoardUnmannedSlug(title string) string {
	switch strings.TrimSpace(title) {
	case "今日还有计划中任务":
		return "planned"
	case "在途任务跟进":
		return "enroute"
	case "到站待卸":
		return "pending_unload"
	case "车辆维修/故障":
		return "maintenance"
	case "低电量车辆":
		return "low_battery"
	case "离线车辆":
		return "offline"
	case "今日取消任务":
		return "cancelled"
	}
	// 兜底：只保留字母数字/下划线，避免空 key；中文标题用稳定 hash-free 计数不可靠，
	// 这里用去掉空白的标题原文（长度截断），同标题仍能复用。
	s := strings.TrimSpace(title)
	if len([]rune(s)) > 32 {
		s = string([]rune(s)[:32])
	}
	return "x_" + s
}

// cosUnmannedAnomalyRefs 当前 UVD 今日工作建议里的异常 refs（用于看板联动汇总）。
func cosUnmannedAnomalyRefs(sugs []cosWorkSuggestion) []cosBoardRef {
	out := make([]cosBoardRef, 0, len(sugs))
	for _, sg := range sugs {
		if strings.TrimSpace(sg.Title) == "今日运营平稳" {
			continue
		}
		out = append(out, cosBoardRef{Kind: "unmanned", RefID: cosBoardUnmannedSlug(sg.Title)})
	}
	return out
}

// cosBoardRefsSorted 稳定排序（测试/汇总用）。
func cosBoardRefsSorted(refs []cosBoardRef) []cosBoardRef {
	out := append([]cosBoardRef{}, refs...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out
}
