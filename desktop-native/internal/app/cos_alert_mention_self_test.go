package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosAlertMentionTargetsExcludeSelf(t *testing.T) {
	cases := []struct {
		owner, self string
		want        []string
	}{
		{"运营履约", "盛包运营履约", nil},
		{"运营履约", "盛包运营履约（测试）", nil}, // 测试账号：去掉「（测试）」后缀仍识别为同一负责人
		{"运营履约", "盛包运营履约(测试)", nil},
		{"运营履约", "盛包仓管", []string{"盛包运营履约"}},
		{"运营履约", "", []string{"盛包运营履约"}}, // 不知道当前账号时保留原行为
		{"仓管/运营履约", "盛包运营履约", []string{"盛包仓管"}},
		{"仓管/运营履约", "盛包运营履约（测试）", []string{"盛包仓管"}},
		{"仓管/运营履约", "盛包仓管", []string{"盛包运营履约"}},
		{"财务+运营", "盛包财务", []string{"盛包运营履约"}},
		{"财务+运营", "盛包运营履约", []string{"盛包财务"}},
		{"运营+司机", "盛包运营履约", nil},
		{"运营+司机", "盛包财务", []string{"盛包运营履约"}},
		{"运营", "盛包数据运维", []string{"盛包运营履约"}}, // 不按基础角色误判：数据运维不是运营履约
		{"运营经理", "盛包运营履约（测试）", nil},
		{"运营履约", "盛包运营", []string{"盛包运营履约"}}, // 不做子串匹配
		{"运营履约", "  ", []string{"盛包运营履约"}},
	}
	for _, tc := range cases {
		got := cosAlertMentionTargets(tc.owner, tc.self)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("targets(owner=%q, self=%q) = %v, want %v", tc.owner, tc.self, got, tc.want)
		}
	}
}

func TestCosAlertMentionDraftNeverAtSelf(t *testing.T) {
	r10 := cosAlertRule{Rule: "R10", Title: "部分发货未发齐", Count: 70, Owner: "运营履约"}
	r9 := cosAlertRule{Rule: "R9", Title: "已拣货待发/少拣差异", Count: 16, Owner: "仓管/运营履约"}
	r15 := cosAlertRule{Rule: "R15", Title: "12月平衡合拢 对账数量差异", Count: 19, Owner: "财务+运营"}

	// 运营履约自己看 R10：不 @ 自己，也不再有 @ 前缀（按钮本身会隐藏）。
	if d := cosAlertMentionDraftFor(r10, "盛包运营履约（测试）"); strings.HasPrefix(d, "@") || !strings.HasPrefix(d, "请跟进：R10") {
		t.Fatalf("self R10 draft = %q", d)
	}
	// 别的岗位看 R10：仍正常 @ 运营履约。
	if d := cosAlertMentionDraftFor(r10, "盛包仓管"); !strings.HasPrefix(d, "@盛包运营履约 请跟进：R10 部分发货未发齐 · 命中 70 条（负责人 运营履约）—— 承诺 OS 异常") {
		t.Fatalf("other R10 draft = %q", d)
	}
	// 共同负责：运营履约看 R9 只 @ 仓管，不 @ 自己；财务看 R15 只 @ 运营。
	if d := cosAlertMentionDraftFor(r9, "盛包运营履约"); !strings.HasPrefix(d, "@盛包仓管 请跟进：R9") || strings.Contains(d, "@盛包运营履约") {
		t.Fatalf("R9 draft for ops = %q", d)
	}
	if d := cosAlertMentionDraftFor(r9, "盛包仓管"); !strings.HasPrefix(d, "@盛包运营履约 请跟进：R9") || strings.Contains(d, "@盛包仓管") {
		t.Fatalf("R9 draft for warehouse = %q", d)
	}
	if d := cosAlertMentionDraftFor(r15, "盛包财务"); !strings.HasPrefix(d, "@盛包运营履约 请跟进：R15") || strings.Contains(d, "@盛包财务") {
		t.Fatalf("R15 draft for finance = %q", d)
	}
	if d := cosAlertMentionDraftFor(r15, "盛包运营履约"); !strings.HasPrefix(d, "@盛包财务 请跟进：R15") || strings.Contains(d, "@盛包运营履约") {
		t.Fatalf("R15 draft for ops = %q", d)
	}
	// 旧纯函数口径保留（测试与历史调用兼容）：不带当前账号时仍列出负责人。
	if d := cosAlertMentionDraft(r10); !strings.HasPrefix(d, "@盛包运营履约 请跟进：R10") {
		t.Fatalf("legacy draft = %q", d)
	}
}

func TestCosAlertMentionBaseName(t *testing.T) {
	cases := map[string]string{
		"盛包运营履约（测试）":    "盛包运营履约",
		"盛包运营履约(测试)":    "盛包运营履约",
		"盛包运营履约（测试）（2）": "盛包运营履约",
		"盛包运营履约":        "盛包运营履约",
		" 盛包仓管（测试） ":    "盛包仓管",
		"":              "",
	}
	for in, want := range cases {
		if got := cosAlertMentionBaseName(in); got != want {
			t.Fatalf("base(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCosAlertMentionSelfName(t *testing.T) {
	oldCache := cosMemberCache
	t.Cleanup(func() { cosMemberCache = oldCache })
	cosMemberCache = cosMemberCacheState{
		items: map[string]cosMemberBrief{
			"USR-OPS-TEST": {ID: "USR-OPS-TEST", Email: "ops-test@cos.local", DisplayName: "盛包运营履约（测试）"},
			"USR-FIN":      {ID: "USR-FIN", Email: "fin@cos.local", DisplayName: "盛包财务"},
		},
	}
	if got := cosAlertMentionSelfName(&cosPanel{client: &cosClient{userName: "盛包运营履约"}}); got != "盛包运营履约" {
		t.Fatalf("self name from userName = %q", got)
	}
	if got := cosAlertMentionSelfName(&cosPanel{client: &cosClient{userID: "USR-OPS-TEST"}}); got != "盛包运营履约（测试）" {
		t.Fatalf("self name from userID cache = %q", got)
	}
	if got := cosAlertMentionSelfName(&cosPanel{client: &cosClient{email: "FIN@cos.local"}}); got != "盛包财务" {
		t.Fatalf("self name from email cache = %q", got)
	}
	if got := cosAlertMentionSelfName(&cosPanel{client: &cosClient{}}); got != "" {
		t.Fatalf("unknown self name = %q, want empty", got)
	}
	if got := cosAlertMentionSelfName(nil); got != "" {
		t.Fatalf("nil panel self name = %q", got)
	}
}

// 渲染守卫：自己负责的规则不再出现「一键催办」，改为「由你负责」；共同负责的规则
// 仍可催办其他人。这里用运营测试账号（显示名带「（测试）」后缀）走真实渲染。
func TestCosAlertMentionRenderHidesSelfOnly(t *testing.T) {
	renderAlerts := func(t *testing.T, rules []cosAlertRule) (texts string, tt *ui.Tester, cleanup func()) {
		t.Helper()
		oldUI := cosapprUISt
		cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
		oldTech := cosTechOpenSt
		cosTechOpenSt = map[string]bool{}
		oldMention := cosAlertMentionSt
		cosAlertMentionSt = map[string]*cosAlertMention{}
		oldAlerts := cosalertsSt
		const tenant = "TEN-ALERT-MENTION-SELF"
		cosalertsSt = &cosalertsState{
			tenant: tenant,
			data: &cosAlertsData{
				Alerts: &cosAlertsResp{Alerts: rules, GeneratedAt: "2026-12-30T01:40:00Z"},
				Wf:     &cosWfOverview{},
			},
		}
		cleanup = func() {
			cosapprUISt = oldUI
			cosTechOpenSt = oldTech
			cosAlertMentionSt = oldMention
			cosalertsSt = oldAlerts
		}
		panel := &cosPanel{
			client: &cosClient{role: "ops", tenant: tenant, userID: "USR-OPS-TEST", userName: "盛包运营履约（测试）"},
			prefix: "cosm-alertself-",
		}
		tt = ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1400).Children(func() {
				(&App{}).cosalertsContent(c, panel, themeLightForTest())
			})
		}, 1120, 1420)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n"), tt, cleanup
	}

	t.Run("自负责规则隐藏催办", func(t *testing.T) {
		texts, tt, cleanup := renderAlerts(t, []cosAlertRule{{
			Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 70, Owner: "运营履约",
			Summary: "70 条订单已发数量小于计划数量", Samples: []cosAlertSample{{
				ExternalID: "10817", OrderNo: "2656157806016755-01", Customer: "石器时代",
				Goods: "【石器时代】餐盒专属链接2【WLZT】", Status: "PICKED", Reason: "计划 1 件，已拣 1 件，已发 0 件，尚差 1 件",
			}},
		}})
		defer cleanup()
		// 列表态只展示规则行，动作在详情页（点行进入）。
		if !strings.Contains(texts, "R10 部分发货未发齐") {
			t.Fatalf("R10 row missing\n%s", texts)
		}
		if strings.Contains(texts, "一键催办") || strings.Contains(texts, "由你负责") || strings.Contains(texts, "去处理") {
			t.Fatalf("list row should not render detail actions inline\n%s", texts)
		}
		if err := tt.Click("R10 部分发货未发齐"); err != nil {
			t.Fatalf("click R10 row: %v", err)
		}
		tt.Frame()
		texts = strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "R10 部分发货未发齐") {
			t.Fatalf("R10 detail missing\n%s", texts)
		}
		if strings.Contains(texts, "一键催办") || strings.Contains(texts, "@盛包运营履约") {
			t.Fatalf("self-owned rule must not offer 催办/self @\n%s", texts)
		}
		if !strings.Contains(texts, "由你负责") {
			t.Fatalf("self-owned rule should say 由你负责\n%s", texts)
		}
		if !strings.Contains(texts, "去处理") {
			t.Fatalf("self-owned R10 should still offer 去处理\n%s", texts)
		}
	})

	t.Run("共同负责规则只催别人", func(t *testing.T) {
		texts, tt, cleanup := renderAlerts(t, []cosAlertRule{{
			Rule: "R9", Severity: "warn", Title: "已拣货待发/少拣差异", Count: 16, Owner: "仓管/运营履约",
			Summary: "已拣货待发/少拣差异 16 条",
		}})
		defer cleanup()
		if !strings.Contains(texts, "R9 已拣货待发/少拣差异") {
			t.Fatalf("R9 row missing\n%s", texts)
		}
		if err := tt.Click("R9 已拣货待发/少拣差异"); err != nil {
			t.Fatalf("click R9 row: %v", err)
		}
		tt.Frame()
		texts = strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "一键催办") {
			t.Fatalf("co-owned rule should offer 催办\n%s", texts)
		}
		if strings.Contains(texts, "由你负责") {
			t.Fatalf("co-owned rule should not say 由你负责\n%s", texts)
		}
		if err := tt.Click("一键催办"); err != nil {
			t.Fatalf("click 一键催办: %v", err)
		}
		tt.Frame()
		opened := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(opened, "收起催办") || !strings.Contains(opened, "只 @ 其他负责人") {
			t.Fatalf("mention panel did not open with self-filter note\n%s", opened)
		}
		if strings.Contains(opened, "@盛包运营履约") {
			t.Fatalf("co-owned R9 draft must not @ self\n%s", opened)
		}
	})
}
