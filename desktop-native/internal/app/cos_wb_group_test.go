package app

// 工作台同类聚合守卫：分组键归一（孤儿行程规则按建议类型归两簇）、组内按等待降序、
// 聚合不丢数（各组条数之和 == 输入条数）、分档（learning→最低）。

import "testing"

func TestCosWbGroupKey(t *testing.T) {
	cases := []struct {
		title, wantKey, wantLabel string
	}{
		{"孤儿行程规则 · 532W → 532EM · 建议不收费 · 孤儿行程归类", "learning|孤儿行程规则|建议不收费", "孤儿行程规则 · 建议不收费"},
		{"孤儿行程规则 · 532W → 532EM · 建议收费 · 孤儿行程归类", "learning|孤儿行程规则|建议收费", "孤儿行程规则 · 建议收费"},
		{"整组换车：鲁B20130T → 鲁B20109T（1 趟待发车）", "approval|整组换车", "整组换车"},
		{"Workflow 实例验证 · 🧩 盛包 waylink（只读） · 自动化工作流", "review|Workflow 实例验证", "Workflow 实例验证"},
		{"无分隔的标题", "todo|无分隔的标题", "无分隔的标题"},
	}
	for _, tc := range cases {
		it := cosInboxItem{Bucket: "learning", Title: tc.title}
		if tc.wantKey[:len("approval")] == "approval" {
			it.Bucket = "approval"
		}
		if len(tc.wantKey) > 6 && tc.wantKey[:6] == "review" {
			it.Bucket = "review"
		}
		if len(tc.wantKey) > 4 && tc.wantKey[:4] == "todo" {
			it.Bucket = "todo"
		}
		k, l := cosWbGroupKey(it)
		if k != tc.wantKey || l != tc.wantLabel {
			t.Fatalf("groupKey(%q) = (%q,%q), want (%q,%q)", tc.title, k, l, tc.wantKey, tc.wantLabel)
		}
	}
}

func TestCosWbGroupItemsNoLoss(t *testing.T) {
	items := []cosInboxItem{
		{Bucket: "learning", RefID: "1", Title: "孤儿行程规则 · A → B · 建议不收费 · 孤儿行程归类", AgeMinutes: 30},
		{Bucket: "learning", RefID: "2", Title: "孤儿行程规则 · C → D · 建议不收费 · 孤儿行程归类", AgeMinutes: 90},
		{Bucket: "learning", RefID: "3", Title: "孤儿行程规则 · E → F · 建议收费 · 孤儿行程归类", AgeMinutes: 10},
		{Bucket: "learning", RefID: "4", Title: "孤儿行程规则 · G → H · 建议不收费 · 孤儿行程归类", AgeMinutes: 60},
	}
	gs := cosWbGroupItems(items)
	if len(gs) != 2 {
		t.Fatalf("应聚为 2 组（收费/不收费），got %d", len(gs))
	}
	if gs[0].label != "孤儿行程规则 · 建议不收费" || len(gs[0].items) != 3 {
		t.Fatalf("组 0 = %q ×%d", gs[0].label, len(gs[0].items))
	}
	// 组内按等待降序（最久在前）
	if gs[0].items[0].RefID != "2" || gs[0].items[1].RefID != "4" || gs[0].items[2].RefID != "1" {
		t.Fatalf("组内应按 age 降序：%v", []string{gs[0].items[0].RefID, gs[0].items[1].RefID, gs[0].items[2].RefID})
	}
	if gs[1].label != "孤儿行程规则 · 建议收费" || len(gs[1].items) != 1 {
		t.Fatalf("组 1 = %q ×%d", gs[1].label, len(gs[1].items))
	}
	// 不丢数：各组条数之和 == 输入条数
	n := 0
	for _, g := range gs {
		n += len(g.items)
	}
	if n != len(items) {
		t.Fatalf("聚合丢数：%d != %d", n, len(items))
	}
}

func TestCosWbTiers(t *testing.T) {
	items := []cosInboxItem{
		{Bucket: "learning", Priority: 4, RefID: "low"},
		{Bucket: "proactive", Priority: 4, RefID: "l2"},
		{Bucket: "review", Priority: 2, RefID: "notify"},
		{Bucket: "learning", Priority: 1, RefID: "ignored"},
	}
	l2, notify, low := cosWbTiers(items)
	if len(l2) != 1 || l2[0].RefID != "l2" {
		t.Fatalf("l2 = %v", l2)
	}
	if len(notify) != 1 || notify[0].RefID != "notify" {
		t.Fatalf("notify = %v", notify)
	}
	if len(low) != 1 || low[0].RefID != "low" {
		t.Fatalf("low = %v", low)
	}
}
