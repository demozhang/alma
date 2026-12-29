package app

import (
	"strings"
	"testing"
)

func TestCosBoardColumnStatusMapping(t *testing.T) {
	cases := map[string]string{"todo": "待跟进", "doing": "进行中", "review": "待验收", "done": "完成", "": "待跟进", "unknown": "待跟进"}
	for col, want := range cases {
		if got := cosBoardColumnStatus(col); got != want {
			t.Fatalf("column %q -> %q want %q", col, got, want)
		}
	}
}

func TestCosBoardRefMarkerRoundTripAndParse(t *testing.T) {
	ref := cosBoardRef{Kind: "order", RefID: "10730"}
	marker := cosBoardRefMarker(ref)
	if !strings.Contains(marker, "[[cos-link:order:10730]]") {
		t.Fatalf("bad marker: %q", marker)
	}
	body := "来自承诺 OS...\n\n" + marker + "\n"
	got, ok := cosParseBoardRef(body)
	if !ok || got != ref {
		t.Fatalf("parse = %+v,%v want %+v,true", got, ok, ref)
	}
	// 无人车异常带下划线可解析
	u := cosBoardRef{Kind: "unmanned", RefID: "pending_unload"}
	if got, ok := cosParseBoardRef(cosBoardRefMarker(u)); !ok || got != u {
		t.Fatalf("unmanned parse = %+v,%v", got, ok)
	}
	if _, ok := cosParseBoardRef("no marker here"); ok {
		t.Fatal("plain text must not parse")
	}
}

func TestCosBoardParseCardsStatusMap(t *testing.T) {
	cards := []bdCard{
		{ID: "c1", Column: "todo", Title: "订单 10730", Body: "说明\n" + cosBoardRefMarker(cosBoardRef{Kind: "order", RefID: "10730"})},
		{ID: "c2", Column: "doing", Title: "无人车待卸", Body: cosBoardRefMarker(cosBoardRef{Kind: "unmanned", RefID: "pending_unload"})},
		{ID: "c3", Column: "review", Title: "待验收", Body: cosBoardRefMarker(cosBoardRef{Kind: "order", RefID: "10731"})},
		{ID: "c4", Column: "done", Title: "完成", Body: cosBoardRefMarker(cosBoardRef{Kind: "order", RefID: "10732"})},
		{ID: "c5", Column: "todo", Title: "无关联", Body: "manual card"},
		{ID: "c6", Column: "review", Title: "跟进订单 10733 · 一楼一", Body: "旧卡无 marker"},
	}
	links := cosBoardParseCards(bdBoard{ID: "b1", Name: cosBoardName}, cards)
	if len(links) != 5 {
		t.Fatalf("want 5 links, got %d", len(links))
	}
	want := map[string]string{"order:10730": "待跟进", "unmanned:pending_unload": "进行中", "order:10731": "待验收", "order:10732": "完成", "order:10733": "待验收"}
	for k, st := range want {
		if links[k].Status != st {
			t.Fatalf("%s status = %q want %q", k, links[k].Status, st)
		}
	}
}

func TestCosBoardUnmannedSlugAndSummary(t *testing.T) {
	if cosBoardUnmannedSlug("到站待卸") != "pending_unload" {
		t.Fatal("pending_unload slug")
	}
	if cosBoardUnmannedSlug("低电量车辆") != "low_battery" {
		t.Fatal("low_battery slug")
	}
	refs := []cosBoardRef{{Kind: "order", RefID: "1"}, {Kind: "order", RefID: "2"}, {Kind: "order", RefID: "3"}}
	cosBoardSyncSt.mu.Lock()
	prev := cosBoardSyncSt.links
	cosBoardSyncSt.links = map[string]cosBoardLinkInfo{
		"order:1": {Status: "待跟进"}, "order:2": {Status: "进行中"}, "order:3": {Status: "完成"},
	}
	cosBoardSyncSt.mu.Unlock()
	defer func() {
		cosBoardSyncSt.mu.Lock()
		cosBoardSyncSt.links = prev
		cosBoardSyncSt.mu.Unlock()
	}()
	sum := cosBoardSyncSummary(refs)
	if !strings.Contains(sum, "待跟进 1") || !strings.Contains(sum, "进行中 1") || !strings.Contains(sum, "待验收 0") || !strings.Contains(sum, "完成 1") {
		t.Fatalf("summary = %q", sum)
	}
}
