package app

// 工具第二层详情人话版 · 截断 JSON 守卫（2026-12-31 创始人再次截图：「还是代码」）。
// 真因：query_work_inbox 生产返回 >6000 字符，后端直接按字符截断成非法 JSON；旧人话版严格
// 解析失败后把整段原文当普通文本显示。这里用真实查岗位待办返回形状（as_of_label/counts/roles/
// role/state/returned/items/note，并在 6000 字符处截断）锁住：
// ① 默认视图必须是中文摘要、各岗位计数、明细卡片，不出现 JSON 字段名/编码值；
// ② 截断处给出明确提示，不能假装数据完整；
// ③ 原始 JSON 仍然只在默认折叠的「查看原始数据」里（排查用，不默认铺开）；
// ④ 截断修复只接结构边界，不把半截字符串/半截数字当真实值。

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosToolWorkInboxRaw() string {
	roles := []map[string]any{
		{"key": "运营经理", "label": "运营经理", "todo": 152, "waiting": 3, "done_today": 0},
		{"key": "供应经理", "label": "供应经理", "todo": 36, "waiting": 0, "done_today": 0},
		{"key": "财务经理", "label": "财务经理", "todo": 4, "waiting": 0, "done_today": 0},
		{"key": "销售经理", "label": "销售经理", "todo": 0, "waiting": 0, "done_today": 0},
		{"key": "数据运维", "label": "数据运维", "todo": 252, "waiting": 0, "done_today": 0},
		{"key": "所有者", "label": "所有者", "todo": 0, "waiting": 0, "done_today": 0},
	}
	items := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		items = append(items, map[string]any{
			"kind": "delegation", "state": "todo", "role_key": "运营经理",
			"title": fmt.Sprintf("核查 2222778807334045-%02d 的 R3「自仓在途积压（未拣配超期）」，"+
				"核对库存流水与期初、采购入库、同 SKU 余额及关联来源单，给出处理建议和下一步。", i+1),
			"object_id":      fmt.Sprintf("%d", 8116+i),
			"customer":       "",
			"order_no":       "",
			"rule_id":        "R3",
			"actions":        []string{"nudge"},
			"ref_id":         fmt.Sprintf("D-20261230-%04d", i+10),
			"waited_minutes": 466,
		})
	}
	marshal := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	var b strings.Builder
	b.WriteString(`{"as_of_label":` + marshal("01:17"))
	b.WriteString(`,"counts":` + marshal(map[string]any{"todo": 444, "waiting": 3, "done_today": 0}))
	b.WriteString(`,"roles":` + marshal(roles))
	b.WriteString(`,"role":` + marshal("运营经理"))
	b.WriteString(`,"state":` + marshal("todo"))
	b.WriteString(`,"returned":20,"items":[`)
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(marshal(it))
	}
	b.WriteString(`],"note":` + marshal("只读聚合（GET /work-inbox 同源）；R5 数据质量不进；本工具不批准、不推进、不写源端。"))
	b.WriteString("}")
	// Python 的 [:6000] 按字符截断；Go 这里按 rune 模拟，落在 JSON 中间制造非法 JSON。
	r := []rune(b.String())
	if len(r) > 6000 {
		r = r[:6000]
	}
	return string(r)
}

func TestCosWBToolDetailHumanizesTruncatedWorkInbox(t *testing.T) {
	oldRaw, oldNote := cosWBToolRawOpen, cosWBToolNoteOpen
	t.Cleanup(func() { cosWBToolRawOpen, cosWBToolNoteOpen = oldRaw, oldNote })
	cosWBToolRawOpen = map[string]bool{}
	cosWBToolNoteOpen = map[string]bool{}

	raw := cosToolWorkInboxRaw()
	if len([]rune(raw)) != 6000 {
		t.Fatalf("fixture 应正好 6000 字符，实际 %d", len([]rune(raw)))
	}
	if _, ok := cosToolParseResult(raw); ok {
		t.Fatal("fixture 应是截断后的非法 JSON（严格解析应失败）")
	}
	v, ok := cosToolParseTruncatedJSON(raw)
	if !ok {
		t.Fatal("截断 JSON 应能保守修复出可识别前缀")
	}
	m, _ := v.(map[string]any)
	if m == nil {
		t.Fatalf("解析结果应为对象，实际 %T", v)
	}
	if m["as_of_label"] != "01:17" || m["returned"] != float64(20) {
		t.Errorf("截断前缀里的完整字段应保留：as_of_label=%v returned=%v", m["as_of_label"], m["returned"])
	}
	if roles, _ := m["roles"].([]any); len(roles) != 6 {
		t.Errorf("截断前缀里的 roles 应完整 6 个，实际 %d", len(roles))
	}
	if items, _ := m["items"].([]any); len(items) == 0 {
		t.Error("截断前缀里应至少保留一条完整 items（供人话明细卡片）")
	}

	panel := &cosPanel{
		client:  &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix:  "toolwi-",
		section: cosSecInbox,
	}
	e := cosWBToolEntry{
		Tool:   "query_work_inbox",
		Args:   map[string]any{"role_label": "运营经理", "state": "todo"},
		Result: raw,
		Chars:  6000,
	}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(2600).Children(func() {
			(&App{}).cosWBToolHumanDetail(ctx, panel, themeLightForTest(), "wi-trunc", e)
		})
	}, 920, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	flat := strings.ReplaceAll(texts, "\n", " ")

	for _, want := range []string{
		"查询条件", "运营经理", "状态", "待办",
		"查询结果", "数据截至 01:17", "返回条数 20 条",
		"待办 444", "等待中 3", "今日完成 0",
		"各岗位", "待办：152", "等待中：3", "今日完成：0",
		"明细", "类型：委托", "状态：待办", "岗位：运营经理",
		"规则：R3", "对象编号：8116", "可用动作：催办", "关联编号：D-20261230-0010",
		"已等待：7 小时 46 分钟",
		"本次返回较长", "前 6000 字符", "尾部未显示",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("截断工具详情的人话版缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 默认视图不能出现花括号、JSON 字段名或内部编码值（这就是「还是代码」的地方）。
	for _, bad := range []string{
		`"counts"`, `"roles"`, `"returned"`, `"items"`, `"as_of_label"`, `"role_key"`,
		`"waited_minutes"`, `"kind"`, `"delegation"`, `"nudge"`, `"todo"`, `"done_today"`,
		"query_work_inbox", "{", "}",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("人话版默认不应出现原始 JSON/工具名/编码值 %q\n--- texts ---\n%s", bad, texts)
		}
	}
	// 原始数据默认折叠；点开才显示截断的原始 JSON（仅排查用）。
	if err := tt.Click("查看原始数据"); err != nil {
		t.Fatalf("展开原始数据失败: %v", err)
	}
	tt.Frame()
	rawTexts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"工具标识：query_work_inbox", `"counts"`, `"as_of_label"`, `"delegation"`} {
		if !strings.Contains(rawTexts, want) {
			t.Errorf("原始数据折叠区缺 %q", want)
		}
	}
}

func TestCosToolParseTruncatedJSONDoesNotInventValues(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantOK bool
		a      any
		items  int
	}{
		{"逗号处截断", `{"a":1,"b":"x","items":[{"id":"1"},{"id":"2"},{"id":`, true, float64(1), 2},
		{"字符串中截断", `{"a":1,"b":"hel`, true, float64(1), 0},
		{"半截数字不接", `{"a": 12`, false, nil, 0},
		{"半截字符串不接", `{"a": "hello`, false, nil, 0},
		{"完整 true 可截断", `{"a": true`, true, true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, ok := cosToolParseTruncatedJSON(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v，希望 %v（v=%v）", ok, tc.wantOK, v)
			}
			if !ok {
				return
			}
			m, _ := v.(map[string]any)
			if m == nil {
				t.Fatalf("应解析为对象，实际 %T", v)
			}
			if m["a"] != tc.a {
				t.Errorf("a=%v，希望 %v", m["a"], tc.a)
			}
			if tc.items > 0 {
				if got, _ := m["items"].([]any); len(got) != tc.items {
					t.Errorf("items=%d 项，希望 %d", len(got), tc.items)
				}
			}
		})
	}
}
