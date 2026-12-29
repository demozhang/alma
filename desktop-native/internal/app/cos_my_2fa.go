package app

// 个人 2FA（TOTP）原生页（P3 尾项，所有登录用户）：
//   GET  /auth/2fa/status → {enabled, setup_pending, recovery_codes_remaining}
//   POST /auth/2fa/setup → {ok, secret, otpauth_uri}
//   POST /auth/2fa/enable {code:"6位"} → {ok, enabled, recovery_codes:[...]}
//   POST /auth/2fa/disable {code} ；POST /auth/2fa/recovery/regenerate {code}
// 写操作只作用于当前登录账号；恢复码仅本次展示（可选中复制）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecMy2FA = "my-2fa"

type cosMy2FAStatus struct {
	Enabled                bool `json:"enabled"`
	SetupPending           bool `json:"setup_pending"`
	RecoveryCodesRemaining int  `json:"recovery_codes_remaining"`
}

type cosMy2FAState struct {
	loaded         bool
	loading        bool
	err            string
	status         cosMy2FAStatus
	secret, uri    string
	code           string
	busy           string
	confirmDisable bool
	note           string
	recovery       []string
	actErr         string
}

var cosMy2FASt *cosMy2FAState

func cosMy2FAGetState() *cosMy2FAState {
	if cosMy2FASt == nil {
		cosMy2FASt = &cosMy2FAState{}
	}
	return cosMy2FASt
}

func (c *cosClient) cos2FACall(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, rd)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return cosRuleProposalError(resp.StatusCode, b)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (a *App) cosMy2FALoad(s *cosPanel) {
	st := cosMy2FAGetState()
	if st.loaded || st.loading {
		return
	}
	st.loading = true
	go func() {
		var out cosMy2FAStatus
		err := s.client.cos2FACall("GET", "/auth/2fa/status", nil, &out)
		a.cosMutateState(s, func() {
			st.loading = false
			st.loaded = true
			if err != nil {
				st.err = err.Error()
				return
			}
			st.err, st.status = "", out
		})
	}()
}

func (a *App) cosMy2FASetup(s *cosPanel) {
	st := cosMy2FAGetState()
	if st.busy != "" {
		return
	}
	st.busy, st.actErr, st.note, st.recovery = "setup", "", "", nil
	go func() {
		var out struct {
			OK     bool   `json:"ok"`
			Secret string `json:"secret"`
			URI    string `json:"otpauth_uri"`
		}
		err := s.client.cos2FACall("POST", "/auth/2fa/setup", map[string]any{}, &out)
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "生成密钥失败：" + err.Error()
				return
			}
			st.secret, st.uri = out.Secret, out.URI
			st.note = "已生成 TOTP 密钥；请用验证器扫码/录入后输入 6 位验证码启用"
		})
	}()
}

func (a *App) cosMy2FAEnable(s *cosPanel) {
	st := cosMy2FAGetState()
	if st.busy != "" {
		return
	}
	code := strings.TrimSpace(st.code)
	if len(code) != 6 {
		st.actErr, st.note = "启用失败：验证码需 6 位", ""
		return
	}
	st.busy, st.actErr, st.note = "enable", "", ""
	go func() {
		var out struct {
			OK            bool     `json:"ok"`
			Enabled       bool     `json:"enabled"`
			RecoveryCodes []string `json:"recovery_codes"`
		}
		err := s.client.cos2FACall("POST", "/auth/2fa/enable", map[string]any{"code": code}, &out)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "启用 2FA 失败：" + err.Error()
				return
			}
			st.status.Enabled = true
			st.recovery = out.RecoveryCodes
			st.secret, st.uri, st.code = "", "", ""
			st.note = "2FA 已启用；恢复码仅本次展示一次，请立即保存"
		})
		a.update(func() { st.loaded = false; a.cosMy2FALoad(s) })
	}()
}

func (a *App) cosMy2FADisable(s *cosPanel) {
	st := cosMy2FAGetState()
	if st.busy != "" {
		return
	}
	code := strings.TrimSpace(st.code)
	if code == "" {
		st.actErr, st.note = "关闭失败：请输入 6 位验证码", ""
		return
	}
	st.busy, st.confirmDisable, st.actErr, st.note = "disable", false, "", ""
	go func() {
		var out map[string]any
		err := s.client.cos2FACall("POST", "/auth/2fa/disable", map[string]any{"code": code}, &out)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "关闭 2FA 失败：" + err.Error()
				return
			}
			st.status.Enabled, st.code, st.recovery = false, "", nil
			st.note = "2FA 已关闭"
		})
		a.update(func() { st.loaded = false; a.cosMy2FALoad(s) })
	}()
}

func (a *App) cosMy2FARegenerate(s *cosPanel) {
	st := cosMy2FAGetState()
	if st.busy != "" {
		return
	}
	code := strings.TrimSpace(st.code)
	if code == "" {
		st.actErr, st.note = "重新生成失败：请输入 6 位验证码", ""
		return
	}
	st.busy, st.actErr, st.note, st.recovery = "regen", "", "", nil
	go func() {
		var out struct {
			OK            bool     `json:"ok"`
			RecoveryCodes []string `json:"recovery_codes"`
		}
		err := s.client.cos2FACall("POST", "/auth/2fa/recovery/regenerate", map[string]any{"code": code}, &out)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "重新生成恢复码失败：" + err.Error()
				return
			}
			st.recovery = out.RecoveryCodes
			st.code = ""
			st.note = "恢复码已重新生成（仅本次展示，旧恢复码失效）"
		})
	}()
}

func (a *App) cosMy2FAContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosMy2FAGetState()
	a.cosMy2FALoad(s)
	ui.Column(c.Key("cos-my-2fa")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "我的 2FA · TOTP 双重认证（仅作用于当前登录账号）").FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MaxLines(1)
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if st.err != "" {
					cosErrLine(c, p, st.err)
					return
				}
				if st.loading && !st.loaded {
					cosLoadingLine(c, p)
					return
				}
				statusLabel := "未启用"
				if st.status.Enabled {
					statusLabel = "已启用"
				}
				setupLabel := "未设置"
				if st.status.Enabled {
					setupLabel = "已完成"
				} else if st.status.SetupPending {
					setupLabel = "待设置"
				}
				ui.Text(c, fmt.Sprintf("状态：%s · 设置：%s · 恢复码剩余 %d 个", statusLabel, setupLabel, st.status.RecoveryCodesRemaining)).
					FontSize(textXs).TextColor(p.Foreground).FontWeight(600).Wrap()
				cosHumanTechFold(c, p, "my2fa-status", cosHumanJSON(st.status))
				if st.actErr != "" {
					cosHumanErrorBlock(c, p, "my2fa-act-err", st.actErr)
				}
				if st.note != "" && st.actErr == "" {
					ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
				}
				if len(st.recovery) > 0 {
					ui.Column(c.Key("my2fa-recovery")).FillWidth().Padding(8).Margin(4, 0, 6, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
						ui.Text(c, "恢复码（仅本次展示一次，请立即保存）").FontSize(textXs).TextColor(cvIndAmber(p)).FontWeight(600)
						ui.Text(c, strings.Join(st.recovery, "\n")).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap().Selectable()
					})
				}
				if !st.status.Enabled {
					if st.secret == "" {
						ui.Text(c, "尚未启用 TOTP。点击下方生成密钥后用验证器 App 添加，再输入 6 位验证码启用。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						if st.busy == "setup" {
							ui.Text(c, "生成中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else {
							ui.Button(c, "生成 TOTP 密钥").Key(s.key("my2fa-setup")).Shrink(0).OnClick(func() { a.cosMy2FASetup(s) })
						}
					} else {
						ui.Column(c.Key("my2fa-setup-box")).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
							ui.Text(c, "密钥（请录入验证器）："+st.secret).FontSize(textXs).TextColor(p.Foreground).Wrap().Selectable()
							if st.uri != "" {
								ui.Text(c, "验证器 URI："+st.uri).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap().Selectable()
							}
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
								ui.TextInput(c.Key(s.key("my2fa-code")), &st.code).Width(140).Placeholder("6 位验证码")
								if st.busy == "enable" {
									ui.Text(c, "启用中…").FontSize(textXs).TextColor(p.MutedForeground)
								} else {
									ui.Button(c, "启用 2FA").Key(s.key("my2fa-enable")).Shrink(0).OnClick(func() { a.cosMy2FAEnable(s) })
								}
							})
						})
					}
				} else {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.TextInput(c.Key(s.key("my2fa-code")), &st.code).Width(140).Placeholder("6 位验证码")
						if st.busy == "regen" {
							ui.Text(c, "生成中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else {
							ui.Button(c, "重新生成恢复码").Key(s.key("my2fa-regen")).Shrink(0).OnClick(func() { a.cosMy2FARegenerate(s) })
						}
						if st.confirmDisable {
							ui.Text(c, "确认关闭 2FA？").FontSize(textXs).TextColor(cvIndAmber(p))
							ui.Button(c, "取消").Key(s.key("my2fa-d-cancel")).Shrink(0).OnClick(func() { st.confirmDisable = false })
							ui.Button(c, "确认关闭").Key(s.key("my2fa-d-ok")).Shrink(0).OnClick(func() { a.cosMy2FADisable(s) })
						} else if st.busy == "disable" {
							ui.Text(c, "关闭中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else {
							ui.Button(c, "关闭 2FA").Key(s.key("my2fa-disable")).Shrink(0).OnClick(func() { st.confirmDisable = true; st.actErr, st.note = "", "" })
						}
					})
				}
			})
		})
	})
}
