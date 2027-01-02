package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// btnGuardSkip are the files that draw on purpose in another style: the
// retro window themes and the games, which bevel their own buttons.
var btnGuardSkip = regexp.MustCompile(`(_test\.go$|^gwmine_|^lz_winxp|^wx_longhorn|^w3_retro|^sl_winscreen|^z6r)`)

// btnGuardFill is what a hand-rolled text button paints itself with.
var btnGuardFill = regexp.MustCompile(`p\.(Primary|Destructive)(\.Alpha\(|\.Mix\(|\))|Background\(p\.Muted\.Alpha|Border\(1, p\.(Border|Input)\)|hoverFill\(p\)|p\.Input\.Alpha|outlineSurface\(|g3OutlineLook\(|agOutlineLook\(|qwPaOutline\(|gwlOutline\(|cosPrimaryInk\(|cosIndGreen\(|cosWarnInk\(|cosDangerInk\(|cosSemantic\(`)

// btnGuardAllow are ButtonBases that paint with those colours and are not
// text buttons (rows, segmented controls, chips, tabs) — "file.go:func".
var btnGuardAllow = map[string]bool{
	// 上游行/胶囊/开关类 ButtonBase（非文本按钮，上游守卫未及登记）：
	"a1_main.go:a1GenErrorBanner":         true,
	"artifacts_git_repos.go:artGRepoItem": true,
	"bd_page.go:effortChips":              true,
	"bots_newroom.go:botsNewRoomList":     true,
	"composer.go:cmpNoModelHint":          true,
	"composer_model.go:cmpGroupRow":       true,
	// Agent 改进整行可点（Orca BotItemRow）：是列表行不是文字按钮，文字动作仍走 mgBtn。
	"cos_agent_improve.go:cosAgentImproveRow": true,
	"d6_notice.go:d6RoutineChip":              true,
	"hd_glue.go:hdsScreenOff":                 true,
	"hdc_subagents.go:hdcSubagentCard":        true,
	"hdc_widget.go:hdcWidgetNote":             true,
	"hds_machines.go:hdsChip":                 true,
	"hds_picker.go:hdsPickerEffortList":       true,
	"hds_picker.go:hdsPickerModelList":        true,
	"hds_sidebar.go:hdsSettingsFooter":        true,
	"hds_smart.go:hdsSmartControlBar":         true,
	"hds_smart.go:hdsSmartNotice":             true,
	"lead_ui.go:leadBannerRow":                true,
	"lead_ui.go:leadCard":                     true,
	"lead_ui.go:leadGoalView":                 true,
	"messages_chrome_usage.go:msgInlineUsage": true,
	"sb_groups.go:sbThreadGroupHeader":        true,
	"settings_skills.go:skAgentsCheck":        true,
	"sidebar_smart.go:sbSmartControlBar":      true,
	"sidebar_smart.go:sbSmartNotice":          true,
	"sn_note.go:snNotePill":                   true,
	"ux34_side_chat.go:ux34CiteBar":           true,
	"ux34_side_tabs.go:ux34History":           true,
	"ux34_side_tabs.go:ux34TabButton":         true,
	"ux4_conn.go:ux4ConnBanner":               true,

	// Orca 统一工作台（2026-12-30）：行/决策卡/右栏 tab 头是自绘行与 tab（非文本按钮），
	// 沿用既有 COS 卡片/行样式，登记为非文本 ButtonBase。
	// C-03 标题带：窄屏页签下拉（当前页签 + 菜单行）是 tab/选择器，不是文本按钮。
	"cos_wb_orca_frame.go:cosOrcaHeaderCompactTabs": true,
	// 站内「去学习中心 / 订单监控 / 问 COS 助手」文字链接（真实语义链接，不是按钮）：
	// btnGuardFill 已覆盖 cosPrimaryInk，恢复可见性后仍按链接例外登记。
	"cos_sections.go:cosInboxActionButtons":         true,
	"cos_sections.go:cosBriefContent":               true,
	"cos_workbench_chat_cards.go:cosWBCardDecision": true,
	"cos_workbench_chat_cards.go:cosWBItemRow":      true,
	// cosWBRightHeader：2027-01-01 Material 角色改造后，其浮层不再在函数体内直接写
	// ButtonBase+Border，守卫按自身提示移除这条过期白名单（不是新增处罚）。
	// COS（承诺 OS）界面为独立设计系统：卡片/行/胶囊/徽标走 cos 自有样式，
	// 不套 mgBtn（上游守卫只约束上游控件；新增 COS 手写文本按钮仍会被本守卫点名）。
	"cos_ai_assistants.go:cosAIChat":                   true,
	"cos_ai_assistants.go:cosAIList":                   true,
	"cos_alerts.go:cosAlertMentionBtn":                 true,
	"cos_alerts.go:cosAlertMentionPanel":               true,
	"cos_alerts.go:cosAlertsOwnerChips":                true,
	"cos_alerts.go:cosAlertsRuleCard":                  true,
	"cos_alerts.go:cosalertsContent":                   true,
	"cos_appr_purge.go:cosApprPurgeDetail":             true,
	"cos_approval_center_write.go:cosApprovalEditForm": true,
	"cos_board_link.go:cosFocusOrderRow":               true,
	"cos_capabilities.go:coscapabilitiesContent":       true,
	"cos_config_center.go:cosConfigCenterContent":      true,
	"cos_console.go:cosConsoleNavRows":                 true,
	"cos_diag.go:cosDiagLine":                          true,
	"cos_digest.go:cosDigestCard":                      true,
	"cos_followups.go:cosFollowCard":                   true,
	"cos_followups.go:cosFollowContent":                true,
	"cos_human_text.go:cosHumanTechFoldWithLabel":      true,
	"cos_learning.go:cosLearningScopeRow":              true,
	"cos_ledger.go:cosLedgerCaseRow":                   true,
	"cos_list_filters.go:cosClearFiltersLink":          true,
	"cos_list_filters.go:cosPresetChip":                true,
	"cos_members.go:cosmembersContent":                 true,
	"cos_members_write.go:cosMembersTabs":              true,
	"cos_members_write2.go:cosRolesPermissionTab":      true,
	"cos_mywork.go:cosMyWorkDiffSection":               true,
	"cos_mywork.go:cosMyWorkPlanSection":               true,
	"cos_mywork.go:cosMyWorkUnmanned":                  true,
	"cos_notices.go:cosNoticesContent":                 true,
	"cos_ops.go:cosOpsBoardSection":                    true,
	"cos_ops.go:cosOpsGroupBlock":                      true,
	"cos_ops.go:cosOpsSwapSection":                     true,
	"cos_ops_alerts.go:cosOpsAlertBoardAction":         true,
	"cos_ops_intel.go:cosOpsIntelContent":              true,
	"cos_order_center.go:cosOrderCenterActionBar":      true,
	"cos_order_center.go:cosOrderCenterDetailBody":     true,
	"cos_order_center.go:cosOrderCenterPager":          true,
	"cos_order_center.go:cosOrderCenterRetryRow":       true,
	"cos_order_center.go:cosOrderCenterRuleHitCard":    true,
	"cos_order_center.go:cosOrderCenterTaskCard":       true,
	"cos_order_progress.go:cosOrderListFilter":         true,
	"cos_order_progress.go:cosOrderRowView":            true,
	"cos_order_progress.go:cosOrderRowsView":           true,
	"cos_orders.go:cosOrdersTaskBlock":                 true,
	"cos_orders.go:cosQuickOrderBtn":                   true,
	"cos_orders.go:cosQuickOrderPanel":                 true,
	"cos_plan.go:cosPlanRowCard":                       true,
	"cos_plan.go:cosplanContent":                       true,
	"cos_plugin_tools.go:cospluginToolsContent":        true,
	"cos_proactive.go:cosProDraftRow":                  true,
	"cos_proactive.go:cosProactiveDetail":              true,
	"cos_proprietary.go:cosProprietaryContent":         true,
	"cos_reconcile_ops.go:cosReconOpsClaimsTab":        true,
	"cos_reconcile_ops.go:cosReconOpsSection":          true,
	"cos_rules.go:cosRuleCard":                         true,
	"cos_rules.go:cosRulesOwnerChips":                  true,
	"cos_sections.go:cosApprListRow":                   true,
	"cos_sections.go:cosBriefRiskRow":                  true,
	"cos_sections.go:cosNavBottomRows":                 true,
	"cos_sections.go:cosNavGroupHeader":                true,
	"cos_sections.go:cosNavRow":                        true,
	"cos_settings.go:cosSettingsBreadcrumb":            true,
	"cos_settings.go:cosSettingsContent":               true,
	"cos_settings.go:cosTopGhostButton":                true,
	"cos_sso_groups.go:cosSsoGroupsContent":            true,
	"cos_suggest.go:cosSuggestForm":                    true,
	"cos_system_extra.go:cosSystemExtraContent":        true,
	"cos_system_security.go:cosSystemContent":          true,
	"cos_system_security.go:cosSystemSecurityTab":      true,
	"cos_tasks_center.go:cosTasksDetail":               true,
	"cos_tasks_center.go:cosTasksMentionBox":           true,
	"cos_unload.go:cosUnloadMsgRow":                    true,
	"cos_unload.go:cosUnloadPanel":                     true,
	"cos_unload_plate.go:cosUnloadPlateSection":        true,
	"cos_uvd_alerts_notify.go:cosOpsAlertsContent":     true,
	// UVD 设置首页：整张设置卡（图标块 + 两行文字 + 箭头）是卡片，不是手写文字按钮。
	"cos_uvd_settings.go:cosUVDSettingsCard": true,
	"cos_vehicles.go:cosvehiclesContent":     true,
	"cos_wb_alerts.go:cosWbAlertsSection":    true,
	"cos_work_ledger_ui.go:cosWLListView":    true,
	// 2027-01-02 B9：以下 5 处是整行/页签/卡片折叠头，不是文字按钮（手绘文本按钮已改走 mgBtn / cosOrcaChip）。
	"cos_agent_model.go:cosAskModelRow":          true, // 模型选择菜单行（整行选择器，同 composer_model.go:cmpModelRow）
	"cos_ia_pages.go:cosIARuleCard":              true, // 规则卡折叠头（整行展开/收起）
	"cos_ia_pages.go:cosIATabBar":                true, // 分析页圆角胶囊页签
	"cos_order_monitor.go:cosOMFocusApprovalRow": true, // 待审批整行（点整行去审批中心）
	"cos_order_monitor.go:cosOMFocusSampleRow":   true, // 命中样例订单整行（点整行开只读详情）
	// 统一工作台：带橙点的 Needs you 行不是文本按钮；岗位列表行/侧栏行
	// 2027-01-01 安静导航改造后已不再手写 p.Muted.Alpha 底色与 p.Border 描边，守卫按提示移除过期白名单。
	"cos_unified_workbench.go:cosWorkbenchNeedRow": true,
	// 右栏待办列表行（Orca ActivityInboxRow：类型块 + 单号/规则/客户两行 + 选中填充），不是文本按钮。
	"cos_unified_workbench.go:cosWorkbenchRightRow": true,
	"cos_workbench.go:cosWbBulkApproveBar":          true,
	"cos_workbench.go:cosWbChips":                   true,
	"cos_workbench.go:cosWorkbenchContent":          true,
	"cos_workflow_board.go:cosboardBulkAdvanceBar":  true,
	"cos_workflow_board.go:cosboardCard":            true,
	"cos_workflow_board.go:cosboardColumn":          true,
	"cos_workflow_board.go:cosboardMentionBox":      true,
	"hdc_swarm.go:hdcSwarmHead":                     true, // the panel's tabs
	"lg_barracks.go:lgUnitRow":                      true,
	"lg_battle.go:lgMemberCard":                     true,
	"lg_battle.go:lgPerkDialog":                     true,
	"lg_battle.go:lgPill":                           true,
	"lg_page.go:lgSlotCard":                         true,
	"a1_main.go:a1MsgErrorBox":                      true,
	"ap_preview_office.go:apPptRail":                true,
	"artifacts_browser.go:artBrowserBar":            true,
	"artifacts_diff.go:artDiffItem":                 true,
	"artifacts_files_preview.go:artPreviewHeader":   true,
	"artifacts_git_branch.go:artGBranchGroup":       true,
	"artifacts_git_detail.go:artGStatList":          true,
	"artifacts_git_sections.go:artGCommitItem":      true,
	"bd_page.go:bdAgentChips":                       true,
	"bp_view.go:bpServerControls":                   true,
	"c1_art_ppt.go:c1ArtPptLayerRow":                true,
	"c1_art_ppt.go:c1ArtPptSub":                     true,
	"chatview_date.go:cvDateSections":               true,
	"chatview_harness.go:cvHarnessAttemptCard":      true,
	"chatview_harness.go:cvHarnessSprint":           true,
	"chatview_team.go:cvTeamGhostIcon":              true,
	"chatview_team.go:cvTeamHitRow":                 true,
	"chatview_team.go:cvTeamInviteBlock":            true,
	"chatview_title.go:cvMeta":                      true,
	"chatview_updater.go:cvUpdateBadgeButton":       true,
	"composer.go:cmpSubmitButton":                   true,
	"composer_caps.go:cmpSkillRow":                  true,
	"composer_caps.go:cmpToolCell":                  true,
	"composer_model.go:cmpModelRow":                 true,
	"composer_workspace.go:cmpWsRow":                true,
	"d1_hds_browse.go:d1HdsFolderRow":               true,
	"fa1_media.go:fa1DataDownload":                  true,
	"hdc_bars.go:hdcPromptOption":                   true,
	"hdc_rewind.go:hdcRewindList":                   true,
	"hdc_rewind.go:hdcRewindOptions":                true,
	"hdc_subagents.go:hdcSubagentPrompt":            true,
	"hdc_subagents.go:hdcSubagentRow":               true,
	"hds_accounts.go:hdsAccountChip":                true,
	"hds_dialogs.go:hdsNewWorkspaceDialog":          true,
	"hds_dialogs.go:hdsSessionTitles":               true,
	"hds_folder_browse.go:hdsBrowseBody":            true,
	"hds_folder_browse.go:hdsPathBar":               true,
	"messages_row.go:msgCompaction":                 true,
	"messages_tool_text.go:msgArtifactIndicator":    true,
	"n3a_herdrcards.go:n3aHerdrCard":                true,
	"pj_crystal.go:pjCrystalDialog":                 true,
	"pj_crystal.go:pjDockRow":                       true,
	"pj_listpicker.go:pjSelect":                     true,
	"pj_snippet.go:pjBundleDialog":                  true,
	"quota_glance.go:quotaMarks":                    true,
	"qw_pa_editor.go:qwPaPlaceholderEditor":         true,
	"qw_pa_history.go:qwPaHistCard":                 true,
	"qw_pa_runner.go:tileChrome":                    true,
	"qw_pa_runner.go:uploader":                      true,
	"qw_share.go:qwShareRow":                        true,
	"recovery_chip.go:msgRecovery":                  true,
	"settings_channels.go:chChannelCombo":           true,
	"settings_channels.go:chModelPopover":           true,
	"settings_general.go:appIconChoice":             true,
	"settings_kit.go:sLink":                         true,
	"settings_mcp_dialogs.go:mcDialogs":             true,
	"settings_providers_widgets.go:provPickList":    true,
	"settings_ui_font.go:uiSFontCombo":              true,
	"sidebar.go:sbArmedDelete":                      true, // sized to a 28px row
	"sidebar_gtd.go:sbGtdHeader":                    true,
	"sidebar_gtd.go:sbGtdSelectHeader":              true,
	"sidebar_project.go:sbPinnedRow":                true,
	"sidebar_project.go:sbPluginBadge":              true,
	"sidebar_project.go:sbProjSelectRow":            true,
	"sidebar_sbmo.go:sbmoPluginBadge":               true,
	"src_resources.go:srcResourcesTrigger":          true,
	"src_sources.go:srcSourcesList":                 true,
	"sz_handoff.go:szHoCheckbox":                    true,
	"t2_listpad.go:t2ShareCheckbox":                 true,
	"td_today.go:tdFileChip":                        true,
	"tk_quote.go:tkQuoteCardOf":                     true,
	"ux18_search.go:psList":                         true,
	"w5_resources.go:w5CardShell":                   true,
	"w6_tooloutput.go:w6Result":                     true,

	// 对话转任务（2027-01-02）：导出包会话行是可选中的列表行（两行 + 已选/未选 pill），
	// 不是文本按钮；行内写动作仍全部走 mgBtn。
	"cos_chat_import_ui.go:cosChatImportPackageBlock": true,

	// LLM 网关（2026-12-31）：tab 胶囊与「高级选项」折叠头是自绘 tab/行，不是文本按钮；
	// 写动作（生成默认密钥/签发/吊销/充值/保存/停用启用/初始化/手动新增/复制/关闭）走 ui.Button。
	"cos_llm_gateway.go:cosLlmGatewayContent":       true,
	"cos_llm_gateway.go:cosLlmGatewayKeysTab":       true,
	"cos_llm_gateway_platform.go:cosPlatformLlmTab": true,
}

// Every text button draws through mgBtn (settings_kit.go). The About
// page's Downloading… sat beside Check for updates with another corner
// radius and grey because it was a hand-rolled copy the redesign never
// reached; a new ButtonBase that fills itself and holds a label fails here
// until it uses mgBtn, or is listed above as not a text button.
func TestButtonsDrawThroughMgBtn(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fs := token.NewFileSet()
	seen := map[string]bool{}
	var bad []string
	for _, f := range files {
		if btnGuardSkip.MatchString(f) {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fs, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			body := string(src[fs.Position(fd.Body.Pos()).Offset:fs.Position(fd.Body.End()).Offset])
			for i := 0; ; {
				j := strings.Index(body[i:], "ButtonBase(")
				if j < 0 {
					break
				}
				k := i + j
				end := min(k+900, len(body))
				if chain := body[k:end]; btnGuardFill.MatchString(chain) && strings.Contains(chain, "Text(") {
					key := f + ":" + fd.Name.Name
					seen[key] = true
					if !btnGuardAllow[key] {
						bad = append(bad, key)
					}
					break
				}
				i = k + len("ButtonBase(")
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("hand-rolled text buttons (draw them with mgBtn/sButton/sButtonIcon, or allow-list what is not a text button):\n  %s", strings.Join(bad, "\n  "))
	}
	for k := range btnGuardAllow {
		if !seen[k] {
			t.Errorf("btnGuardAllow lists %s, which no longer paints a button: drop it", k)
		}
	}
}
