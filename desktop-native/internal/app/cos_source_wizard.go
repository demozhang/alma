package app

// 新建数据源向导（2026-12-30 feat/data-align-wizard-20261230，P0 G1+G2 前端闭环）。
//
// 六步闭环（复用后端既有积木，零后端改动）：
//   ① 基础信息     → 填 id/名称/图标/描述/data_url/actions_url/凭据（本地校验，不发请求）
//   ② 连接测试     → POST /app-plugins/discover-fields 真拉一次（传 data_url+token），
//                    显示行数/字段数/建议映射/主键检查，全部中文；失败可重试。
//                    数据地址为空 = 只注册、不同步（如实提示，可跳过本步）。
//   ③ 字段映射     → 选对象类型/主键，映射行默认按发现建议预填；target 下拉限该对象
//                    标准字段词典（cosStdFieldsByType），数值字段必填单位（与后端同尺）。
//   ④ 保存注册     → POST /app-plugins 二次确认 + 写审计提示；同名数据源存在时明示
//                    「保存将覆盖其配置与映射」。upsert 幂等，409/422 走中文映射。
//   ⑤ 预览对齐     → POST /app-plugins/{id}/preview-align 只读试对齐，显示行数/样例/
//                    主键检查/对齐报告；空地址时后端如实返回「只注册、不同步」。
//   ⑥ 同步与批次   → POST /app-plugins/{id}/sync 确认后同步（不写源端），显示批次/行数/
//                    完整性与最近批次；失败可重试；完成回数据源页并刷新。
//
// 前后步骤可自由往返、取消有确认（已填内容不丢：状态在全局 cosWizardSt，只随
// 「确认取消」或注册成功后的完成动作重置）。owner/ops 才显示入口；平台控制台
// drill-in 只读（隐藏写入入口，与「映射与权限」页口径一致）。
//
// 后端缺口如实呈现：preview-align 必须已有插件 id（路径参数），因此向导顺序是
// 先注册（④）再预览（⑤）；注册前不做预览、不伪造结果。auth-probe 同样需要已
// 注册插件，连接测试用 discover-fields（不需要插件 id）完成。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 步骤状态机（纯数据，测试靶）----

type cosWizardStep int

const (
	cosWizStepBasics cosWizardStep = iota
	cosWizStepProbe
	cosWizStepMapping
	cosWizStepRegister
	cosWizStepPreview
	cosWizStepSync
)

func cosWizardStepLabel(step cosWizardStep) string {
	switch step {
	case cosWizStepBasics:
		return "基础信息"
	case cosWizStepProbe:
		return "连接测试"
	case cosWizStepMapping:
		return "字段映射"
	case cosWizStepRegister:
		return "保存注册"
	case cosWizStepPreview:
		return "预览对齐"
	case cosWizStepSync:
		return "同步与批次"
	}
	return "未知步骤"
}

// cosWizardProbeInputs 连接测试入参快照（判定「输入已改、结果过期」用）。
type cosWizardProbeInputs struct {
	DataURL    string
	Token      string
	SourcePath string
	ObjType    string
	IDField    string
}

type cosPluginRegisterResp struct {
	OK     bool   `json:"ok"`
	ID     string `json:"id"`
	Action string `json:"action"`
}

type cosSourceWizardState struct {
	open    bool
	step    cosWizardStep
	maxStep cosWizardStep
	// 从应用市场带过来的预填（空=数据源页自发新建）
	fromAppID string
	// ① 基础信息
	pluginID   string
	name       string
	icon       string
	desc       string
	dataURL    string
	actionsURL string
	authType   string
	secret     string
	// ② 连接测试
	sourcePath  string
	objType     string
	idField     string
	token       string
	probeBusy   string
	probeRes    *cosDiscoverFieldsResp
	probeErr    string
	probeInputs cosWizardProbeInputs
	// ③ 字段映射
	mapRows []cosMappingRow
	mapErr  string
	// ④ 注册
	regBusy      string
	regConfirm   bool
	regErr       string
	regNote      string
	registeredID string
	// ⑤ 预览
	prevBusy string
	prevRes  *cosPreviewAlignResp
	prevErr  string
	prevRan  bool
	// ⑥ 同步
	syncBusy    string
	syncConfirm bool
	syncErr     string
	syncNote    string
	syncRes     *cosSourceSyncResp
	syncRan     bool
	batches     *cosDataBatchesResp
	syncState   *cosDataSyncState
	// 取消
	cancelConfirm bool
}

var cosWizardSt *cosSourceWizardState

func cosWizardGetState() *cosSourceWizardState {
	if cosWizardSt == nil {
		cosWizardSt = &cosSourceWizardState{}
	}
	return cosWizardSt
}

func cosWizardReset(st *cosSourceWizardState) {
	if st == nil {
		return
	}
	*st = cosSourceWizardState{}
}

// ---- 纯函数：校验 / 组包 / 文案（测试靶）----

// cosWizardValidateBasics 基础信息本地校验（与后端 PluginIn 同尺：slug 2-31、名称
// ≤60、图标≤8、描述≤200、地址≤500、凭据≤500、auth_type 白名单）。返回清洗后的值。
func cosWizardValidateBasics(pluginID, name, icon, desc, dataURL, actionsURL, authType, secret string) error {
	pluginID = strings.TrimSpace(pluginID)
	name = strings.TrimSpace(name)
	icon = strings.TrimSpace(icon)
	desc = strings.TrimSpace(desc)
	dataURL = strings.TrimSpace(dataURL)
	actionsURL = strings.TrimSpace(actionsURL)
	authType = strings.TrimSpace(authType)
	secret = strings.TrimSpace(secret)
	if len(pluginID) < 2 || len(pluginID) > 31 {
		return fmt.Errorf("数据源标识需小写字母/数字/连字符（2-31 位）")
	}
	for _, r := range pluginID {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return fmt.Errorf("数据源标识只能用小写字母/数字/连字符：%s", pluginID)
		}
	}
	if strings.HasPrefix(pluginID, "-") {
		return fmt.Errorf("数据源标识首字符不能是连字符")
	}
	if name == "" || len([]rune(name)) > 60 {
		return fmt.Errorf("名称必填且不超过 60 字")
	}
	if len([]rune(icon)) > 8 {
		return fmt.Errorf("图标不超过 8 字符")
	}
	if len([]rune(desc)) > 200 {
		return fmt.Errorf("描述不超过 200 字")
	}
	if len([]rune(dataURL)) > 500 || len([]rune(actionsURL)) > 500 {
		return fmt.Errorf("数据地址与操作地址均不超过 500 字")
	}
	if len([]rune(secret)) > 500 {
		return fmt.Errorf("凭据密钥不超过 500 字")
	}
	if authType == "" {
		authType = "bearer_token"
	}
	if secret != "" && authType != "bearer_token" && authType != "basic" {
		return fmt.Errorf("凭据类型只能选择令牌认证或用户名密码认证")
	}
	return nil
}

// cosWizardProbeSnapshot 当前输入快照（与上次成功测试的入参比对，判结果是否过期）。
func cosWizardProbeSnapshot(st *cosSourceWizardState) cosWizardProbeInputs {
	if st == nil {
		return cosWizardProbeInputs{}
	}
	return cosWizardProbeInputs{
		DataURL:    strings.TrimSpace(st.dataURL),
		Token:      st.token,
		SourcePath: strings.TrimSpace(st.sourcePath),
		ObjType:    strings.TrimSpace(st.objType),
		IDField:    strings.TrimSpace(st.idField),
	}
}

func cosWizardProbeStale(st *cosSourceWizardState) bool {
	if st == nil || st.probeRes == nil {
		return false
	}
	return cosWizardProbeSnapshot(st) != st.probeInputs
}

// cosWizardDiscoverBody 连接测试/重新发现请求体（DiscoverFieldsIn 同构）。
func cosWizardDiscoverBody(st *cosSourceWizardState) map[string]any {
	if st == nil {
		return map[string]any{}
	}
	obj := strings.TrimSpace(st.objType)
	if obj == "" {
		obj = "customer"
	}
	return map[string]any{
		"data_url":    strings.TrimSpace(st.dataURL),
		"token":       st.token,
		"source_path": strings.TrimSpace(st.sourcePath),
		"object_type": obj,
		"base_url":    cosDefaultBaseURL(),
		"id_field":    strings.TrimSpace(st.idField),
	}
}

// cosWizardRowsFromSuggest 按发现结果预填映射行：target=建议的标准字段；meaning 取
// 平台词典的业务含义；单位留空（数值字段在保存前由校验强制补）。
func cosWizardRowsFromSuggest(res *cosDiscoverFieldsResp) []cosMappingRow {
	if res == nil || len(res.SuggestedMap) == 0 {
		return nil
	}
	keys := make([]string, 0, len(res.SuggestedMap))
	for k := range res.SuggestedMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rows := make([]cosMappingRow, 0, len(keys))
	for _, src := range keys {
		target := strings.TrimSpace(res.SuggestedMap[src])
		meaning := ""
		if def, ok := cosStdFieldDefs[target]; ok && def.Label != "" {
			meaning = def.Label
		}
		rows = append(rows, cosMappingRow{Source: src, Target: target, Meaning: meaning})
	}
	return rows
}

// cosWizardMappingConfig 按映射行组出注册用的 config（objects 富声明 + 只读声明）。
// 行校验与「映射与权限」页同尺（cosMappingBuildFieldMap）：空行跳过、成对必填、
// 重复报错、数值标准字段必填单位、至少一行。
func cosWizardMappingConfig(objType, sourcePath, idField string, rows []cosMappingRow) (map[string]any, error) {
	objType = strings.TrimSpace(objType)
	if objType == "" {
		objType = "order"
	}
	sourcePath = strings.TrimSpace(sourcePath)
	ok := false
	for _, t := range cosMappingObjectTypes {
		if t == objType {
			ok = true
			break
		}
	}
	if !ok {
		labels := make([]string, 0, len(cosMappingObjectTypes))
		for _, t := range cosMappingObjectTypes {
			labels = append(labels, cosHumanObjectTypeLabel(t))
		}
		return nil, fmt.Errorf("对象类型只能选择：%s", strings.Join(labels, "、"))
	}
	idField = strings.TrimSpace(idField)
	if idField == "" {
		idField = "id"
	}
	fm, err := cosMappingBuildFieldMap(rows)
	if err != nil {
		return nil, err
	}
	obj := map[string]any{"type": objType, "id_field": idField, "field_map": fm}
	if sourcePath != "" {
		obj["source_path"] = sourcePath
	}
	return map[string]any{
		"objects": []any{obj},
	}, nil
}

// cosWizardRegisterBody 注册请求体（PluginIn 同构）：plugin_type 固定 custom、
// access_mode 固定 read_only（后端只接受 read_only）；secret 非空才带 credential。
func cosWizardRegisterBody(pluginID, name, icon, desc, dataURL, actionsURL, authType, secret string, config map[string]any) map[string]any {
	body := map[string]any{
		"id":          strings.TrimSpace(pluginID),
		"name":        strings.TrimSpace(name),
		"icon":        strings.TrimSpace(icon),
		"description": strings.TrimSpace(desc),
		"data_url":    strings.TrimSpace(dataURL),
		"actions_url": strings.TrimSpace(actionsURL),
		"plugin_type": "custom",
		"config":      config,
		"access_mode": "read_only",
	}
	if strings.TrimSpace(secret) != "" {
		at := strings.TrimSpace(authType)
		if at == "" {
			at = "bearer_token"
		}
		body["credential"] = map[string]any{"auth_type": at, "secret": secret}
	}
	return body
}

// cosWizardProbeSummary 连接测试结果中文摘要。
func cosWizardProbeSummary(res *cosDiscoverFieldsResp) string {
	if res == nil {
		return "连接测试无结果"
	}
	return fmt.Sprintf("连接成功：拉到 %d 行 · 识别 %d 个字段 · 建议映射 %d 个 · 未映射 %d 个",
		res.Rows, len(res.Fields), len(res.SuggestedMap), len(res.Unmapped))
}

// cosWizardIDCheckText 主键唯一性检查中文（唯一/重复/未检查三态）。
func cosWizardIDCheckText(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	idField := cosConfigStr(m["id_field"])
	unique, hasUnique := m["unique"].(bool)
	dupCount := 0
	if v, ok := m["dup_count"].(float64); ok {
		dupCount = int(v)
	}
	checked := 0
	if v, ok := m["checked_rows"].(float64); ok {
		checked = int(v)
	}
	base := ""
	if idField != "" {
		base = "主键 " + cosHumanDataFieldLabel(idField) + " · "
	}
	if checked > 0 {
		base += fmt.Sprintf("抽查 %d 行 · ", checked)
	}
	if hasUnique && unique {
		return base + "未发现重复"
	}
	if hasUnique && !unique {
		return base + fmt.Sprintf("发现 %d 处重复（不唯一意味着对齐会覆盖丢行）", dupCount)
	}
	return base + "未能检查唯一性"
}

// cosWizardPreviewSummary 预览对齐结果中文摘要（空地址如实显示「只注册、不同步」，
// 优先用后端返回的说明避免同义重复）。
func cosWizardPreviewSummary(res *cosPreviewAlignResp) string {
	if res == nil {
		return "预览对齐无结果"
	}
	if !res.WillSync {
		if n := strings.TrimSpace(res.Note); n != "" {
			if s, _ := cosHumanDetailSummary(n); s != "" && s != "详情见技术详情" {
				return s
			}
		}
		return "本次只注册、不同步（数据地址为空，不会去读任何接口）"
	}
	out := fmt.Sprintf("试对齐 %d 行 · 接入方式 %s", res.Rows, cosSourceAccessLabel(res.AccessMode))
	if len(res.SampleRows) > 0 {
		out += fmt.Sprintf(" · 样例 %d 行", len(res.SampleRows))
	}
	return out
}

// cosWizardRegisterNote 注册成功后的中文提示（含审计口径）。
func cosWizardRegisterNote(resp *cosPluginRegisterResp, pluginID string) string {
	if resp == nil {
		return ""
	}
	action := "注册"
	if resp.Action == "updated" {
		action = "更新"
	}
	return fmt.Sprintf("已%s数据源 %s（写审计；凭据只写不读、页面不回显）", action, pluginID)
}

// cosWizardHasContent 是否已填任何内容（取消前确认用：有内容才问，空向导直接关）。
func cosWizardHasContent(st *cosSourceWizardState) bool {
	if st == nil {
		return false
	}
	if st.pluginID != "" || st.name != "" || st.icon != "" || st.desc != "" || st.dataURL != "" ||
		st.actionsURL != "" || st.secret != "" || st.sourcePath != "" || st.idField != "" || st.token != "" {
		return true
	}
	if len(st.mapRows) > 0 || st.probeRes != nil || st.prevRes != nil || st.syncRes != nil {
		return true
	}
	return false
}

// cosWizardAdvance 步骤前进（纯函数，测试靶）：按当前步做本地校验，通过才换步；
// 任何情况下不清空已填内容（前后往返不丢数据）。maxStep 记录到达过的最远步（步骤条用）。
func cosWizardAdvance(st *cosSourceWizardState) (cosWizardStep, error) {
	if st == nil {
		return 0, fmt.Errorf("向导未初始化")
	}
	if st.step > st.maxStep {
		st.maxStep = st.step
	}
	switch st.step {
	case cosWizStepBasics:
		if err := cosWizardValidateBasics(st.pluginID, st.name, st.icon, st.desc, st.dataURL, st.actionsURL, st.authType, st.secret); err != nil {
			return st.step, err
		}
		st.step = cosWizStepProbe
	case cosWizStepProbe:
		if strings.TrimSpace(st.dataURL) != "" && st.probeRes == nil {
			return st.step, fmt.Errorf("请先运行连接测试（或返回上一步把数据地址清空＝只注册、不同步）")
		}
		// 首次进入映射步：按发现结果预填主键与映射行（已有编辑不覆盖）。
		if len(st.mapRows) == 0 && st.probeRes != nil {
			if strings.TrimSpace(st.idField) == "" && st.probeRes.SuggestedIDField != nil {
				st.idField = strings.TrimSpace(*st.probeRes.SuggestedIDField)
			}
			st.mapRows = cosWizardRowsFromSuggest(st.probeRes)
		}
		st.step = cosWizStepMapping
	case cosWizStepMapping:
		if _, err := cosWizardMappingConfig(st.objType, st.sourcePath, st.idField, st.mapRows); err != nil {
			return st.step, fmt.Errorf("字段映射有误：%s", err.Error())
		}
		st.step = cosWizStepRegister
	case cosWizStepRegister:
		if strings.TrimSpace(st.registeredID) == "" {
			return st.step, fmt.Errorf("请先确认保存注册（写入审计）再继续")
		}
		st.step = cosWizStepPreview
	case cosWizStepPreview:
		st.step = cosWizStepSync
	case cosWizStepSync:
		return st.step, nil
	}
	if st.step > st.maxStep {
		st.maxStep = st.step
	}
	return st.step, nil
}

// cosWizardBack 上一步（最低停在基础信息；不清空任何内容）。
func cosWizardBack(st *cosSourceWizardState) cosWizardStep {
	if st == nil {
		return 0
	}
	if st.step > cosWizStepBasics {
		st.step--
	}
	return st.step
}

// ---- 客户端调用（POST app-plugins / discover-fields / preview-align / sync）----

// cosWizardPostError 保留 RFC7807 code 的写口错误（cosRuleProposalError 丢 code；
// 向导需要 INVALID_OBJECT_MAPPING / DISCOVER_FETCH_FAILED / PREVIEW_FETCH_FAILED 等
// code→中文映射，cosHumanErrorText 按 code 取口径、原始 detail 进技术详情）。
func cosWizardPostError(status int, raw []byte) error {
	msg, code := "", ""
	var pe struct {
		Detail any    `json:"detail"`
		Title  string `json:"title"`
		Code   string `json:"code"`
	}
	if json.Unmarshal(raw, &pe) == nil {
		code = strings.TrimSpace(pe.Code)
		switch d := pe.Detail.(type) {
		case string:
			msg = strings.TrimSpace(d)
		case []any:
			parts := make([]string, 0, len(d))
			for _, it := range d {
				switch x := it.(type) {
				case string:
					if s := strings.TrimSpace(x); s != "" {
						parts = append(parts, s)
					}
				case map[string]any:
					if s, _ := x["msg"].(string); strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
			}
			msg = strings.Join(parts, "；")
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Title)
		}
		if code != "" && msg != "" && code != msg {
			msg = code + "：" + msg
		}
	}
	if msg == "" {
		msg = fmt.Sprintf("操作失败（HTTP %d）", status)
	}
	return cosErrf(status, "%s", msg)
}

// cosWizardPostJSONFor 向导专用 POST（与 cosPluginPostJSONFor 同构，只换错误构造：
// 保留 code 供中文映射）。
func (c *cosClient) cosWizardPostJSONFor(tenant, path string, body any, out any, timeout time.Duration) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	req, err := http.NewRequest("POST", strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.hc
	if timeout > 0 {
		hc = &http.Client{Timeout: timeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 400 {
		return cosWizardPostError(resp.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *cosClient) cosPluginRegisterFor(tenant string, body map[string]any) (*cosPluginRegisterResp, error) {
	var out cosPluginRegisterResp
	if err := c.cosWizardPostJSONFor(tenant, "/app-plugins", body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosWizardSyncResultsFor 同步后的只读回读：最近批次 + 对象同步状态。
func (c *cosClient) cosWizardSyncResultsFor(tenant, pluginID string) (*cosDataBatchesResp, *cosDataSyncState, error) {
	var batches *cosDataBatchesResp
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins/"+url.PathEscape(pluginID)+"/batches?limit=5")
	if err != nil {
		return nil, nil, err
	}
	if v, derr := cosDecodeSource[cosDataBatchesResp](b); derr != nil {
		return nil, nil, derr
	} else {
		batches = &v
	}
	var syncState *cosDataSyncState
	b, err = c.cosTenantGetBytesFor(tenant, "/app-plugins/"+url.PathEscape(pluginID)+"/sync-state")
	if err != nil {
		return batches, nil, err
	}
	if v, derr := cosDecodeSource[cosDataSyncState](b); derr != nil {
		return batches, nil, derr
	} else {
		syncState = &v
	}
	return batches, syncState, nil
}

// ---- 动作 ----

// cosWizardOpen 数据源页「＋添加数据源」：全新向导（基础信息空表单）。
func (a *App) cosWizardOpen(s *cosPanel) {
	st := cosWizardGetState()
	*st = cosSourceWizardState{open: true, step: cosWizStepBasics, authType: "bearer_token", objType: "customer"}
}

// cosWizardOpenForApp 应用市场「创建/关联数据源」：预填 app_id/名称/数据地址到向导
// （只预填，不自动保存；保存走同一条 POST /app-plugins upsert 幂等路径）。
func (a *App) cosWizardOpenForApp(s *cosPanel, appID, name, dataURL string) {
	st := cosWizardGetState()
	*st = cosSourceWizardState{
		open: true, step: cosWizStepBasics, fromAppID: strings.TrimSpace(appID),
		pluginID: strings.TrimSpace(appID), name: strings.TrimSpace(name), dataURL: strings.TrimSpace(dataURL),
		authType: "bearer_token", objType: "customer",
	}
}

// cosWizardNext 下一步（校验失败中文提示留在当前步；不清数据）。
func (a *App) cosWizardNext(s *cosPanel) {
	st := cosWizardGetState()
	st.mapErr, st.regErr, st.probeErr, st.prevErr, st.syncErr = "", "", "", "", ""
	if _, err := cosWizardAdvance(st); err != nil {
		switch st.step {
		case cosWizStepBasics:
			st.regErr = err.Error()
		case cosWizStepProbe:
			st.probeErr = err.Error()
		case cosWizStepMapping:
			st.mapErr = err.Error()
		case cosWizStepRegister:
			st.regErr = err.Error()
		}
	}
}

// cosWizardProbe 连接测试：POST discover-fields（不需要已注册插件；只读不落库）。
func (a *App) cosWizardProbe(s *cosPanel) {
	st := cosWizardGetState()
	if st.probeBusy != "" {
		return
	}
	if strings.TrimSpace(st.dataURL) == "" {
		return
	}
	st.probeErr, st.probeRes, st.mapErr = "", nil, ""
	body := cosWizardDiscoverBody(st)
	cur, _ := cosConsoleDrillTenant(s)
	st.probeBusy = "probe"
	go func() {
		res, err := s.client.cosPluginDiscoverFieldsFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.probeBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.probeBusy = ""
			if err != nil {
				st.probeRes = nil
				st.probeErr = cosHumanSourceActionErr("连接测试失败", err.Error())
				return
			}
			st.probeRes = res
			st.probeErr = ""
			st.probeInputs = cosWizardProbeSnapshot(st)
		})
	}()
}

// cosWizardRedoDiscover 映射步「按所选对象类型/主键重新发现」：重跑 discover-fields；
// 成功后只在映射行仍为空时预填建议（不覆盖用户已改的行）。
func (a *App) cosWizardRedoDiscover(s *cosPanel) {
	st := cosWizardGetState()
	if st.probeBusy != "" {
		return
	}
	st.probeErr, st.mapErr = "", ""
	body := cosWizardDiscoverBody(st)
	cur, _ := cosConsoleDrillTenant(s)
	hadRows := len(st.mapRows) > 0
	st.probeBusy = "probe"
	go func() {
		res, err := s.client.cosPluginDiscoverFieldsFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.probeBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.probeBusy = ""
			if err != nil {
				st.probeErr = cosHumanSourceActionErr("字段发现失败", err.Error())
				return
			}
			st.probeRes = res
			st.probeErr = ""
			st.probeInputs = cosWizardProbeSnapshot(st)
			if !hadRows && len(st.mapRows) == 0 {
				if strings.TrimSpace(st.idField) == "" && res.SuggestedIDField != nil {
					st.idField = strings.TrimSpace(*res.SuggestedIDField)
				}
				st.mapRows = cosWizardRowsFromSuggest(res)
			}
		})
	}()
}

// cosWizardRegister 保存注册：本地再校验一次映射（防半途改动），POST /app-plugins。
func (a *App) cosWizardRegister(s *cosPanel) {
	st := cosWizardGetState()
	if st.regBusy != "" {
		return
	}
	st.regErr, st.regNote = "", ""
	if err := cosWizardValidateBasics(st.pluginID, st.name, st.icon, st.desc, st.dataURL, st.actionsURL, st.authType, st.secret); err != nil {
		st.regErr = "保存注册失败：" + err.Error()
		st.regConfirm = false
		return
	}
	config, err := cosWizardMappingConfig(st.objType, st.sourcePath, st.idField, st.mapRows)
	if err != nil {
		st.regErr = "保存注册失败：" + err.Error()
		st.regConfirm = false
		return
	}
	body := cosWizardRegisterBody(st.pluginID, st.name, st.icon, st.desc, st.dataURL, st.actionsURL, st.authType, st.secret, config)
	cur, _ := cosConsoleDrillTenant(s)
	pid := strings.TrimSpace(st.pluginID)
	st.regBusy = "register"
	go func() {
		resp, err := s.client.cosPluginRegisterFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.regBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.regBusy = ""
			if err != nil {
				st.regErr = cosHumanSourceActionErr("保存注册失败", err.Error())
				st.regConfirm = false
				return
			}
			st.regErr = ""
			st.regNote = cosWizardRegisterNote(resp, pid)
			if resp != nil && strings.TrimSpace(resp.ID) != "" {
				st.registeredID = strings.TrimSpace(resp.ID)
			} else {
				st.registeredID = pid
			}
			st.regConfirm = false
		})
	}()
}

// cosWizardPreview 预览对齐：POST /{id}/preview-align（只读真读，不落库）。
func (a *App) cosWizardPreview(s *cosPanel) {
	st := cosWizardGetState()
	if st.prevBusy != "" {
		return
	}
	pid := strings.TrimSpace(st.registeredID)
	if pid == "" {
		st.prevErr = "请先保存注册再预览对齐"
		return
	}
	st.prevErr, st.prevRes = "", nil
	body := map[string]any{
		"data_url":    strings.TrimSpace(st.dataURL),
		"token":       st.token,
		"source_url":  cosDefaultBaseURL(),
		"source_path": strings.TrimSpace(st.sourcePath),
	}
	cur, _ := cosConsoleDrillTenant(s)
	st.prevBusy = "preview"
	go func() {
		res, err := s.client.cosPluginPreviewAlignFor(cur, pid, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.prevBusy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.prevBusy = ""
			st.prevRan = true
			if err != nil {
				st.prevRes = nil
				st.prevErr = cosHumanSourceActionErr("预览对齐失败", err.Error())
				return
			}
			st.prevRes = res
			st.prevErr = ""
		})
	}()
}

// cosWizardSync 手动同步：POST /{id}/sync（写本地快照/批次；不写源端），成功后回读批次。
func (a *App) cosWizardSync(s *cosPanel) {
	st := cosWizardGetState()
	if st.syncBusy != "" {
		return
	}
	pid := strings.TrimSpace(st.registeredID)
	if pid == "" {
		st.syncErr = "请先保存注册再同步"
		return
	}
	st.syncErr, st.syncNote, st.syncConfirm = "", "", false
	cur, _ := cosConsoleDrillTenant(s)
	st.syncBusy = "sync"
	go func() {
		resp, err := s.client.cosPluginSyncFor(cur, pid)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.syncBusy = "" })
			return
		}
		if err != nil {
			a.cosMutateState(s, func() {
				st.syncBusy = ""
				st.syncRan = true
				st.syncErr = cosHumanSourceActionErr("手动同步失败", err.Error())
			})
			return
		}
		batches, ss, berr := s.client.cosWizardSyncResultsFor(cur, pid)
		a.cosMutateState(s, func() {
			st.syncBusy = ""
			st.syncRan = true
			st.syncRes = resp
			st.syncNote = cosSourceSyncSummary(resp)
			if berr != nil {
				st.batches, st.syncState = nil, nil
			} else {
				st.batches, st.syncState = batches, ss
			}
		})
	}()
}

// cosWizardFinish 完成：清空向导并刷新数据源页（新插件出现在列表里）。
func (a *App) cosWizardFinish(s *cosPanel) {
	st := cosWizardGetState()
	cosWizardReset(st)
	a.cossourcesFetch(s)
}

// ---- 视图 ----

func (a *App) cosSourceWizardView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	title := "新建数据源向导"
	if st.fromAppID != "" {
		title = "创建/关联数据源 · 应用 " + st.fromAppID
	}
	ui.Column(c.Key("cos-wizard")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Primary.Alpha(0.55)).Background(p.Background).Children(func() {
		// 标题 + 取消
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Button(c, "取消").Key(s.key("wiz-cancel")).Shrink(0).OnClick(func() {
				if cosWizardHasContent(st) {
					st.cancelConfirm = true
				} else {
					cosWizardReset(st)
				}
			})
		})
		// 步骤条
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(4).Margin(4, 0, 0, 0).Children(func() {
			for i := cosWizardStep(0); i <= cosWizStepSync; i++ {
				active := st.step == i
				done := st.maxStep > i
				label := fmt.Sprintf("%d · %s", int(i)+1, cosWizardStepLabel(i))
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				} else if done {
					ink = cosIndGreen(p)
				}
				ui.Text(c, label).FontSize(textXs).TextColor(ink).
					Padding(2, 7).Radius(999).Background(func() ui.Color {
					if active {
						return p.Primary.Alpha(0.10)
					}
					return ui.Color{}
				}()).Shrink(0)
			}
		})
		// 取消确认（有内容才问；确认=丢弃全部已填内容）
		if st.cancelConfirm {
			ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "确认取消？已填内容不会保存，取消后需要重新填写。").FontSize(textXs).
					TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "继续编辑").Key(s.key("wiz-cancel-back")).Shrink(0).OnClick(func() { st.cancelConfirm = false })
				ui.Button(c, "确认取消").Key(s.key("wiz-cancel-ok")).Shrink(0).OnClick(func() {
					cosWizardReset(st)
				})
			})
		}
		// 步骤内容
		switch st.step {
		case cosWizStepBasics:
			a.cosWizardBasicsView(c, s, p, st)
		case cosWizStepProbe:
			a.cosWizardProbeView(c, s, p, st)
		case cosWizStepMapping:
			a.cosWizardMappingView(c, s, p, st)
		case cosWizStepRegister:
			a.cosWizardRegisterView(c, s, p, st)
		case cosWizStepPreview:
			a.cosWizardPreviewView(c, s, p, st)
		case cosWizStepSync:
			a.cosWizardSyncView(c, s, p, st)
		}
		// 底部导航：上一步 / 下一步（最后一步=完成）
		ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Button(c, "上一步").Key(s.key("wiz-back")).Shrink(0).Disabled(st.step == cosWizStepBasics || st.regBusy != "" || st.probeBusy != "" || st.prevBusy != "" || st.syncBusy != "").
				OnClick(func() {
					cosWizardBack(st)
					st.mapErr, st.regErr, st.probeErr, st.prevErr, st.syncErr = "", "", "", "", ""
					st.cancelConfirm = false
				})
			ui.Box(c).Grow(1)
			if st.step == cosWizStepSync {
				ui.Button(c, "完成").Key(s.key("wiz-finish")).Shrink(0).OnClick(func() { a.cosWizardFinish(s) })
			} else {
				ui.Button(c, "下一步").Key(s.key("wiz-next")).Shrink(0).
					Disabled(st.regBusy != "" || st.probeBusy != "" || st.prevBusy != "" || st.syncBusy != "").
					OnClick(func() { a.cosWizardNext(s) })
			}
		})
	})
}

func (a *App) cosWizardBasicsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	ui.Text(c, "数据源是「应用从哪取数」的登记：填标识与数据接口地址；凭据只写不读（保存后页面不回显）。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("wiz-b-id")), &st.pluginID).Width(150).Placeholder("数据源标识（小写字母/数字/连字符）")
		ui.TextInput(c.Key(s.key("wiz-b-name")), &st.name).Grow(1).MinWidth(0).Placeholder("名称（必填，≤60 字）")
		ui.TextInput(c.Key(s.key("wiz-b-icon")), &st.icon).Width(50).Placeholder("图标")
	})
	ui.TextInput(c.Key(s.key("wiz-b-desc")), &st.desc).FillWidth().Margin(6, 0, 0, 0).Placeholder("描述（≤200 字）")
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("wiz-b-dataurl")), &st.dataURL).Grow(1).MinWidth(0).Placeholder("数据接口地址（返回 JSON 列表；站内可填相对路径；留空=只注册不同步）")
		ui.TextInput(c.Key(s.key("wiz-b-actionsurl")), &st.actionsURL).Grow(1).MinWidth(0).Placeholder("操作接口地址（可空）")
	})
	authLabel := func(v string) string {
		if v == "basic" {
			return "用户名密码认证"
		}
		return "令牌认证"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.PopoverMenuButton(c, authLabel(st.authType), func(m *ui.Menu) {
			for _, at := range []string{"bearer_token", "basic"} {
				if m.Item(authLabel(at)).Checked(st.authType == at).Chosen() {
					st.authType = at
				}
			}
		})
		ui.TextInput(c.Key(s.key("wiz-b-secret")), &st.secret).Grow(1).MinWidth(0).Placeholder("访问凭据（可选；只写不读，留空=匿名访问）")
	})
	if strings.TrimSpace(st.dataURL) == "" {
		ui.Text(c, "数据地址为空：本次将「只注册、不同步」（不会去读任何接口）。").FontSize(textXs).
			TextColor(cvIndAmber(p)).Margin(6, 0, 0, 0).Wrap()
	}
	if st.fromAppID != "" {
		ui.Text(c, "从应用 "+st.fromAppID+" 带入：保存后同名数据源与该应用打通（应用保存时也会同步这份映射）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	}
	if st.regErr != "" {
		cosErrLine(c, p, st.regErr)
	}
}

func (a *App) cosWizardProbeView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	ui.Text(c, "连接测试：真拉一次数据接口（只读，不落库），确认地址与凭据能连通、接口返回 JSON 列表。地址为空可跳过本步。").FontSize(textXs).
		TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	if strings.TrimSpace(st.dataURL) == "" {
		ui.Text(c, "数据地址为空：本次「只注册、不同步」，跳过连接测试直接下一步即可。").FontSize(textXs).
			TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.TextInput(c.Key(s.key("wiz-p-path")), &st.sourcePath).Grow(1).MinWidth(0).Placeholder("数据路径（点分隔，可空）")
		ui.PopoverMenuButton(c, "对象类型："+cosHumanObjectTypeLabel(st.objType), func(m *ui.Menu) {
			for _, t := range cosMappingObjectTypes {
				if m.Item(cosHumanObjectTypeLabel(t)).Checked(st.objType == t).Chosen() {
					st.objType = t
				}
			}
		})
		ui.TextInput(c.Key(s.key("wiz-p-idfield")), &st.idField).Width(130).Placeholder("主键字段（可空）")
		ui.TextInput(c.Key(s.key("wiz-p-token")), &st.token).Width(150).Placeholder("访问凭证（可空）")
	})
	if st.probeBusy == "probe" {
		ui.Text(c, "连接测试中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
	} else {
		ui.Button(c, "开始连接测试").Key(s.key("wiz-probe-run")).Shrink(0).Margin(6, 0, 0, 0).OnClick(func() {
			a.cosWizardProbe(s)
		})
	}
	if st.probeErr != "" {
		cosErrLine(c, p, st.probeErr)
	}
	if st.probeRes != nil {
		r := st.probeRes
		if cosWizardProbeStale(st) {
			ui.Text(c, "输入已修改：上面的结果对应修改前的参数，请重新测试。").FontSize(textXs).
				TextColor(cvIndAmber(p)).Margin(6, 0, 0, 0).Wrap()
		}
		ui.Text(c, cosWizardProbeSummary(r)).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
		if idText := cosWizardIDCheckText(r.IDCheck); idText != "" {
			ink := p.MutedForeground
			if strings.Contains(idText, "重复") {
				ink = cvIndAmber(p)
			}
			ui.Text(c, "主键检查："+idText).FontSize(textXs).TextColor(ink).Margin(2, 0, 0, 0).Wrap()
		}
		if n := strings.TrimSpace(r.Note); n != "" {
			if sum, _ := cosHumanDetailSummary(n); sum != "" && sum != "详情见技术详情" {
				ui.Text(c, "说明："+sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
		if len(r.Fields) > 0 {
			ui.Text(c, fmt.Sprintf("识别到的字段：%s", cosWizardFieldList(r))).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if len(r.Unmapped) > 0 {
			ui.Text(c, "未映射字段："+strings.Join(r.Unmapped, "、")).FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
}

// cosWizardFieldList 识别字段+建议目标+置信度的单行列表（截断防爆炸）。
func cosWizardFieldList(r *cosDiscoverFieldsResp) string {
	parts := make([]string, 0, len(r.Fields))
	for _, f := range r.Fields {
		line := cosHumanDataFieldLabel(f.Name)
		if f.Suggested != "" {
			line += "→" + cosHumanDataFieldLabel(f.Suggested)
		}
		parts = append(parts, line)
		if len(parts) >= 12 {
			parts = append(parts, "…")
			break
		}
	}
	return strings.Join(parts, "；")
}

func (a *App) cosWizardMappingView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	ui.Text(c, "字段映射：机器猜映射、人来确认语义。映射行按连接测试的建议预填；target 只从该对象类型的标准字段词典里选（数值字段必须填单位）。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.PopoverMenuButton(c, "对象类型："+cosHumanObjectTypeLabel(st.objType), func(m *ui.Menu) {
			for _, t := range cosMappingObjectTypes {
				if m.Item(cosHumanObjectTypeLabel(t)).Checked(st.objType == t).Chosen() {
					st.objType = t
				}
			}
		})
		ui.TextInput(c.Key(s.key("wiz-m-idfield")), &st.idField).Width(150).Placeholder("主键字段（业务唯一标识）")
		if st.probeBusy == "probe" {
			ui.Text(c, "发现中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		} else {
			ui.Button(c, "按所选类型重新发现").Key(s.key("wiz-m-rediscover")).Shrink(0).OnClick(func() {
				a.cosWizardRedoDiscover(s)
			})
		}
	})
	if len(st.mapRows) == 0 {
		ui.Text(c, "还没有字段映射行（无建议时请手动加行）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
	for i := range st.mapRows {
		ii := i
		row := &st.mapRows[ii]
		ui.Column(c.Key(fmt.Sprintf("wiz-map-row-%d", ii))).FillWidth().Padding(7).Margin(4, 0, 5, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.TextInput(c.Key(s.key(fmt.Sprintf("wiz-map-src-%d", ii))), &row.Source).Grow(1).MinWidth(0).Placeholder("客户字段（源）")
				ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.TextInput(c.Key(s.key(fmt.Sprintf("wiz-map-dst-%d", ii))), &row.Target).Grow(1).MinWidth(0).Placeholder("平台标准字段")
				ui.PopoverMenuButton(c, "▾", func(m *ui.Menu) {
					fields := cosStdFieldsByType[st.objType]
					if len(fields) == 0 {
						m.Item("（该对象类型暂无标准字段词典，请手输）").Disabled(true)
						return
					}
					for _, f := range fields {
						def := cosStdFieldDefs[f]
						label := f
						if def.Label != "" && def.Label != f {
							label += " · " + def.Label
						}
						if cosNumericStdField(f) {
							label += "（数值·需单位）"
						}
						usedElsewhere := false
						for j := range st.mapRows {
							if j != ii && st.mapRows[j].Target == f {
								usedElsewhere = true
								break
							}
						}
						if m.Item(label).Disabled(usedElsewhere).Chosen() {
							row.Target = f
							if row.Meaning == "" && def.Label != "" {
								row.Meaning = def.Label
							}
						}
					}
				})
				ui.TextInput(c.Key(s.key(fmt.Sprintf("wiz-map-mean-%d", ii))), &row.Meaning).Grow(1).MinWidth(0).Placeholder("含义")
				ui.TextInput(c.Key(s.key(fmt.Sprintf("wiz-map-unit-%d", ii))), &row.Unit).Width(90).Placeholder("单位")
				ui.Button(c, "删").Key(s.key(fmt.Sprintf("wiz-map-del-%d", ii))).Shrink(0).OnClick(func() {
					st.mapRows = append(st.mapRows[:ii], st.mapRows[ii+1:]...)
				})
			})
		})
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Button(c, "＋加一行映射").Key(s.key("wiz-map-add")).Shrink(0).OnClick(func() {
			st.mapRows = append(st.mapRows, cosMappingRow{})
		})
	})
	if st.probeErr != "" {
		cosErrLine(c, p, st.probeErr)
	}
	if st.mapErr != "" {
		cosErrLine(c, p, st.mapErr)
	}
	if st.probeRes != nil && cosWizardProbeStale(st) {
		ui.Text(c, "提示：连接测试结果对应修改前的参数；如需按当前对象类型/主键重新建议，点「按所选类型重新发现」。").FontSize(textXs).
			TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
	}
}

func (a *App) cosWizardRegisterView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	cfg, cfgErr := cosWizardMappingConfig(st.objType, st.sourcePath, st.idField, st.mapRows)
	rowCount := 0
	if cfgErr == nil {
		if objs, ok := cfg["objects"].([]any); ok && len(objs) > 0 {
			if m, ok := objs[0].(map[string]any); ok {
				if fm, ok := m["field_map"].(map[string]any); ok {
					rowCount = len(fm)
				}
			}
		}
	}
	ui.Text(c, "确认注册：保存会把数据源登记到本租户并写入审计；凭据加密只写不读（页面不回显）。同名数据源已存在时会更新其配置（见下方提示）。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	ui.Text(c, fmt.Sprintf("标识 %s · 名称 %s · 数据地址 %s · 对象类型 %s · 映射 %d 行 · 接入方式 只读",
		orDash(st.pluginID), orDash(st.name), orDash(st.dataURL), cosHumanObjectTypeLabel(st.objType), rowCount)).
		FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
	if cfgErr != nil {
		cosErrLine(c, p, "保存注册前校验未通过："+cfgErr.Error())
		return
	}
	// 同名数据源已存在：明示保存=覆盖（upsert 幂等；不静默覆盖别人的口径由服务端 config 保护键兜底）。
	if ss := cossourceGetState(); ss != nil && ss.data != nil {
		for _, pl := range ss.data.Plugins {
			if pl.ID == strings.TrimSpace(st.pluginID) {
				ui.Text(c, fmt.Sprintf("同名数据源「%s」已存在：确认保存将覆盖其基础信息与映射（写审计；规则/通知/工作账本等服务端保护配置不会被覆盖）。", pl.ID)).
					FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
				break
			}
		}
	}
	if strings.TrimSpace(st.secret) != "" {
		ui.Text(c, "将写入访问凭据（"+authLabelFor(st.authType)+"；只写不读，保存后不可回显）。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
	}
	if st.regBusy == "register" {
		ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
	} else if st.regConfirm {
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "确认保存注册并写审计？"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).
				TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "取消").Key(s.key("wiz-reg-cancel")).Shrink(0).OnClick(func() { st.regConfirm = false })
			ui.Button(c, "确认保存").Key(s.key("wiz-reg-ok")).Shrink(0).OnClick(func() { a.cosWizardRegister(s) })
		})
	} else {
		ui.Button(c, "保存注册").Key(s.key("wiz-reg-run")).Shrink(0).Margin(6, 0, 0, 0).OnClick(func() {
			st.regConfirm = true
		})
	}
	if st.regNote != "" && st.regErr == "" {
		ui.Text(c, st.regNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
	}
	if st.regErr != "" {
		cosHumanErrorBlock(c, p, "wiz-reg-err", st.regErr)
	}
}

func authLabelFor(v string) string {
	if v == "basic" {
		return "用户名密码认证"
	}
	return "令牌认证"
}

func (a *App) cosWizardPreviewView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	ui.Text(c, "预览对齐：用刚保存的映射只读试对齐一次（不落库、不产生批次），核对行数/样例/主键唯一性。数据地址为空时如实显示「只注册、不同步」。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	if st.regNote != "" {
		ui.Text(c, st.regNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
	}
	if st.prevBusy == "preview" {
		ui.Text(c, "预览中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
	} else {
		ui.Button(c, "运行预览对齐").Key(s.key("wiz-prev-run")).Shrink(0).Margin(6, 0, 0, 0).OnClick(func() {
			a.cosWizardPreview(s)
		})
	}
	if st.prevErr != "" {
		cosHumanErrorBlock(c, p, "wiz-prev-err", st.prevErr)
	}
	if st.prevRes == nil {
		return
	}
	r := st.prevRes
	ui.Text(c, cosWizardPreviewSummary(r)).FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
	if n := strings.TrimSpace(r.Note); n != "" {
		if sum, _ := cosHumanDetailSummary(n); sum != "" && sum != "详情见技术详情" {
			ui.Text(c, "说明："+sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if idText := cosWizardIDCheckText(r.IDCheck); idText != "" {
		ink := p.MutedForeground
		if strings.Contains(idText, "重复") {
			ink = cvIndAmber(p)
		}
		ui.Text(c, "主键检查："+idText).FontSize(textXs).TextColor(ink).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.AlignmentReport) > 0 {
		s := cosHumanMapText(r.AlignmentReport)
		if s == "" || s == "暂无" {
			s = "详见技术详情"
		}
		ui.Text(c, "对齐报告："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(r.SampleRows) > 0 {
		sample := cosHumanSampleInline(r.SampleRows[0])
		if sample == "" {
			sample = "详见技术详情"
		}
		ui.Text(c, fmt.Sprintf("样例行 %d 行：%s", len(r.SampleRows), sample)).FontSize(textXs).
			TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	cosHumanTechFoldWithLabel(c, p, "wiz-prev-raw", "查看技术详情", cosHumanJSON(r))
}

func (a *App) cosWizardSyncView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosSourceWizardState) {
	ui.Text(c, "手动同步：拉取源端写入本地快照/批次（不写源端）。确认后开始；失败可重试。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	if st.syncBusy == "sync" {
		ui.Text(c, "同步中…（可能持续数十秒）").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
	} else if st.syncConfirm {
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "确认手动同步？会拉取源端并更新本地快照/批次（不写源端）。"+cosConsoleDrillConfirmTag(s)).
				FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "取消").Key(s.key("wiz-sync-cancel")).Shrink(0).OnClick(func() { st.syncConfirm = false })
			ui.Button(c, "确认同步").Key(s.key("wiz-sync-ok")).Shrink(0).OnClick(func() { a.cosWizardSync(s) })
		})
	} else {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ui.Button(c, "手动同步").Key(s.key("wiz-sync-run")).Shrink(0).OnClick(func() { st.syncConfirm = true })
			if st.syncRan {
				ui.Text(c, "同步已执行过：可再次同步（幂等）。").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
	}
	if st.syncNote != "" && st.syncErr == "" {
		ui.Text(c, st.syncNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
	}
	if st.syncErr != "" {
		cosHumanErrorBlock(c, p, "wiz-sync-err", st.syncErr)
	}
	if st.syncState != nil {
		ui.Text(c, fmt.Sprintf("对象同步状态 · %d 项 · 最近同步 %s · 最近完整扫描 %s",
			len(st.syncState.Objects), orDash(cosalertsTime(strings.TrimSpace(st.syncState.LastSyncAt))),
			orDash(cosalertsTime(strings.TrimSpace(st.syncState.LastCompleteScanAt))))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		if r := strings.TrimSpace(st.syncState.LastIncompleteReason); r != "" {
			s, _ := cosHumanSourceSummary(r)
			ui.Text(c, "最近一次不完整原因："+s).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if st.batches != nil {
		ui.Text(c, fmt.Sprintf("最近同步批次（共 %d 批，显示最近 %d 批）", st.batches.Count, len(st.batches.Batches))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		if len(st.batches.Batches) == 0 {
			ui.Text(c, "暂无同步批次记录。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		for _, b := range st.batches.Batches {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, strings.TrimSpace(b.ID)+" · "+cosSourceObjectLabel(b.ObjectType)).FontSize(textXs).
					TextColor(p.Foreground).Shrink(0).MaxLines(1)
				ui.Text(c, cosSourceBatchSummary(b)).FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, orDash(cosalertsTime(strings.TrimSpace(b.CreatedAt)))).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			})
			if r := strings.TrimSpace(b.IncompleteReason); r != "" {
				s, _ := cosHumanSourceSummary(r)
				ui.Text(c, "　不完整原因："+s).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
			}
		}
	}
	ui.Text(c, "完成后可点「完成」回数据源页查看该数据源；后续可在数据源页认证探测、修改映射与权限、查看批次。").FontSize(textXs).
		TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
}
