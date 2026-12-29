package app

// 插件自定义通知原生页（2026-12-29 P1，批8）：
//   GET    /app-plugins/{id}/notices
//   POST   /app-plugins/{id}/notices                {title, body, pinned}（owner/ops）
//   PATCH  /app-plugins/{id}/notices/{notice_id}     {title?, body?, pinned?}
//   DELETE /app-plugins/{id}/notices/{notice_id}
// 存 plugin.config.notices；置顶在前；写审计；不外发；自动巡检通知不在此改。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecNotices = "notices"

type cosPluginNotice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Pinned    bool   `json:"pinned"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	UpdatedBy string `json:"updated_by"`
	UpdatedAt string `json:"updated_at"`
}

type cosNoticesState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	plugins  []cosPluginToolPlugin
	selected string
	notices  []cosPluginNotice
	nErr     string
	formOpen bool
	editing  string
	title    string
	body     string
	pinned   bool
	busy     string
	confirm  string
	note     string
	actErr   string
}

var cosNoticesSt *cosNoticesState

func cosNoticesGetState() *cosNoticesState {
	if cosNoticesSt == nil {
		cosNoticesSt = &cosNoticesState{}
	}
	return cosNoticesSt
}

func (c *cosClient) cosNoticesFor(tenant, pluginID string) ([]cosPluginNotice, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins/"+pluginID+"/notices")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Notices []cosPluginNotice `json:"notices"`
		Count   int               `json:"count"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Notices, nil
}

func (c *cosClient) cosNoticeCreateFor(tenant, pluginID, title, body string, pinned bool) error {
	return c.cosPluginPostJSONFor(tenant, "/app-plugins/"+pluginID+"/notices", map[string]any{
		"title": strings.TrimSpace(title), "body": strings.TrimSpace(body), "pinned": pinned,
	}, nil, 30*time.Second)
}

func (c *cosClient) cosNoticePatchFor(tenant, pluginID, noticeID, title, body string, pinned bool) error {
	raw, err := json.Marshal(map[string]any{"title": strings.TrimSpace(title), "body": strings.TrimSpace(body), "pinned": pinned})
	if err != nil {
		return err
	}
	return c.cosJSONDoFor(tenant, "PATCH", "/app-plugins/"+pluginID+"/notices/"+noticeID, raw, nil, 30*time.Second)
}

func (c *cosClient) cosNoticeDeleteFor(tenant, pluginID, noticeID string) error {
	return c.cosJSONDoFor(tenant, "DELETE", "/app-plugins/"+pluginID+"/notices/"+noticeID, nil, nil, 30*time.Second)
}

func cosNoticeValidate(title, body string) (string, string, error) {
	t, b := strings.TrimSpace(title), strings.TrimSpace(body)
	if t == "" {
		return t, b, fmt.Errorf("通知标题必填")
	}
	if len([]rune(t)) > 200 {
		return t, b, fmt.Errorf("通知标题不超过 200 字")
	}
	if len([]rune(b)) > 4000 {
		return t, b, fmt.Errorf("通知正文不超过 4000 字")
	}
	return t, b, nil
}

func (a *App) cosNoticesEnsure(s *cosPanel) {
	st := cosNoticesGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.plugins != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosNoticesFetchPlugins(s)
}

func (a *App) cosNoticesFetchPlugins(s *cosPanel) {
	st := cosNoticesGetState()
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
		list, err := cosFetchRetry2(func() ([]cosPluginToolPlugin, error) { return s.client.cosPluginToolsListFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.plugins = cur, err.Error(), nil
				return
			}
			changed := st.tenant != cur
			st.tenant, st.plugins, st.err = cur, list, ""
			if changed {
				st.selected, st.notices, st.nErr, st.formOpen, st.editing, st.title, st.body, st.pinned = "", nil, "", false, "", "", "", false
				st.busy, st.confirm, st.note, st.actErr = "", "", "", ""
			}
			if st.selected == "" && len(list) > 0 {
				st.selected = list[0].ID
				a.update(func() { a.cosNoticesFetchList(s) })
			}
		})
	}()
}

func (a *App) cosNoticesFetchList(s *cosPanel) {
	st := cosNoticesGetState()
	cur, _ := s.client.tenantInfo()
	pid := st.selected
	if pid == "" {
		st.notices = nil
		return
	}
	st.nErr, st.loading = "", true
	go func() {
		list, err := s.client.cosNoticesFor(cur, pid)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.loading = false })
			return
		}
		a.cosMutateState(s, func() {
			st.loading = false
			if st.tenant != cur || st.selected != pid {
				return
			}
			if err != nil {
				st.nErr = err.Error()
				st.notices = nil
				return
			}
			st.notices, st.nErr = list, ""
		})
	}()
}

func (a *App) cosNoticeSave(s *cosPanel) {
	st := cosNoticesGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	t, b, err := cosNoticeValidate(st.title, st.body)
	if err != nil {
		st.actErr, st.note = "保存通知失败："+err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	pid, editing := st.selected, st.editing
	st.busy, st.confirm, st.actErr, st.note = "save", "", "", ""
	go func() {
		if editing != "" {
			err = s.client.cosNoticePatchFor(cur, pid, editing, t, b, st.pinned)
		} else {
			err = s.client.cosNoticeCreateFor(cur, pid, t, b, st.pinned)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur || st.selected != pid {
				return
			}
			if err != nil {
				st.actErr = "保存通知失败：" + err.Error()
				return
			}
			if editing != "" {
				st.note = "已更新自定义通知（写审计）"
			} else {
				st.note = "已创建自定义通知（写审计）"
			}
			st.formOpen, st.editing, st.title, st.body, st.pinned = false, "", "", "", false
		})
		a.update(func() { a.cosNoticesFetchList(s) })
	}()
}

func (a *App) cosNoticeDelete(s *cosPanel, noticeID string) {
	st := cosNoticesGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	pid := st.selected
	st.busy, st.confirm, st.actErr, st.note = "delete:"+noticeID, "", "", ""
	go func() {
		err := s.client.cosNoticeDeleteFor(cur, pid, noticeID)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur || st.selected != pid {
				return
			}
			if err != nil {
				st.actErr = "删除通知失败：" + err.Error()
				return
			}
			st.note = "已删除自定义通知 " + noticeID + "（写审计；审计记录保留）"
		})
		a.update(func() { a.cosNoticesFetchList(s) })
	}()
}

func (a *App) cosNoticesContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosNoticesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.plugins == nil && st.err == "")) {
		a.cosNoticesFetchPlugins(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("notice-retry")).Shrink(0).OnClick(func() { a.cosNoticesFetchPlugins(s) })
			})
		})
		return
	}
	if st.plugins == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-notices")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "自定义通知（插件级，写审计，不外发）").FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("notice-refresh")).Shrink(0).OnClick(func() { a.cosNoticesFetchList(s) })
			if canWrite {
				ui.Button(c, "新建通知").Key(s.key("notice-new")).Shrink(0).OnClick(func() {
					if st.selected == "" {
						st.actErr, st.note = "请先选择插件", ""
						return
					}
					st.formOpen, st.editing, st.title, st.body, st.pinned, st.confirm, st.actErr, st.note = true, "", "", "", false, "", "", ""
				})
			}
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, pl := range st.plugins {
				label := pl.Name
				if label == "" {
					label = pl.ID
				}
				active := st.selected == pl.ID
				b := ui.ButtonBase(c.Key(s.key("notice-plugin-"+pl.ID))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.selected = pl.ID
					st.notices, st.nErr = nil, ""
					st.formOpen, st.editing, st.confirm, st.actErr, st.note = false, "", "", "", ""
					a.cosNoticesFetchList(s)
				}
			}
		})
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "notice-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		if canWrite && st.formOpen {
			a.cosNoticeFormView(c, s, p, st)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if st.nErr != "" {
					cosErrLine(c, p, "通知读取失败："+st.nErr)
					return
				}
				if st.loading && st.notices == nil {
					cosLoadingLine(c, p)
					return
				}
				if len(st.notices) == 0 {
					cosEmptyLine(c, p, "该插件暂无自定义通知。")
					return
				}
				for _, nt := range st.notices {
					a.cosNoticeCard(c, s, p, st, nt, canWrite)
				}
			})
		})
	})
}

func (a *App) cosNoticeCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosNoticesState, nt cosPluginNotice, canWrite bool) {
	ui.Column(c.Key("cos-notice-"+nt.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, nt.Title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if nt.Pinned {
				g2Badge(c, "置顶", cvIndAmber(p), ui.Color{}, p.Border)
			}
		})
		if nt.Body != "" {
			ui.Text(c, nt.Body).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		meta := []string{nt.ID}
		if nt.UpdatedAt != "" {
			meta = append(meta, "更新于 "+cosalertsTime(nt.UpdatedAt))
		}
		if nt.UpdatedBy != "" {
			meta = append(meta, cosHumanActorLabel(nt.UpdatedBy))
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		cosHumanTechFoldWithLabel(c, p, "notice-raw-"+nt.ID, "查看技术详情（JSON）", cosHumanJSON(nt))
		if !canWrite {
			return
		}
		if st.confirm == "delete:"+nt.ID {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认删除通知「"+nt.Title+"」？仅从插件通知列表中移除，审计记录保留。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "取消").Key(s.key("notice-del-cancel-" + nt.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认删除").Key(s.key("notice-del-ok-" + nt.ID)).Shrink(0).OnClick(func() { a.cosNoticeDelete(s, nt.ID) })
			})
		} else {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Grow(1)
				ui.Button(c, "编辑").Key(s.key("notice-edit-" + nt.ID)).Shrink(0).OnClick(func() {
					st.formOpen, st.editing, st.title, st.body, st.pinned = true, nt.ID, nt.Title, nt.Body, nt.Pinned
					st.confirm, st.actErr, st.note = "", "", ""
				})
				ui.Button(c, "删除").Key(s.key("notice-del-" + nt.ID)).Shrink(0).OnClick(func() { st.confirm = "delete:" + nt.ID })
			})
		}
	})
}

func (a *App) cosNoticeFormView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosNoticesState) {
	title := "新建自定义通知"
	if st.selected != "" {
		name := st.selected
		for _, pl := range st.plugins {
			if pl.ID == st.selected && strings.TrimSpace(pl.Name) != "" {
				name = strings.TrimSpace(pl.Name)
				break
			}
		}
		title += " · 插件 " + name
	}
	if st.editing != "" {
		title = "编辑通知 " + st.editing
	}
	ui.Column(c.Key("cos-notice-form")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("notice-form-close")).Shrink(0).OnClick(func() { st.formOpen = false; st.confirm, st.actErr = "", "" })
		})
		ui.TextInput(c.Key(s.key("notice-f-title")), &st.title).FillWidth().Margin(4, 0, 0, 0).Placeholder("标题（必填 ≤200）")
		ui.TextAreaBase(c.Key(s.key("notice-f-body")), &st.body).Lines(3, 8).MinHeight(72).FillWidth().Margin(4, 0, 0, 0)
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.PopoverMenuButton(c, "置顶："+cosHumanBool(st.pinned), func(m *ui.Menu) {
				if m.Item("置顶：是").Checked(st.pinned).Chosen() {
					st.pinned = true
				}
				if m.Item("置顶：否").Checked(!st.pinned).Chosen() {
					st.pinned = false
				}
			})
			ui.Box(c).Grow(1)
			if st.busy == "save" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm == "save" {
				ui.Text(c, "确认保存通知并写审计？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("notice-save-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("notice-save-ok")).Shrink(0).OnClick(func() { a.cosNoticeSave(s) })
			} else {
				ui.Button(c, "保存").Key(s.key("notice-save")).Shrink(0).OnClick(func() {
					t, b, err := cosNoticeValidate(st.title, st.body)
					if err != nil {
						st.actErr, st.note = "保存通知失败："+err.Error(), ""
						return
					}
					st.title, st.body = t, b
					st.actErr, st.note, st.confirm = "", "", "save"
				})
			}
		})
	})
}
