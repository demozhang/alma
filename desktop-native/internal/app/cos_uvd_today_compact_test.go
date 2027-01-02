package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 2027-01-01 创始人截图反馈（509×1008 无人车右栏「今日运营」）：
// 「上面 2 个项目的尺寸调整一下，特别中间静态的那个，影响下面内容的阅读和操作」。
// 2027-01-01 12:14 CST 适配（并入 RC UP0-02/11/04 后；规格更新，不是放宽门禁）：
//   - 文案按 RC UP0-02 9 态展示合同：今日任务/源平台已完成/已取消、进行中与待发/待发车/在途/到站；
//   - 汇总条改 2×2 紧凑格（每格：标签+值 / 真实副注），509/360 实测均 2 行（跨度 31px，阈值 ≤32；
//     旧流式单行排布在长副注下为 3 行/50px，大卡 2×2 为 99px）；
//   - RC UP0-04 只读卡后移到排车/操作卡之后（不删除/不折叠/保持默认展开）：RC-only 基线排车卡 y=1112.5
//     （1008 视口外），合并初版 y=898.5；适配后实测 y=731.5（阈值 ≤760），排车卡在 1008 视口内露出 ≥276px。
//
// 锁定：
//  1. 顶部「无人车报警」4 个分类 KPI 必须同排单行（不能 2×2 两行占高），且卡片紧凑（≤64px 高）；
//  2. 中间静态「今日任务/进行中与待发/车辆/低电车辆」汇总必须是紧凑内联格（≤2 行、保留全部真实字段与副注），
//     不再用大数字卡（原 2×2 大卡占 ~185px）；
//  3. 下方可操作区（任务/排车/改车/装卸）整体明显上移，在 509×1008 视口里能露出更多内容；
//  4. 分类点击切换详情的能力不变（KPI 仍是可点按钮，待卸货仍可确认）。
func cosUVDCompactFixture(t *testing.T) *cosPanel {
	t.Helper()
	oldUnmanned, oldOps := cosUnmannedSt, cosOpsAlertsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt = oldUnmanned, oldOps })
	cosOpsAlertBannerResetTab()
	t.Cleanup(cosOpsAlertBannerResetTab)
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD-COMPACT",
		tasks: &cosPlatformTasks{
			Day: "2027-01-01", Source: "platform_live", Total: 267,
			Counts: map[string]int{"enroute": 13, "completed": 27, "cancelled": 63, "planned": 163},
			Items: []cosPlatformTask{{
				TaskNo: "DP-270101-045", PlateNo: "鲁B30054T", Origin: "顺丰速运（八大街店）", Dest: "卸车三区",
				PlannedDepartAt: "2027-01-01T15:00:00", Status: "enroute", EffectiveStatus: "enroute",
			}},
		},
		veh: &cosVehicleSummary{Total: 99, LowBattery: 29, Maintenance: 1,
			Counts: map[string]int{"online": 42, "charging": 1, "offline": 56}},
	}
	d := &cosOpsAlerts{Day: "2027-01-01", ReadOnly: true, Source: "platform_live"}
	d.Thresholds.LowBatteryPct = 15
	d.Thresholds.TaskDelayMinutes = 10
	d.Thresholds.UnloadWaitMinutes = 60
	d.LowBattery = []cosOpsLowBattery{
		cosOpsLow("鲁B-I13", "V-I13", 12, true, false),
		cosOpsLow("鲁B-O16", "V-O16", 0, false, false),
	}
	d.Counts.LowBattery, d.Counts.LowBatteryOnline, d.Counts.LowBatteryExecuting = 29, 13, 0
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("DP-270101-099", 20)}
	d.Counts.TaskDelay = 3
	d.PendingUnload = []cosOpsPendingUnload{
		cosOpsUnloadItem(1, "DP-270101-002-3", "鲁B-X60625", 469, "error", false),
		cosOpsUnloadItem(2, "DP-270101-020-3", "鲁B-X65088", 37, "warning", false),
	}
	d.Counts.PendingUnload = 2
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD-COMPACT", data: d, at: time.Now()}
	return &cosPanel{client: &cosClient{tenant: "TEN-UVD-COMPACT", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}, prefix: "uvd-", section: cosSecBrief}
}

func cosUVDCompactRender(t *testing.T, panel *cosPanel, w, h int) (*ui.Tester, string) {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(w)).Height(float32(h)).Children(func() {
			(&App{}).cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, w+20, h+20)
	tt.Frame()
	return tt, strings.Join(tt.Texts(), "\n")
}

func TestCosUVDTodayCompactAt509(t *testing.T) {
	panel := cosUVDCompactFixture(t)
	tt, texts := cosUVDCompactRender(t, panel, 509, 1008)
	cosBatch2Want(t, "uvd today compact", texts, []string{
		"无人车报警", "执行中低电", "在线空闲低电", "任务延误", "待卸货",
		"无", "建议充电", "超 10 分钟未发车", "有超时未确认",
		"今日任务", "267", "平台标记已完成 27 · 已取消 63",
		"进行中与待发", "176", "待发车 163 · 在途 13 · 到站 0",
		"车辆", "99", "在线 42 · 充电 1 · 离线 56", "低电车辆", "29", "维保 1 台",
		"统计方式：按平台记录的状态（旧接口没有最新状态）",
		"排车 / 派车 / 换车 / 装卸确认",
	})

	// 1) 4 个 KPI 必须同排单行、紧凑（≤64px 高），不能回退成 2×2。
	kpiLabels := []string{"执行中低电", "在线空闲低电", "任务延误", "待卸货"}
	var firstY, lastX float32
	for i, label := range kpiLabels {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 KPI %q", label)
		}
		if el.H > 64 {
			t.Errorf("KPI %q 高 %.1f > 64（应紧凑单行，不能回到 2×2 高卡）", label, el.H)
		}
		if i == 0 {
			firstY, lastX = el.Y, el.X
			continue
		}
		if diff := el.Y - firstY; diff < -1 || diff > 1 {
			t.Errorf("KPI %q 与首张不在同一行（Y=%.1f vs %.1f）", label, el.Y, firstY)
		}
		if el.X <= lastX {
			t.Errorf("KPI %q 横向顺序异常（X=%.1f，上一张 X=%.1f）", label, el.X, lastX)
		}
		lastX = el.X
	}
	// 「其他低电」行紧跟单行 KPI 之后（原 2×2 时 y≈261；现应 ≤185）。
	if el, ok := tt.Find("其他低电（离线/充电/无任务）"); !ok {
		t.Error("找不到其他低电行")
	} else if el.Y > 185 {
		t.Errorf("其他低电行 y=%.1f > 185（KPI 区未紧凑，仍把下方内容压低）", el.Y)
	}

	// 2) 中间静态汇总必须紧凑：4 项在 2 行内（2×2 格；标签 Y 跨度阈值 ≤32，509 实测 31），且不再占大卡高度。
	staticLabels := []string{"今日任务", "进行中与待发", "车辆", "低电车辆"}
	var minY, maxY float32
	for i, label := range staticLabels {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到静态汇总 %q", label)
		}
		if i == 0 {
			minY, maxY = el.Y, el.Y
			continue
		}
		if el.Y < minY {
			minY = el.Y
		}
		if el.Y > maxY+0.1 {
			maxY = el.Y
		}
	}
	if maxY-minY > 32 {
		t.Errorf("静态汇总标签 Y 跨度 %.1f > 32（超过 2 行，说明又变成大卡堆高）", maxY-minY)
	}
	if minY > 440 {
		t.Errorf("静态汇总起点 y=%.1f > 440（原大卡 526；应紧凑上移）", minY)
	}
	// 副注必须全部保留（RC 9 态口径：源平台已完成/已取消、待发车/在途/到站；不因紧凑而丢字段）。
	for _, want := range []string{"平台标记已完成 27 · 已取消 63", "待发车 163 · 在途 13 · 到站 0", "在线 42 · 充电 1 · 离线 56", "维保 1 台"} {
		if !strings.Contains(texts, want) {
			t.Errorf("紧凑汇总丢了真实副注 %q", want)
		}
	}
	// 原大卡 2×2 时「车辆」标签在 y≈625；紧凑后应 ≤470。
	if el, ok := tt.Find("车辆"); ok && el.Y > 470 {
		t.Errorf("车辆标签 y=%.1f > 470（静态汇总未压缩）", el.Y)
	}

	// 3) 下方可操作区明显上移：RC-only 基线 y=1112.5（1008 视口外），合并初版 y=898.5；适配后实测 731.5，
	//    阈值 ≤760（1008 视口内露出 ≥248px），且必须排在 UP0-04 只读卡之前（操作优先，只读卡保留在后）。
	actionEl, ok := tt.Find("排车 / 派车 / 换车 / 装卸确认")
	if !ok {
		t.Error("找不到下方排车/派车/换车/装卸确认区")
	} else if actionEl.Y > 760 {
		t.Errorf("下方可操作区 y=%.1f > 760（顶部两块仍占高过多）", actionEl.Y)
	}
	roEl, ok := tt.Find("跨日待卸 / 查单 / 详情（只读）")
	if !ok {
		t.Error("找不到 UP0-04 只读卡（布局适配不得隐藏/删除只读卡）")
	} else if ok && actionEl.Y > 0 && roEl.Y <= actionEl.Y {
		t.Errorf("UP0-04 只读卡应在排车/操作卡之后（只读卡 y=%.1f，排车卡 y=%.1f）", roEl.Y, actionEl.Y)
	}

	// 4) 交互仍可用：点「任务延误」切到该类详情（原 2×2 点击切换能力不能因紧凑化丢失）。
	if err := tt.Click("任务延误"); err != nil {
		t.Fatalf("点击任务延误失败：%v", err)
	}
	tt.Frame()
	got := strings.Join(tt.Texts(), "\n")
	if cosOpsAlertBannerTab != cosOpsAlertTabDelay {
		t.Errorf("点击任务延误后当前 tab=%q，应为 %q", cosOpsAlertBannerTab, cosOpsAlertTabDelay)
	}
	if !strings.Contains(got, "任务延误（") || !strings.Contains(got, "DP-270101-099") {
		t.Errorf("任务延误详情未展开：\n%s", got)
	}
}

// 窄到 360px（无人车右栏最小宽）也不应横向溢出或丢字段：KPI 仍单排可点、静态汇总自动换行。
func TestCosUVDTodayCompactAt360(t *testing.T) {
	panel := cosUVDCompactFixture(t)
	tt, texts := cosUVDCompactRender(t, panel, 360, 900)
	for _, want := range []string{"执行中低电", "在线空闲低电", "任务延误", "待卸货", "今日任务", "进行中与待发", "车辆", "低电车辆", "平台标记已完成 27 · 已取消 63", "待发车 163 · 在途 13 · 到站 0", "在线 42 · 充电 1 · 离线 56", "维保 1 台"} {
		if !strings.Contains(texts, want) {
			t.Errorf("360px 窄栏缺 %q", want)
		}
	}
	var firstY float32
	for i, label := range []string{"执行中低电", "在线空闲低电", "任务延误", "待卸货"} {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("360px 找不到 KPI %q", label)
		}
		if i == 0 {
			firstY = el.Y
			continue
		}
		if diff := el.Y - firstY; diff < -1 || diff > 1 {
			t.Errorf("360px KPI %q 换行（Y=%.1f vs %.1f），窄栏仍应单排", label, el.Y, firstY)
		}
	}
	// 360px 窄栏静态汇总也必须保持 2 行（2×2 格；实测跨度 31，阈值 ≤32）。
	var minY, maxY float32
	for i, label := range []string{"今日任务", "进行中与待发", "车辆", "低电车辆"} {
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("360px 找不到静态汇总 %q", label)
		}
		if i == 0 {
			minY, maxY = el.Y, el.Y
			continue
		}
		if el.Y < minY {
			minY = el.Y
		}
		if el.Y > maxY+0.1 {
			maxY = el.Y
		}
	}
	if maxY-minY > 32 {
		t.Errorf("360px 静态汇总标签 Y 跨度 %.1f > 32（超过 2 行）", maxY-minY)
	}
}
