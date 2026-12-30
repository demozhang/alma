package app

// 异常规则卡界面优化守卫（2026-12-29 截图反馈）：样例行可选中、「查看全部（共 N 条）」
// 展开、「复制全部」写剪贴板、cosAlertSampleLine 不再 120 字硬截断。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosAlertSampleLineNoHardClip(t *testing.T) {
	longCustomer := "客户-" + strings.Repeat("长", 140) // 超 120 字不截断
	line := cosAlertSampleLine(cosAlertSample{
		ExternalID: "EX-1", Customer: longCustomer, Goods: "面单", Status: "待核", Reason: "缺回读",
	})
	if len([]rune(line)) <= 120 {
		t.Fatalf("样例行被硬截断（长度 %d），应完整返回", len([]rune(line)))
	}
	if !strings.Contains(line, longCustomer) || !strings.HasSuffix(line, "缺回读") {
		t.Fatalf("样例行内容不对：%q", line)
	}
}

func TestCosAlertsSamplesPolishRender(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	const tenant = "TEN-ALERTS-POLISH"
	longCustomer := "客户-" + strings.Repeat("长", 140)
	var samples []cosAlertSample
	for i, g := range []string{"样本一", "样本二", "样本三", "样本四", "样本五", "样本六"} {
		sp := cosAlertSample{ExternalID: "EX-" + itoa(i+1), Goods: g, Status: "待核"}
		if i == 0 {
			sp.Customer = longCustomer
		}
		samples = append(samples, sp)
	}
	oldSt := cosalertsSt
	cosalertsSt = &cosalertsState{
		tenant: tenant,
		data: &cosAlertsData{
			Alerts: &cosAlertsResp{
				Alerts: []cosAlertRule{{
					Rule: "R6", Severity: "error", Title: "同步健康", Count: 6,
					Owner: "数据运维", Summary: "源端同步异常", Samples: samples,
				}},
				GeneratedAt: "2026-12-29T08:00:00Z",
			},
			Wf: &cosWfOverview{Notifications: []cosWfNote{{
				ID: "N1", Title: "流程进展", Status: "ok", At: "2026-12-29T08:00:00Z", Summary: "推进 2",
			}}},
		},
	}
	t.Cleanup(func() { cosalertsSt = oldSt })

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1600).Children(func() {
			(&App{}).cosalertsContent(c, panel, themeLightForTest())
		})
	}, 1120, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 列表态是通栏行：只有规则信息与视图切换，样例/复制只在详情页（不同屏）。
	cosBatch2Want(t, "alerts list", texts, []string{
		"按规则 1", "最近通知 1", "R6 同步健康", "错误", "6 条", "数据运维",
	})
	cosBatch2NoLeak(t, "alerts list", texts, []string{"查看全部（共 6 条）", "复制全部", "样本一"})
	// 「最近通知」子视图：真实通知数据与状态仍在（不因改成通栏行而丢字段）。
	if err := tt.Click("最近通知 1"); err != nil {
		t.Fatalf("click notes view: %v", err)
	}
	tt.Frame()
	notes := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "alerts notes", notes, []string{"流程进展", "成功", "推进 2", "最近通知 1"})
	if strings.Contains(notes, "R6 同步健康") {
		t.Errorf("切换到最近通知后不应再显示规则行\n%s", notes)
	}
	if err := tt.Click("按规则 1"); err != nil {
		t.Fatalf("click rules view: %v", err)
	}
	tt.Frame()
	// 点规则行 → 规则详情页；样例行/复制全部/说明折叠/动作都在详情里。
	if err := tt.Click("R6 同步健康"); err != nil {
		t.Fatalf("click rule row: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "alerts polish", texts, []string{
		"R6 同步健康", "错误", "查看全部（共 6 条）", "复制全部",
		"样本一", "样本二", "样本三", "样本四",
	})
	// 默认收起：第 5/6 条样例不在屏上；旧的「… 另 N 条」尾注已删。
	if strings.Contains(texts, "样本五") || strings.Contains(texts, "样本六") {
		t.Errorf("默认收起态不该显示第 5/6 条样例\n--- texts ---\n%s", texts)
	}
	cosBatch2NoLeak(t, "alerts polish", texts, []string{"… 另", "EX-5", "EX-6"})

	// 展开：全部样例出现 + 收起钮。
	if err := tt.Click("查看全部（共 6 条）"); err != nil {
		t.Fatalf("click view all: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"样本五", "样本六", "收起样例", longCustomer} {
		if !strings.Contains(opened, want) {
			t.Errorf("展开后缺 %q", want)
		}
	}

	// 复制全部：剪贴板 = 6 行样例行（完整文本，无硬截断）。
	if err := tt.Click("复制全部"); err != nil {
		t.Fatalf("click copy all: %v", err)
	}
	tt.Frame()
	clip := tt.Clipboard()
	lines := strings.Split(strings.TrimSpace(clip), "\n")
	if len(lines) != 6 {
		t.Fatalf("剪贴板行数 = %d, want 6\nclip: %q", len(lines), clip)
	}
	if !strings.Contains(clip, longCustomer) {
		t.Errorf("剪贴板里长样例被截断或缺字段：%q", clip)
	}
	for _, want := range []string{"样本一", "样本六", "待核"} {
		if !strings.Contains(clip, want) {
			t.Errorf("剪贴板缺 %q：%q", want, clip)
		}
	}
}
