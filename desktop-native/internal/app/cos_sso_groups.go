package app

// SSO 与用户组原生页（P3，批9）：
//   用户组  GET/POST /groups；PATCH/DELETE /groups/{slug}
//   OIDC    GET/PATCH /sso/oidc/config；POST /sso/oidc/test（只读探测）
//   SAML    GET/PATCH /sso/saml/config；POST /sso/saml/import-metadata
// 写操作 owner/ops，二次确认 + 写审计；viewer 只读。

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSsoGroups = "sso-groups"

var cosGroupSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

type cosGroupRow struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Members     []string `json:"members"`
	MemberCount int      `json:"member_count"`
	CreatedBy   string   `json:"created_by"`
	UpdatedAt   string   `json:"updated_at"`
}

type cosSsoGroupsState struct {
	tenant string
	tab    string // groups | oidc | saml
	// groups
	gLoaded                       bool
	gLoading                      bool
	gErr                          string
	groups                        []cosGroupRow
	gOpen                         bool
	gEditing                      string
	gSlug, gName, gDesc, gMembers string
	gBusy                         string
	gConfirm                      string
	gNote                         string
	// oidc/saml shared form
	oLoaded           bool
	oLoading          bool
	oErr              string
	oFields           map[string]string
	oPtrs             map[string]*string
	oEnabled          bool
	oSecretConfigured bool
	oBusy             bool
	oConfirm          bool
	oNote             string
	oTest             map[string]any
	sLoaded           bool
	sLoading          bool
	sErr              string
	sFields           map[string]string
	sPtrs             map[string]*string
	sEnabled          bool
	sBusy             string
	sConfirm          bool
	sNote             string
	sMetaIn           string
	sCaps             any
}

var cosSsoGroupsSt *cosSsoGroupsState

func cosSsoGroupsGetState() *cosSsoGroupsState {
	if cosSsoGroupsSt == nil {
		cosSsoGroupsSt = &cosSsoGroupsState{tab: "groups"}
	}
	return cosSsoGroupsSt
}

func (st *cosSsoGroupsState) ptr(m *map[string]*string, fields map[string]string, k string) *string {
	if *m == nil {
		*m = map[string]*string{}
	}
	if (*m)[k] == nil {
		v := fields[k]
		(*m)[k] = &v
	}
	return (*m)[k]
}

func (st *cosSsoGroupsState) sync(m map[string]*string, fields map[string]string) {
	if fields == nil {
		return
	}
	for k, p := range m {
		if p != nil {
			fields[k] = *p
		}
	}
}

func cosGroupMembersCSV(s string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\n' || r == ';' }) {
		e := strings.ToLower(strings.TrimSpace(p))
		if e != "" && !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

func cosGroupBody(slug, name, desc, members string, creating bool) (string, map[string]any, error) {
	s := strings.ToLower(strings.TrimSpace(slug))
	n := strings.TrimSpace(name)
	d := strings.TrimSpace(desc)
	if creating && !cosGroupSlugRe.MatchString(s) {
		return "", nil, fmt.Errorf("slug 需小写字母/数字/下划线/连字符，以字母或数字开头，≤40")
	}
	if n == "" || len([]rune(n)) > 80 {
		return "", nil, fmt.Errorf("name 必填且≤80")
	}
	if len([]rune(d)) > 200 {
		return "", nil, fmt.Errorf("description ≤200")
	}
	ms := cosGroupMembersCSV(members)
	if len(ms) > 500 {
		return "", nil, fmt.Errorf("members 最多 500 个")
	}
	body := map[string]any{"name": n, "description": d, "members": ms}
	if creating {
		body["slug"] = s
	}
	return s, body, nil
}

func (a *App) cosSsoGroupsLoadTab(s *cosPanel, tab string) {
	st := cosSsoGroupsGetState()
	cur, _ := s.client.tenantInfo()
	switch tab {
	case "groups":
		if st.gLoaded || st.gLoading {
			return
		}
		st.gLoading = true
		go func() {
			var out struct {
				Items []cosGroupRow `json:"items"`
			}
			err := s.client.cosSysGetJSON(cur, "/groups", &out)
			a.cosMutateState(s, func() {
				st.gLoading = false
				st.gLoaded = true
				if err != nil {
					st.gErr = err.Error()
					return
				}
				st.gErr, st.groups = "", out.Items
			})
		}()
	case "oidc":
		if st.oLoaded || st.oLoading {
			return
		}
		st.oLoading = true
		go func() {
			var out struct {
				Config map[string]any `json:"config"`
			}
			err := s.client.cosSysGetJSON(cur, "/sso/oidc/config", &out)
			a.cosMutateState(s, func() {
				st.oLoading = false
				st.oLoaded = true
				if err != nil {
					st.oErr = err.Error()
					return
				}
				st.oErr = ""
				st.oEnabled = cosSysBool(out.Config, "enabled")
				st.oSecretConfigured = cosSysBool(out.Config, "secret_configured")
				st.oFields = map[string]string{
					"display_name": cosSysStr(out.Config, "display_name"), "issuer": cosSysStr(out.Config, "issuer"),
					"client_id": cosSysStr(out.Config, "client_id"), "client_secret_env": cosSysStr(out.Config, "client_secret_env"),
					"redirect_uri": cosSysStr(out.Config, "redirect_uri"), "token_auth_method": cosSysStr(out.Config, "token_auth_method"),
				}
				if arr, ok := out.Config["scopes"].([]any); ok {
					parts := []string{}
					for _, v := range arr {
						parts = append(parts, fmt.Sprint(v))
					}
					st.oFields["scopes"] = strings.Join(parts, ", ")
				}
				if arr, ok := out.Config["email_domains"].([]any); ok {
					parts := []string{}
					for _, v := range arr {
						parts = append(parts, fmt.Sprint(v))
					}
					st.oFields["email_domains"] = strings.Join(parts, ", ")
				}
				st.oPtrs = nil
			})
		}()
	case "saml":
		if st.sLoaded || st.sLoading {
			return
		}
		st.sLoading = true
		go func() {
			var out struct {
				Config       map[string]any `json:"config"`
				Capabilities any            `json:"capabilities"`
			}
			err := s.client.cosSysGetJSON(cur, "/sso/saml/config", &out)
			a.cosMutateState(s, func() {
				st.sLoading = false
				st.sLoaded = true
				if err != nil {
					st.sErr = err.Error()
					return
				}
				st.sErr, st.sCaps = "", out.Capabilities
				st.sEnabled = cosSysBool(out.Config, "enabled")
				st.sFields = map[string]string{
					"idp_entity_id": cosSysStr(out.Config, "idp_entity_id"), "idp_sso_url": cosSysStr(out.Config, "idp_sso_url"),
					"idp_x509_cert": cosSysStr(out.Config, "idp_x509_cert"), "sp_entity_id": cosSysStr(out.Config, "sp_entity_id"),
					"email_attribute": cosSysStr(out.Config, "email_attribute"),
				}
				st.sPtrs = nil
			})
		}()
	}
}

func (a *App) cosSsoGroupSave(s *cosPanel) {
	st := cosSsoGroupsGetState()
	if st.gBusy != "" {
		return
	}
	creating := st.gEditing == ""
	slug, body, err := cosGroupBody(st.gSlug, st.gName, st.gDesc, st.gMembers, creating)
	if err != nil {
		st.gErr, st.gNote = "保存失败："+err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.gBusy, st.gConfirm, st.gErr, st.gNote = "save", "", "", ""
	go func() {
		if creating {
			err = s.client.cosSysSend(cur, "POST", "/groups", body)
		} else {
			err = s.client.cosSysSend(cur, "PATCH", "/groups/"+slug, body)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.gBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.gBusy = ""
			if err != nil {
				st.gErr = "保存用户组失败：" + err.Error()
				return
			}
			if creating {
				st.gNote = "已创建用户组 " + slug
			} else {
				st.gNote = "已更新用户组 " + slug
			}
			st.gOpen, st.gEditing, st.gSlug, st.gName, st.gDesc, st.gMembers = false, "", "", "", "", ""
		})
		a.update(func() { st.gLoaded = false; a.cosSsoGroupsLoadTab(s, "groups") })
	}()
}

func (a *App) cosSsoGroupDelete(s *cosPanel, slug string) {
	st := cosSsoGroupsGetState()
	if st.gBusy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.gBusy, st.gConfirm, st.gNote = "del:"+slug, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "DELETE", "/groups/"+slug, nil)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.gBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.gBusy = ""
			if err != nil {
				st.gErr = "删除用户组失败：" + err.Error()
				return
			}
			st.gNote = "已删除用户组 " + slug
		})
		a.update(func() { st.gLoaded = false; a.cosSsoGroupsLoadTab(s, "groups") })
	}()
}

func (a *App) cosSsoOidcSave(s *cosPanel) {
	st := cosSsoGroupsGetState()
	if st.oBusy {
		return
	}
	st.sync(st.oPtrs, st.oFields)
	f := st.oFields
	body := map[string]any{
		"enabled": st.oEnabled, "display_name": strings.TrimSpace(f["display_name"]), "issuer": strings.TrimSpace(f["issuer"]),
		"client_id": strings.TrimSpace(f["client_id"]), "client_secret_env": strings.TrimSpace(f["client_secret_env"]),
		"scopes": cosSysCSV(f["scopes"]), "redirect_uri": strings.TrimSpace(f["redirect_uri"]),
		"email_domains": cosSysCSV(f["email_domains"]), "token_auth_method": strings.TrimSpace(f["token_auth_method"]),
	}
	cur, _ := s.client.tenantInfo()
	st.oBusy, st.oConfirm, st.oErr, st.oNote = true, false, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/sso/oidc/config", body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.oBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.oBusy = false
			if err != nil {
				st.oErr = "保存 OIDC 配置失败：" + err.Error()
				return
			}
			st.oNote = "OIDC 配置已保存（写审计）"
		})
		a.update(func() { st.oLoaded = false; a.cosSsoGroupsLoadTab(s, "oidc") })
	}()
}

func (a *App) cosSsoOidcTest(s *cosPanel) {
	st := cosSsoGroupsGetState()
	if st.oBusy {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.oBusy, st.oErr, st.oNote = true, "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/sso/oidc/test", map[string]any{}, &out, 60*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.oBusy = false })
			return
		}
		a.cosMutateState(s, func() {
			st.oBusy = false
			if err != nil {
				st.oErr = "OIDC 测试失败：" + err.Error()
				return
			}
			st.oTest = out
			st.oNote = "OIDC Discovery + JWKS 测试通过（只读探测，不保存）"
		})
	}()
}

func (a *App) cosSsoSamlSave(s *cosPanel) {
	st := cosSsoGroupsGetState()
	if st.sBusy != "" {
		return
	}
	st.sync(st.sPtrs, st.sFields)
	f := st.sFields
	body := map[string]any{
		"enabled": st.sEnabled, "idp_entity_id": strings.TrimSpace(f["idp_entity_id"]),
		"idp_sso_url": strings.TrimSpace(f["idp_sso_url"]), "idp_x509_cert": strings.TrimSpace(f["idp_x509_cert"]),
		"sp_entity_id": strings.TrimSpace(f["sp_entity_id"]), "email_attribute": strings.TrimSpace(f["email_attribute"]),
	}
	cur, _ := s.client.tenantInfo()
	st.sBusy, st.sConfirm, st.sErr, st.sNote = "save", false, "", ""
	go func() {
		err := s.client.cosSysSend(cur, "PATCH", "/sso/saml/config", body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.sBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.sBusy = ""
			if err != nil {
				st.sErr = "保存 SAML 配置失败：" + err.Error()
				return
			}
			st.sNote = "SAML 配置已保存（写审计）"
		})
		a.update(func() { st.sLoaded = false; a.cosSsoGroupsLoadTab(s, "saml") })
	}()
}

func (a *App) cosSsoSamlImport(s *cosPanel) {
	st := cosSsoGroupsGetState()
	if st.sBusy != "" {
		return
	}
	xml := strings.TrimSpace(st.sMetaIn)
	if xml == "" {
		st.sErr, st.sNote = "导入失败：请粘贴 IdP Metadata XML", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	st.sBusy, st.sErr, st.sNote = "import", "", ""
	go func() {
		var out map[string]any
		err := s.client.cosPluginPostJSONFor(cur, "/sso/saml/import-metadata", map[string]any{"metadata_xml": xml}, &out, 60*time.Second)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.sBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.sBusy = ""
			if err != nil {
				st.sErr = "导入 Metadata 失败：" + err.Error()
				return
			}
			if fields, ok := out["fields"].(map[string]any); ok && st.sFields != nil {
				for _, k := range []string{"idp_entity_id", "idp_sso_url", "idp_x509_cert", "sp_entity_id", "email_attribute"} {
					if v := cosSysStr(fields, k); v != "" {
						st.sFields[k] = v
						if st.sPtrs != nil && st.sPtrs[k] != nil {
							*st.sPtrs[k] = v
						}
					}
				}
			}
			st.sNote = "已解析 IdP Metadata 字段（未保存，请核对后点保存）"
		})
	}()
}

func (a *App) cosSsoGroupsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosSsoGroupsGetState()
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		st.tab = "groups"
	}
	st.tenant = cur
	if st.tab == "" {
		st.tab = "groups"
	}
	a.cosSsoGroupsLoadTab(s, st.tab)
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-sso-groups")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "SSO 与用户组 · 用户组 / OIDC / SAML（写操作 owner/ops）").FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"groups", "用户组"}, {"oidc", "SSO · OIDC"}, {"saml", "SSO · SAML"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("sso-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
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
				case "groups":
					a.cosSsoGroupsTab(c, s, p, st, canWrite)
				case "oidc":
					a.cosSsoOidcTab(c, s, p, st, canWrite)
				case "saml":
					a.cosSsoSamlTab(c, s, p, st, canWrite)
				}
			})
		})
	})
}

func (a *App) cosSsoGroupsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSsoGroupsState, canWrite bool) {
	if st.gErr != "" {
		ui.Text(c, st.gErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.gNote != "" && st.gErr == "" {
		ui.Text(c, st.gNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, fmt.Sprintf("用户组（%d 个；owner/ops 管理）", len(st.groups))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
		if canWrite {
			ui.Button(c, "＋新建用户组").Key(s.key("grp-new")).Shrink(0).OnClick(func() {
				st.gOpen, st.gEditing, st.gSlug, st.gName, st.gDesc, st.gMembers, st.gConfirm, st.gErr, st.gNote = true, "", "", "", "", "", "", "", ""
			})
		}
	})
	if canWrite && st.gOpen {
		ui.Column(c.Key("grp-form")).FillWidth().Padding(9).Margin(6, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, func() string {
					if st.gEditing == "" {
						return "新建用户组"
					}
					return "编辑用户组 " + st.gEditing
				}()).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
				ui.Button(c, "收起").Key(s.key("grp-close")).Shrink(0).OnClick(func() { st.gOpen, st.gConfirm, st.gErr = false, "", "" })
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("grp-slug")), &st.gSlug).Width(150).Placeholder("slug（小写/数字/_-）")
				ui.TextInput(c.Key(s.key("grp-name")), &st.gName).Grow(1).MinWidth(0).Placeholder("名称（必填 ≤80）")
			})
			ui.TextInput(c.Key(s.key("grp-desc")), &st.gDesc).FillWidth().Margin(4, 0, 0, 0).Placeholder("描述（≤200）")
			ui.TextInput(c.Key(s.key("grp-members")), &st.gMembers).FillWidth().Margin(4, 0, 0, 0).Placeholder("成员邮箱（逗号分隔，≤500）")
			ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Grow(1)
				if st.gBusy == "save" {
					ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground)
				} else if st.gConfirm == "save" {
					ui.Text(c, "确认保存用户组并写审计？").FontSize(textXs).TextColor(cvIndAmber(p))
					ui.Button(c, "取消").Key(s.key("grp-save-cancel")).Shrink(0).OnClick(func() { st.gConfirm = "" })
					ui.Button(c, "确认保存").Key(s.key("grp-save-ok")).Shrink(0).OnClick(func() { a.cosSsoGroupSave(s) })
				} else {
					ui.Button(c, "保存用户组").Key(s.key("grp-save")).Shrink(0).OnClick(func() {
						if _, _, err := cosGroupBody(st.gSlug, st.gName, st.gDesc, st.gMembers, st.gEditing == ""); err != nil {
							st.gErr, st.gNote = "保存失败："+err.Error(), ""
							return
						}
						st.gConfirm = "save"
					})
				}
			})
		})
	}
	for _, g := range st.groups {
		ui.Column(c.Key("grp-row-"+g.Slug)).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, g.Name+" · "+g.Slug).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, fmt.Sprintf("成员 %d", g.MemberCount), p.MutedForeground, ui.Color{}, p.Border)
			})
			if g.Description != "" {
				ui.Text(c, g.Description).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(g.Members) > 0 {
				ui.Text(c, "成员："+strings.Join(g.Members, ", ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
			}
			if !canWrite {
				return
			}
			if st.gConfirm == "del:"+g.Slug {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认删除用户组 "+g.Slug+"？").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
					ui.Button(c, "取消").Key(s.key("grp-del-cancel-" + g.Slug)).Shrink(0).OnClick(func() { st.gConfirm = "" })
					ui.Button(c, "确认删除").Key(s.key("grp-del-ok-" + g.Slug)).Shrink(0).OnClick(func() { a.cosSsoGroupDelete(s, g.Slug) })
				})
			} else {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					if st.gBusy == "del:"+g.Slug {
						ui.Text(c, "删除中…").FontSize(textXs).TextColor(p.MutedForeground)
					} else {
						ui.Button(c, "编辑").Key(s.key("grp-edit-" + g.Slug)).Shrink(0).OnClick(func() {
							st.gOpen, st.gEditing, st.gSlug, st.gName, st.gDesc, st.gMembers = true, g.Slug, g.Slug, g.Name, g.Description, strings.Join(g.Members, ", ")
							st.gConfirm, st.gErr, st.gNote = "", "", ""
						})
						ui.Button(c, "删除").Key(s.key("grp-del-" + g.Slug)).Shrink(0).OnClick(func() { st.gConfirm = "del:" + g.Slug; st.gErr, st.gNote = "", "" })
					}
				})
			}
		})
	}
	if len(st.groups) == 0 && st.gLoaded {
		ui.Text(c, "还没有用户组。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
}

func (a *App) cosSsoOidcTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSsoGroupsState, canWrite bool) {
	if st.oErr != "" {
		ui.Text(c, st.oErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.oNote != "" && st.oErr == "" {
		ui.Text(c, st.oNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "OIDC 单点登录（GET/PATCH /sso/oidc/config；client secret 走环境变量名，服务端只显示是否已配置）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.oFields == nil {
		st.oFields = map[string]string{}
	}
	if st.oPtrs == nil {
		st.oPtrs = map[string]*string{}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.PopoverMenuButton(c, func() string {
			if st.oEnabled {
				return "enabled=true"
			}
			return "enabled=false"
		}(), func(m *ui.Menu) {
			if m.Item("enabled=true").Checked(st.oEnabled).Chosen() {
				st.oEnabled = true
				st.oConfirm = false
			}
			if m.Item("enabled=false").Checked(!st.oEnabled).Chosen() {
				st.oEnabled = false
				st.oConfirm = false
			}
		})
		ui.Text(c, fmt.Sprintf("secret_configured=%v", st.oSecretConfigured)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
	})
	ui.TextInput(c.Key(s.key("oidc-display")), st.ptr(&st.oPtrs, st.oFields, "display_name")).FillWidth().Margin(3, 0, 0, 0).Placeholder("display_name")
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("oidc-issuer")), st.ptr(&st.oPtrs, st.oFields, "issuer")).Grow(1).MinWidth(0).Placeholder("issuer（https://...）")
		ui.TextInput(c.Key(s.key("oidc-client")), st.ptr(&st.oPtrs, st.oFields, "client_id")).Grow(1).MinWidth(0).Placeholder("client_id")
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("oidc-secret-env")), st.ptr(&st.oPtrs, st.oFields, "client_secret_env")).Grow(1).MinWidth(0).Placeholder("client_secret_env")
		ui.TextInput(c.Key(s.key("oidc-redirect")), st.ptr(&st.oPtrs, st.oFields, "redirect_uri")).Grow(1).MinWidth(0).Placeholder("redirect_uri")
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("oidc-scopes")), st.ptr(&st.oPtrs, st.oFields, "scopes")).Grow(1).MinWidth(0).Placeholder("scopes（逗号）")
		ui.TextInput(c.Key(s.key("oidc-domains")), st.ptr(&st.oPtrs, st.oFields, "email_domains")).Grow(1).MinWidth(0).Placeholder("email_domains（逗号）")
		ui.TextInput(c.Key(s.key("oidc-auth-method")), st.ptr(&st.oPtrs, st.oFields, "token_auth_method")).Width(150).Placeholder("token_auth_method")
	})
	if oidcAllow := st.oTest; oidcAllow != nil {
		ui.Text(c, "测试结果："+cosWLCompact(oidcAllow)).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if st.oBusy {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.Button(c, "测试 Discovery + JWKS").Key(s.key("oidc-test")).Shrink(0).OnClick(func() { st.oConfirm = false; a.cosSsoOidcTest(s) })
			}
			ui.Box(c).Grow(1)
			if !st.oBusy && st.oConfirm {
				ui.Text(c, "确认保存 OIDC 配置？").FontSize(textXs).TextColor(cvIndAmber(p))
				ui.Button(c, "取消").Key(s.key("oidc-cancel")).Shrink(0).OnClick(func() { st.oConfirm = false })
				ui.Button(c, "确认保存").Key(s.key("oidc-ok")).Shrink(0).OnClick(func() { a.cosSsoOidcSave(s) })
			} else if !st.oBusy {
				ui.Button(c, "保存 OIDC 配置").Key(s.key("oidc-save")).Shrink(0).OnClick(func() { st.oConfirm = true; st.oErr, st.oNote = "", "" })
			}
		})
	} else {
		ui.Text(c, "viewer 只读：修改 OIDC 配置需 owner/ops。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	}
}

func (a *App) cosSsoSamlTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSsoGroupsState, canWrite bool) {
	if st.sErr != "" {
		ui.Text(c, st.sErr).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
	if st.sNote != "" && st.sErr == "" {
		ui.Text(c, st.sNote).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap()
	}
	ui.Text(c, "SAML 单点登录（GET/PATCH /sso/saml/config；粘贴 IdP Metadata XML 仅解析不自动保存）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.sCaps != nil {
		ui.Text(c, "capabilities："+cosWLCompact(st.sCaps)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if st.sFields == nil {
		st.sFields = map[string]string{}
	}
	if st.sPtrs == nil {
		st.sPtrs = map[string]*string{}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.PopoverMenuButton(c, func() string {
			if st.sEnabled {
				return "enabled=true"
			}
			return "enabled=false"
		}(), func(m *ui.Menu) {
			if m.Item("enabled=true").Checked(st.sEnabled).Chosen() {
				st.sEnabled = true
				st.sConfirm = false
			}
			if m.Item("enabled=false").Checked(!st.sEnabled).Chosen() {
				st.sEnabled = false
				st.sConfirm = false
			}
		})
		ui.TextInput(c.Key(s.key("saml-idp-entity")), st.ptr(&st.sPtrs, st.sFields, "idp_entity_id")).Grow(1).MinWidth(0).Placeholder("idp_entity_id")
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("saml-idp-url")), st.ptr(&st.sPtrs, st.sFields, "idp_sso_url")).Grow(1).MinWidth(0).Placeholder("idp_sso_url（公网 https）")
		ui.TextInput(c.Key(s.key("saml-sp-entity")), st.ptr(&st.sPtrs, st.sFields, "sp_entity_id")).Grow(1).MinWidth(0).Placeholder("sp_entity_id")
		ui.TextInput(c.Key(s.key("saml-email-attr")), st.ptr(&st.sPtrs, st.sFields, "email_attribute")).Width(140).Placeholder("email_attribute")
	})
	ui.Text(c, "idp_x509_cert（PEM 证书）").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	ui.TextAreaBase(c.Key(s.key("saml-cert")), st.ptr(&st.sPtrs, st.sFields, "idp_x509_cert")).Lines(3, 8).MinHeight(70).FillWidth().Margin(2, 0, 0, 0)
	if canWrite {
		ui.Text(c, "导入 IdP Metadata XML（解析字段，需再点保存）").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		ui.TextAreaBase(c.Key(s.key("saml-meta")), &st.sMetaIn).Lines(2, 6).MinHeight(54).FillWidth().Margin(2, 0, 0, 0)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if st.sBusy == "import" {
				ui.Text(c, "解析中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else {
				ui.Button(c, "解析 Metadata").Key(s.key("saml-import")).Shrink(0).OnClick(func() { a.cosSsoSamlImport(s) })
			}
			ui.Box(c).Grow(1)
			if st.sBusy != "" {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground)
			} else if st.sConfirm {
				ui.Text(c, "确认保存 SAML 配置？").FontSize(textXs).TextColor(cvIndAmber(p))
				ui.Button(c, "取消").Key(s.key("saml-cancel")).Shrink(0).OnClick(func() { st.sConfirm = false })
				ui.Button(c, "确认保存").Key(s.key("saml-ok")).Shrink(0).OnClick(func() { a.cosSsoSamlSave(s) })
			} else {
				ui.Button(c, "保存 SAML 配置").Key(s.key("saml-save")).Shrink(0).OnClick(func() { st.sConfirm = true; st.sErr, st.sNote = "", "" })
			}
		})
	} else {
		ui.Text(c, "viewer 只读：修改 SAML 配置需 owner/ops。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	}
}
