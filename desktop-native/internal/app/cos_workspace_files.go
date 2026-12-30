package app

// 工作区文件 / 画布原生页（2026-12-29 P1，旧 console addDoc 契约）：
//   GET  /v1/tenants/{t}/agent-tasks?limit=500
//   POST /v1/tenants/{t}/agent-tasks
//   旧 console 把工作区文件/画布存为 AgentTask：
//     task_type=slack.file|slack.canvas，title="📄 |🖼 "+name，role=operations，
//     goal="Slack 工作区文件|画布："+name，
//     context={source:"slack_workspace_doc", kind:"file"|"canvas", name}，
//     payload={content,name,kind}，acceptance_criteria:["存储"]，evidence_required:[]。
// 列表按 task_type 过滤；点击查看全文。写操作仅 owner/ops 显示（viewer 只读）。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecWorkspaceFiles = "workspace-files"

type cosWorkspaceDoc struct {
	ID        string         `json:"id"`
	TaskType  string         `json:"task_type"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Goal      string         `json:"goal"`
	Payload   map[string]any `json:"payload"`
	Context   map[string]any `json:"context"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
}

func (d cosWorkspaceDoc) kind() string {
	if d.TaskType == "slack.canvas" {
		return "canvas"
	}
	return "file"
}

func (d cosWorkspaceDoc) name() string {
	if d.Payload != nil {
		if s, ok := d.Payload["name"].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	t := strings.TrimSpace(d.Title)
	t = strings.TrimPrefix(t, "📄 ")
	t = strings.TrimPrefix(t, "🖼 ")
	if t != "" {
		return t
	}
	if d.ID != "" {
		return d.ID
	}
	return "未命名"
}

func (d cosWorkspaceDoc) content() string {
	if d.Payload != nil {
		if s, ok := d.Payload["content"].(string); ok {
			return s
		}
	}
	return ""
}

func (d cosWorkspaceDoc) isDoc() bool {
	return d.TaskType == "slack.file" || d.TaskType == "slack.canvas"
}

func cosWorkspaceDocLabel(d cosWorkspaceDoc) string {
	if d.kind() == "canvas" {
		return "画布"
	}
	return "文件"
}

func cosWorkspaceDocsFilterReverse(all []cosWorkspaceDoc) []cosWorkspaceDoc {
	out := make([]cosWorkspaceDoc, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].isDoc() {
			out = append(out, all[i])
		}
	}
	return out
}

// cosWorkspaceAskContext 当前打开的工作区文件上下文（给分区数据助手用）。
// 助手据此知道「这个文档」是哪个 id/名字，再调 query_workspace_docs 读正文；不把全文塞进 prompt。
func cosWorkspaceAskContext(section, cur string) map[string]any {
	if section != cosSecWorkspaceFiles || strings.TrimSpace(cur) == "" {
		return nil
	}
	st := cosWorkspaceFilesGetState()
	if st == nil || st.tenant != cur || strings.TrimSpace(st.selected) == "" {
		return nil
	}
	for _, d := range st.docs {
		if d.ID == st.selected {
			return map[string]any{
				"entity_type": "workspace_file",
				"entity_id":   d.ID,
				"title":       d.name(),
			}
		}
	}
	return nil
}

func cosWorkspaceDocCreateBody(kind, name, content string) (map[string]any, error) {
	k := strings.TrimSpace(kind)
	if k != "file" && k != "canvas" {
		return nil, fmt.Errorf("kind 只能是 file 或 canvas")
	}
	n := strings.TrimSpace(name)
	if n == "" {
		return nil, fmt.Errorf("名称必填")
	}
	if len([]rune(n)) > 200 {
		return nil, fmt.Errorf("名称不超过 200 字")
	}
	if len([]rune(content)) > 200000 {
		return nil, fmt.Errorf("内容不超过 200000 字")
	}
	taskType := "slack.file"
	icon, label := "📄", "文件"
	if k == "canvas" {
		taskType, icon, label = "slack.canvas", "🖼", "画布"
	}
	return map[string]any{
		"task_type":           taskType,
		"title":               icon + " " + n,
		"role":                "operations",
		"goal":                "Slack 工作区" + label + "：" + n,
		"context":             map[string]any{"source": "slack_workspace_doc", "kind": k, "name": n},
		"payload":             map[string]any{"content": content, "name": n, "kind": k},
		"acceptance_criteria": []string{"存储"},
		"evidence_required":   []string{},
	}, nil
}

type cosWorkspaceFilesState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	docs     []cosWorkspaceDoc
	selected string
	formOpen bool
	formKind string // file | canvas
	name     string
	content  string
	busy     string
	note     string
	actErr   string
}

var cosWorkspaceFilesSt *cosWorkspaceFilesState

func cosWorkspaceFilesGetState() *cosWorkspaceFilesState {
	if cosWorkspaceFilesSt == nil {
		cosWorkspaceFilesSt = &cosWorkspaceFilesState{}
	}
	return cosWorkspaceFilesSt
}

func (c *cosClient) cosWorkspaceDocsFor(tenant string) ([]cosWorkspaceDoc, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/agent-tasks?limit=500")
	if err != nil {
		return nil, err
	}
	var arr []cosWorkspaceDoc
	if err := json.Unmarshal(b, &arr); err != nil {
		var wrap struct {
			Items []cosWorkspaceDoc `json:"items"`
		}
		if werr := json.Unmarshal(b, &wrap); werr != nil {
			return nil, err
		}
		arr = wrap.Items
	}
	return arr, nil
}

func (c *cosClient) cosWorkspaceDocCreateFor(tenant string, body map[string]any) error {
	return c.cosPluginPostJSONFor(tenant, "/agent-tasks", body, nil, 30*time.Second)
}

func (a *App) cosWorkspaceFilesEnsure(s *cosPanel) {
	st := cosWorkspaceFilesGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.docs != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosWorkspaceFilesFetch(s)
}

func (a *App) cosWorkspaceFilesFetch(s *cosPanel) {
	st := cosWorkspaceFilesGetState()
	if s == nil || s.client == nil || s.client.hc == nil {
		return // 无 HTTP 客户端（未就绪/本地夹具）不发请求，避免空指针
	}
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		all, err := cosFetchRetry2(func() ([]cosWorkspaceDoc, error) { return s.client.cosWorkspaceDocsFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.docs = cur, err.Error(), nil
				return
			}
			if st.tenant != cur {
				st.selected, st.formOpen, st.formKind, st.name, st.content, st.busy, st.note, st.actErr = "", false, "", "", "", "", "", ""
			}
			st.tenant, st.err = cur, ""
			st.docs = cosWorkspaceDocsFilterReverse(all)
		})
	}()
}

func (a *App) cosWorkspaceDocCreate(s *cosPanel) {
	st := cosWorkspaceFilesGetState()
	if st.busy != "" {
		return
	}
	body, err := cosWorkspaceDocCreateBody(st.formKind, st.name, st.content)
	if err != nil {
		st.actErr, st.note = "保存失败："+err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	kind := st.formKind
	st.busy, st.actErr, st.note = "create", "", ""
	go func() {
		err := s.client.cosWorkspaceDocCreateFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "保存失败：" + err.Error()
				return
			}
			if kind == "canvas" {
				st.note = "已保存工作区画布（AgentTask slack.canvas）"
			} else {
				st.note = "已保存工作区文件（AgentTask slack.file）"
			}
			st.formOpen, st.name, st.content = false, "", ""
		})
		a.update(func() { a.cosWorkspaceFilesFetch(s) })
	}()
}

func (a *App) cosWorkspaceFilesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWorkspaceFilesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.docs == nil && st.err == "")) {
		a.cosWorkspaceFilesFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("wsfile-retry")).Shrink(0).OnClick(func() { a.cosWorkspaceFilesFetch(s) })
			})
		})
		return
	}
	if st.docs == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	if st.selected != "" {
		a.cosWorkspaceFileDetailView(c, s, p, st)
		return
	}
	ui.Column(c.Key("cos-workspace-files")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("工作区文件与画布 · %d 个（服务端 AgentTask 存储）", len(st.docs))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			if !cosWBEmbeddedModule { // 右栏模块已由顶栏刷新统一入口，避免同屏两个刷新
				ui.Button(c, "刷新").Key(s.key("wsfile-refresh")).Shrink(0).OnClick(func() { a.cosWorkspaceFilesFetch(s) })
			}
			if canWrite {
				ui.Button(c, "＋新建文件").Key(s.key("wsfile-new-file")).Shrink(0).OnClick(func() {
					st.formOpen, st.formKind, st.name, st.content, st.actErr, st.note = true, "file", "新建文件.md", "", "", ""
				})
				ui.Button(c, "＋新建画布").Key(s.key("wsfile-new-canvas")).Shrink(0).OnClick(func() {
					st.formOpen, st.formKind, st.name, st.content, st.actErr, st.note = true, "canvas", "频道画布", "", "", ""
				})
			}
		})
		ui.Text(c, "文件/画布以 AgentTask（slack.file / slack.canvas）服务端持久化，工作区成员可见；写操作 owner/ops，viewer 只读。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 4, 6).Wrap()
		if st.actErr != "" {
			ui.Text(c, st.actErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 0, 0).Wrap()
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		if canWrite && st.formOpen {
			a.cosWorkspaceFileForm(c, s, p, st)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if len(st.docs) == 0 {
					cosEmptyLine(c, p, "还没有服务端文件/画布。")
					return
				}
				for _, d := range st.docs {
					a.cosWorkspaceFileCard(c, s, p, st, d)
				}
			})
		})
	})
}

func (a *App) cosWorkspaceFileForm(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkspaceFilesState) {
	label := "文件"
	if st.formKind == "canvas" {
		label = "画布"
	}
	ui.Column(c.Key("cos-wsfile-form")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "新建工作区"+label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("wsfile-form-close")).Shrink(0).OnClick(func() { st.formOpen, st.actErr = false, "" })
		})
		ui.TextInput(c.Key(s.key("wsfile-f-name")), &st.name).FillWidth().Margin(4, 0, 0, 0).Placeholder("名称（必填 ≤200）")
		ui.TextAreaBase(c.Key(s.key("wsfile-f-content")), &st.content).Lines(5, 12).MinHeight(110).FillWidth().Margin(4, 0, 0, 0)
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Grow(1)
			if st.busy == "create" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else {
				ui.Button(c, "保存"+label).Key(s.key("wsfile-f-save")).Shrink(0).OnClick(func() { a.cosWorkspaceDocCreate(s) })
			}
		})
	})
}

func (a *App) cosWorkspaceFileCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkspaceFilesState, d cosWorkspaceDoc) {
	icon := "📄"
	if d.kind() == "canvas" {
		icon = "🖼"
	}
	ui.Column(c.Key("cos-wsfile-"+d.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, icon+" "+d.name()).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			g2Badge(c, cosWorkspaceDocLabel(d), p.MutedForeground, ui.Color{}, p.Border)
		})
		content := d.content()
		if content != "" {
			preview := content
			if len([]rune(preview)) > 220 {
				preview = string([]rune(preview)[:220]) + "…"
			}
			ui.Text(c, preview).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, "（空内容）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		meta := []string{d.ID}
		if d.CreatedAt != "" {
			meta = append(meta, cosalertsTime(d.CreatedAt))
		}
		if d.Status != "" {
			meta = append(meta, d.Status)
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			ui.Button(c, "查看全文").Key(s.key("wsfile-open-" + d.ID)).Shrink(0).OnClick(func() { st.selected = d.ID })
		})
	})
}

func (a *App) cosWorkspaceFileDetailView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWorkspaceFilesState) {
	var d *cosWorkspaceDoc
	for i := range st.docs {
		if st.docs[i].ID == st.selected {
			d = &st.docs[i]
			break
		}
	}
	if d == nil {
		st.selected = ""
		return
	}
	icon := "📄"
	if d.kind() == "canvas" {
		icon = "🖼"
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 8).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Button(c, "← 返回列表").Key(s.key("wsfile-back")).Shrink(0).OnClick(func() { st.selected = "" })
		ui.Text(c, icon+" "+d.name()).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
	})
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12).Children(func() {
			ui.Text(c, "存储：AgentTask "+d.ID+" · "+d.TaskType).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			ui.Text(c, d.content()).FontSize(textBody).TextColor(p.Foreground).Margin(8, 0, 0, 0).Wrap().Selectable()
		})
	})
}
