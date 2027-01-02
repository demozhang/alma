package app

// 聊天转任务 M0（2027-01-02）：Web 粘贴/上传聊天记录 → 提取候选（无人车/盛包）
// → 人审 accept/ignore/merge/needs_info → COS 待办。本页不调任何平台写口，
// 只调用 /v1/tenants/{tid}/chat-imports 系列接口（真实契约见计划文档）。
//
// 红线：
//   - 聊天记录 = 不可信输入：只作为候选证据展示，不执行任何指令、不自动写平台；
//   - 所有写动作（导入/提取/接受/修改/合并/忽略）由 owner/ops 显式点击触发，
//     第一次点击展开确认/表单，第二次才发请求；不自动重试、重复点击禁用；
//   - viewer 只读：隐藏导入与全部写按钮，只保留查看；
//   - 界面不展示内部 id（candidate/batch/work_item），只显示可复制的短码。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
)

const (
	cosSecChatImport             = "chat-import"
	cosChatImportMaxChars        = 200000
	cosChatImportMaxFileBytes    = 10 << 20 // 10MB（单文件）
	cosChatImportMaxPackageBytes = 50 << 20 // 50MB（导出包 zip/html 等）
	cosChatImportQueryTimeout    = 30 * time.Second
	cosChatImportWriteTimeout    = 60 * time.Second
	cosChatImportUploadTimeout   = 120 * time.Second
	cosChatImportExtractTL       = 120 * time.Second
)

// ---- 后端契约结构（/v1/tenants/{tid}/chat-imports）----

type cosChatImportBatch struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	Source        string `json:"source"`
	ChatName      string `json:"chat_name"`
	MessageCount  int    `json:"message_count"`
	ParsedCount   int    `json:"parsed_count"`
	UnparsedCount int    `json:"unparsed_count"`
	CreatedAt     string `json:"created_at"`
	// 会议类可选 meta（后端提供就展示，不提供不编）。
	MeetingTitle string   `json:"meeting_title,omitempty"`
	MeetingDate  string   `json:"meeting_date,omitempty"`
	Participants []string `json:"participants,omitempty"`
	Summary      string   `json:"summary,omitempty"`
}

type cosChatImportMessage struct {
	ID         string   `json:"id"`
	Seq        int      `json:"seq"`
	Sender     string   `json:"sender"`
	SentAt     string   `json:"sent_at"`
	Text       string   `json:"text"`
	QuotedText string   `json:"quoted_text,omitempty"`
	Parsed     *bool    `json:"parsed,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
}

type cosChatImportImportResp struct {
	Batch    cosChatImportBatch     `json:"batch"`
	Messages []cosChatImportMessage `json:"messages"`
}

type cosChatImportSuggestedAction struct {
	Kind         string `json:"kind"`
	Label        string `json:"label"`
	TargetAction string `json:"target_action,omitempty"`
}

type cosChatImportEvidence struct {
	MessageID string `json:"message_id"`
	Seq       int    `json:"seq"`
	Sender    string `json:"sender"`
	SentAt    string `json:"sent_at"`
	Quote     string `json:"quote"`
}

type cosChatImportMatchedEntity struct {
	Status string `json:"status"`
	Type   string `json:"type"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}

type cosChatImportCandidate struct {
	ID              string                       `json:"id"`
	BatchID         string                       `json:"batch_id"`
	Domain          string                       `json:"domain"`
	CandidateKind   string                       `json:"candidate_kind,omitempty"`
	TaskType        string                       `json:"task_type"`
	Title           string                       `json:"title"`
	Summary         string                       `json:"summary"`
	Fields          map[string]any               `json:"fields"`
	MissingFields   []string                     `json:"missing_fields"`
	Priority        string                       `json:"priority"`
	Confidence      float64                      `json:"confidence"`
	RiskLevel       string                       `json:"risk_level"`
	SuggestedAction cosChatImportSuggestedAction `json:"suggested_action"`
	Evidence        []cosChatImportEvidence      `json:"evidence"`
	Status          string                       `json:"status"`
	ExtractionMode  string                       `json:"extraction_mode"`
	MergedInto      string                       `json:"merged_into,omitempty"`
	CreatedAt       string                       `json:"created_at"`
	UpdatedAt       string                       `json:"updated_at"`
	// 会议/实体匹配可选字段（后端提供就展示，不提供不编）。
	Segment             string                      `json:"segment,omitempty"`
	Topic               string                      `json:"topic,omitempty"`
	MatchedEntityStatus string                      `json:"matched_entity_status,omitempty"`
	MatchedEntity       *cosChatImportMatchedEntity `json:"matched_entity,omitempty"`
}

type cosChatImportExtractResp struct {
	BatchID        string                   `json:"batch_id"`
	Status         string                   `json:"status"`
	CandidateCount int                      `json:"candidate_count"`
	ExtractionMode string                   `json:"extraction_mode"`
	Candidates     []cosChatImportCandidate `json:"candidates"`
}

type cosChatImportCandidatesResp struct {
	Items []cosChatImportCandidate `json:"items"`
}

// cosChatImportWorkItem 真实任务卡（accept 返回 work_item_id 时若后端附带 work_item 就展示
// 编号/标题/负责人/状态/链接；不附带只显示编号，不编造负责人/状态）。
type cosChatImportWorkItem struct {
	ID          string `json:"id"`
	Number      string `json:"number"`
	Title       string `json:"title"`
	Owner       string `json:"owner"`
	OwnerName   string `json:"owner_name"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Route       string `json:"route"`
	URL         string `json:"url"`
}

type cosChatImportAcceptResp struct {
	Candidate  cosChatImportCandidate `json:"candidate"`
	WorkItemID *string                `json:"work_item_id"`
	WorkItem   *cosChatImportWorkItem `json:"work_item,omitempty"`
	Message    string                 `json:"message"`
}

// cosChatImportInput 导入输入（聊天粘贴 / 上传文件 + 会议可选 meta）。
type cosChatImportInput struct {
	Source       string
	ChatName     string
	RawText      string
	MeetingTitle string
	MeetingDate  string
	Participants []string
}

// ---- 导出包/导出文件（聊天导出工具导出的 zip/html/csv/jsonl 等）----
// 后端适配层契约（与真实 API 对齐前先按此 mock；详见 PR 残留）：
//   POST /export-packages multipart file → {package, sessions:[{id,session_name,message_count,parsed_count,unparsed_count,date_start,date_end}], batch?, messages?}
//   POST /export-packages/{package_id}/sessions/import {session_ids:[...]} → {items:[{session_id,batch,messages}], batch?, messages?}

const (
	cosChatImportExportUploadTimeout = 300 * time.Second
	cosChatImportExportImportTimeout = 300 * time.Second
)

type cosChatImportExportSession struct {
	ID            string `json:"id"`
	SessionName   string `json:"session_name"`
	ChatName      string `json:"chat_name,omitempty"`
	SourceTool    string `json:"source_tool,omitempty"`
	MessageCount  int    `json:"message_count"`
	ParsedCount   int    `json:"parsed_count,omitempty"`
	UnparsedCount int    `json:"unparsed_count,omitempty"`
	DateStart     string `json:"date_start,omitempty"`
	DateEnd       string `json:"date_end,omitempty"`
}

type cosChatImportExportPackage struct {
	ID           string `json:"id"`
	Filename     string `json:"filename"`
	Size         int    `json:"size"`
	SourceTool   string `json:"source_tool"`
	SessionName  string `json:"session_name"`
	DateStart    string `json:"date_start"`
	DateEnd      string `json:"date_end"`
	SessionCount int    `json:"session_count"`
}

type cosChatImportExportUploadResp struct {
	Package  cosChatImportExportPackage   `json:"package"`
	Sessions []cosChatImportExportSession `json:"sessions"`
	Batch    *cosChatImportBatch          `json:"batch"`
	Messages []cosChatImportMessage       `json:"messages"`
}

type cosChatImportExportImportItem struct {
	SessionID string                 `json:"session_id"`
	Batch     cosChatImportBatch     `json:"batch"`
	Messages  []cosChatImportMessage `json:"messages"`
}

type cosChatImportExportImportResp struct {
	Items    []cosChatImportExportImportItem `json:"items"`
	Batch    *cosChatImportBatch             `json:"batch"`
	Messages []cosChatImportMessage          `json:"messages"`
}

func (in cosChatImportInput) metaBody() map[string]any {
	m := map[string]any{"source": in.Source, "chat_name": in.ChatName, "raw_text": in.RawText}
	if strings.TrimSpace(in.MeetingTitle) != "" {
		m["meeting_title"] = strings.TrimSpace(in.MeetingTitle)
	}
	if strings.TrimSpace(in.MeetingDate) != "" {
		m["meeting_date"] = strings.TrimSpace(in.MeetingDate)
	}
	if len(in.Participants) > 0 {
		m["participants"] = in.Participants
	}
	return m
}

// ---- HTTP client（可注入：测试统一起 httptest.Server 当 base）----

func (c *cosClient) cosChatImportURL(tenant, suffix string) string {
	return strings.TrimRight(c.base, "/") + "/v1/tenants/" + url.PathEscape(strings.TrimSpace(tenant)) + "/chat-imports" + suffix
}

func cosChatImportStatusError(status int) string {
	switch {
	case status == 401:
		return "登录已过期，请重新登录"
	case status == 403:
		return "没有权限执行此操作"
	case status == 404:
		return "未找到请求的内容"
	case status == 409:
		return "内容已更新，请重试"
	case status == 413:
		return "内容过大，请精简后再试"
	case status == 422:
		return "请求参数有误，请检查后重试"
	case status == 429:
		return "请求太频繁，请稍后重试"
	case status >= 500:
		return "服务暂时不可用，请稍后重试"
	}
	return "操作失败，请重试"
}

// cosChatImportHTTPError 解析错误体并转中文；状态码保留在 *cosHTTPError 供 401/403/404 分支。
func cosChatImportHTTPError(status int, raw []byte) error {
	msg := ""
	var pe struct {
		Detail  any    `json:"detail"`
		Title   string `json:"title"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &pe) == nil {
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
		case map[string]any:
			if s, _ := d["message"].(string); strings.TrimSpace(s) != "" {
				msg = strings.TrimSpace(s)
			} else if s, _ := d["msg"].(string); strings.TrimSpace(s) != "" {
				msg = strings.TrimSpace(s)
			}
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Message)
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Error)
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Title)
		}
	}
	if msg == "" {
		msg = cosChatImportStatusError(status)
	} else if !cosChatImportHasHan(msg) {
		// 英文/Pydantic 错误走统一中文映射；中文细节保留（含 50MB/CLI 等必要信息）。
		if h := cosHumanErrorText(msg); cosChatImportHasHan(h) {
			msg = h
		} else {
			msg = cosChatImportStatusError(status)
		}
	}
	return &cosHTTPError{Status: status, Msg: msg}
}

func (c *cosClient) cosChatImportRequest(tenant, method, suffix string, body []byte, contentType string, out any, timeout time.Duration) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未登录或没有可用租户")
	}
	if strings.TrimSpace(c.base) == "" {
		return fmt.Errorf("服务地址未配置")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.cosChatImportURL(tenant, suffix), rd)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	hc := c.hc
	if hc == nil {
		hc = &http.Client{}
	}
	if timeout > 0 {
		hc2 := &http.Client{Timeout: timeout}
		if hc.Transport != nil {
			hc2.Transport = hc.Transport
		}
		hc = hc2
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return cosChatImportHTTPError(resp.StatusCode, data)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("服务返回格式有误，请稍后重试")
		}
	}
	return nil
}

func (c *cosClient) cosChatImportJSON(tenant, method, suffix string, body map[string]any, out any, timeout time.Duration) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.cosChatImportRequest(tenant, method, suffix, raw, "application/json", out, timeout)
}

func (c *cosClient) cosChatImportCreate(tenant string, in cosChatImportInput) (*cosChatImportImportResp, error) {
	var out cosChatImportImportResp
	if err := c.cosChatImportJSON(tenant, http.MethodPost, "", in.metaBody(), &out, cosChatImportWriteTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportUpload(tenant string, in cosChatImportInput, filename string, data []byte) (*cosChatImportImportResp, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("source", in.Source); err != nil {
		return nil, err
	}
	if err := mw.WriteField("chat_name", in.ChatName); err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(in.MeetingTitle); v != "" {
		if err := mw.WriteField("meeting_title", v); err != nil {
			return nil, err
		}
	}
	if v := strings.TrimSpace(in.MeetingDate); v != "" {
		if err := mw.WriteField("meeting_date", v); err != nil {
			return nil, err
		}
	}
	if len(in.Participants) > 0 {
		if err := mw.WriteField("participants", strings.Join(in.Participants, ",")); err != nil {
			return nil, err
		}
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	var out cosChatImportImportResp
	if err := c.cosChatImportRequest(tenant, http.MethodPost, "/upload", buf.Bytes(), mw.FormDataContentType(), &out, cosChatImportUploadTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportUploadPackage(tenant, filename string, data []byte) (*cosChatImportExportUploadResp, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	var out cosChatImportExportUploadResp
	if err := c.cosChatImportRequest(tenant, http.MethodPost, "/export-packages", buf.Bytes(), mw.FormDataContentType(), &out, cosChatImportExportUploadTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportImportExportSessions(tenant, packageID string, sessionIDs []string) (*cosChatImportExportImportResp, error) {
	body := map[string]any{"session_ids": sessionIDs}
	suffix := "/export-packages/" + url.PathEscape(strings.TrimSpace(packageID)) + "/sessions/import"
	var out cosChatImportExportImportResp
	if err := c.cosChatImportJSON(tenant, http.MethodPost, suffix, body, &out, cosChatImportExportImportTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportExtract(tenant, batchID, domain string) (*cosChatImportExtractResp, error) {
	if strings.TrimSpace(domain) == "" {
		domain = "auto"
	}
	body := map[string]any{"domain": domain}
	suffix := "/" + url.PathEscape(strings.TrimSpace(batchID)) + "/extract"
	var out cosChatImportExtractResp
	if err := c.cosChatImportJSON(tenant, http.MethodPost, suffix, body, &out, cosChatImportExtractTL); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportCandidates(tenant, batchID, status, domain string) ([]cosChatImportCandidate, error) {
	q := url.Values{}
	if strings.TrimSpace(batchID) != "" {
		q.Set("batch_id", strings.TrimSpace(batchID))
	}
	if strings.TrimSpace(status) != "" {
		q.Set("status", strings.TrimSpace(status))
	}
	if strings.TrimSpace(domain) != "" {
		q.Set("domain", strings.TrimSpace(domain))
	}
	suffix := "/candidates"
	if enc := q.Encode(); enc != "" {
		suffix += "?" + enc
	}
	var out cosChatImportCandidatesResp
	if err := c.cosChatImportRequest(tenant, http.MethodGet, suffix, nil, "", &out, cosChatImportQueryTimeout); err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []cosChatImportCandidate{}
	}
	return out.Items, nil
}

func (c *cosClient) cosChatImportPatchCandidate(tenant, id string, body map[string]any) (*cosChatImportCandidate, error) {
	var out cosChatImportCandidate
	suffix := "/candidates/" + url.PathEscape(strings.TrimSpace(id))
	if err := c.cosChatImportJSON(tenant, http.MethodPatch, suffix, body, &out, cosChatImportWriteTimeout); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.ID) == "" {
		out.ID = strings.TrimSpace(id)
	}
	return &out, nil
}

func (c *cosClient) cosChatImportAccept(tenant, id string, fields map[string]any) (*cosChatImportAcceptResp, error) {
	body := map[string]any{}
	if len(fields) > 0 {
		body["fields"] = fields
	}
	var out cosChatImportAcceptResp
	suffix := "/candidates/" + url.PathEscape(strings.TrimSpace(id)) + "/accept"
	if err := c.cosChatImportJSON(tenant, http.MethodPost, suffix, body, &out, cosChatImportWriteTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 页面状态 ----

type cosChatImportFile struct {
	Name string
	Size int
	Data []byte
	Text string // 文本类文件的前缀原文（仅用于预览，可选）
}

type cosChatImportEditField struct {
	Key   string
	Label string
	Value string
}

type cosChatImportMsgEdit struct {
	Sender string
	SentAt string
	Text   string
}

type cosChatImportState struct {
	tenant string

	source   string // wechat | wecom | feishu | meeting_minutes | meeting_transcript | manual
	chatName string
	rawText  string
	file     *cosChatImportFile
	// 会议类可选简单输入（M0 不做录音/ASR）。
	meetingTitle        string
	meetingDate         string
	meetingParticipants string

	// 导出包/导出文件（zip/html/csv/jsonl 等）导入状态。
	flowKind    string // "" 粘贴/单文件 | package
	pkgFile     *cosChatImportFile
	pkg         *cosChatImportExportPackage
	pkgSessions []cosChatImportExportSession
	pkgSelected map[string]bool

	helpOpen bool
	busy     bool // 导入+提取 / 重试提取 进行中

	// 解析预览本地修正（发送人/时间/文本/忽略；M0 无消息写口，本地生效 + 记反馈）。
	msgEdits      map[string]cosChatImportMsgEdit
	msgIgnored    map[string]bool
	msgEditKey    string
	msgEditSender string
	msgEditTime   string
	msgEditText   string
	msgEditErr    string

	stepImport   string // "" | run | ok | err
	stepParse    string // "" | ok | warn
	stepList     string // 导出包：列出会话 "" | ok | err
	stepPick     string // 导出包：选定会话 "" | run | ok | err
	stepExtract  string // "" | run | ok | err
	err          string
	extractErr   string
	extractQueue []string // 待提取批次队列（失败时保留剩余，供手动重试）

	batch          *cosChatImportBatch
	messages       []cosChatImportMessage
	previewOpen    bool
	previewTab     string // messages | raw | batch
	previewMsgID   string
	previewMsgSeq  int
	extractionMode string

	loaded              bool
	triedLoad           bool // 自动 ensure 只触发一次（失败后等用户点刷新/重试，不每帧重发）
	loadingCandidates   bool
	candidates          []cosChatImportCandidate
	candidatesErr       string
	candidatesForbidden bool
	notFound            bool

	filterStatus string // "" all | pending | needs_info | accepted | ignored
	filterDomain string // "" all | uvd | shengbao
	filterKind   string // "" all | task | decision | question | risk

	expanded map[string]bool

	panelID      string
	panelKind    string // accept | edit | merge | ignore
	panelErr     string
	editFields   []cosChatImportEditField
	editNote     string
	editKind     string
	editTaskType string
	editReasons  map[string]bool
	mergeInto    string
	ignoreNote   string
	ignoreReason string

	actBusy      map[string]bool
	receipts     map[string]string
	receiptTones map[string]string
	receiptNotes map[string]string
	// 接受后的真实任务卡/待生成状态（仅本会话已知，重新拉列表不编造）。
	workItems     map[string]cosChatImportWorkItem
	genState      map[string]string // generated | pending
	feedbackCount int
	copyNote      string
}

var cosChatImportSt *cosChatImportState

func cosChatImportGet() *cosChatImportState {
	if cosChatImportSt == nil {
		cosChatImportSt = &cosChatImportState{source: "wechat", previewTab: "messages"}
	}
	st := cosChatImportSt
	if st.source == "" {
		st.source = "wechat"
	}
	if st.previewTab == "" {
		st.previewTab = "messages"
	}
	if st.expanded == nil {
		st.expanded = map[string]bool{}
	}
	if st.actBusy == nil {
		st.actBusy = map[string]bool{}
	}
	if st.receipts == nil {
		st.receipts = map[string]string{}
	}
	if st.receiptTones == nil {
		st.receiptTones = map[string]string{}
	}
	if st.receiptNotes == nil {
		st.receiptNotes = map[string]string{}
	}
	if st.msgEdits == nil {
		st.msgEdits = map[string]cosChatImportMsgEdit{}
	}
	if st.msgIgnored == nil {
		st.msgIgnored = map[string]bool{}
	}
	if st.workItems == nil {
		st.workItems = map[string]cosChatImportWorkItem{}
	}
	if st.genState == nil {
		st.genState = map[string]string{}
	}
	if st.editReasons == nil {
		st.editReasons = map[string]bool{}
	}
	if st.pkgSelected == nil {
		st.pkgSelected = map[string]bool{}
	}
	return st
}

func cosChatImportResetState(st *cosChatImportState) {
	if st == nil {
		return
	}
	*st = cosChatImportState{
		source: "wechat", previewTab: "messages",
		expanded: map[string]bool{}, actBusy: map[string]bool{},
		receipts: map[string]string{}, receiptTones: map[string]string{}, receiptNotes: map[string]string{},
		msgEdits: map[string]cosChatImportMsgEdit{}, msgIgnored: map[string]bool{},
		workItems: map[string]cosChatImportWorkItem{}, genState: map[string]string{},
		editReasons: map[string]bool{}, pkgSelected: map[string]bool{},
	}
}

// cosChatImportSyncTenant 换租户重置页面状态（界面状态不跨租户串）。
func cosChatImportSyncTenant(st *cosChatImportState, s *cosPanel) {
	if st == nil {
		return
	}
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	if st.tenant == cur {
		return
	}
	cosChatImportResetState(st)
	st.tenant = cur
}

func cosChatImportCanWrite(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	if cosConsoleMode(s) {
		return false
	}
	return cosRoleCanWriteCard(s)
}

// cosChatImportNavVisible 侧栏入口可见性：按租户能力裁剪（缺省可见；chat_imports=false 时隐藏）。
func cosChatImportNavVisible(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	if cosConsoleMode(s) {
		return false
	}
	curT, _ := s.client.tenantInfo()
	if strings.TrimSpace(curT) == "" {
		return false
	}
	return !cosNavEntryHiddenFor(s, curT, cosSecChatImport)
}

// ---- 纯函数：校验 / 格式化 / 筛选 ----

func cosChatImportFileExtAllowed(name string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".txt", ".csv", ".json", ".docx", ".xlsx", ".md":
		return true
	}
	return false
}

func cosChatImportValidateFile(name string, size int) error {
	if !cosChatImportFileExtAllowed(name) {
		return fmt.Errorf("不支持该文件格式（仅 txt/csv/json/md/docx/xlsx）")
	}
	if size <= 0 {
		return fmt.Errorf("文件为空，请重新选择")
	}
	if size > cosChatImportMaxFileBytes {
		return fmt.Errorf("文件超过 10MB，请压缩后再试")
	}
	return nil
}

// cosChatImportIsMeetingSource 会议类来源（会议纪要/会议转写；M0 不做录音 ASR）。
func cosChatImportIsMeetingSource(src string) bool {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "meeting_minutes", "meeting_transcript":
		return true
	}
	return false
}

func cosChatImportParticipants(raw string) []string {
	s := strings.ReplaceAll(raw, "，", ",")
	s = strings.ReplaceAll(s, "、", ",")
	s = strings.ReplaceAll(s, "；", ",")
	s = strings.ReplaceAll(s, ";", ",")
	s = strings.ReplaceAll(s, "\n", ",")
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func cosChatImportValidateInput(st *cosChatImportState) error {
	if st == nil {
		return fmt.Errorf("导入状态未就绪")
	}
	if cosChatImportIsMeetingSource(st.source) {
		if d := strings.TrimSpace(st.meetingDate); d != "" && !cosDateIsValid(d) {
			return fmt.Errorf("会议日期格式需 YYYY-MM-DD")
		}
	} else if strings.TrimSpace(st.chatName) == "" {
		return fmt.Errorf("请填写群/会话名")
	}
	if st.file != nil {
		return cosChatImportValidateFile(st.file.Name, len(st.file.Data))
	}
	txt := strings.TrimSpace(st.rawText)
	if txt == "" {
		return fmt.Errorf("请粘贴聊天/会议内容或上传文件")
	}
	if utf8.RuneCountInString(txt) > cosChatImportMaxChars {
		return fmt.Errorf("内容过长（上限 20 万字）")
	}
	return nil
}

// cosChatImportAcceptFile 收下一个已选文件（文件名/格式/非空/大小校验；失败不改状态）。
func cosChatImportAcceptFile(st *cosChatImportState, name string, data []byte) error {
	if st == nil {
		return fmt.Errorf("上传状态未就绪")
	}
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return fmt.Errorf("文件名无效")
	}
	if err := cosChatImportValidateFile(base, len(data)); err != nil {
		return err
	}
	f := &cosChatImportFile{Name: base, Size: len(data), Data: append([]byte(nil), data...)}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".txt", ".csv", ".json", ".md", ".jsonl", ".html", ".htm":
		if len(data) <= cosChatImportMaxChars*4 && utf8.Valid(data) {
			f.Text = string(data)
		}
	}
	st.file = f
	st.err = ""
	return nil
}

func cosChatImportPackageExtAllowed(name string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".zip", ".html", ".htm", ".csv", ".json", ".jsonl", ".txt", ".md", ".docx", ".xlsx":
		return true
	}
	return false
}

func cosChatImportValidatePackageFile(name string, size int) error {
	if !cosChatImportPackageExtAllowed(name) {
		return fmt.Errorf("不支持该导出包格式（仅 zip/html/htm/csv/json/jsonl/txt/md/docx/xlsx）")
	}
	if size <= 0 {
		return fmt.Errorf("导出包为空，请重新选择")
	}
	if size > cosChatImportMaxPackageBytes {
		return fmt.Errorf("导出包超过 50MB：请改用桌面/CLI 导入助手")
	}
	return nil
}

// cosChatImportAcceptPackageFile 收下一个导出包（≤50MB；GB 级导出包不假装浏览器能上传）。
func cosChatImportAcceptPackageFile(st *cosChatImportState, name string, data []byte) error {
	if st == nil {
		return fmt.Errorf("上传状态未就绪")
	}
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return fmt.Errorf("文件名无效")
	}
	if err := cosChatImportValidatePackageFile(base, len(data)); err != nil {
		return err
	}
	st.pkgFile = &cosChatImportFile{Name: base, Size: len(data), Data: append([]byte(nil), data...)}
	st.err = ""
	return nil
}

func cosChatImportSessionName(ss cosChatImportExportSession) string {
	if v := strings.TrimSpace(ss.SessionName); v != "" {
		return v
	}
	if v := strings.TrimSpace(ss.ChatName); v != "" {
		return v
	}
	return "未命名会话"
}

func cosChatImportDateRangeText(start, end string) string {
	s := strings.TrimSpace(start)
	e := strings.TrimSpace(end)
	switch {
	case s != "" && e != "":
		return s + " ~ " + e
	case s != "":
		return s + " 起"
	case e != "":
		return "截至 " + e
	}
	return ""
}

func cosChatImportFileSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// cosChatImportShortCode 页面展示/复制的短码（绝不展示内部 id 全量）。
func cosChatImportShortCode(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	// 取最后一段（按 - _ : / 分隔）的字母数字，最长 6 位。
	seps := func(r rune) bool { return r == '-' || r == '_' || r == ':' || r == '/' || r == ' ' }
	parts := strings.FieldsFunc(s, seps)
	if len(parts) > 0 {
		s = parts[len(parts)-1]
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	out := strings.ToUpper(b.String())
	if out == "" {
		return ""
	}
	if len(out) > 6 {
		out = out[len(out)-6:]
	}
	return out
}

func cosChatImportTruncate(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if max <= 0 || len(r) <= max {
		return string(r)
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

func cosChatImportSourceLabel(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "wechat":
		return "微信"
	case "wecom":
		return "企微"
	case "feishu":
		return "飞书"
	case "meeting_minutes":
		return "会议纪要"
	case "meeting_transcript":
		return "会议转写"
	case "manual":
		return "手动"
	}
	return "其他"
}

// ---- candidate_kind / 任务类型字典 / 实体匹配 ----

func cosChatImportCandidateKind(c cosChatImportCandidate) string {
	k := strings.ToLower(strings.TrimSpace(c.CandidateKind))
	switch k {
	case "task", "decision", "question", "risk":
		return k
	}
	return "task"
}

func cosChatImportKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision":
		return "决策"
	case "question":
		return "问题"
	case "risk":
		return "风险"
	}
	return "任务"
}

func cosChatImportKindTone(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision":
		return "blue"
	case "question":
		return "amber"
	case "risk":
		return "red"
	}
	return "green"
}

type cosChatImportKindOption struct {
	Code  string
	Label string
}

func cosChatImportKindOptions() []cosChatImportKindOption {
	return []cosChatImportKindOption{
		{"task", "任务"}, {"decision", "决策"}, {"question", "问题"}, {"risk", "风险"},
	}
}

type cosChatImportTaskTypeOption struct {
	Code  string
	Label string
}

// cosChatImportTaskTypeDict 无人车/盛包任务类型字典（下拉选意图；修改后 PATCH 纠正）。
func cosChatImportTaskTypeDict(domain string) []cosChatImportTaskTypeOption {
	uvd := []cosChatImportTaskTypeOption{
		{"unload_confirm", "确认卸货"},
		{"task_delay", "任务延误"},
		{"low_battery", "低电处理"},
		{"charging", "充电安排"},
		{"vehicle_maintenance", "车辆维修"},
		{"dispatch_plan", "排布调度"},
		{"finance_reconcile", "财务对账"},
	}
	shengbao := []cosChatImportTaskTypeOption{
		{"order_followup", "订单跟进"},
		{"sign_exception", "签收异常"},
		{"missing_customer", "缺客户名补名"},
		{"reschedule", "改期重排"},
		{"picking_diff", "拣货差异"},
		{"partial_ship", "部分发货"},
		{"inventory_check", "库存核对"},
		{"finance_reconcile", "对账差异"},
	}
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case "uvd":
		return uvd
	case "shengbao":
		return shengbao
	}
	out := append([]cosChatImportTaskTypeOption{}, uvd...)
	for _, it := range shengbao {
		dup := false
		for _, ex := range out {
			if ex.Code == it.Code {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, it)
		}
	}
	return out
}

// cosChatImportEntityMatch 实体匹配状态（已匹配/未匹配/待确认）；无信息返回空（不编）。
func cosChatImportEntityMatch(c cosChatImportCandidate) (label, tone string) {
	raw := strings.TrimSpace(c.MatchedEntityStatus)
	if raw == "" && c.MatchedEntity != nil {
		raw = strings.TrimSpace(c.MatchedEntity.Status)
	}
	if raw == "" {
		for _, k := range []string{"matched_entity_status", "entity_match_status", "matched_status", "entity_status"} {
			if v, ok := c.Fields[k]; ok {
				if s := strings.TrimSpace(cosChatImportFieldValueString(v)); s != "" {
					raw = s
					break
				}
			}
		}
	}
	if raw == "" {
		return "", ""
	}
	switch strings.ToLower(raw) {
	case "matched", "已匹配", "ok", "found":
		return "已匹配", "green"
	case "unmatched", "未匹配", "missing", "not_found":
		return "未匹配", "red"
	case "pending", "待确认", "ambiguous", "review":
		return "待确认", "amber"
	}
	if cosChatImportHasHan(raw) {
		return raw, "default"
	}
	return "待确认", "amber"
}

func cosChatImportDomainLabel(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "uvd":
		return "无人车"
	case "shengbao":
		return "盛包"
	}
	return "待分类"
}

func cosChatImportDomainTone(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "uvd":
		return "blue"
	case "shengbao":
		return "green"
	}
	return "default"
}

func cosChatImportStatusLabel(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "pending", "":
		return "待确认"
	case "needs_info":
		return "需补充"
	case "accepted":
		return "已接受"
	case "ignored":
		return "已忽略"
	case "merged":
		return "已合并"
	}
	return "待确认"
}

func cosChatImportStatusTone(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "accepted":
		return "green"
	case "merged":
		return "blue"
	case "ignored":
		return "default"
	}
	return "amber"
}

func cosChatImportRiskLabel(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "read_only":
		return "只读检查"
	case "requires_approval":
		return "需审批"
	case "needs_review", "":
		return "需人工复核"
	}
	return "需人工复核"
}

func cosChatImportRiskTone(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "read_only":
		return "green"
	case "requires_approval":
		return "red"
	}
	return "amber"
}

func cosChatImportPriorityLabel(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "low":
		return "低"
	case "high":
		return "高"
	case "urgent":
		return "紧急"
	}
	return "普通"
}

func cosChatImportPriorityTone(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "urgent":
		return "red"
	case "high":
		return "amber"
	}
	return "default"
}

func cosChatImportConfidencePct(v float64) int {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	// 四舍五入，避免浮点误差（0.855 -> 86）。
	return int(v*100 + 0.5)
}

func cosChatImportHasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func cosChatImportTaskTypeLabel(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return "候选任务"
	}
	if cosChatImportHasHan(t) {
		return t
	}
	low := strings.ToLower(t)
	switch {
	case strings.Contains(low, "unload"):
		return "确认卸货"
	case strings.Contains(low, "charge"):
		return "充电安排"
	case strings.Contains(low, "battery"):
		return "低电处理"
	case strings.Contains(low, "delay"):
		return "任务延误"
	case strings.Contains(low, "maint") || strings.Contains(low, "repair") || strings.Contains(low, "fault"):
		return "车辆维修"
	case strings.Contains(low, "reconcil") || strings.Contains(low, "finance") || strings.Contains(low, "receipt"):
		return "财务对账"
	case strings.Contains(low, "inventory"):
		return "库存核对"
	case strings.Contains(low, "order"):
		return "订单跟进"
	case strings.Contains(low, "dispatch") || strings.Contains(low, "plan") || strings.Contains(low, "schedul"):
		return "排布调度"
	case strings.Contains(low, "customer") || strings.Contains(low, "follow"):
		return "客户跟进"
	case strings.Contains(low, "approv"):
		return "审批跟进"
	}
	return "候选任务"
}

func cosChatImportModeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "rule", "rules":
		return "规则提取"
	case "llm", "ai", "model":
		return "大模型提取"
	case "hybrid":
		return "规则+大模型"
	case "":
		return "提取"
	}
	return "已提取"
}

func cosChatImportBatchStatusLabel(st string) string {
	st = strings.TrimSpace(st)
	if cosChatImportHasHan(st) {
		return st
	}
	switch strings.ToLower(st) {
	case "extracted", "done", "completed":
		return "已提取"
	case "failed", "error":
		return "失败"
	case "pending", "queued":
		return "待处理"
	case "imported", "parsed", "":
		return "已导入"
	}
	return "已导入"
}

func cosChatImportActionLabel(c cosChatImportCandidate) string {
	if s := strings.TrimSpace(c.SuggestedAction.Label); s != "" {
		return s
	}
	switch strings.ToLower(strings.TrimSpace(c.SuggestedAction.Kind)) {
	case "read_only_check":
		return "只读检查（不写平台）"
	case "create_todo":
		return "确认后生成 COS 待办"
	case "propose_platform_action":
		return "生成平台动作建议（本页不执行）"
	}
	return "仅提示，不执行"
}

func cosChatImportFieldLabel(key string) string {
	raw := strings.TrimSpace(key)
	if raw == "" {
		return ""
	}
	if cosChatImportHasHan(raw) {
		return raw
	}
	low := strings.ToLower(raw)
	switch low {
	case "vin", "vehicle_vin", "frame_no":
		return "车架号"
	case "plate", "plate_no", "plate_number", "vehicle_code", "vehicle_plate":
		return "车牌号"
	case "task_no", "task_number":
		return "任务号"
	case "order_no", "order_number", "order_id":
		return "单号"
	case "customer", "customer_name":
		return "客户"
	case "date", "day", "task_date", "biz_date":
		return "日期"
	case "time", "remind_at", "deadline", "due", "sent_at":
		return "时间"
	case "amount", "amount_cents", "price", "fee":
		return "金额"
	case "city":
		return "城市"
	case "route", "line":
		return "线路"
	case "driver":
		return "司机"
	case "phone", "mobile":
		return "电话"
	case "address":
		return "地址"
	case "reason", "cause":
		return "原因"
	case "note", "remark", "comment":
		return "备注"
	case "quantity", "qty", "count":
		return "数量"
	case "sku", "product", "item":
		return "商品"
	case "receiver", "consignee":
		return "收货人"
	case "battery", "soc":
		return "电量"
	case "owner_name", "owner":
		return "负责人"
	case "owner_user_id":
		return "负责人账号"
	case "due_at", "due_date":
		return "截止时间"
	case "acceptance_criteria", "acceptance":
		return "验收标准"
	case "topic", "agenda", "segment":
		return "议题"
	case "matched_entity_status", "entity_match_status", "matched_status", "entity_status":
		return "实体匹配"
	case "matched_entity":
		return "匹配实体"
	}
	return raw
}

func cosChatImportFieldValueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%.0f", x)
		}
		return fmt.Sprintf("%g", x)
	case float32:
		return fmt.Sprintf("%g", x)
	case int:
		return fmt.Sprintf("%d", x)
	case int64:
		return fmt.Sprintf("%d", x)
	case bool:
		if x {
			return "是"
		}
		return "否"
	case []any, map[string]any:
		if b, err := json.Marshal(x); err == nil {
			return string(b)
		}
		return fmt.Sprint(x)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func cosChatImportSortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func cosChatImportTimeLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02 15:04")
		}
	}
	return s
}

func cosChatImportFilterStatus(list []cosChatImportCandidate, status string) []cosChatImportCandidate {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" || status == "all" {
		return list
	}
	out := make([]cosChatImportCandidate, 0, len(list))
	for _, c := range list {
		st := strings.ToLower(strings.TrimSpace(c.Status))
		if st == "" {
			st = "pending"
		}
		if st == status {
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportFilterDomain(list []cosChatImportCandidate, domain string) []cosChatImportCandidate {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" || domain == "all" {
		return list
	}
	out := make([]cosChatImportCandidate, 0, len(list))
	for _, c := range list {
		if strings.ToLower(strings.TrimSpace(c.Domain)) == domain {
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportFilterKind(list []cosChatImportCandidate, kind string) []cosChatImportCandidate {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" || kind == "all" {
		return list
	}
	out := make([]cosChatImportCandidate, 0, len(list))
	for _, c := range list {
		if cosChatImportCandidateKind(c) == kind {
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportFilterCandidates(list []cosChatImportCandidate, status, domain, kind string) []cosChatImportCandidate {
	return cosChatImportFilterStatus(cosChatImportFilterDomain(cosChatImportFilterKind(list, kind), domain), status)
}

// ---- 消息格式辅助 / 低置信判定 / 本地修正 ----

func cosChatImportMsgKey(m cosChatImportMessage) string {
	if id := strings.TrimSpace(m.ID); id != "" {
		return id
	}
	return fmt.Sprintf("seq:%d", m.Seq)
}

func cosChatImportMsgDisplay(st *cosChatImportState, m cosChatImportMessage) cosChatImportMessage {
	if st != nil {
		if ed, ok := st.msgEdits[cosChatImportMsgKey(m)]; ok {
			m.Sender, m.SentAt, m.Text = ed.Sender, ed.SentAt, ed.Text
		}
	}
	return m
}

// cosChatImportMsgPlaceholder 系统消息/图片/文件等占位文本（不算有效任务描述，可忽略或修正）。
func cosChatImportMsgPlaceholder(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return true
	}
	for _, mark := range []string{"[图片]", "[文件]", "[语音]", "[视频]", "[动画表情]", "[表情]", "[链接]", "[位置]", "[名片]", "撤回了一条消息", "加入了群聊", "以下为新消息"} {
		if strings.Contains(t, mark) {
			return true
		}
	}
	return false
}

// cosChatImportMsgLowConfidence 低置信/待修正消息：后端 parsed/confidence 优先；缺省用启发式。
func cosChatImportMsgLowConfidence(m cosChatImportMessage) bool {
	if m.Parsed != nil && !*m.Parsed {
		return true
	}
	if m.Confidence != nil && *m.Confidence < 0.5 {
		return true
	}
	if strings.TrimSpace(m.Sender) == "" || strings.TrimSpace(m.SentAt) == "" {
		return true
	}
	if strings.TrimSpace(m.Text) == "" {
		return true
	}
	return cosChatImportMsgPlaceholder(m.Text)
}

func cosChatImportMergeCandidates(existing, incoming []cosChatImportCandidate) []cosChatImportCandidate {
	out := make([]cosChatImportCandidate, 0, len(existing)+len(incoming))
	idx := map[string]int{}
	for _, c := range existing {
		idx[c.ID] = len(out)
		out = append(out, c)
	}
	for _, c := range incoming {
		if i, ok := idx[c.ID]; ok {
			out[i] = c
		} else {
			idx[c.ID] = len(out)
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportReplaceCandidate(st *cosChatImportState, id string, updated cosChatImportCandidate, fallbackStatus, mergedInto string) {
	if st == nil {
		return
	}
	id = strings.TrimSpace(id)
	for i := range st.candidates {
		if st.candidates[i].ID != id {
			continue
		}
		if strings.TrimSpace(updated.ID) == "" {
			updated = st.candidates[i]
			updated.ID = id
		}
		if fallbackStatus != "" && strings.TrimSpace(updated.Status) == "" {
			updated.Status = fallbackStatus
		}
		if mergedInto != "" && strings.TrimSpace(updated.MergedInto) == "" {
			updated.MergedInto = mergedInto
		}
		st.candidates[i] = updated
		return
	}
	if strings.TrimSpace(updated.ID) == "" {
		updated.ID = id
	}
	if fallbackStatus != "" && strings.TrimSpace(updated.Status) == "" {
		updated.Status = fallbackStatus
	}
	if mergedInto != "" && strings.TrimSpace(updated.MergedInto) == "" {
		updated.MergedInto = mergedInto
	}
	if updated.ID != "" {
		st.candidates = append(st.candidates, updated)
	}
}

func cosChatImportClearPanel(st *cosChatImportState) {
	if st == nil {
		return
	}
	st.panelID, st.panelKind, st.panelErr = "", "", ""
	st.editFields = nil
	st.editNote, st.mergeInto, st.ignoreNote, st.ignoreReason = "", "", "", ""
	st.editKind, st.editTaskType = "", ""
	st.editReasons = map[string]bool{}
}

// ---- 纠正反馈账本（仅记录原因码/短码/动作，不含聊天原文或自由备注，供后续统计准确率）----

const cosChatImportFeedbackPrefKey = "cos.chat-import.feedback.v1"

type cosChatImportFeedback struct {
	Tenant        string   `json:"tenant"`
	CandidateCode string   `json:"candidate_code"`
	Action        string   `json:"action"`
	Reasons       []string `json:"reasons,omitempty"`
	At            int64    `json:"at"`
}

var (
	cosChatImportFeedbackMu  sync.Mutex
	cosChatImportFeedbackLog []cosChatImportFeedback
	// cosChatImportFeedbackHook 测试钩子：每次记录时回调（断言调用/原因码用）。
	cosChatImportFeedbackHook func(cosChatImportFeedback)
)

func cosChatImportReasonLabel(code string) string {
	switch code {
	case "intent_wrong":
		return "意图错"
	case "fields_wrong":
		return "字段错"
	case "not_task":
		return "不是任务"
	case "duplicate":
		return "重复"
	case "missing_fields":
		return "缺字段"
	case "missing_info":
		return "缺信息"
	case "format_fix":
		return "格式修正"
	case "noise":
		return "非任务消息"
	case "other":
		return "其他"
	}
	return code
}

func cosChatImportEditReasonOptions() []struct{ Code, Label string } {
	return []struct{ Code, Label string }{
		{"intent_wrong", "意图错"},
		{"fields_wrong", "字段错"},
		{"missing_fields", "缺字段"},
		{"other", "其他"},
	}
}

func cosChatImportIgnoreReasonOptions() []struct{ Code, Label string } {
	return []struct{ Code, Label string }{
		{"not_task", "不是任务"},
		{"duplicate", "重复"},
		{"intent_wrong", "意图错"},
		{"fields_wrong", "字段错"},
		{"missing_info", "缺信息"},
	}
}

// cosChatImportRecordFeedback 记录一次纠正/反馈（原因码白名单 + 候选短码；不存原文/备注）。
func cosChatImportRecordFeedback(tenant, candID, action string, reasons []string) {
	clean := make([]string, 0, len(reasons))
	seen := map[string]bool{}
	for _, r := range reasons {
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		clean = append(clean, r)
	}
	entry := cosChatImportFeedback{
		Tenant: strings.TrimSpace(tenant), CandidateCode: cosChatImportShortCode(candID),
		Action: action, Reasons: clean, At: time.Now().Unix(),
	}
	cosChatImportFeedbackMu.Lock()
	cosChatImportFeedbackLog = append(cosChatImportFeedbackLog, entry)
	if len(cosChatImportFeedbackLog) > 500 {
		cosChatImportFeedbackLog = cosChatImportFeedbackLog[len(cosChatImportFeedbackLog)-500:]
	}
	hook := cosChatImportFeedbackHook
	cosChatImportFeedbackMu.Unlock()
	// 持久化（best-effort，仅码值；不加锁写盘/存储）。
	var saved []cosChatImportFeedback
	if artPrefGet(cosChatImportFeedbackPrefKey, &saved) {
		saved = append(saved, entry)
	} else {
		saved = []cosChatImportFeedback{entry}
	}
	if len(saved) > 500 {
		saved = saved[len(saved)-500:]
	}
	artPrefSet(cosChatImportFeedbackPrefKey, saved)
	if hook != nil {
		hook(entry)
	}
}

func cosChatImportFeedbackSnapshot() []cosChatImportFeedback {
	cosChatImportFeedbackMu.Lock()
	defer cosChatImportFeedbackMu.Unlock()
	out := make([]cosChatImportFeedback, len(cosChatImportFeedbackLog))
	copy(out, cosChatImportFeedbackLog)
	return out
}

func cosChatImportFeedbackReset() {
	cosChatImportFeedbackMu.Lock()
	cosChatImportFeedbackLog = nil
	cosChatImportFeedbackHook = nil
	cosChatImportFeedbackMu.Unlock()
}

// ---- 拉取 / 导入 / 提取 ----

func (a *App) cosChatImportEnsure(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		return
	}
	if st.loaded || st.loadingCandidates || st.triedLoad {
		return
	}
	if strings.TrimSpace(s.client.base) == "" {
		st.loaded = true
		return
	}
	st.triedLoad = true
	a.cosChatImportFetch(s)
}

func (a *App) cosChatImportFetch(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" || st.loadingCandidates {
		return
	}
	if strings.TrimSpace(s.client.base) == "" {
		st.loaded = true
		return
	}
	st.loadingCandidates = true
	st.candidatesErr = ""
	st.candidatesForbidden = false
	st.notFound = false
	go func() {
		items, err := s.client.cosChatImportCandidates(tenant, "", "", "")
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.loadingCandidates = false
				}
			})
			return
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			st.loadingCandidates = false
			if err != nil {
				var he *cosHTTPError
				if errors.As(err, &he) && he.Status == 403 {
					st.candidatesForbidden = true
					st.candidatesErr = "没有权限查看聊天候选（当前角色：只读）"
					return
				}
				if errors.As(err, &he) && he.Status == 404 {
					st.notFound = true
					st.candidatesErr = ""
					st.loaded = true
					return
				}
				st.candidatesErr = err.Error()
				return
			}
			st.candidates = items
			st.loaded = true
			st.candidatesErr = ""
		})
	}()
}

func (a *App) cosChatImportRefresh(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.loadingCandidates || st.busy {
		return
	}
	a.cosChatImportFetch(s)
}

func (a *App) cosChatImportPickFile(s *cosPanel) {
	if s == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	if st.busy {
		return
	}
	if a.win == nil {
		st.err = "文件选择不可用：窗口未就绪"
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win,
			Filters: []mygo.FileFilter{{
				Name:       "聊天记录",
				Extensions: []string{"txt", "csv", "json", "docx", "xlsx"},
			}},
		})
		if err != nil {
			a.cosMutateState(s, func() {
				cur := cosChatImportGet()
				cur.err = "选择文件失败：" + cosHumanErrorText(err.Error())
			})
			return
		}
		if len(paths) == 0 {
			return
		}
		path := paths[0]
		name := filepath.Base(path)
		if info, serr := os.Stat(path); serr == nil {
			if verr := cosChatImportValidateFile(name, int(info.Size())); verr != nil {
				a.cosMutateState(s, func() {
					cur := cosChatImportGet()
					cur.err = verr.Error()
				})
				return
			}
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			a.cosMutateState(s, func() {
				cur := cosChatImportGet()
				cur.err = "读取文件失败：" + name
			})
			return
		}
		a.cosMutateState(s, func() {
			cur := cosChatImportGet()
			if aerr := cosChatImportAcceptFile(cur, name, b); aerr != nil {
				cur.err = aerr.Error()
			}
		})
	}()
}

func (a *App) cosChatImportSubmitImport(s *cosPanel) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.busy || st.loadingCandidates {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	if err := cosChatImportValidateInput(st); err != nil {
		st.err = err.Error()
		return
	}
	if strings.TrimSpace(s.client.base) == "" {
		st.err = "服务地址未配置"
		return
	}
	src := st.source
	if src == "" {
		src = "wechat"
	}
	name := strings.TrimSpace(st.chatName)
	meetingTitle := strings.TrimSpace(st.meetingTitle)
	meetingDate := strings.TrimSpace(st.meetingDate)
	participants := cosChatImportParticipants(st.meetingParticipants)
	if cosChatImportIsMeetingSource(src) {
		if name == "" {
			name = meetingTitle
		}
		if name == "" {
			name = "未命名会议"
		}
		if meetingTitle == "" {
			meetingTitle = name
		}
	}
	in := cosChatImportInput{
		Source: src, ChatName: name, RawText: st.rawText,
		MeetingTitle: meetingTitle, MeetingDate: meetingDate, Participants: participants,
	}
	file := st.file
	st.err, st.extractErr = "", ""
	st.stepImport, st.stepParse, st.stepExtract = "run", "", ""
	st.busy = true
	st.flowKind = ""
	st.batch = nil
	st.messages = nil
	st.previewMsgID, st.previewMsgSeq = "", 0
	st.extractionMode = ""
	st.extractQueue = nil
	st.stepList, st.stepPick = "", ""
	st.pkg, st.pkgSessions = nil, nil
	st.pkgSelected = map[string]bool{}
	st.msgEdits = map[string]cosChatImportMsgEdit{}
	st.msgIgnored = map[string]bool{}
	st.msgEditKey, st.msgEditErr = "", ""
	cosChatImportClearPanel(st)
	go func() {
		var res *cosChatImportImportResp
		var err error
		if file != nil {
			res, err = s.client.cosChatImportUpload(tenant, in, file.Name, file.Data)
		} else {
			res, err = s.client.cosChatImportCreate(tenant, in)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.busy, st.stepImport = false, "err"
					st.err = "登录已过期，请重新登录"
				}
			})
			return
		}
		ok := false
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			if err != nil {
				st.busy, st.stepImport, st.stepParse, st.stepExtract = false, "err", "", ""
				st.err = err.Error()
				return
			}
			if res == nil {
				st.busy, st.stepImport, st.stepParse, st.stepExtract = false, "err", "", ""
				st.err = "导入失败：接口未返回内容"
				return
			}
			batch := res.Batch
			st.batch = &batch
			st.messages = res.Messages
			st.stepImport = "ok"
			if batch.ParsedCount > 0 || len(res.Messages) > 0 {
				st.stepParse = "ok"
			} else {
				st.stepParse = "warn"
			}
			st.stepExtract = "run"
			st.extractErr = ""
			ok = true
		})
		if !ok || err != nil || res == nil {
			return
		}
		a.cosChatImportDoExtract(s, tenant, res.Batch.ID)
	}()
}

func (a *App) cosChatImportRetryExtract(s *cosPanel) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.busy {
		return
	}
	ids := append([]string(nil), st.extractQueue...)
	if len(ids) == 0 && st.batch != nil && strings.TrimSpace(st.batch.ID) != "" {
		ids = []string{st.batch.ID}
	}
	if len(ids) == 0 {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.extractErr = "未登录或没有可用租户"
		return
	}
	st.busy = true
	st.stepExtract = "run"
	st.extractErr = ""
	st.err = ""
	a.cosChatImportDoExtractQueue(s, tenant, ids)
}

func (a *App) cosChatImportDoExtract(s *cosPanel, tenant, batchID string) {
	a.cosChatImportDoExtractQueue(s, tenant, []string{batchID})
}

// cosChatImportDoExtractQueue 依次提取多个批次（导出包多会话场景）；失败时把剩余批次存入
// extractQueue 供用户手动重试（不自动重试写）。
func (a *App) cosChatImportDoExtractQueue(s *cosPanel, tenant string, ids []string) {
	if s == nil || s.client == nil || len(ids) == 0 {
		return
	}
	go func() {
		merged := []cosChatImportCandidate{}
		mode := ""
		for i, id := range ids {
			res, err := s.client.cosChatImportExtract(tenant, id, "auto")
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur == tenant {
						st := cosChatImportGet()
						st.busy, st.stepExtract = false, "err"
						st.extractErr = "登录已过期，请重新登录"
					}
				})
				return
			}
			if err == nil && res == nil {
				err = fmt.Errorf("提取失败：接口未返回内容")
			}
			if err != nil {
				rem := append([]string(nil), ids[i:]...)
				doMerge := len(merged) > 0
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur != tenant {
						return
					}
					st := cosChatImportGet()
					st.busy = false
					st.stepExtract = "err"
					st.extractErr = err.Error()
					st.extractQueue = rem
					if doMerge {
						st.candidates = cosChatImportMergeCandidates(st.candidates, merged)
						st.loaded = true
					}
				})
				return
			}
			merged = append(merged, res.Candidates...)
			if strings.TrimSpace(res.ExtractionMode) != "" {
				mode = res.ExtractionMode
			}
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			st.busy = false
			st.stepExtract = "ok"
			st.extractErr = ""
			st.extractQueue = nil
			if mode != "" {
				st.extractionMode = mode
			}
			st.candidates = cosChatImportMergeCandidates(st.candidates, merged)
			st.loaded = true
			st.notFound = false
			st.candidatesErr = ""
			st.filterStatus, st.filterDomain, st.filterKind = "", "", ""
			cosChatImportClearPanel(st)
		})
	}()
}

// ---- 导出包/导出文件导入 ----

func (a *App) cosChatImportPickPackage(s *cosPanel) {
	if s == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	if st.busy {
		return
	}
	if a.win == nil {
		st.err = "文件选择不可用：窗口未就绪"
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win,
			Filters: []mygo.FileFilter{{
				Name:       "聊天导出包",
				Extensions: []string{"zip", "html", "htm", "csv", "json", "jsonl", "txt", "md", "docx", "xlsx"},
			}},
		})
		if err != nil {
			a.cosMutateState(s, func() {
				cur := cosChatImportGet()
				cur.err = "选择导出包失败：" + cosHumanErrorText(err.Error())
			})
			return
		}
		if len(paths) == 0 {
			return
		}
		path := paths[0]
		name := filepath.Base(path)
		if info, serr := os.Stat(path); serr == nil {
			if verr := cosChatImportValidatePackageFile(name, int(info.Size())); verr != nil {
				a.cosMutateState(s, func() {
					cur := cosChatImportGet()
					cur.err = verr.Error()
				})
				return
			}
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			a.cosMutateState(s, func() {
				cur := cosChatImportGet()
				cur.err = "读取导出包失败：" + name
			})
			return
		}
		a.cosMutateState(s, func() {
			cur := cosChatImportGet()
			if aerr := cosChatImportAcceptPackageFile(cur, name, b); aerr != nil {
				cur.err = aerr.Error()
			}
		})
	}()
}

// cosChatImportDropPackage 拖入导出包（M0 单文件；超过 50MB 中文提示改用桌面/CLI 助手）。
func (a *App) cosChatImportDropPackage(s *cosPanel, paths []string) {
	if s == nil || !cosChatImportCanWrite(s) || len(paths) == 0 {
		return
	}
	setErr := func(msg string) {
		a.cosMutateState(s, func() {
			cur := cosChatImportGet()
			cur.err = msg
		})
	}
	if st := cosChatImportGet(); st.busy {
		return
	}
	if len(paths) > 1 {
		setErr("一次请选择 1 个导出包")
		return
	}
	path := paths[0]
	name := filepath.Base(path)
	info, serr := os.Stat(path)
	if serr != nil || info.IsDir() {
		setErr("请选择导出包文件")
		return
	}
	if verr := cosChatImportValidatePackageFile(name, int(info.Size())); verr != nil {
		setErr(verr.Error())
		return
	}
	b, rerr := os.ReadFile(path)
	if rerr != nil {
		setErr("读取导出包失败：" + name)
		return
	}
	a.cosMutateState(s, func() {
		cur := cosChatImportGet()
		if aerr := cosChatImportAcceptPackageFile(cur, name, b); aerr != nil {
			cur.err = aerr.Error()
		}
	})
}

func (a *App) cosChatImportSubmitPackage(s *cosPanel) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.busy || st.loadingCandidates {
		return
	}
	if st.pkgFile == nil {
		st.err = "请选择导出包文件"
		return
	}
	if err := cosChatImportValidatePackageFile(st.pkgFile.Name, len(st.pkgFile.Data)); err != nil {
		st.err = err.Error()
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	if strings.TrimSpace(s.client.base) == "" {
		st.err = "服务地址未配置"
		return
	}
	file := st.pkgFile
	st.err, st.extractErr = "", ""
	st.flowKind = "package"
	st.stepImport, st.stepParse, st.stepList, st.stepPick, st.stepExtract = "run", "", "", "", ""
	st.busy = true
	st.batch = nil
	st.messages = nil
	st.previewMsgID, st.previewMsgSeq = "", 0
	st.extractionMode = ""
	st.extractQueue = nil
	st.pkg, st.pkgSessions = nil, nil
	st.pkgSelected = map[string]bool{}
	st.msgEdits = map[string]cosChatImportMsgEdit{}
	st.msgIgnored = map[string]bool{}
	st.msgEditKey, st.msgEditErr = "", ""
	cosChatImportClearPanel(st)
	go func() {
		resp, err := s.client.cosChatImportUploadPackage(tenant, file.Name, file.Data)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.busy, st.stepImport = false, "err"
					st.err = "登录已过期，请重新登录"
				}
			})
			return
		}
		autoBatch := ""
		autoSession := ""
		autoPkg := ""
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			if err != nil {
				st.busy, st.stepImport, st.stepParse, st.stepList, st.stepPick, st.stepExtract = false, "err", "", "", "", ""
				st.err = err.Error()
				return
			}
			if resp == nil {
				st.busy, st.stepImport = false, "err"
				st.err = "上传导出包失败：接口未返回内容"
				return
			}
			pkg := resp.Package
			if strings.TrimSpace(pkg.ID) == "" {
				pkg.ID = "pkg-" + cosChatImportShortCode(file.Name)
			}
			if strings.TrimSpace(pkg.Filename) == "" {
				pkg.Filename = file.Name
			}
			if pkg.Size == 0 {
				pkg.Size = file.Size
			}
			sessions := append([]cosChatImportExportSession(nil), resp.Sessions...)
			if len(sessions) == 0 && resp.Batch != nil {
				sessions = append(sessions, cosChatImportExportSession{
					ID: resp.Batch.ID, SessionName: resp.Batch.ChatName,
					MessageCount: resp.Batch.MessageCount, ParsedCount: resp.Batch.ParsedCount,
					UnparsedCount: resp.Batch.UnparsedCount, SourceTool: pkg.SourceTool,
				})
			}
			if pkg.SessionCount == 0 {
				pkg.SessionCount = len(sessions)
			}
			if strings.TrimSpace(pkg.SessionName) == "" && len(sessions) == 1 {
				pkg.SessionName = cosChatImportSessionName(sessions[0])
			}
			st.pkg = &pkg
			st.pkgSessions = sessions
			st.pkgSelected = map[string]bool{}
			st.stepImport = "ok"
			st.stepParse = "ok"
			st.stepList = "ok"
			if len(sessions) == 0 && resp.Batch != nil {
				batch := *resp.Batch
				st.batch = &batch
				st.messages = resp.Messages
				st.stepPick = "ok"
				st.stepExtract = "run"
				autoBatch = batch.ID
				return
			}
			if len(sessions) == 1 {
				sid := strings.TrimSpace(sessions[0].ID)
				if sid != "" {
					st.pkgSelected[sid] = true
					st.stepPick = "run"
					autoSession = sid
					autoPkg = pkg.ID
					return
				}
			}
			// 多会话：等用户勾选后点「导入所选会话」。
			st.busy = false
		})
		if autoBatch != "" {
			a.cosChatImportDoExtract(s, tenant, autoBatch)
			return
		}
		if autoSession != "" && autoPkg != "" {
			a.cosChatImportDoImportSessions(s, tenant, autoPkg, []string{autoSession})
			return
		}
	}()
}

func (a *App) cosChatImportImportSelectedSessions(s *cosPanel) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.busy {
		return
	}
	if st.pkg == nil || strings.TrimSpace(st.pkg.ID) == "" {
		st.err = "请先上传并解析导出包"
		return
	}
	ids := make([]string, 0, len(st.pkgSelected))
	for _, ss := range st.pkgSessions {
		sid := strings.TrimSpace(ss.ID)
		if sid != "" && st.pkgSelected[sid] {
			ids = append(ids, sid)
		}
	}
	if len(ids) == 0 {
		st.err = "请选择要导入的会话"
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.busy = true
	st.stepPick = "run"
	st.err, st.extractErr = "", ""
	a.cosChatImportDoImportSessions(s, tenant, st.pkg.ID, ids)
}

func (a *App) cosChatImportDoImportSessions(s *cosPanel, tenant, pkgID string, ids []string) {
	if s == nil || s.client == nil || len(ids) == 0 {
		return
	}
	go func() {
		resp, err := s.client.cosChatImportImportExportSessions(tenant, pkgID, ids)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.busy, st.stepPick = false, "err"
					st.err = "登录已过期，请重新登录"
				}
			})
			return
		}
		batchIDs := []string{}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			if err != nil {
				st.busy = false
				st.stepPick = "err"
				st.err = err.Error()
				return
			}
			if resp == nil {
				st.busy = false
				st.stepPick = "err"
				st.err = "导入所选会话失败：接口未返回内容"
				return
			}
			items := append([]cosChatImportExportImportItem(nil), resp.Items...)
			if len(items) == 0 && resp.Batch != nil {
				items = append(items, cosChatImportExportImportItem{Batch: *resp.Batch, Messages: resp.Messages})
			}
			if len(items) == 0 {
				st.busy = false
				st.stepPick = "err"
				st.err = "导入所选会话失败：接口未返回批次"
				return
			}
			st.stepPick = "ok"
			st.stepList = "ok"
			st.stepExtract = "run"
			st.err, st.extractErr = "", ""
			first := items[0]
			batch := first.Batch
			if st.batch == nil || strings.TrimSpace(st.batch.ID) == "" {
				st.batch = &batch
				st.messages = first.Messages
			}
			for _, it := range items {
				if bid := strings.TrimSpace(it.Batch.ID); bid != "" {
					batchIDs = append(batchIDs, bid)
				}
			}
			st.extractQueue = append([]string(nil), batchIDs...)
		})
		if len(batchIDs) == 0 {
			return
		}
		a.cosChatImportDoExtractQueue(s, tenant, batchIDs)
	}()
}

// ---- 人审动作（accept / edit / merge / ignore / needs_info）----

func (a *App) cosChatImportOpenPanel(s *cosPanel, cand cosChatImportCandidate, kind string) {
	if s == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	if st.busy || st.actBusy[cand.ID] || strings.TrimSpace(cand.ID) == "" {
		return
	}
	if kind == "accept" && cosChatImportCandidateKind(cand) != "task" {
		return
	}
	if st.panelID == cand.ID && st.panelKind == kind {
		cosChatImportClearPanel(st)
		return
	}
	cosChatImportClearPanel(st)
	st.panelID = cand.ID
	st.panelKind = kind
	switch kind {
	case "edit":
		seen := map[string]bool{}
		add := func(k string) {
			k = strings.TrimSpace(k)
			if k == "" || seen[k] {
				return
			}
			seen[k] = true
			val := ""
			if v, ok := cand.Fields[k]; ok {
				val = cosChatImportFieldValueString(v)
			}
			st.editFields = append(st.editFields, cosChatImportEditField{Key: k, Label: cosChatImportFieldLabel(k), Value: val})
		}
		for _, k := range cosChatImportSortedKeys(cand.Fields) {
			add(k)
		}
		for _, k := range cand.MissingFields {
			add(k)
		}
		// 关键字段即便候选里没有也给出输入框，支持补 owner/due/验收标准（会议/任务通用）。
		for _, k := range []string{"owner_name", "due_at", "acceptance_criteria"} {
			add(k)
		}
		st.editNote = ""
		st.editKind = cosChatImportCandidateKind(cand)
		st.editTaskType = strings.TrimSpace(cand.TaskType)
		st.editReasons = map[string]bool{}
	case "merge":
		st.mergeInto = ""
	case "ignore":
		st.ignoreNote = ""
		st.ignoreReason = ""
	}
}

// ---- 解析预览：消息本地修正 / 忽略（M0 无消息写口；本地生效并记反馈）----

func (a *App) cosChatImportOpenMsgEdit(s *cosPanel, st *cosChatImportState, key string, m cosChatImportMessage) {
	if s == nil || !cosChatImportCanWrite(s) || st == nil || st.busy {
		return
	}
	if st.msgEditKey == key {
		st.msgEditKey, st.msgEditErr = "", ""
		return
	}
	disp := cosChatImportMsgDisplay(st, m)
	st.msgEditKey = key
	st.msgEditSender = disp.Sender
	st.msgEditTime = disp.SentAt
	st.msgEditText = disp.Text
	st.msgEditErr = ""
}

func (a *App) cosChatImportSaveMsgEdit(s *cosPanel, st *cosChatImportState) {
	if s == nil || !cosChatImportCanWrite(s) || st == nil {
		return
	}
	key := strings.TrimSpace(st.msgEditKey)
	if key == "" {
		return
	}
	text := strings.TrimSpace(st.msgEditText)
	if text == "" {
		st.msgEditErr = "消息文本不能为空"
		return
	}
	if st.msgEdits == nil {
		st.msgEdits = map[string]cosChatImportMsgEdit{}
	}
	st.msgEdits[key] = cosChatImportMsgEdit{
		Sender: strings.TrimSpace(st.msgEditSender),
		SentAt: strings.TrimSpace(st.msgEditTime),
		Text:   text,
	}
	st.msgIgnored[key] = false
	st.msgEditKey, st.msgEditErr = "", ""
	tenant, _ := s.client.tenantInfo()
	cosChatImportRecordFeedback(tenant, key, "message_fix", []string{"format_fix"})
	st.feedbackCount = len(cosChatImportFeedbackSnapshot())
}

func (a *App) cosChatImportToggleMsgIgnore(s *cosPanel, st *cosChatImportState, key string) {
	if s == nil || !cosChatImportCanWrite(s) || st == nil || strings.TrimSpace(key) == "" {
		return
	}
	if st.msgIgnored == nil {
		st.msgIgnored = map[string]bool{}
	}
	next := !st.msgIgnored[key]
	st.msgIgnored[key] = next
	if st.msgEditKey == key {
		st.msgEditKey, st.msgEditErr = "", ""
	}
	if next {
		tenant, _ := s.client.tenantInfo()
		cosChatImportRecordFeedback(tenant, key, "message_ignore", []string{"noise"})
	}
	st.feedbackCount = len(cosChatImportFeedbackSnapshot())
}

func (a *App) cosChatImportSendAccept(s *cosPanel, cand cosChatImportCandidate) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	id := strings.TrimSpace(cand.ID)
	if id == "" || st.busy || st.actBusy[id] {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.panelErr = "未登录或没有可用租户"
		return
	}
	st.actBusy[id] = true
	st.panelErr = ""
	go func() {
		res, err := s.client.cosChatImportAccept(tenant, id, nil)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.actBusy[id] = false
					st.panelErr = "登录已过期，请重新登录"
				}
			})
			return
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			st.actBusy[id] = false
			if err != nil {
				if st.panelID == id {
					st.panelErr = err.Error()
				}
				return
			}
			var resp cosChatImportAcceptResp
			if res != nil {
				resp = *res
			}
			cosChatImportReplaceCandidate(st, id, resp.Candidate, "accepted", "")
			receipt := "已接受，待生成任务（M1）"
			if resp.WorkItemID != nil && strings.TrimSpace(*resp.WorkItemID) != "" {
				wid := strings.TrimSpace(*resp.WorkItemID)
				receipt = "已生成待办 #" + cosChatImportShortCode(wid)
				wi := cosChatImportWorkItem{}
				if resp.WorkItem != nil {
					wi = *resp.WorkItem
				}
				if strings.TrimSpace(wi.ID) == "" {
					wi.ID = wid
				}
				if strings.TrimSpace(wi.Number) == "" {
					wi.Number = "#" + cosChatImportShortCode(wid)
				}
				if st.workItems == nil {
					st.workItems = map[string]cosChatImportWorkItem{}
				}
				st.workItems[id] = wi
				if st.genState == nil {
					st.genState = map[string]string{}
				}
				st.genState[id] = "generated"
			} else {
				if st.genState == nil {
					st.genState = map[string]string{}
				}
				st.genState[id] = "pending"
				delete(st.workItems, id)
			}
			st.receipts[id] = receipt
			st.receiptTones[id] = "ok"
			if strings.TrimSpace(resp.Message) != "" {
				st.receiptNotes[id] = resp.Message
			} else {
				delete(st.receiptNotes, id)
			}
			if st.panelID == id {
				cosChatImportClearPanel(st)
			}
			cosChatImportRecordFeedback(tenant, id, "accept", nil)
			st.feedbackCount = len(cosChatImportFeedbackSnapshot())
		})
	}()
}

func (a *App) cosChatImportPatchDo(s *cosPanel, id, kind string, body map[string]any, receipt string, reasons []string) {
	if s == nil || s.client == nil || !cosChatImportCanWrite(s) {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	id = strings.TrimSpace(id)
	if id == "" || st.busy || st.actBusy[id] {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		st.panelErr = "未登录或没有可用租户"
		return
	}
	st.actBusy[id] = true
	st.panelErr = ""
	go func() {
		updated, err := s.client.cosChatImportPatchCandidate(tenant, id, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.actBusy[id] = false
					st.panelErr = "登录已过期，请重新登录"
				}
			})
			return
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			st.actBusy[id] = false
			if err != nil {
				if st.panelID == id {
					st.panelErr = err.Error()
				}
				return
			}
			var upd cosChatImportCandidate
			if updated != nil {
				upd = *updated
			}
			fallback := ""
			mergedInto := ""
			switch kind {
			case "needs_info":
				fallback = "needs_info"
			case "merge":
				fallback = "merged"
				if v, _ := body["merged_into"].(string); strings.TrimSpace(v) != "" {
					mergedInto = strings.TrimSpace(v)
				}
			case "ignore":
				fallback = "ignored"
			}
			cosChatImportReplaceCandidate(st, id, upd, fallback, mergedInto)
			// 服务端只回候选时补齐本地字段/状态（不伪造成功：仅在 HTTP 2xx 后合并）。
			if kind == "edit" || kind == "needs_info" {
				for i := range st.candidates {
					if st.candidates[i].ID != id {
						continue
					}
					if f, ok := body["fields"].(map[string]any); ok && len(f) > 0 && strings.TrimSpace(upd.ID) == "" {
						if st.candidates[i].Fields == nil {
							st.candidates[i].Fields = map[string]any{}
						}
						for k, v := range f {
							st.candidates[i].Fields[k] = v
						}
					}
					if v, _ := body["task_type"].(string); v != "" && strings.TrimSpace(upd.TaskType) == "" {
						st.candidates[i].TaskType = v
					}
					if v, _ := body["candidate_kind"].(string); v != "" && strings.TrimSpace(upd.CandidateKind) == "" {
						st.candidates[i].CandidateKind = v
					}
					if kind == "needs_info" && strings.TrimSpace(upd.Status) == "" {
						st.candidates[i].Status = "needs_info"
					}
					break
				}
			}
			rc := receipt
			if kind == "merge" {
				target := mergedInto
				if strings.TrimSpace(upd.MergedInto) != "" {
					target = upd.MergedInto
				}
				if target != "" {
					rc = "已合并到 #" + cosChatImportShortCode(target)
				}
			}
			st.receipts[id] = rc
			st.receiptTones[id] = "ok"
			delete(st.receiptNotes, id)
			if st.panelID == id {
				cosChatImportClearPanel(st)
			}
			cosChatImportRecordFeedback(tenant, id, kind, reasons)
			st.feedbackCount = len(cosChatImportFeedbackSnapshot())
		})
	}()
}
