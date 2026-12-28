package app

// 运维与智能原生页（P3 剩余）：
//   可观测案例 GET /observability/overview、GET /observability/review-queue；
//     POST /observability/cases、POST /cases/{id}/triage、POST /cases/{id}/independent-review
//   主动智能体（仅无人车）GET/POST /agent/proactive/runs|plans、POST /runs/{id}/resume
//   健康度/用量 GET /ops/health、GET /model/usage?days=7
// 写操作 owner/ops，二次确认（triage/create/proactive）或按钮动作；错误 detail 透传。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecOpsIntel = "ops-intel"

type cosOpsHealthJob struct {
	Job        string `json:"job"`
	Label      string `json:"label"`
	LastStatus string `json:"last_status"`
	LastRunAt  string `json:"last_run_at"`
	Runs24h    int    `json:"runs_24h"`
	OK24h      int    `json:"ok_24h"`
	Failed24h  int    `json:"failed_24h"`
	LastError  string `json:"last_error"`
}

type cosOpsHealthResp struct {
	WindowHours int               `json:"window_hours"`
	GeneratedAt string            `json:"generated_at"`
	Jobs        []cosOpsHealthJob `json:"jobs"`
	Notes       []string          `json:"notes"`
}

type cosOpsIntelState struct {
	tenant string
	tab    string // observability | proactive | health
	// observability
	obsLoaded   bool
	obsLoading  bool
	obsErr      string
	obsOverview map[string]any
	obsQueue    []map[string]any
	obsNote     string
	obsConfirm  string
	obsBusy     string
	// create case
	cOpen                                                     bool
	cTitle, cSymptom, cErrorKind, cSeverity, cCategory, cNote string
	// triage
	tCase, tVerdict, tCategory, tEvidence, tNext, tNote string
	// proactive
	proLoaded  bool
	proLoading bool
	proErr     string
	runs       []map[string]any
	plans      []map[string]any
	proGoal    string
	proNote    string
	proBusy    string
	// health/usage
	hLoaded  bool
	hLoading bool
	hErr     string
	health   *cosOpsHealthResp
	usage    map[string]any
	usageErr string
}

var cosOpsIntelSt *cosOpsIntelState

func cosOpsIntelGetState() *cosOpsIntelState {
	if cosOpsIntelSt == nil {
		cosOpsIntelSt = &cosOpsIntelState{tab: "observability", tEvidence: "partial", tNext: "collect_evidence"}
	}
	return cosOpsIntelSt
}

func (a *App) cosOpsIntelLoadTab(s *cosPanel, tab string) {
	st := cosOpsIntelGetState()
	cur, _ := s.client.tenantInfo()
	switch tab {
	case "observability":
		if st.obsLoaded || st.obsLoading {
			return
		}
		st.obsLoading = true
		go func() {
			var ov map[string]any
			e1 := s.client.cosSysGetJSON(cur, "/observability/overview", &ov)
			var rq struct {
				Items []map[string]any `json:"items"`
				Queue []map[string]any `json:"queue"`
			}
			e2 := s.client.cosSysGetJSON(cur, "/observability/review-queue?days=30&limit=50", &rq)
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.obsLoading = false
				st.obsLoaded = true
				if err != nil {
					st.obsErr = err.Error()
					return
				}
				st.obsErr, st.obsOverview = "", ov
				items := rq.Items
				if len(items) == 0 {
					items = rq.Queue
				}
				st.obsQueue = items
			})
		}()
	case "proactive":
		if st.proLoaded || st.proLoading {
			return
		}
		st.proLoading = true
		go func() {
			var rr struct {
				Items []map[string]any `json:"items"`
			}
			e1 := s.client.cosSysGetJSON(cur, "/agent/proactive/runs?limit=10", &rr)
			var pr struct {
				Items []map[string]any `json:"items"`
			}
			e2 := s.client.cosSysGetJSON(cur, "/agent/proactive/plans?limit=10", &pr)
			err := e1
			if err == nil {
				err = e2
			}
			a.cosMutateState(s, func() {
				st.proLoading = false
				st.proLoaded = true
				if err != nil {
					st.proErr = err.Error()
					return
				}
				st.proErr, st.runs, st.plans = "", rr.Items, pr.Items
			})
		}()
	case "health":
		if st.hLoaded || st.hLoading {
			return
		}
		st.hLoading = true
		go func() {
			var hr cosOpsHealthResp
			e1 := s.client.cosSysGetJSON(cur, "/ops/health", &hr)
			var us map[string]any
			e2 := s.client.cosSysGetJSON(cur, "/model/usage?days=7", &us)
			a.cosMutateState(s, func() {
				st.hLoading = false
				st.hLoaded = true
				if e1 != nil {
					st.hErr = e1.Error()
				} else {
					st.hErr = ""
					st.health = &hr
				}
				if e2 != nil {
					st.usageErr = e2.Error()
				} else {
					st.usageErr = ""
					st.usage = us
				}
			})
		}()
	}
}

func (a *App) cosObsCreateCase(s *cosPanel) {
	st := cosOpsIntelGetState()
	if st.obsBusy != "" {
		return
	}
	title := strings.TrimSpace(st.cTitle)
	if title == "" || len([]rune(title)) > 200 {
		st.obsErr, st.obsNote = "创建失败：title 必填 ≤200", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	body := map[string]any{"title": title, "symptom": strings.TrimSpace(st.cSymptom), "observed": "", "expected": "",
		"field_name": "", "error_kind": strings.TrimSpace(st.cErrorKind), "severity": strings.TrimSpace(st.cSeverity),
		"category": strings.TrimSpace(st.cCategory), "source": "manual", "note": strings.TrimSpace(st.cNote)}
	if body["error_kind"] == "" {
		body["error_kind"] = "other"
	}
	if body["severity"] == "" {
		body["severity"] = "medium"
	}
	st.obsBusy, st.obsConfirm, st.obsErr, st.obsNote = "create", "", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/observability/cases", body, &out, 30*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.obsBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.obsBusy = ""
			if err != nil {
				st.obsErr = "创建错例失败：" + err.Error()
				return
			}
			st.obsNote = "已记录可观测错例（写审计）"
			st.cOpen, st.cTitle, st.cSymptom, st.cNote, st.cErrorKind, st.cSeverity, st.cCategory = false, "", "", "", "", "", ""
		})
		a.update(func() { st.obsLoaded = false; a.cosOpsIntelLoadTab(s, "observability") })
	}()
}

func (a *App) cosObsTriageCase(s *cosPanel, caseID string) {
	st := cosOpsIntelGetState()
	if st.obsBusy != "" {
		return
	}
	if strings.TrimSpace(st.tVerdict) == "" {
		st.obsErr, st.obsNote = "判别失败：verdict 必填", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	body := map[string]any{"verdict": strings.TrimSpace(st.tVerdict), "category": strings.TrimSpace(st.tCategory),
		"evidence_sufficient": strings.TrimSpace(st.tEvidence), "next_step": strings.TrimSpace(st.tNext), "note": strings.TrimSpace(st.tNote)}
	st.obsBusy, st.obsErr, st.obsNote = "triage", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/observability/cases/"+caseID+"/triage", body, &out, 30*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.obsBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.obsBusy = ""
			if err != nil {
				st.obsErr = "判别失败：" + err.Error()
				return
			}
			st.obsNote = "已提交人工判别：" + caseID
			st.tCase, st.tVerdict, st.tCategory, st.tNote = "", "", "", ""
		})
		a.update(func() { st.obsLoaded = false; a.cosOpsIntelLoadTab(s, "observability") })
	}()
}

func (a *App) cosObsIndependentReview(s *cosPanel, caseID string) {
	st := cosOpsIntelGetState()
	if st.obsBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.obsBusy, st.obsErr, st.obsNote = "review", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/observability/cases/"+caseID+"/independent-review", map[string]any{}, &out, 90*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.obsBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.obsBusy = ""
			if err != nil {
				st.obsErr = "独立复核失败：" + err.Error()
				return
			}
			msg := cosSysStr(out, "message")
			if cosSysStr(out, "ok") == "true" {
				st.obsNote = "独立复核已返回：" + cosWLCompact(out)
			} else if msg != "" {
				st.obsErr = "独立复核：" + msg
			} else {
				st.obsErr = "独立复核未成功：" + cosWLCompact(out)
			}
		})
	}()
}

func (a *App) cosProactiveRun(s *cosPanel, kind string) {
	st := cosOpsIntelGetState()
	if st.proBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	body := map[string]any{}
	if g := strings.TrimSpace(st.proGoal); g != "" {
		body["goal"] = g
	}
	path := "/agent/proactive/runs"
	label := "主动巡检"
	if kind == "plan" {
		path = "/agent/proactive/plans"
		label = "LLM 规划"
	}
	st.proBusy, st.proErr, st.proNote = kind, "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, path, body, &out, 90*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.proBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.proBusy = ""
			if err != nil {
				st.proErr = label + "失败：" + err.Error()
				return
			}
			st.proNote = label + "已提交：" + cosWLCompact(out)
		})
		a.update(func() { st.proLoaded = false; a.cosOpsIntelLoadTab(s, "proactive") })
	}()
}

func (a *App) cosProactiveResume(s *cosPanel, runID string) {
	st := cosOpsIntelGetState()
	if st.proBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.proBusy, st.proErr, st.proNote = "resume:"+runID, "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/agent/proactive/runs/"+runID+"/resume", map[string]any{}, &out, 90*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.proBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.proBusy = ""
			if err != nil {
				st.proErr = "重试失败：" + err.Error()
				return
			}
			st.proNote = "已重试 Run " + runID
		})
		a.update(func() { st.proLoaded = false; a.cosOpsIntelLoadTab(s, "proactive") })
	}()
}

func (a *App) cosOpsIntelContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOpsIntelGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.tab = "observability"
	}
	st.tenant = cur
	if st.tab == "" {
		st.tab = "observability"
	}
	a.cosOpsIntelLoadTab(s, st.tab)
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-ops-intel")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "运维与智能 · 可观测案例 / 主动智能体（仅无人车）/ 健康度与模型用量").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"observability", "可观测案例"}, {"proactive", "主动智能体"}, {"health", "健康度/用量"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("oi-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.tab = tb.id
				}
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				switch st.tab {
				case "observability":
					a.cosOpsIntelObsTab(c, s, p, st, canWrite)
				case "proactive":
					a.cosOpsIntelProTab(c, s, p, st, canWrite)
				case "health":
					a.cosOpsIntelHealthTab(c, s, p, st)
				}
			})
		})
	})
}

// cosObsCaseItem 解析 review-queue 条目：真实响应为 {case:{case_id,title,...}, materials:[...]}；
// 兼容旧平铺结构（无 case 子对象时直接用条目本身）。
func cosObsCaseItem(raw map[string]any) (map[string]any, []any) {
	cs := raw
	if inner, ok := raw["case"].(map[string]any); ok && inner != nil {
		cs = inner
	}
	var mats []any
	if m, ok := raw["materials"].([]any); ok {
		mats = m
	}
	return cs, mats
}

// cosMapLines 把 map 渲染为 k=v 行（最多 max 行；嵌套值压成紧凑 JSON 截断）。
func cosMapLines(m map[string]any, max int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if max > 0 && len(out) >= max {
			break
		}
		v := m[k]
		switch x := v.(type) {
		case nil:
			out = append(out, k+"=—")
		case string, bool, float64:
			out = append(out, k+"="+cosSysStr(m, k))
		default:
			out = append(out, k+"="+cosWLCompact(x))
		}
	}
	return out
}

func (a *App) cosOpsIntelObsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOpsIntelState, canWrite bool) {
	if st.obsErr != "" {
		ui.Text(c, st.obsErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.obsNote != "" && st.obsErr == "" {
		ui.Text(c, st.obsNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	if st.obsOverview != nil {
		ui.Text(c, "总览：").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		for _, line := range cosMapLines(st.obsOverview, 10) {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
	}
	if canWrite {
		if !st.cOpen {
			ui.Row(c).FillWidth().Margin(3, 0, 0, 0).Children(func() {
				ui.Button(c, "＋记录错例").Key(s.key("obs-new")).Shrink(0).OnClick(func() { st.cOpen, st.obsConfirm, st.obsErr, st.obsNote = true, "", "", "" })
			})
		} else {
			ui.Column(c.Key("obs-create")).FillWidth().Padding(8).Margin(3, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "记录可观测错例").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
					ui.Button(c, "收起").Key(s.key("obs-new-close")).Shrink(0).OnClick(func() { st.cOpen, st.obsConfirm = false, "" })
				})
				ui.TextInput(c.Key(s.key("obs-c-title")), &st.cTitle).FillWidth().Margin(3, 0, 0, 0).Placeholder("title（必填 ≤200）")
				ui.TextInput(c.Key(s.key("obs-c-symptom")), &st.cSymptom).FillWidth().Margin(3, 0, 0, 0).Placeholder("symptom（≤4000）")
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("obs-c-kind")), &st.cErrorKind).Grow(1).MinWidth(0).Placeholder("error_kind（默认 other）")
					ui.PopoverMenuButton(c, "severity："+func() string {
						if st.cSeverity == "" {
							return "medium"
						}
						return st.cSeverity
					}(), func(m *ui.Menu) {
						for _, sv := range []string{"low", "medium", "high", "critical"} {
							if m.Item(sv).Checked(st.cSeverity == sv).Chosen() {
								st.cSeverity = sv
								st.obsConfirm = ""
							}
						}
					})
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("obs-c-cat")), &st.cCategory).Grow(1).MinWidth(0).Placeholder("category（可空/auto）")
					ui.TextInput(c.Key(s.key("obs-c-note")), &st.cNote).Grow(1).MinWidth(0).Placeholder("note（≤4000）")
				})
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					if st.obsBusy == "create" {
						ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground)
					} else if st.obsConfirm == "create" {
						ui.Text(c, "确认记录错例？").FontSize(textXs).TextColor(cvIndAmber(p))
						ui.Button(c, "取消").Key(s.key("obs-c-cancel")).Shrink(0).OnClick(func() { st.obsConfirm = "" })
						ui.Button(c, "确认创建").Key(s.key("obs-c-ok")).Shrink(0).OnClick(func() { a.cosObsCreateCase(s) })
					} else {
						ui.Button(c, "创建错例").Key(s.key("obs-c-save")).Shrink(0).OnClick(func() {
							if strings.TrimSpace(st.cTitle) == "" {
								st.obsErr, st.obsNote = "创建失败：title 必填", ""
								return
							}
							st.obsConfirm = "create"
						})
					}
				})
			})
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("待判别/复核错例（%d 条）", len(st.obsQueue))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Button(c, "刷新").Key(s.key("obs-refresh")).Shrink(0).OnClick(func() { st.obsLoaded = false; a.cosOpsIntelLoadTab(s, "observability") })
	})
	for i, raw := range st.obsQueue {
		if i >= 30 {
			break
		}
		cs, mats := cosObsCaseItem(raw)
		id := cosSysStr(cs, "case_id")
		if id == "" {
			id = cosSysStr(cs, "id")
		}
		title := cosSysStr(cs, "title")
		if title == "" {
			title = id
		}
		if title == "" {
			title = fmt.Sprintf("错例 #%d", i+1)
		}
		ui.Column(c.Key("obs-case-"+id)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			meta := []string{id}
			for _, k := range []string{"status", "severity", "category", "error_kind", "source"} {
				if v := cosSysStr(cs, k); v != "" {
					meta = append(meta, k+"="+v)
				}
			}
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if sym := cosSysStr(cs, "symptom"); sym != "" {
				ui.Text(c, "症状："+sym).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
			}
			if len(mats) > 0 {
				ui.Text(c, fmt.Sprintf("证据材料 %d 项", len(mats))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			}
			if !canWrite || id == "" {
				return
			}
			if st.tCase != id {
				ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					if st.obsBusy == "review" {
						ui.Text(c, "复核中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					} else {
						ui.Button(c, "独立复核").Key(s.key("obs-ind-" + id)).Shrink(0).OnClick(func() { a.cosObsIndependentReview(s, id) })
					}
					ui.Box(c).Grow(1)
					ui.Button(c, "人工判别").Key(s.key("obs-tri-" + id)).Shrink(0).OnClick(func() {
						st.tCase = id
						st.tVerdict, st.tCategory, st.tEvidence, st.tNext, st.tNote, st.obsConfirm, st.obsErr = "", "", "partial", "collect_evidence", "", "", ""
					})
				})
			} else {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("obs-t-verdict-"+id)), &st.tVerdict).Grow(1).MinWidth(0).Placeholder("verdict（必填）")
					ui.TextInput(c.Key(s.key("obs-t-cat-"+id)), &st.tCategory).Grow(1).MinWidth(0).Placeholder("category（可空）")
					ui.TextInput(c.Key(s.key("obs-t-note-"+id)), &st.tNote).Grow(1).MinWidth(0).Placeholder("note（≤1000）")
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.PopoverMenuButton(c, "证据："+st.tEvidence, func(m *ui.Menu) {
						for _, ev := range []string{"partial", "sufficient", "insufficient"} {
							if m.Item(ev).Checked(st.tEvidence == ev).Chosen() {
								st.tEvidence = ev
							}
						}
					})
					ui.TextInput(c.Key(s.key("obs-t-next-"+id)), &st.tNext).Grow(1).MinWidth(0).Placeholder("next_step（默认 collect_evidence）")
				})
				ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Button(c, "收起").Key(s.key("obs-t-close-" + id)).Shrink(0).OnClick(func() { st.tCase, st.obsConfirm = "", "" })
					ui.Box(c).Grow(1)
					if st.obsBusy == "triage" {
						ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground)
					} else if st.obsConfirm == "triage" {
						ui.Text(c, "确认提交人工判别？").FontSize(textXs).TextColor(cvIndAmber(p))
						ui.Button(c, "取消").Key(s.key("obs-t-cancel-" + id)).Shrink(0).OnClick(func() { st.obsConfirm = "" })
						ui.Button(c, "确认提交").Key(s.key("obs-t-ok-" + id)).Shrink(0).OnClick(func() { a.cosObsTriageCase(s, id) })
					} else {
						ui.Button(c, "提交判别").Key(s.key("obs-t-submit-" + id)).Shrink(0).OnClick(func() {
							if strings.TrimSpace(st.tVerdict) == "" {
								st.obsErr, st.obsNote = "判别失败：verdict 必填", ""
								return
							}
							st.obsConfirm = "triage"
						})
					}
				})
			}
		})
	}
	if len(st.obsQueue) == 0 && st.obsLoaded {
		ui.Text(c, "待判别队列为空。").FontSize(textXs).TextColor(p.MutedForeground)
	}
}

func (a *App) cosOpsIntelProTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOpsIntelState, canWrite bool) {
	ui.Text(c, "主动智能体（仅无人车租户；盛包 403 原样提示）：服务端巡检/LLM 规划只读观察、只建档待确认草稿，不写平台。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.proErr != "" {
		ui.Text(c, st.proErr).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	}
	if st.proNote != "" && st.proErr == "" {
		ui.Text(c, st.proNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("pro-goal")), &st.proGoal).Grow(1).MinWidth(0).Placeholder("goal（可空 ≤300）")
			if st.proBusy == "runs" || st.proBusy == "plan" {
				ui.Text(c, "运行中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.Button(c, "立即主动巡检").Key(s.key("pro-run")).Shrink(0).OnClick(func() { a.cosProactiveRun(s, "runs") })
				ui.Button(c, "LLM 规划").Key(s.key("pro-plan")).Shrink(0).OnClick(func() { a.cosProactiveRun(s, "plan") })
			}
		})
	}
	ui.Text(c, fmt.Sprintf("巡检 Runs（%d）", len(st.runs))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
	for i, r := range st.runs {
		if i >= 10 {
			break
		}
		id := cosSysStr(r, "id")
		line := fmt.Sprintf("%s · status=%s · trigger=%s · day=%s · steps=%d", id, orDash(cosSysStr(r, "status")), orDash(cosSysStr(r, "trigger")), orDash(cosSysStr(r, "day")), len(anySlice(r["steps"])))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			if canWrite && id != "" && cosSysStr(r, "status") == "failed" {
				if st.proBusy == "resume:"+id {
					ui.Text(c, "重试中…").FontSize(textXs).TextColor(p.MutedForeground)
				} else {
					ui.Button(c, "重试").Key(s.key("pro-resume-" + id)).Shrink(0).OnClick(func() { a.cosProactiveResume(s, id) })
				}
			}
		})
		if errText := cosSysStr(r, "error"); errText != "" {
			ui.Text(c, "  error："+errText).FontSize(textXs).TextColor(p.Destructive).Wrap()
		}
	}
	ui.Text(c, fmt.Sprintf("LLM 规划 Plans（%d）", len(st.plans))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
	for i, pl := range st.plans {
		if i >= 10 {
			break
		}
		ui.Text(c, "· "+cosWLCompact(pl)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
	}
}

func anySlice(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func (a *App) cosOpsIntelHealthTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOpsIntelState) {
	if st.hErr != "" {
		ui.Text(c, st.hErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.health != nil {
		h := st.health
		ui.Text(c, fmt.Sprintf("调度健康 · 窗口 %d 小时 · 生成于 %s · jobs %d", h.WindowHours, cosalertsTime(h.GeneratedAt), len(h.Jobs))).
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		for _, job := range h.Jobs {
			line := fmt.Sprintf("%s（%s）· status=%s · runs=%d ok=%d failed=%d · last=%s", job.Label, job.Job, orDash(job.LastStatus), job.Runs24h, job.OK24h, job.Failed24h, orDash(job.LastRunAt))
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if job.LastError != "" {
				ui.Text(c, "  error："+job.LastError).FontSize(textXs).TextColor(p.Destructive).Wrap()
			}
		}
		for _, n := range h.Notes {
			ui.Text(c, "说明："+n).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	}
	if st.usageErr != "" {
		ui.Text(c, "模型用量读取失败："+st.usageErr).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
	}
	if st.usage != nil {
		ui.Text(c, "模型用量（近 7 天）：").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(6, 0, 0, 0)
		for _, line := range cosMapLines(st.usage, 12) {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
	}
	ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		ui.Button(c, "刷新").Key(s.key("oi-health-refresh")).Shrink(0).OnClick(func() { st.hLoaded = false; a.cosOpsIntelLoadTab(s, "health") })
	})
}
