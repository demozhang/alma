package app

// 通知冷却/去重（对齐 Orca notification-burst-cooldown）与 qwNt 优先级守卫。
// 时钟注入假时间，不 sleep；通知卡走 headless 的 qwNt 队列（不弹系统通知/窗口）。

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestCosNotifyGateCooldownWindow(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	g := &cosNotifyGate{}
	if !g.reserve("a", base) {
		t.Fatal("first reserve should pass")
	}
	if g.reserve("a", base.Add(4*time.Second+999*time.Millisecond)) {
		t.Fatal("same key inside 5s window must be held")
	}
	if !g.reserve("b", base.Add(time.Second)) {
		t.Fatal("a different key must not be held by a's cooldown")
	}
	if !g.reserve("a", base.Add(5*time.Second)) {
		t.Fatal("boundary at exactly 5s should release the key")
	}
	// 双侧时间窗：时钟往回调也按绝对差算；退过 5s 立刻释放，不会锁到时钟追上。
	if g.reserve("a", base.Add(1*time.Second)) {
		t.Fatal("clock stepped back 4s is still inside the window")
	}
	if !g.reserve("a", base.Add(0)) {
		t.Fatal("clock stepped back past the window must release the key")
	}
}

func TestCosNotifyGatePrunesExpiredAndOldest(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	g := &cosNotifyGate{}
	g.reserve("old", base)
	g.reserve("recent", base.Add(4*time.Second))
	// 超上限时先清掉冷却已过的 old，保留还在窗口内的 recent。
	g.prune(base.Add(5*time.Second+time.Millisecond), 1)
	if len(g.sent) != 1 || g.order[0] != "recent" {
		t.Fatalf("expired entry not pruned first: sent=%v order=%v", g.sent, g.order)
	}

	g2 := &cosNotifyGate{}
	now := base.Add(20 * time.Second)
	for _, k := range []string{"k0", "k1", "k2"} {
		g2.reserve(k, now)
	}
	g2.prune(now, 2)
	if len(g2.sent) != 2 || g2.order[0] != "k1" || g2.order[1] != "k2" {
		t.Fatalf("oldest not trimmed to limit: sent=%v order=%v", g2.sent, g2.order)
	}

	// reserve 自身有界：51 个不同 key 同时写入，只留最新 50 个。
	g3 := &cosNotifyGate{}
	for i := 0; i < 51; i++ {
		g3.reserve(fmt.Sprintf("key-%02d", i), now)
	}
	if len(g3.sent) != cosNotifyRecentMax || len(g3.order) != cosNotifyRecentMax {
		t.Fatalf("gate not bounded: sent=%d order=%d", len(g3.sent), len(g3.order))
	}
	if _, ok := g3.sent["key-00"]; ok {
		t.Fatal("oldest key should have been trimmed")
	}
	if _, ok := g3.sent["key-50"]; !ok {
		t.Fatal("newest key should be kept")
	}
}

func TestCosNotifyKeyStableAndScoped(t *testing.T) {
	a := cosNotifyKey("approvals", "T1", "AP-1", "AP-2")
	b := cosNotifyKey("approvals", "T1", "AP-2", "AP-1")
	if a != b {
		t.Fatalf("same set must hash the same regardless of order: %q vs %q", a, b)
	}
	if a == cosNotifyKey("ops_alerts", "T1", "AP-1", "AP-2") {
		t.Fatal("different scopes must not share a cooldown key")
	}
	if a == cosNotifyKey("approvals", "T2", "AP-1", "AP-2") {
		t.Fatal("different tenants must not share a cooldown key")
	}
	if a == cosNotifyKey("approvals", "T1", "AP-1") {
		t.Fatal("new content must get a fresh key (L2 not swallowed by an older cooldown)")
	}
}

// cosNotifyTestSetup wires a headless App whose qwNt notifications stay in the
// in-memory queue, with a fake clock and all COS notify gates cleared.
func cosNotifyTestSetup(t *testing.T, now *time.Time) *App {
	t.Helper()
	use, inWin, wins, newWin, chime, speak := hdnUseSystem, qwNtInWindow, qwNtWindows, qwNtNewWindow, qwNtChime, qwNtSpeak
	oldNow := cosNotifyNow
	t.Cleanup(func() {
		hdnUseSystem, qwNtInWindow, qwNtWindows, qwNtNewWindow, qwNtChime, qwNtSpeak = use, inWin, wins, newWin, chime, speak
		cosNotifyNow = oldNow
		qwNt = qwNtManager{}
		cosNotifyReset()
	})
	hdnUseSystem = func() bool { return false }
	qwNtInWindow = func() bool { return false }
	qwNtWindows = func(*App) bool { return false }
	qwNtNewWindow = func(mygo.WindowOptions) *mygo.Window { return nil }
	qwNtChime = func() {}
	qwNtSpeak = func(*App, string) {}
	qwNt = qwNtManager{}
	cosNotifyReset()
	cosNotifyNow = func() time.Time { return *now }
	return New()
}

func cosNotifyCards() int { return len(qwNt.visible) + len(qwNt.queue) }

func TestCosPollL2GateCooldownDedup(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	now := base
	a := cosNotifyTestSetup(t, &now)

	oldBaseline, oldTenant := cosPollBaseline, cosPollBaselineTenant
	t.Cleanup(func() { cosPollBaseline, cosPollBaselineTenant = oldBaseline, oldTenant })
	cosPollBaseline, cosPollBaselineTenant = nil, "T1"

	a.cosPollL2Gate(nil) // 首轮只建基线
	if cosNotifyCards() != 0 {
		t.Fatalf("首轮建基线不应通知，got %d", cosNotifyCards())
	}
	a.cosPollL2Gate([]cosApproval{{ID: "AP-1"}})
	if cosNotifyCards() != 1 {
		t.Fatalf("新待批应通知 1 条，got %d", cosNotifyCards())
	}
	// 同一批新待批在 5 秒内再次出现（重复轮询/基线被重置）→ 冷却拦住。
	cosPollBaseline = []string{}
	a.cosPollL2Gate([]cosApproval{{ID: "AP-1"}})
	if cosNotifyCards() != 1 {
		t.Fatalf("5 秒内同样内容不应重复通知，got %d", cosNotifyCards())
	}
	// 不同内容的新待批不被上一条的冷却吞掉。
	cosPollBaseline = []string{"AP-1"}
	a.cosPollL2Gate([]cosApproval{{ID: "AP-1"}, {ID: "AP-2"}})
	if cosNotifyCards() != 2 {
		t.Fatalf("新内容应放行，got %d", cosNotifyCards())
	}
	// 过了 5 秒，同一内容可再次提醒。
	now = base.Add(6 * time.Second)
	cosPollBaseline = []string{}
	a.cosPollL2Gate([]cosApproval{{ID: "AP-1"}})
	if cosNotifyCards() != 3 {
		t.Fatalf("冷却过后应放行，got %d", cosNotifyCards())
	}
	// COS 审批提醒带 Priority，队列里排在普通通知前面。
	prioritized := false
	for _, it := range append(append([]*qwNtItem{}, qwNt.visible...), qwNt.queue...) {
		if it.n.Priority {
			prioritized = true
		}
	}
	if !prioritized {
		t.Fatal("COS 审批提醒应带 Priority")
	}
}

func TestCosPollAlertGateCooldownDedup(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	now := base
	a := cosNotifyTestSetup(t, &now)

	oldBaseline, oldTenant := cosPollAlertBaseline, cosPollAlertBaselineTenant
	t.Cleanup(func() { cosPollAlertBaseline, cosPollAlertBaselineTenant = oldBaseline, oldTenant })
	cosPollAlertBaseline, cosPollAlertBaselineTenant = nil, ""

	rule := func(name string) cosAlertRule {
		return cosAlertRule{Rule: name, Severity: "error", Title: "规则 " + name, Count: 1, Summary: "命中 1 条", Owner: "运营"}
	}
	a.cosPollAlertGate("T1", []cosAlertRule{rule("R1")}) // 首轮建基线
	if cosNotifyCards() != 0 {
		t.Fatalf("首轮建基线不应通知，got %d", cosNotifyCards())
	}
	a.cosPollAlertGate("T1", []cosAlertRule{rule("R1"), rule("R2")})
	if cosNotifyCards() != 1 {
		t.Fatalf("新 error 规则应通知 1 条，got %d", cosNotifyCards())
	}
	// 5 秒内同一组新规则再次出现 → 冷却拦住。
	cosPollAlertBaseline = []string{"R1"}
	a.cosPollAlertGate("T1", []cosAlertRule{rule("R1"), rule("R2")})
	if cosNotifyCards() != 1 {
		t.Fatalf("5 秒内同样内容不应重复通知，got %d", cosNotifyCards())
	}
	// 另一条新规则不被吞。
	cosPollAlertBaseline = []string{"R1", "R2"}
	a.cosPollAlertGate("T1", []cosAlertRule{rule("R1"), rule("R2"), rule("R3")})
	if cosNotifyCards() != 2 {
		t.Fatalf("新规则内容应放行，got %d", cosNotifyCards())
	}
	now = base.Add(6 * time.Second)
	cosPollAlertBaseline = []string{"R1", "R3"}
	a.cosPollAlertGate("T1", []cosAlertRule{rule("R1"), rule("R2"), rule("R3")})
	if cosNotifyCards() != 3 {
		t.Fatalf("冷却过后应放行，got %d", cosNotifyCards())
	}
}

func TestCosOpsAlertGateCooldownDedup(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	now := base
	a := cosNotifyTestSetup(t, &now)

	oldMem, oldTenant, oldDay := cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay
	t.Cleanup(func() { cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = oldMem, oldTenant, oldDay })
	cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = nil, "", ""

	data := func(codes ...string) *cosOpsAlerts {
		d := &cosOpsAlerts{Day: "2026-12-29"}
		for _, c := range codes {
			d.LowBattery = append(d.LowBattery, cosOpsLowBattery{
				Kind: "low_battery", VehicleCode: c, Online: true, Text: "车辆 " + c + " 电量低",
			})
		}
		return d
	}
	a.cosOpsAlertGate("T-UVD", data("V1")) // 首轮建基线
	if cosNotifyCards() != 0 {
		t.Fatalf("首轮建基线不应通知，got %d", cosNotifyCards())
	}
	// 基线回到不含 V1（模拟应用重启后按天补发/缓存在别处先记）→ V1 新出现，通知。
	cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = map[string]bool{"low_battery:OTHER": true}, "T-UVD", "2026-12-29"
	a.cosOpsAlertGate("T-UVD", data("V1"))
	if cosNotifyCards() != 1 {
		t.Fatalf("新告警应通知 1 条，got %d", cosNotifyCards())
	}
	// 5 秒内同样内容再次出现 → 冷却拦住。
	cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = map[string]bool{"low_battery:OTHER": true}, "T-UVD", "2026-12-29"
	a.cosOpsAlertGate("T-UVD", data("V1"))
	if cosNotifyCards() != 1 {
		t.Fatalf("5 秒内同样内容不应重复通知，got %d", cosNotifyCards())
	}
	// 另一台车出现（新内容）→ 不被吞。
	cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = map[string]bool{"low_battery:OTHER": true}, "T-UVD", "2026-12-29"
	a.cosOpsAlertGate("T-UVD", data("V1", "V2"))
	if cosNotifyCards() != 2 {
		t.Fatalf("新内容应放行，got %d", cosNotifyCards())
	}
	now = base.Add(6 * time.Second)
	cosOpsBaseline, cosOpsBaselineTenant, cosOpsBaselineDay = map[string]bool{"low_battery:OTHER": true}, "T-UVD", "2026-12-29"
	a.cosOpsAlertGate("T-UVD", data("V1"))
	if cosNotifyCards() != 3 {
		t.Fatalf("冷却过后应放行，got %d", cosNotifyCards())
	}
}

func TestQwNtPriorityJumpsQueue(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	now := base
	a := cosNotifyTestSetup(t, &now)
	oldMax := qwNtMaxVisible
	t.Cleanup(func() { qwNtMaxVisible = oldMax })
	qwNtMaxVisible = 1

	a.qwNtNotify(qwNtNotification{Title: "普通一"})
	a.qwNtNotify(qwNtNotification{Title: "普通二"})
	a.qwNtNotify(qwNtNotification{Title: "审批提醒", Priority: true})
	if len(qwNt.visible) != 1 || qwNt.visible[0].n.Title != "普通一" {
		t.Fatalf("visible = %d, want 普通一", len(qwNt.visible))
	}
	if len(qwNt.queue) != 2 {
		t.Fatalf("queue = %d, want 2", len(qwNt.queue))
	}
	// 让出可见位后，优先项先出，普通项顺延。
	qwNt.visible = nil
	a.qwNtPump()
	if len(qwNt.visible) != 1 || qwNt.visible[0].n.Title != "审批提醒" {
		t.Fatalf("priority card did not jump the queue: %+v", qwNt.visible)
	}
	if len(qwNt.queue) != 1 || qwNt.queue[0].n.Title != "普通二" {
		t.Fatalf("ordinary queue = %d, want 普通二", len(qwNt.queue))
	}
	// 同类优先项保持原有先后顺序。
	qwNt.visible, qwNt.queue = nil, nil
	qwNtMaxVisible = 5
	a.qwNtNotify(qwNtNotification{Title: "p1", Priority: true})
	a.qwNtNotify(qwNtNotification{Title: "p2", Priority: true})
	if len(qwNt.visible) != 2 || qwNt.visible[0].n.Title != "p1" || qwNt.visible[1].n.Title != "p2" {
		t.Fatalf("priority cards lost their order: %+v", qwNt.visible)
	}
}
