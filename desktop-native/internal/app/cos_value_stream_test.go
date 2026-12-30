package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWorkbenchSnapshotIncludeStreamPath(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"snapshot_id":"WB-1","as_of_label":"14:30","refresh_seconds":60,"stale_after_seconds":120,`+
			`"counts":{},"total":0,"delegations":[],"sync":{"available":false},`+
			`"value_stream":{"available":true,"snapshot_id":"WB-1","as_of_label":"14:30","thresholds_status":"待拍（D-11）",`+
			`"summary":{"red":0,"yellow":0,"green":0,"unavailable":11,"open_records":0},"rings":[],"note":"n"}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-VS"
	d, err := c.cosWorkbenchSnapshot(true)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotURI != "/v1/tenants/TEN-VS/workbench-snapshot?include=value_stream" {
		t.Fatalf("uri = %q", gotURI)
	}
	if d.ValueStream == nil || !d.ValueStream.Available || d.ValueStream.ThresholdsStatus != "待拍（D-11）" {
		t.Fatalf("value_stream = %+v", d.ValueStream)
	}
}

func TestCosValueStreamBoardRender(t *testing.T) {
	inProg, overdue := 84, 0
	wait := "等仓/等工厂"
	rings := []cosValueStreamRing{
		{Ring: "F-01", Name: "客户咨询/需求", Connected: false, Status: "未接入",
			Missing: "未接入（需新增：客户会话/委托记录表 customer_request，S1–S4 对话落表）"},
		{Ring: "F-06", Name: "拣配/发货/改期", Connected: true, Status: "黄", Rules: []string{"R10"},
			Missing: "部分接入：改期堆积 A-RESCHED-1 需新增",
			Cells: cosValueStreamCells{InProgress: &inProg, Overdue: &overdue,
				AvgStayDisplay: "—", CompletionRateDisplay: "—", TopWaitReason: &wait, TopWaitReasonInferred: true},
			Samples: []cosValueStreamSample{
				{ExternalID: "10720", OrderNo: "SO-10720", Customer: "石器时代", FulfillmentStatus: "PICKED",
					Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}},
				{ExternalID: "10817", OrderNo: "SO-10817", Customer: "石器时代",
					Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}},
			}},
	}
	for _, code := range []string{"F-02", "F-03", "F-04", "F-05", "F-07", "F-08", "F-09", "F-10", "F-11"} {
		rings = append(rings, cosValueStreamRing{Ring: code, Name: code, Connected: false, Status: "未接入",
			Missing: "未接入（需新增：xxx）"})
	}
	old := cosWorkbenchSt
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-X", data: &cosWorkbenchSnapshot{
			SnapshotID: "WB-TEST", AsOfLabel: "14:30", RefreshSeconds: 60, StaleAfterSeconds: 120,
			ValueStream: &cosValueStream{
				Available: true, SnapshotID: "WB-TEST", AsOfLabel: "14:30", ThresholdsStatus: "待拍（D-11）",
				Summary: cosValueStreamSummary{Red: 0, Yellow: 1, Green: 0, Unavailable: 10, OpenRecords: 84},
				Rings:   rings, Note: "只读聚合：不补 0；阈值数字待 D-11。",
			},
		},
		streamOpen: map[string]bool{"F-06": true},
	}
	t.Cleanup(func() { cosWorkbenchSt = old })
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1500).Height(1400).Children(func() {
			a.cosValueStreamBoard(ctx, panel, themeLightForTest())
		})
	}, 1520, 1420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"价值流看板 · 11 环", "截至 14:30 · 快照 WB-TEST", "待拍（D-11）",
		"红 0 · 黄 1 · 绿 0 · 未接入 10",
		"F-06 拣配/发货/改期", "在单 84 · 超时 0 · 停留 — · 达成率 — · 等待 等仓/等工厂（推断）",
		"F-01 客户咨询/需求", "未接入（需新增：客户会话/委托记录表 customer_request",
		"单 SO-10720（10720）· 石器时代 · R10 部分发货未发齐", "去订单", "收起 ▴",
		"不补 0",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("价值流看板缺 %q\n%s", want, texts)
		}
	}
	// 全 11 环都在
	for i := 1; i <= 11; i++ {
		code := fmt.Sprintf("F-%02d", i)
		if !strings.Contains(texts, code) {
			t.Errorf("看板缺环 %s", code)
		}
	}
}

func TestCosValueStreamHeadlineAndSuggestions(t *testing.T) {
	vs := &cosValueStream{
		Available: true, AsOfLabel: "14:30",
		Summary: cosValueStreamSummary{Red: 1, Yellow: 1, Green: 0, Unavailable: 9, OpenUniqueOrders: 12},
		Rings: []cosValueStreamRing{
			{Ring: "F-06", Name: "拣配/发货/改期", Connected: true, Status: "黄",
				Samples: []cosValueStreamSample{
					{ExternalID: "10720", OrderNo: "SO-10720", Customer: "石器时代",
						Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}},
					{ExternalID: "9785", OrderNo: "SO-9785", Customer: "石器时代",
						Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}},
				}},
			{Ring: "F-07", Name: "签收/异常", Connected: true, Status: "红",
				Samples: []cosValueStreamSample{
					{ExternalID: "9785", OrderNo: "SO-9785", Customer: "石器时代",
						Rules: []cosValueStreamRule{{Rule: "R2", Title: "已签收应收为0", Severity: "error"}}},
				}},
		},
	}
	hl := cosValueStreamHeadline(vs)
	for _, want := range []string{
		"今日在单 12 单", "红瓶颈 1 项（F-07 签收/异常）", "最急 SO-9785（已签收应收为0）",
		"建议" + cosWorkRuleHint("R2"),
	} {
		if !strings.Contains(hl, want) {
			t.Errorf("headline 缺 %q: %s", want, hl)
		}
	}
	sugs := cosValueStreamSuggestions(vs)
	if len(sugs) != 2 {
		t.Fatalf("suggestions = %d, want 2 (同单去重、≤3): %+v", len(sugs), sugs)
	}
	if sugs[0].Ring != "F-07" || sugs[0].Rule != "R2" || sugs[0].Action == "" || sugs[0].Severity != "error" {
		t.Errorf("red ring suggestion should come first with strictest rule: %+v", sugs[0])
	}
	if sugs[1].Ring != "F-06" || sugs[1].ExternalID != "10720" || sugs[1].Rule != "R10" {
		t.Errorf("second suggestion = %+v", sugs[1])
	}
	// 0 在单：不编「最急」
	empty := &cosValueStream{Available: true, Summary: cosValueStreamSummary{OpenUniqueOrders: 0}}
	if h := cosValueStreamHeadline(empty); !strings.Contains(h, "规则命中在单 0 单") {
		t.Errorf("empty headline = %s", h)
	}
	if got := cosValueStreamSuggestions(empty); len(got) != 0 {
		t.Errorf("empty suggestions = %+v", got)
	}
}

func TestCosValueStreamTopRender(t *testing.T) {
	old := cosWorkbenchSt
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-X",
		data: &cosWorkbenchSnapshot{
			SnapshotID: "WB-TEST", AsOfLabel: "14:30",
			Delegations: []cosDelegation{
				{ID: "D-1", ObjectID: "10720", RuleID: "R10", Status: "pending", NudgeCount: 0, MaxNudge: 3},
			},
			ValueStream: &cosValueStream{
				Available: true, AsOfLabel: "14:30",
				Summary: cosValueStreamSummary{Red: 1, Yellow: 1, Unavailable: 9, OpenUniqueOrders: 12},
				Rings: []cosValueStreamRing{
					{Ring: "F-06", Name: "拣配/发货/改期", Connected: true, Status: "黄",
						Samples: []cosValueStreamSample{{ExternalID: "10720", OrderNo: "SO-10720", Customer: "石器时代",
							Rules: []cosValueStreamRule{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}}}}},
					{Ring: "F-07", Name: "签收/异常", Connected: true, Status: "红",
						Samples: []cosValueStreamSample{{ExternalID: "9785", OrderNo: "SO-9785", Customer: "石器时代",
							Rules: []cosValueStreamRule{{Rule: "R2", Title: "已签收应收为0", Severity: "error"}}}}},
				},
			},
		},
	}
	t.Cleanup(func() { cosWorkbenchSt = old })
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1400).Height(700).Children(func() {
			a.cosValueStreamTop(ctx, panel, themeLightForTest())
		})
	}, 1420, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"今日在单 12 单", "红瓶颈 1 项（F-07 签收/异常）", "最急 SO-9785（已签收应收为0）",
		"建议条（≤3，同单取最严；动作来自规则口径）",
		"SO-9785（石器时代）已签收应收为0，建议" + cosWorkRuleHint("R2") + "；否则按 SLA 升级（T+2h 岗位经理 / T+24h owner）。",
		"SO-10720（石器时代）部分发货未发齐，建议" + cosWorkRuleHint("R10"),
		"看单", "催办",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("总览前两层缺 %q\n%s", want, texts)
		}
	}
}
