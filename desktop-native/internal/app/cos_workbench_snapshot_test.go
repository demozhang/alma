package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCosWorkbenchSnapshotClient(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"snapshot_id":"WB-20261230143000-TEN-WB","as_of":"2026-12-30T06:30:00Z","as_of_label":"14:30",`+
			`"refresh_seconds":60,"stale_after_seconds":120,"counts":{"pending":1,"awaiting_readback":2,"closed":1},"total":4,`+
			`"delegations":[{"id":"D-20261230-0001","goal":"催仓","object_id":"10720","rule_id":"R10","status":"awaiting_readback","nudge_count":2,"max_nudge":3,"waiting_reason":"等仓"}],`+
			`"sync":{"available":true,"last_sync_at":"2026-12-30T05:20:00Z","delay_minutes":70,"source_stale":true},`+
			`"note":"快照"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-WB"
	d, err := c.cosWorkbenchSnapshot(false)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-WB/workbench-snapshot" {
		t.Fatalf("path = %q", gotPath)
	}
	if d.SnapshotID == "" || d.AsOfLabel != "14:30" || d.RefreshSeconds != 60 || d.StaleAfterSeconds != 120 {
		t.Fatalf("snapshot = %+v", d)
	}
	if d.Counts["pending"] != 1 || d.Total != 4 || len(d.Delegations) != 1 {
		t.Fatalf("counts/delegations = %+v / %d", d.Counts, len(d.Delegations))
	}
	if d.Delegations[0].WaitingReason != "等仓" {
		t.Fatalf("waiting_reason = %q", d.Delegations[0].WaitingReason)
	}
	if !d.Sync.Available || !d.Sync.SourceStale || d.Sync.DelayMinutes == nil || *d.Sync.DelayMinutes != 70 {
		t.Fatalf("sync = %+v", d.Sync)
	}
}

func TestCosWorkbenchHeader(t *testing.T) {
	delay := 72
	st := &cosWorkbenchState{
		fetchedAt: time.Now(),
		data: &cosWorkbenchSnapshot{
			AsOfLabel: "14:30", RefreshSeconds: 60, StaleAfterSeconds: 120,
			Sync: cosWorkbenchSync{Available: true, DelayMinutes: &delay, SourceStale: true},
		},
	}
	text, stale := cosWorkbenchHeader(st)
	if stale {
		t.Fatalf("fresh snapshot should not be stale")
	}
	for _, want := range []string{"快照截至 14:30", "60s 自动刷新", "源端同步延迟 72 分钟", "R1"} {
		if !strings.Contains(text, want) {
			t.Errorf("header missing %q: %s", want, text)
		}
	}
	st.fetchedAt = time.Now().Add(-3 * time.Minute)
	if _, stale2 := cosWorkbenchHeader(st); !stale2 {
		t.Errorf("snapshot older than 2 cycles should be stale")
	}
	if text, stale := cosWorkbenchHeader(nil); text != "" || stale {
		t.Errorf("nil state should be empty")
	}
}
