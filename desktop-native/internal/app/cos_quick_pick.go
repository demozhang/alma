package app

// 下单弹框的客户/商品模糊查询下拉（创始人截图反馈「要能模糊查询」——
// 原来客户/商品是纯自由文本，没有联想）。2026-12-29。
//
// 后端已有对象查询端点：GET /v1/tenants/{t}/app-plugins/shengbao-waylink/
// objects/{object_type}?limit=&q=。q 的语义（local-8010 app_plugins.py
// _object_matches_query，2026-12-29 实测钉死）：标准字段值内连续子串
// 不区分大小写、空格分词可跨字段、纯汉字词允许不连续跳字（满姐→满姐饺子）、
// 数字/英文只做子串。因此前端直接把输入当 q 发给服务端，不做二次过滤。
//
// 真值（2026-12-29 用 shengbao-ops-test@cos.local 全量扫 963 客户 / 3267 商品）：
//   customer 字段：customer_name（名）/ customer_code（编码）/ region /
//     sales_rep / customer_intro / delivery_days…，没有联系人/电话/地址字段
//     → 点候选只填客户名；cosQuickPickContact 留着兼容将来映射加字段。
//   product 字段：goods_name（名）/ spu_code（编码）/ category_name（品类）/
//     shelf_status…，没有规格/单位字段 → 副信息用 编码+品类。
//
// 交互：边打边防抖（cosQuickPickDebounce，默认 300ms）异步拉 limit=20；
// 请求序号 cosQuickPickState.seq 防乱序覆盖；输入为空/拉取失败给中文提示
// 不卡死；候选用 ui.ComboboxBase 浮层下拉（不裁剪、支持 ↑↓/Enter/Esc/点击）；
// 点击候选只填客户/商品名，收货人/电话/地址只补当前为空的（保留已填）。
// 发送句 cosReorderSentence 仍用填好的文本；发送成功后 picker 状态一并清空。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosQuickPickLimit = 20 // 服务端每页条数（后端上限 200）
	cosQuickPickShow  = 6  // 下拉最多显示候选行数（紧凑）
)

// cosQuickPickDebounce 输入防抖时长；测试可调小/调 0。
var cosQuickPickDebounce = 300 * time.Millisecond

// cosQuickPickRow 一行候选：Name 是点击后填入字段的文本；Sub 是短副信息。
type cosQuickPickRow struct {
	Name   string
	Sub    string
	Fields map[string]any // 原对象字段（客户自动补全联系人/电话/地址用）
}

// cosQuickPickState 单个输入框（客户/商品）的候选查询状态。
type cosQuickPickState struct {
	seen     bool   // 是否已记录过当前文本（首帧只记基线，不触发查询）
	prev     string // 上一帧看到的文本，用于探测变化
	timer    *time.Timer
	seq      int // 请求序号：每有新输入 +1，过期响应作废（防乱序覆盖）
	loading  bool
	err      string
	cands    []cosQuickPickRow
	wantOpen bool // 重试成功后下一帧重开下拉
}

// cosQuickPickReset 收起/发送后清空候选状态（防旧候选闪现到下一单）。
func (st *cosQuickPickState) cosQuickPickReset() {
	if st == nil {
		return
	}
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.seq++
	st.loading, st.err = false, ""
	st.cands = nil
	st.wantOpen = false
}

func (st *cosQuickPickState) rowByName(name string) (cosQuickPickRow, bool) {
	for _, r := range st.cands {
		if r.Name == name {
			return r, true
		}
	}
	return cosQuickPickRow{}, false
}

// cosQuickPickParse 对象行 → 候选行（纯函数，测试靶）：
// customer 取 customer_name + 编码（有区域/业务员再拼上）；product 取
// goods_name + 编码（有品类再拼上）。空名跳过、同名去重（服务端按
// updated_at desc 排序，保留的第一个最新）。
func cosQuickPickParse(objectType string, objs []cosOrderObjRow) []cosQuickPickRow {
	seen := map[string]bool{}
	rows := make([]cosQuickPickRow, 0, len(objs))
	for _, o := range objs {
		var name, sub string
		if objectType == "customer" {
			name = cosStrField(o.Fields, "customer_name")
			sub = cosStrField(o.Fields, "customer_code")
			if extra := cosStrField(o.Fields, "region"); extra != "" {
				sub = cosQuickPickJoinSub(sub, extra)
			} else if extra := cosStrField(o.Fields, "sales_rep"); extra != "" {
				sub = cosQuickPickJoinSub(sub, extra)
			}
		} else {
			name = cosStrField(o.Fields, "goods_name")
			sub = cosStrField(o.Fields, "spu_code")
			if extra := cosStrField(o.Fields, "category_name"); extra != "" {
				sub = cosQuickPickJoinSub(sub, extra)
			}
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		rows = append(rows, cosQuickPickRow{Name: name, Sub: sub, Fields: o.Fields})
	}
	return rows
}

// cosQuickPickJoinSub 拼副信息（"编码 · 品类"），任一端缺就不带分隔符。
func cosQuickPickJoinSub(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + " · " + b
}

// cosQuickPickContact 客户对象里的联系人/电话/地址（缺→""）。
// 当前 waylink 客户映射没有这些字段（2026-12-29 全量 963 行实测，只有
// customer_name/code/region/sales_rep…），将来映射加了字段即自动生效；
// 容忍多种常见字段名。
func cosQuickPickContact(fields map[string]any) (recv, phone, addr string) {
	if fields == nil {
		return "", "", ""
	}
	pick := func(names ...string) string {
		for _, n := range names {
			if v := cosStrField(fields, n); v != "" {
				return v
			}
		}
		return ""
	}
	recv = pick("contact_name", "contact", "receiver", "收货人", "联系人")
	phone = pick("contact_phone", "phone", "mobile", "tel", "telephone", "联系电话", "电话")
	addr = pick("contact_address", "address", "addr", "delivery_address", "收货地址", "地址")
	return recv, phone, addr
}

// cosQuickPickAutofill 选中客户候选后补全：只填当前为空的 收货人/电话/地址，
// 用户已填的内容一律保留。
func cosQuickPickAutofill(q *cosQuickOrderState, row cosQuickPickRow) {
	recv, phone, addr := cosQuickPickContact(row.Fields)
	if strings.TrimSpace(q.fields[4]) == "" {
		q.fields[4] = recv
	}
	if strings.TrimSpace(q.fields[5]) == "" {
		q.fields[5] = phone
	}
	if strings.TrimSpace(q.fields[6]) == "" {
		q.fields[6] = addr
	}
}

// cosQuickPickObjects 下单弹框候选：GET /objects/{type}?limit=20&q=…。
// 服务端 q 已做中文子串/跳字/编码模糊，前端不再二次过滤。
func (c *cosClient) cosQuickPickObjects(objectType, q string) ([]cosQuickPickRow, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/app-plugins/" + cosAlertsPlugin +
		"/objects/" + objectType + "?limit=" + itoa(cosQuickPickLimit) + "&q=" + urlQueryEscape(q)
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "客户商品候选查询失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderObjList
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return cosQuickPickParse(objectType, out.Objects), nil
}

// cosQuickPickInput 输入变化：空输入取消在途并清空；非空防抖后拉候选。
// 每次变化 st.seq+1（主线程），并把序号快照传给后续请求；在途响应序号
// 对不上就丢弃（防乱序覆盖）。
func (a *App) cosQuickPickInput(s *cosPanel, objectType string, st *cosQuickPickState, cur string) {
	cur = strings.TrimSpace(cur)
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.seq++
	st.err = ""
	st.cands = nil
	if cur == "" {
		st.loading = false
		return
	}
	st.loading = true
	my := st.seq
	st.timer = time.AfterFunc(cosQuickPickDebounce, func() {
		// 状态写回主线程（cosMutateState 纪律），再起拉取 goroutine。
		a.cosMutateState(s, func() { a.cosQuickPickFetch(s, objectType, st, cur, my) })
	})
}

// cosQuickPickFetch 发一次候选请求（my=请求序号快照，主线程捕获）；
// 结果主线程写入，序号对不上就丢弃。
func (a *App) cosQuickPickFetch(s *cosPanel, objectType string, st *cosQuickPickState, qText string, my int) {
	qText = strings.TrimSpace(qText)
	if qText == "" {
		return
	}
	if s == nil || s.client == nil {
		st.loading, st.err = false, "COS 客户端未就绪"
		return
	}
	st.loading, st.err = true, ""
	client := s.client
	go func() {
		rows, err := client.cosQuickPickObjects(objectType, qText)
		a.cosMutateState(s, func() {
			if my != st.seq {
				return // 过期响应：期间有了新输入/新请求
			}
			st.loading = false
			if err != nil {
				st.err = cosHumanErrorText(err.Error())
				return
			}
			st.cands = rows
		})
	}()
}

// cosQuickPickField 客户/商品输入框 + 模糊候选下拉（替换原纯文本输入）。
// idx 0=客户、1=商品；其余字段仍走原 TextInput。
func (a *App) cosQuickPickField(c *ui.Context, s *cosPanel, p *theme.Palette, idx int, ph string, st *cosQuickPickState) {
	q := cosQuickOrder()
	objectType := "customer"
	if idx == 1 {
		objectType = "product"
	}
	cb := ui.ComboboxBase(c.Key(s.key("qo-f"+itoa(idx))), &q.fields[idx])
	// 与 ui.TextInput 同款外观（原面板用的默认 TextInput）。
	cb.Input.Grow(1).MinWidth(0).Placeholder(ph).
		Padding(c.Theme().Space(1.5), c.Theme().Space(2.5)).Radius(c.Theme().Radius).
		Background(c.Theme().Surface).Border(1, c.Theme().Border)
	// 文本变化探测：首帧只记基线；之后变化才触发防抖查询（避免每帧重复请求）。
	cur := q.fields[idx]
	if !st.seen {
		st.seen, st.prev = true, cur
	} else if st.prev != cur {
		st.prev = cur
		a.cosQuickPickInput(s, objectType, st, cur)
	}
	if st.wantOpen && cb.Input.Focused() {
		cb.SetOpen(true)
		st.wantOpen = false
	}
	trimmed := strings.TrimSpace(cur)
	cb.Popup(func(panel ui.Element) {
		panel.Padding(4).Background(p.Popover).Border(1, p.Border).Radius(radiusSm)
		if trimmed == "" {
			return // 空输入不显示任何候选行
		}
		switch {
		case st.loading:
			cosQuickPickHint(c, cb, p, "查询中…", trimmed)
		case st.err != "":
			cosQuickPickHint(c, cb, p, st.err+"（点击重试）", trimmed)
		case len(st.cands) == 0:
			cosQuickPickHint(c, cb, p, "未找到匹配，可继续手动输入", trimmed)
		default:
			for i, row := range st.cands {
				if i >= cosQuickPickShow {
					break
				}
				item := cb.Item(row.Name)
				item.Padding(6, 8)
				switch {
				case item.Highlighted():
					item.Background(p.Accent)
				case item.Hovered():
					item.Background(p.Muted.Alpha(0.6))
				}
				item.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, row.Name).FontSize(textSm).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						if row.Sub != "" {
							ui.Text(c, row.Sub).FontSize(textXs).TextColor(p.MutedForeground).
								Shrink(0).MaxLines(1).Ellipsis("…")
						}
					})
				})
			}
		}
	})
	if v, ok := cb.Chosen(); ok {
		// 选择（点击/Enter）不当作「新输入」再触发查询。
		st.prev = q.fields[idx]
		if st.err != "" {
			// 点「点击重试」行：立即重拉（不防抖），成功后重开下拉。
			st.err = ""
			st.wantOpen = true
			a.cosQuickPickFetch(s, objectType, st, trimmed, st.seq)
			return
		}
		if row, hit := st.rowByName(v); hit {
			q.fields[idx] = v
			if idx == 0 {
				cosQuickPickAutofill(q, row)
			}
		}
	}
}

// cosQuickPickHint 下拉里的状态行（加载/失败/无匹配）。value 取当前输入，
// 点击/回车 = 保持输入不变（无副作用；失败行由调用方另行重试）。
func cosQuickPickHint(c *ui.Context, cb ui.ComboboxParts, p *theme.Palette, label, cur string) {
	item := cb.Item(cur)
	item.Padding(6, 8)
	if item.Highlighted() || item.Hovered() {
		item.Background(p.Muted.Alpha(0.6))
	}
	item.Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
	})
}
