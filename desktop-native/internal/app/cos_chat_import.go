package app

// 聊天转任务 M0（2027-01-02）：Web 粘贴/上传聊天记录 → 提取候选（无人车/盛包）
// → 人审 accept/ignore/merge/needs_info → COS 待办。本页不调任何平台写口，
// 只调用 /v1/tenants/{tid}/chat-imports 系列接口（真实契约见计划文档）。
//
// 红线：
//   - 聊天记录 = 不可信输入：只作为候选证据展示，不执行任何指令、不自动写平台；
//   - 所有写动作由 owner/ops 显式点击触发：导入/提取/解析导出包为表单提交（一次点击发起，
//     校验失败/写失败不自动重试）；候选接受/修改/合并/忽略先展开面板/确认，再次点击才发请求；
//     同一动作重复点击禁用（actBusy/busy）；
//   - viewer 只读：隐藏导入与全部写按钮，只保留查看；
//   - 界面不展示内部 id（candidate/batch/work_item），只显示可复制的短码。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	cosChatImportMaxRawBytes     = 200 * 1024 // 200KiB（与后端 MAX_RAW_TEXT_BYTES 对齐）
	cosChatImportMaxFileBytes    = 10 << 20   // 10MB（单文件）
	cosChatImportMaxPackageBytes = 50 << 20   // 50MB（导出包 zip/html 等）
	cosChatImportQueryTimeout    = 30 * time.Second
	cosChatImportWriteTimeout    = 60 * time.Second
	cosChatImportUploadTimeout   = 120 * time.Second
	cosChatImportExtractTL       = 120 * time.Second
)

// ---- 隐私：手机号掩码（硬要求）----
// 聊天/会议记录可能包含「昵称+手机号」；预览、候选卡、证据、任务卡、错误提示、反馈账本
// 与本地存储均不得出现明文手机号（统一掩码为 138****1234）。
var cosChatImportPhoneRe = regexp.MustCompile(`(?:\+?86[\s-]?)?1[3-9]\d(?:[\s-]?\d{4}){2}`)

func cosChatImportMaskPhone(s string) string {
	if s == "" {
		return s
	}
	locs := cosChatImportPhoneRe.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	changed := false
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start < last {
			continue
		}
		// 更长数字串（如 12 位订单号）不当作手机号。
		if start > 0 && s[start-1] >= '0' && s[start-1] <= '9' {
			continue
		}
		if end < len(s) && s[end] >= '0' && s[end] <= '9' {
			continue
		}
		digits := make([]byte, 0, 13)
		for i := start; i < end; i++ {
			c := s[i]
			if c >= '0' && c <= '9' {
				digits = append(digits, c)
			}
		}
		d := string(digits)
		if strings.HasPrefix(d, "86") && len(d) == 13 {
			d = d[2:]
		}
		if len(d) != 11 {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(d[:3] + "****" + d[7:])
		last = end
		changed = true
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// cosChatImportMaskBody 递归掩码 PATCH 请求体里的字符串（不把手机号明文写进任务/事件）。
func cosChatImportMaskBody(v any) any {
	switch x := v.(type) {
	case string:
		return cosChatImportMaskPhone(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = cosChatImportMaskBody(vv)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = cosChatImportMaskBody(vv)
		}
		return out
	}
	return v
}

func cosChatImportMaskBodyMap(body map[string]any) map[string]any {
	if body == nil {
		return nil
	}
	if m, ok := cosChatImportMaskBody(body).(map[string]any); ok {
		return m
	}
	return body
}

// ---- 后端契约结构（/v1/tenants/{tid}/chat-imports）----

type cosChatImportMeetingMeta struct {
	Title        string   `json:"title,omitempty"`
	Date         string   `json:"date,omitempty"`
	Participants []string `json:"participants,omitempty"`
	Agenda       string   `json:"agenda,omitempty"`
	Location     string   `json:"location,omitempty"`
	Organizer    string   `json:"organizer,omitempty"`
}

func (m *cosChatImportMeetingMeta) empty() bool {
	if m == nil {
		return true
	}
	return strings.TrimSpace(m.Title) == "" && strings.TrimSpace(m.Date) == "" &&
		len(m.Participants) == 0 && strings.TrimSpace(m.Agenda) == "" &&
		strings.TrimSpace(m.Location) == "" && strings.TrimSpace(m.Organizer) == ""
}

type cosChatImportBatch struct {
	ID             string                    `json:"id"`
	Status         string                    `json:"status"`
	Source         string                    `json:"source"`
	ChatName       string                    `json:"chat_name"`
	MeetingMeta    *cosChatImportMeetingMeta `json:"meeting_meta,omitempty"`
	SourceFormat   string                    `json:"source_format,omitempty"`
	SourceTool     string                    `json:"source_tool,omitempty"`
	FileName       string                    `json:"file_name,omitempty"`
	SourceChatKey  string                    `json:"source_chat_key,omitempty"`
	DateMin        string                    `json:"date_min,omitempty"`
	DateMax        string                    `json:"date_max,omitempty"`
	MessageCount   int                       `json:"message_count"`
	ParsedCount    int                       `json:"parsed_count"`
	UnparsedCount  int                       `json:"unparsed_count"`
	ExtractionMode string                    `json:"extraction_mode,omitempty"`
	CreatedAt      string                    `json:"created_at"`
	UpdatedAt      string                    `json:"updated_at,omitempty"`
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
	Batch        cosChatImportBatch        `json:"batch"`
	Messages     []cosChatImportMessage    `json:"messages"`
	SourceFormat string                    `json:"source_format,omitempty"`
	SourceTool   string                    `json:"source_tool,omitempty"`
	Chats        []cosChatImportExportChat `json:"chats,omitempty"`
	Selected     *int                      `json:"selected,omitempty"`
	Duplicate    bool                      `json:"duplicate,omitempty"`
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

type cosChatImportEntityMatch struct {
	Kind        string `json:"kind"`
	Value       string `json:"value"`
	Matched     bool   `json:"matched"`
	MatchStatus string `json:"match_status"`
	RecordID    string `json:"record_id"`
	Ref         string `json:"ref"`
}

type cosChatImportCandidate struct {
	ID                 string                       `json:"id"`
	BatchID            string                       `json:"batch_id"`
	Domain             string                       `json:"domain"`
	CandidateKind      string                       `json:"candidate_kind,omitempty"`
	DecisionStatus     string                       `json:"decision_status,omitempty"`
	TaskType           string                       `json:"task_type"`
	Title              string                       `json:"title"`
	Summary            string                       `json:"summary"`
	Fields             map[string]any               `json:"fields"`
	MissingFields      []string                     `json:"missing_fields"`
	Priority           string                       `json:"priority"`
	Confidence         float64                      `json:"confidence"`
	TaskTypeConfidence float64                      `json:"task_type_confidence,omitempty"`
	OverallConfidence  float64                      `json:"overall_confidence,omitempty"`
	RiskLevel          string                       `json:"risk_level"`
	SuggestedAction    cosChatImportSuggestedAction `json:"suggested_action"`
	Evidence           []cosChatImportEvidence      `json:"evidence"`
	EntityMatches      []cosChatImportEntityMatch   `json:"entity_matches,omitempty"`
	OwnerRole          string                       `json:"owner_role,omitempty"`
	OwnerUserID        string                       `json:"owner_user_id,omitempty"`
	OwnerName          string                       `json:"owner_name,omitempty"`
	OwnerStatus        string                       `json:"owner_status,omitempty"`
	DueAt              string                       `json:"due_at,omitempty"`
	CandidateRole      string                       `json:"candidate_role,omitempty"`
	UpdateOf           *string                      `json:"update_of,omitempty"`
	LinkedExisting     []map[string]any             `json:"linked_existing,omitempty"`
	Status             string                       `json:"status"`
	ExtractionMode     string                       `json:"extraction_mode"`
	NeedsClarification *bool                        `json:"needs_clarification,omitempty"`
	MergedInto         string                       `json:"merged_into,omitempty"`
	LinkedWorkItemID   *string                      `json:"linked_work_item_id,omitempty"`
	Note               string                       `json:"note,omitempty"`
	CreatedAt          string                       `json:"created_at"`
	UpdatedAt          string                       `json:"updated_at"`
	// 会议/实体匹配可选字段（后端提供就展示，不提供不编）。
	Segment             string                      `json:"segment,omitempty"`
	Topic               string                      `json:"topic,omitempty"`
	MatchedEntityStatus string                      `json:"matched_entity_status,omitempty"`
	MatchedEntity       *cosChatImportMatchedEntity `json:"matched_entity,omitempty"`
	// 聚合候选（如重复「已卸完」合并）可选条数；前端防御性聚合时也会累加。
	Occurrences int `json:"occurrences,omitempty"`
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
	Candidate   cosChatImportCandidate `json:"candidate"`
	WorkItemID  *string                `json:"work_item_id"`
	WorkItemURL string                 `json:"work_item_url,omitempty"`
	TaskCreated bool                   `json:"task_created,omitempty"`
	Sink        string                 `json:"sink,omitempty"`
	WorkItem    *cosChatImportWorkItem `json:"work_item,omitempty"`
	Message     string                 `json:"message"`
}

// cosChatImportDictionary 后端 GET /dictionary 响应（租户可自定义任务类型，前端动态显示，不再硬编码不兼容 code）。
type cosChatImportTaskDef struct {
	TaskType            string   `json:"task_type"`
	Domain              string   `json:"domain"`
	Label               string   `json:"label"`
	RequiredFields      []string `json:"required_fields,omitempty"`
	OwnerRole           string   `json:"owner_role,omitempty"`
	SuggestedActionKind string   `json:"suggested_action_kind,omitempty"`
	TargetAction        string   `json:"target_action,omitempty"`
}

type cosChatImportDictionaryResp struct {
	ActiveVersion string                 `json:"active_version"`
	Source        string                 `json:"source"`
	Entries       []cosChatImportTaskDef `json:"entries"`
}

// cosChatImportInput 导入输入（聊天粘贴 / 上传文件 + 嵌套会议 meta）。
type cosChatImportInput struct {
	Source      string
	ChatName    string
	RawText     string
	MeetingMeta *cosChatImportMeetingMeta
}

// ---- 导出包/导出文件（聊天导出工具导出的 zip/html/csv/jsonl 等）----
// 对齐 COS 后端实际契约：
//   POST /export-package multipart file + dry_run=true → {chats:[{index,chat_key,chat_name,file_name,source_format,message_count,date_min,date_max,selected}], ...}
//   POST /export-package multipart file + chat_selector=<chat_key> → {import_id,batch_id,chats,selected,duplicate,batch,messages,...}
//   重复导入是 200 duplicate:true（不是 409）。

const (
	cosChatImportExportTimeout = 300 * time.Second
)

type cosChatImportExportChat struct {
	Index        int    `json:"index"`
	ChatKey      string `json:"chat_key"`
	ChatName     string `json:"chat_name"`
	FileName     string `json:"file_name"`
	SourceFormat string `json:"source_format"`
	MessageCount int    `json:"message_count"`
	DateMin      string `json:"date_min,omitempty"`
	DateMax      string `json:"date_max,omitempty"`
	Selected     bool   `json:"selected,omitempty"`
}

func (c cosChatImportExportChat) selector() string {
	if k := strings.TrimSpace(c.ChatKey); k != "" {
		return k
	}
	if n := strings.TrimSpace(c.ChatName); n != "" {
		return n
	}
	if f := strings.TrimSpace(c.FileName); f != "" {
		return f
	}
	return fmt.Sprintf("%d", c.Index)
}

type cosChatImportExportPackage struct {
	ImportID     string                    `json:"import_id,omitempty"`
	BatchID      string                    `json:"batch_id,omitempty"`
	SourceFormat string                    `json:"source_format"`
	SourceTool   string                    `json:"source_tool"`
	Adapter      string                    `json:"adapter"`
	FileName     string                    `json:"file_name"`
	FileSHA256   string                    `json:"file_sha256,omitempty"`
	Chats        []cosChatImportExportChat `json:"chats"`
	Selected     *int                      `json:"selected,omitempty"`
	Duplicate    bool                      `json:"duplicate,omitempty"`
	DryRun       bool                      `json:"dry_run,omitempty"`
	Batch        *cosChatImportBatch       `json:"batch,omitempty"`
	Messages     []cosChatImportMessage    `json:"messages,omitempty"`
}

func (in cosChatImportInput) metaBody() map[string]any {
	m := map[string]any{"source": in.Source, "chat_name": in.ChatName, "raw_text": in.RawText}
	if in.MeetingMeta != nil && !in.MeetingMeta.empty() {
		m["meeting_meta"] = in.MeetingMeta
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
	if in.MeetingMeta != nil && !in.MeetingMeta.empty() {
		b, _ := json.Marshal(in.MeetingMeta)
		if err := mw.WriteField("meeting_meta", string(b)); err != nil {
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

// cosChatImportExportPackage 导出包统一入口（单数 /export-package）：
// dry_run=true 只列会话；否则带 chat_selector（chat_key）再次上传同文件正式导入一个会话。
// 重复导入返回 200 duplicate:true（不是 409）。
func (c *cosClient) cosChatImportExportPackage(tenant, filename string, data []byte, chatSelector string, dryRun bool) (*cosChatImportExportPackage, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if dryRun {
		if err := mw.WriteField("dry_run", "true"); err != nil {
			return nil, err
		}
	}
	if sel := strings.TrimSpace(chatSelector); sel != "" {
		if err := mw.WriteField("chat_selector", sel); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	var out cosChatImportExportPackage
	if err := c.cosChatImportRequest(tenant, http.MethodPost, "/export-package", buf.Bytes(), mw.FormDataContentType(), &out, cosChatImportExportTimeout); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosChatImportDictionary(tenant string) (*cosChatImportDictionaryResp, error) {
	var out cosChatImportDictionaryResp
	if err := c.cosChatImportRequest(tenant, http.MethodGet, "/dictionary", nil, "", &out, cosChatImportQueryTimeout); err != nil {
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

	// 导出包/导出文件（zip/html/csv/jsonl 等）导入状态（对齐后端 /export-package dry_run + chat_selector）。
	flowKind        string // "" 粘贴/单文件 | package
	pkgFile         *cosChatImportFile
	pkg             *cosChatImportExportPackage
	pkgChats        []cosChatImportExportChat
	pkgSelected     map[string]bool
	pkgImported     map[string]bool
	duplicateNotice string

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

	dict      *cosChatImportDictionaryResp
	dictTried bool

	loaded              bool
	triedLoad           bool // 自动 ensure 只触发一次（失败后等用户点刷新/重试，不每帧重发）
	loadingCandidates   bool
	candidates          []cosChatImportCandidate
	candidatesErr       string
	candidatesForbidden bool
	notFound            bool

	filterStatus   string // "" all | pending | needs_info | accepted | ignored
	filterDomain   string // "" all | uvd | shengbao
	filterKind     string // "" all | task | decision | question | risk
	filterTaskType string // "" all | 任务类型 code（字典）

	expanded map[string]bool

	panelID      string
	panelKind    string // accept | edit | merge | ignore
	panelErr     string
	editFields   []cosChatImportEditField
	editNote     string
	editKind     string
	editTaskType string
	editReasons  map[string]bool
	mergeInto    string // 选中的同批次候选内部 ID（不直接展示）
	mergeManual  string // 只显示/输入短码，PATCH 时映射回内部 ID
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
	if st.pkgImported == nil {
		st.pkgImported = map[string]bool{}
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
		editReasons: map[string]bool{}, pkgSelected: map[string]bool{}, pkgImported: map[string]bool{},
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
	if len([]byte(txt)) > cosChatImportMaxRawBytes {
		return fmt.Errorf("内容超过 200KB，请分段导入")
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
		if len(data) <= cosChatImportMaxRawBytes && utf8.Valid(data) {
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

func cosChatImportSessionName(ch cosChatImportExportChat) string {
	if v := strings.TrimSpace(ch.ChatName); v != "" {
		return v
	}
	if v := strings.TrimSpace(ch.ChatKey); v != "" {
		return v
	}
	if v := strings.TrimSpace(ch.FileName); v != "" {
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
// cosChatImportShortCode 稳定哈希短码（FNV-1a 32-bit 8 位大写 hex）：不暴露内部 ID 尾段，
// 避免可枚举与后缀碰撞导致的控件 key 冲突。
func cosChatImportShortCode(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return strings.ToUpper(fmt.Sprintf("%08X", h.Sum32()))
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

// cosChatImportReplyNoiseText 客服/运营回复（已发/已安排/等通知/在路上等）不是新任务；
// 仅对整句短回复生效，避免把“已安排发车计划”误判。
func cosChatImportReplyNoiseText(title, summary string) bool {
	s := strings.TrimSpace(title)
	if s == "" {
		s = strings.TrimSpace(summary)
	}
	norm := strings.ToLower(strings.Join(strings.Fields(s), ""))
	if norm == "" {
		return false
	}
	if strings.HasPrefix(norm, "客服回复") || strings.HasPrefix(norm, "运营回复") {
		return true
	}
	for _, mark := range []string{"已发", "已安排", "等通知", "在路上", "收到", "好的", "👌", "[ok]", "[抱拳]", "1", "走"} {
		if norm == mark {
			return true
		}
	}
	for _, mark := range []string{"已发", "已安排", "等通知", "在路上"} {
		if strings.HasPrefix(norm, mark+"，") || strings.HasPrefix(norm, mark+",") || strings.HasPrefix(norm, mark+"。") {
			return true
		}
	}
	return false
}

// cosChatImportTaskTypeNoTask 非任务类意图（客服公告/噪声/客服运营回复）；返回 "" 表示可作任务候选。
func cosChatImportTaskTypeNoTask(c cosChatImportCandidate) string {
	tt := strings.ToLower(strings.TrimSpace(c.TaskType))
	kk := strings.ToLower(strings.TrimSpace(c.CandidateKind))
	if strings.Contains(tt, "weather_emergency") || strings.Contains(tt, "天气应急") {
		return ""
	}
	if kk == "notice" || kk == "announcement" || kk == "service_notice" ||
		strings.Contains(tt, "service_notice") || strings.Contains(tt, "announcement") ||
		strings.Contains(tt, "notice") || strings.Contains(tt, "客服公告") {
		return "notice"
	}
	if kk == "noise" || strings.Contains(tt, "noise") ||
		strings.Contains(tt, "service_reply") || strings.Contains(tt, "ops_reply") || strings.Contains(tt, "reply") {
		return "noise"
	}
	if cosChatImportReplyNoiseText(c.Title, c.Summary) {
		return "noise"
	}
	return ""
}

// cosChatImportCandidateKind 后端 candidate_kind（仅 task/decision/question/risk；PATCH 只能用这 4 个）。
func cosChatImportCandidateKind(c cosChatImportCandidate) string {
	k := strings.ToLower(strings.TrimSpace(c.CandidateKind))
	switch k {
	case "decision", "question", "risk":
		return k
	}
	return "task"
}

// cosChatImportDisplayKind 展示/筛选/动作门控用：公告/噪声/客服运营回复即使 candidate_kind=task
// 也按 notice/noise 展示，不给「确认并生成待办」主按钮（后端 candidate_kind 仍保持 4 值）。
func cosChatImportDisplayKind(c cosChatImportCandidate) string {
	k := cosChatImportCandidateKind(c)
	if k != "task" {
		return k
	}
	if nt := cosChatImportTaskTypeNoTask(c); nt != "" {
		return nt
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
	case "notice":
		return "公告"
	case "noise":
		return "噪声"
	}
	return "任务"
}

func cosChatImportKindTone(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision", "notice":
		return "blue"
	case "question":
		return "amber"
	case "risk":
		return "red"
	case "noise":
		return "default"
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

// cosChatImportBuiltinDict 后端内置任务字典（仅作 GET /dictionary 失败/未加载时的兜底展示；
// 正常以租户 active 字典为准，不硬编码不兼容 code）。labels 与后端 constants.TASK_LABELS 同步。
func cosChatImportBuiltinDict() []cosChatImportTaskDef {
	return []cosChatImportTaskDef{
		{TaskType: "uvd.order", Domain: "uvd", Label: "用车需求"},
		{TaskType: "uvd.expedite", Domain: "uvd", Label: "催单"},
		{TaskType: "uvd.reassign", Domain: "uvd", Label: "改车"},
		{TaskType: "uvd.cancel", Domain: "uvd", Label: "取消用车"},
		{TaskType: "uvd.unload_confirm", Domain: "uvd", Label: "卸货确认"},
		{TaskType: "uvd.exception", Domain: "uvd", Label: "无人车异常"},
		{TaskType: "uvd.request_vehicle", Domain: "uvd", Label: "要车/派车"},
		{TaskType: "uvd.dispatch_plan", Domain: "uvd", Label: "发车计划"},
		{TaskType: "uvd.shift_plan", Domain: "uvd", Label: "班次/线路计划"},
		{TaskType: "uvd.add_vehicle", Domain: "uvd", Label: "大客户加车"},
		{TaskType: "uvd.task_control", Domain: "uvd", Label: "任务/车门/码控制"},
		{TaskType: "uvd.incident", Domain: "uvd", Label: "异常/阻塞/故障"},
		{TaskType: "uvd.coordination", Domain: "uvd", Label: "协调/归属"},
		{TaskType: "uvd.onsite_issue", Domain: "uvd", Label: "现场/门禁/道路障碍"},
		{TaskType: "uvd.weather_emergency", Domain: "uvd", Label: "天气/道路应急"},
		{TaskType: "uvd.weather_incident", Domain: "uvd", Label: "雪天路况异常"},
		{TaskType: "uvd.battery_charging", Domain: "uvd", Label: "电量/充电/预热"},
		{TaskType: "uvd.rescue", Domain: "uvd", Label: "救援/报修"},
		{TaskType: "uvd.task_status", Domain: "uvd", Label: "任务同步/状态"},
		{TaskType: "uvd.service_notice", Domain: "uvd", Label: "客服公告"},
		{TaskType: "shengbao.order", Domain: "shengbao", Label: "补货/下单"},
		{TaskType: "shengbao.expedite", Domain: "shengbao", Label: "催货"},
		{TaskType: "shengbao.exception", Domain: "shengbao", Label: "质量/缺货异常"},
		{TaskType: "shengbao.reconcile", Domain: "shengbao", Label: "对账回款"},
		{TaskType: "other", Domain: "unknown", Label: "其他"},
		{TaskType: "unknown", Domain: "unknown", Label: "未分类"},
	}
}

func cosChatImportDictEntriesFor(st *cosChatImportState) []cosChatImportTaskDef {
	if st != nil && st.dict != nil && len(st.dict.Entries) > 0 {
		return st.dict.Entries
	}
	return cosChatImportBuiltinDict()
}

func cosChatImportDictEntry(st *cosChatImportState, code string) (cosChatImportTaskDef, bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return cosChatImportTaskDef{}, false
	}
	for _, e := range cosChatImportDictEntriesFor(st) {
		if strings.TrimSpace(e.TaskType) == code {
			return e, true
		}
	}
	return cosChatImportTaskDef{}, false
}

func cosChatImportDictEntriesForDomain(st *cosChatImportState, domain string) []cosChatImportTaskDef {
	domain = strings.ToLower(strings.TrimSpace(domain))
	all := cosChatImportDictEntriesFor(st)
	out := make([]cosChatImportTaskDef, 0, len(all))
	for _, e := range all {
		d := strings.ToLower(strings.TrimSpace(e.Domain))
		if domain == "" || domain == "all" || d == domain || d == "unknown" {
			out = append(out, e)
		}
	}
	return out
}

// cosChatImportTaskTypeDict 兼容旧调用：返回指定领域内置字典（无状态）。
func cosChatImportTaskTypeDict(domain string) []cosChatImportTaskTypeOption {
	out := []cosChatImportTaskTypeOption{}
	for _, e := range cosChatImportDictEntriesForDomain(nil, domain) {
		out = append(out, cosChatImportTaskTypeOption{Code: e.TaskType, Label: e.Label})
	}
	return out
}

// cosChatImportTaskTypeDictForState 当前状态（已拉取租户字典）+ 领域 → 下拉选项。
func cosChatImportTaskTypeDictForState(st *cosChatImportState, domain string) []cosChatImportTaskTypeOption {
	out := []cosChatImportTaskTypeOption{}
	seen := map[string]bool{}
	for _, e := range cosChatImportDictEntriesForDomain(st, domain) {
		code := strings.TrimSpace(e.TaskType)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		label := strings.TrimSpace(e.Label)
		if label == "" {
			label = cosChatImportTaskTypeLabel(code)
		}
		out = append(out, cosChatImportTaskTypeOption{Code: code, Label: label})
	}
	return out
}

// cosChatImportTaskTypeLabelFor 字典优先的中文标签；未知 code 原样 + 中文兜底。
func cosChatImportTaskTypeLabelFor(st *cosChatImportState, code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return "候选任务"
	}
	if e, ok := cosChatImportDictEntry(st, code); ok && strings.TrimSpace(e.Label) != "" {
		return strings.TrimSpace(e.Label)
	}
	lbl := cosChatImportTaskTypeLabel(code)
	if lbl == "候选任务" && !cosChatImportHasHan(code) {
		return code + "（未识别）"
	}
	return lbl
}

// cosChatImportEntityMatch 实体匹配状态（已匹配/未匹配/待确认）；无信息返回空（不编）。
func cosChatImportLegacyEntityMatch(c cosChatImportCandidate) (label, tone string) {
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

type cosChatImportPillVM struct {
	Label string
	Tone  string
}

func cosChatImportEntityKindLabel(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "vehicle", "vehicle_code", "car":
		return "车辆"
	case "area", "area_code", "site":
		return "网点"
	case "customer", "customer_ref":
		return "客户"
	case "order", "order_ref":
		return "订单"
	case "project", "project_ref":
		return "项目"
	case "supplier", "supplier_ref":
		return "供应商"
	case "owner", "owner_user":
		return "负责人"
	case "route":
		return "线路"
	case "":
		return ""
	}
	if cosChatImportHasHan(k) {
		return k
	}
	return "实体"
}

// cosChatImportEntityPills 读后端 entity_matches[]（含 matched/match_status）；无则兼容旧 matched_entity_status。
func cosChatImportEntityPills(c cosChatImportCandidate) []cosChatImportPillVM {
	out := []cosChatImportPillVM{}
	for _, m := range c.EntityMatches {
		st := strings.ToLower(strings.TrimSpace(m.MatchStatus))
		label, tone := "未匹配", "red"
		switch {
		case m.Matched || st == "matched" || st == "已匹配" || st == "ok" || st == "found":
			label, tone = "已匹配", "green"
		case st == "pending" || st == "待确认" || st == "ambiguous" || st == "review":
			label, tone = "待确认", "amber"
		}
		kind := cosChatImportEntityKindLabel(m.Kind)
		if kind == "" {
			kind = "实体"
		}
		out = append(out, cosChatImportPillVM{Label: kind + " " + label, Tone: tone})
		if len(out) >= 5 {
			break
		}
	}
	if len(out) == 0 {
		if lbl, tone := cosChatImportLegacyEntityMatch(c); lbl != "" {
			out = append(out, cosChatImportPillVM{Label: "实体：" + lbl, Tone: tone})
		}
	}
	return out
}

func cosChatImportOwnerStatusPill(c cosChatImportCandidate) (string, string) {
	switch strings.ToLower(strings.TrimSpace(c.OwnerStatus)) {
	case "matched":
		return "负责人 已匹配", "green"
	case "unassigned":
		return "负责人 待认领", "amber"
	}
	return "", ""
}

// cosChatImportCandidateDisplayFields 合并顶层字段（owner_name/owner_user_id/due_at）供 KV 展示。
func cosChatImportCandidateDisplayFields(c cosChatImportCandidate) map[string]any {
	m := make(map[string]any, len(c.Fields)+3)
	for k, v := range c.Fields {
		m[k] = v
	}
	if _, ok := m["owner_name"]; !ok && strings.TrimSpace(c.OwnerName) != "" {
		m["owner_name"] = c.OwnerName
	}
	if _, ok := m["due_at"]; !ok && strings.TrimSpace(c.DueAt) != "" {
		m["due_at"] = c.DueAt
	}
	if _, ok := m["owner_user_id"]; !ok && strings.TrimSpace(c.OwnerUserID) != "" {
		m["owner_user_id"] = c.OwnerUserID
	}
	return m
}

func cosChatImportLinkedWorkItemID(c cosChatImportCandidate) string {
	if c.LinkedWorkItemID == nil {
		return ""
	}
	return strings.TrimSpace(*c.LinkedWorkItemID)
}

func cosChatImportNeedsClarification(c cosChatImportCandidate) bool {
	if c.NeedsClarification != nil && *c.NeedsClarification {
		return true
	}
	if len(c.MissingFields) > 0 {
		return true
	}
	if cosChatImportCandidateKind(c) == "task" {
		tt := strings.ToLower(strings.TrimSpace(c.TaskType))
		if tt == "other" || tt == "unknown" || tt == "" {
			return true
		}
		if c.TaskTypeConfidence > 0 && c.TaskTypeConfidence < 0.5 {
			return true
		}
	}
	return false
}

func cosChatImportConfidenceValue(c cosChatImportCandidate) float64 {
	if c.OverallConfidence > 0 {
		return c.OverallConfidence
	}
	return c.Confidence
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

// cosChatImportTaskTypeLabel 无状态兜底中文标签（正常展示用 WithDict/For 优先取租户字典 label）。
func cosChatImportTaskTypeLabel(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return "候选任务"
	}
	if cosChatImportHasHan(t) {
		return t
	}
	low := strings.ToLower(t)
	switch low {
	case "uvd.order":
		return "用车需求"
	case "uvd.expedite", "shengbao.expedite":
		if low == "uvd.expedite" {
			return "催单"
		}
		return "催货"
	case "uvd.reassign":
		return "改车"
	case "uvd.cancel":
		return "取消用车"
	case "uvd.unload_confirm":
		return "卸货确认"
	case "unload_confirm":
		return "确认卸货"
	case "uvd.exception":
		return "无人车异常"
	case "shengbao.order":
		return "补货/下单"
	case "shengbao.exception":
		return "质量/缺货异常"
	case "shengbao.reconcile":
		return "对账回款"
	case "other":
		return "其他"
	case "unknown":
		return "未分类"
	}
	switch {
	case strings.Contains(low, "weather_emergency"):
		return "天气/道路应急"
	case strings.Contains(low, "weather_incident"):
		return "雪天路况异常"
	case strings.Contains(low, "battery_charging") || strings.Contains(low, "battery_rescue"):
		return "电量/充电/预热"
	case low == "uvd.rescue" || strings.Contains(low, "rescue"):
		return "救援/报修"
	case strings.Contains(low, "shift_plan") || strings.Contains(low, "route_plan"):
		return "班次/线路计划"
	case strings.Contains(low, "add_vehicle") || strings.Contains(low, "add_cancel") || strings.Contains(low, "cancel_vehicle"):
		return "大客户加车"
	case strings.Contains(low, "task_control"):
		return "任务/车门/码控制"
	case strings.Contains(low, "onsite_issue"):
		return "现场/门禁/道路障碍"
	case strings.Contains(low, "task_status"):
		return "任务同步/状态"
	case strings.Contains(low, "task_reassign") || strings.Contains(low, "reassign"):
		return "改车"
	case strings.Contains(low, "request_vehicle"):
		return "要车/派车"
	case strings.Contains(low, "dispatch_plan"):
		return "发车计划"
	case strings.Contains(low, "confirm_unload") || strings.Contains(low, "unload"):
		return "卸货确认"
	case strings.Contains(low, "incident"):
		return "异常/阻塞/故障"
	case strings.Contains(low, "coordination"):
		return "协调/归属"
	case strings.Contains(low, "change_destination") || strings.Contains(low, "destination"):
		return "改目的点"
	case strings.Contains(low, "service_notice") || strings.Contains(low, "announcement") || strings.Contains(low, "notice"):
		return "客服公告"
	case strings.Contains(low, "noise"):
		return "噪声（不建任务）"
	case low == "low_battery":
		return "低电处理"
	case strings.Contains(low, "battery"):
		return "电量/充电/预热"
	case strings.Contains(low, "charge"):
		return "充电/电量"
	case strings.Contains(low, "delay"):
		return "任务延误"
	case strings.Contains(low, "maint") || strings.Contains(low, "repair") || strings.Contains(low, "fault"):
		return "车辆维修"
	case strings.Contains(low, "reconcil") || strings.Contains(low, "finance") || strings.Contains(low, "receipt"):
		return "对账回款"
	case strings.Contains(low, "inventory"):
		return "库存核对"
	case strings.Contains(low, "order"):
		return "订单跟进"
	case strings.Contains(low, "dispatch") || strings.Contains(low, "plan") || strings.Contains(low, "schedul"):
		return "发车计划"
	case strings.Contains(low, "customer") || strings.Contains(low, "follow"):
		return "客户跟进"
	case strings.Contains(low, "approv"):
		return "审批跟进"
	}
	return "候选任务"
}

// cosChatImportIsEmergency 应急类候选（天气应急等）：显著高优提示，但仍只生成候选/待办，不写平台。
func cosChatImportIsEmergency(c cosChatImportCandidate) bool {
	t := strings.ToLower(strings.TrimSpace(c.TaskType))
	return strings.Contains(t, "weather_emergency") || strings.Contains(t, "emergency") || strings.Contains(t, "应急")
}

// cosChatImportTaskTypeFilterOptions 任务类型筛选下拉选项：租户字典（领域匹配）+ 候选里出现的未知类型（原样+兜底）。
func cosChatImportTaskTypeFilterOptions(st *cosChatImportState) []cosChatImportTaskTypeOption {
	seen := map[string]bool{}
	out := []cosChatImportTaskTypeOption{}
	domain := ""
	if st != nil {
		domain = st.filterDomain
	}
	for _, e := range cosChatImportDictEntriesForDomain(st, domain) {
		code := strings.TrimSpace(e.TaskType)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		label := strings.TrimSpace(e.Label)
		if label == "" {
			label = cosChatImportTaskTypeLabel(code)
		}
		out = append(out, cosChatImportTaskTypeOption{Code: code, Label: label})
	}
	if st != nil {
		for _, c := range st.candidates {
			code := strings.TrimSpace(c.TaskType)
			if code == "" || seen[code] {
				continue
			}
			seen[code] = true
			out = append(out, cosChatImportTaskTypeOption{Code: code, Label: cosChatImportTaskTypeLabelFor(st, code)})
		}
	}
	return out
}

// cosChatImportIsUnloadConfirm 卸货确认类候选（重复「已卸完」需聚合为一条，不逐条显示）。
func cosChatImportIsUnloadConfirm(c cosChatImportCandidate) bool {
	tt := strings.ToLower(strings.TrimSpace(c.TaskType))
	return strings.Contains(tt, "confirm_unload") || strings.Contains(tt, "unload_confirm") ||
		strings.Contains(tt, "卸货确认") || strings.Contains(tt, "已卸完")
}

func cosChatImportAggregateKey(c cosChatImportCandidate) string {
	if !cosChatImportIsUnloadConfirm(c) {
		return ""
	}
	veh := strings.TrimSpace(cosChatImportFieldValueString(c.Fields["vehicle_code"]))
	if veh == "" {
		veh = strings.TrimSpace(cosChatImportFieldValueString(c.Fields["plate"]))
	}
	area := strings.TrimSpace(cosChatImportFieldValueString(c.Fields["area_code"]))
	title := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(c.Title))), "")
	return strings.ToLower(strings.TrimSpace(c.Domain)) + "|" + strings.ToLower(veh) + "|" + strings.ToLower(area) + "|" + title
}

func cosChatImportMergeEvidence(a, b []cosChatImportEvidence) []cosChatImportEvidence {
	out := append([]cosChatImportEvidence(nil), a...)
	seen := map[string]bool{}
	key := func(ev cosChatImportEvidence) string {
		if id := strings.TrimSpace(ev.MessageID); id != "" {
			return "id:" + id
		}
		return fmt.Sprintf("seq:%d|%s|%s", ev.Seq, ev.Sender, ev.Quote)
	}
	for _, ev := range out {
		seen[key(ev)] = true
	}
	for _, ev := range b {
		k := key(ev)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, ev)
	}
	return out
}

// cosChatImportAggregateCandidates 防御性聚合重复的卸货确认候选（同车辆/区域/标题合并，
// 证据去重叠加，累加 occurrences）；非卸货确认候选原样保留。
func cosChatImportAggregateCandidates(list []cosChatImportCandidate) []cosChatImportCandidate {
	if len(list) <= 1 {
		return list
	}
	out := make([]cosChatImportCandidate, 0, len(list))
	idx := map[string]int{}
	for _, c := range list {
		key := cosChatImportAggregateKey(c)
		if key == "" {
			out = append(out, c)
			continue
		}
		if i, ok := idx[key]; ok {
			merged := out[i]
			merged.Evidence = cosChatImportMergeEvidence(merged.Evidence, c.Evidence)
			if merged.Fields == nil && len(c.Fields) > 0 {
				merged.Fields = c.Fields
			}
			n1, n2 := merged.Occurrences, c.Occurrences
			if n1 < 1 {
				n1 = 1
			}
			if n2 < 1 {
				n2 = 1
			}
			merged.Occurrences = n1 + n2
			out[i] = merged
			continue
		}
		if c.Occurrences < 1 {
			c.Occurrences = 1
		}
		idx[key] = len(out)
		out = append(out, c)
	}
	return out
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
	// 后端 FIELD_KEYS 白名单全覆盖（避免真实字段露英文 snake_case）。
	case "task_type":
		return "任务类型"
	case "task_no", "task_number", "code", "task_code":
		return "任务号"
	case "vehicle_code":
		return "车辆代码"
	case "plate", "plate_no", "plate_number", "vehicle_plate":
		return "车牌号"
	case "vin", "vehicle_vin", "frame_no":
		return "车架号"
	case "order_no", "order_number", "order_id":
		return "单号"
	case "customer", "customer_name":
		return "客户"
	case "customer_ref":
		return "客户关联"
	case "order_ref":
		return "订单关联"
	case "project_ref":
		return "项目关联"
	case "supplier", "supplier_name":
		return "供应商"
	case "supplier_ref":
		return "供应商关联"
	case "scheduled_at", "depart_time":
		return "发车时间"
	case "scheduled_basis":
		return "时间依据"
	case "due_at", "due_date":
		return "截止时间"
	case "deadline":
		return "最晚时间"
	case "date", "day", "task_date", "biz_date":
		return "日期"
	case "time", "time_window", "remind_at", "due", "sent_at":
		return "时间"
	case "amount_cents":
		return "金额（分）"
	case "amount", "price", "fee":
		return "金额"
	case "quantity", "qty", "count":
		return "数量"
	case "priority":
		return "优先级"
	case "dependencies":
		return "依赖"
	case "segment_key":
		return "分段"
	case "topic", "agenda", "segment":
		return "议题"
	case "area_code", "area":
		return "网点/区域代码"
	case "scope":
		return "范围"
	case "shift":
		return "班次"
	case "routes":
		return "发车线路"
	case "route_from":
		return "起点线路"
	case "route_to":
		return "终点线路"
	case "action":
		return "动作"
	case "incident_kind":
		return "异常类型"
	case "blocker":
		return "阻塞原因"
	case "current_state":
		return "当前状态"
	case "parties":
		return "相关方"
	case "location":
		return "位置"
	case "destination":
		return "目的点"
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
	case "sku", "product", "item":
		return "商品"
	case "receiver", "consignee":
		return "收货人"
	case "battery":
		return "电量"
	case "battery_state", "soc":
		return "电量状态"
	case "owner_name", "owner":
		return "负责人"
	case "owner_user_id":
		return "负责人账号"
	case "acceptance_criteria", "acceptance":
		return "验收标准"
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
		if cosChatImportDisplayKind(c) == kind {
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportFilterTaskType(list []cosChatImportCandidate, taskType string) []cosChatImportCandidate {
	taskType = strings.ToLower(strings.TrimSpace(taskType))
	if taskType == "" || taskType == "all" {
		return list
	}
	out := make([]cosChatImportCandidate, 0, len(list))
	for _, c := range list {
		if strings.ToLower(strings.TrimSpace(c.TaskType)) == taskType {
			out = append(out, c)
		}
	}
	return out
}

func cosChatImportFilterCandidates(list []cosChatImportCandidate, status, domain, kind, taskType string) []cosChatImportCandidate {
	return cosChatImportFilterStatus(cosChatImportFilterTaskType(cosChatImportFilterDomain(cosChatImportFilterKind(list, kind), domain), taskType), status)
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
	// 展示硬脱敏：手机号统一掩码；无发送人/时间保持空（不编假值）。
	m.Sender = cosChatImportMaskPhone(m.Sender)
	m.SentAt = cosChatImportMaskPhone(m.SentAt)
	m.Text = cosChatImportMaskPhone(m.Text)
	m.QuotedText = cosChatImportMaskPhone(m.QuotedText)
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
	st.editNote, st.mergeInto, st.mergeManual, st.ignoreNote, st.ignoreReason = "", "", "", "", ""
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
	for i := range clean {
		clean[i] = cosChatImportMaskPhone(clean[i])
	}
	entry := cosChatImportFeedback{
		Tenant: cosChatImportMaskPhone(strings.TrimSpace(tenant)), CandidateCode: cosChatImportShortCode(candID),
		Action: cosChatImportMaskPhone(action), Reasons: clean, At: time.Now().Unix(),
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
	if strings.TrimSpace(s.client.base) == "" {
		st.loaded = true
		return
	}
	a.cosChatImportEnsureDict(s)
	if st.loaded || st.loadingCandidates || st.triedLoad {
		return
	}
	st.triedLoad = true
	a.cosChatImportFetch(s)
}

// cosChatImportEnsureDict 拉取租户任务字典 GET /dictionary（失败/404 静默回退内置字典，不阻断页面）。
func (a *App) cosChatImportEnsureDict(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	st := cosChatImportGet()
	cosChatImportSyncTenant(st, s)
	if st.dictTried || st.dict != nil || strings.TrimSpace(s.client.base) == "" {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		return
	}
	st.dictTried = true
	go func() {
		d, err := s.client.cosChatImportDictionary(tenant)
		if err != nil {
			return
		}
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			if d != nil && len(d.Entries) > 0 {
				cosChatImportGet().dict = d
			}
		})
	}()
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
	var meta *cosChatImportMeetingMeta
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
		meta = &cosChatImportMeetingMeta{Title: meetingTitle, Date: meetingDate, Participants: participants}
	}
	in := cosChatImportInput{Source: src, ChatName: name, RawText: st.rawText, MeetingMeta: meta}
	file := st.file
	st.err, st.extractErr, st.duplicateNotice = "", "", ""
	st.stepImport, st.stepParse, st.stepExtract = "run", "", ""
	st.busy = true
	st.flowKind = ""
	st.batch = nil
	st.messages = nil
	st.previewMsgID, st.previewMsgSeq = "", 0
	st.extractionMode = ""
	st.extractQueue = nil
	st.stepList, st.stepPick = "", ""
	st.pkg, st.pkgChats = nil, nil
	st.pkgSelected, st.pkgImported = map[string]bool{}, map[string]bool{}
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
			if res.Duplicate {
				st.duplicateNotice = "该记录已导入过，已载入原批次"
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
	st.err, st.extractErr, st.duplicateNotice = "", "", ""
	st.flowKind = "package"
	st.stepImport, st.stepParse, st.stepList, st.stepPick, st.stepExtract = "run", "", "", "", ""
	st.busy = true
	st.batch = nil
	st.messages = nil
	st.previewMsgID, st.previewMsgSeq = "", 0
	st.extractionMode = ""
	st.extractQueue = nil
	st.pkg, st.pkgChats = nil, nil
	st.pkgSelected, st.pkgImported = map[string]bool{}, map[string]bool{}
	st.msgEdits = map[string]cosChatImportMsgEdit{}
	st.msgIgnored = map[string]bool{}
	st.msgEditKey, st.msgEditErr = "", ""
	cosChatImportClearPanel(st)
	go func() {
		resp, err := s.client.cosChatImportExportPackage(tenant, file.Name, file.Data, "", true)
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
		autoChatKey := ""
		var autoChat cosChatImportExportChat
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
			pkg := *resp
			if strings.TrimSpace(pkg.FileName) == "" {
				pkg.FileName = file.Name
			}
			if strings.TrimSpace(pkg.SourceTool) == "" && strings.TrimSpace(pkg.Adapter) != "" {
				pkg.SourceTool = pkg.Adapter
			}
			st.pkg = &pkg
			st.pkgChats = append([]cosChatImportExportChat(nil), pkg.Chats...)
			st.pkgSelected = map[string]bool{}
			st.pkgImported = map[string]bool{}
			st.stepImport = "ok"
			st.stepParse = "ok"
			st.stepList = "ok"
			if len(pkg.Chats) == 0 {
				// 兜底：后端若直接返回 batch/messages（非 dry_run 响应），按单会话直接提取。
				if pkg.Batch != nil && strings.TrimSpace(pkg.Batch.ID) != "" {
					batch := *pkg.Batch
					st.batch = &batch
					st.messages = pkg.Messages
					chat := cosChatImportExportChat{
						Index: 0, ChatKey: batch.ID, ChatName: batch.ChatName, FileName: pkg.FileName,
						SourceFormat: pkg.SourceFormat, MessageCount: batch.MessageCount,
						DateMin: batch.DateMin, DateMax: batch.DateMax,
					}
					st.pkgChats = []cosChatImportExportChat{chat}
					st.pkgSelected[chat.selector()] = true
					st.stepPick = "ok"
					st.stepExtract = "run"
					autoBatch = batch.ID
					return
				}
				st.busy = false
				st.stepList = "err"
				st.stepPick = "err"
				st.err = "导出包里没有可解析的会话"
				return
			}
			if len(pkg.Chats) == 1 {
				// 单会话：自动选定并走正式导入（再次上传同文件 + chat_selector）。
				ch := pkg.Chats[0]
				st.pkgSelected[ch.selector()] = true
				st.stepPick = "run"
				autoChat = ch
				autoChatKey = ch.selector()
				return
			}
			// 多会话：列出会话等用户勾选后点「导入所选会话」。
			st.busy = false
		})
		if autoBatch != "" {
			a.cosChatImportDoExtract(s, tenant, autoBatch)
			return
		}
		if autoChatKey != "" {
			a.cosChatImportDoPackageImports(s, tenant, file, []cosChatImportExportChat{autoChat})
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
	if st.pkg == nil || st.pkgFile == nil || len(st.pkgChats) == 0 {
		st.err = "请先上传并解析导出包"
		return
	}
	chats := make([]cosChatImportExportChat, 0, len(st.pkgSelected))
	for _, ch := range st.pkgChats {
		key := ch.selector()
		if st.pkgSelected[key] {
			chats = append(chats, ch)
		}
	}
	if len(chats) == 0 {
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
	st.err, st.extractErr, st.duplicateNotice = "", "", ""
	a.cosChatImportDoPackageImports(s, tenant, st.pkgFile, chats)
}

// cosChatImportDoPackageImports 逐个 chat_selector 再次上传同文件正式导入（串行；重复导入 200 duplicate:true 当提示不报错），
// 随后按批次队列提取候选；成功后保留导出包与其余会话，可继续勾选导入。
func (a *App) cosChatImportDoPackageImports(s *cosPanel, tenant string, file *cosChatImportFile, chats []cosChatImportExportChat) {
	if s == nil || s.client == nil || file == nil || len(chats) == 0 {
		return
	}
	go func() {
		type pkgImportItem struct {
			chat      cosChatImportExportChat
			batch     cosChatImportBatch
			messages  []cosChatImportMessage
			duplicate bool
		}
		items := []pkgImportItem{}
		duplicateCount := 0
		for _, ch := range chats {
			resp, err := s.client.cosChatImportExportPackage(tenant, file.Name, file.Data, ch.selector(), false)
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
			if err != nil {
				name := cosChatImportMaskPhone(cosChatImportSessionName(ch))
				msg := err.Error()
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur != tenant {
						return
					}
					st := cosChatImportGet()
					st.busy = false
					st.stepPick = "err"
					st.err = "导入「" + name + "」失败：" + msg
				})
				return
			}
			if resp == nil {
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur != tenant {
						return
					}
					st := cosChatImportGet()
					st.busy = false
					st.stepPick = "err"
					st.err = "导入所选会话失败：接口未返回内容"
				})
				return
			}
			var batch cosChatImportBatch
			if resp.Batch != nil {
				batch = *resp.Batch
			} else {
				batch.ID = strings.TrimSpace(resp.BatchID)
			}
			if strings.TrimSpace(batch.ID) == "" {
				a.cosMutateState(s, func() {
					if cur, _ := s.client.tenantInfo(); cur != tenant {
						return
					}
					st := cosChatImportGet()
					st.busy = false
					st.stepPick = "err"
					st.err = "导入所选会话失败：接口未返回批次"
				})
				return
			}
			if strings.TrimSpace(batch.ChatName) == "" {
				batch.ChatName = cosChatImportSessionName(ch)
			}
			if strings.TrimSpace(batch.SourceFormat) == "" {
				batch.SourceFormat = cosChatImportFirstNonEmpty(ch.SourceFormat, resp.SourceFormat)
			}
			if strings.TrimSpace(batch.SourceTool) == "" {
				batch.SourceTool = resp.SourceTool
			}
			if strings.TrimSpace(batch.DateMin) == "" {
				batch.DateMin = ch.DateMin
			}
			if strings.TrimSpace(batch.DateMax) == "" {
				batch.DateMax = ch.DateMax
			}
			if resp.Duplicate {
				duplicateCount++
			}
			items = append(items, pkgImportItem{chat: ch, batch: batch, messages: resp.Messages, duplicate: resp.Duplicate})
		}
		batchIDs := make([]string, 0, len(items))
		for _, it := range items {
			if bid := strings.TrimSpace(it.batch.ID); bid != "" {
				batchIDs = append(batchIDs, bid)
			}
		}
		first := items[0]
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				return
			}
			st := cosChatImportGet()
			st.stepPick = "ok"
			st.stepList = "ok"
			st.stepExtract = "run"
			st.err, st.extractErr = "", ""
			batch := first.batch
			st.batch = &batch
			st.messages = first.messages
			if st.pkgImported == nil {
				st.pkgImported = map[string]bool{}
			}
			for _, it := range items {
				key := it.chat.selector()
				st.pkgImported[key] = true
				delete(st.pkgSelected, key)
			}
			st.extractQueue = append([]string(nil), batchIDs...)
			switch {
			case duplicateCount == 1:
				st.duplicateNotice = "该会话已导入过，已载入原批次"
			case duplicateCount > 1:
				st.duplicateNotice = fmt.Sprintf("%d 个会话已导入过，已载入原批次", duplicateCount)
			default:
				st.duplicateNotice = ""
			}
		})
		if len(batchIDs) == 0 {
			a.cosMutateState(s, func() {
				if cur, _ := s.client.tenantInfo(); cur == tenant {
					st := cosChatImportGet()
					st.busy = false
				}
			})
			return
		}
		a.cosChatImportDoExtractQueue(s, tenant, batchIDs)
	}()
}

func cosChatImportFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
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
	if kind == "accept" && cosChatImportDisplayKind(cand) != "task" {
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
		displayFields := cosChatImportCandidateDisplayFields(cand)
		add := func(k string) {
			k = strings.TrimSpace(k)
			// task_type 不在 PATCH fields 白名单内（用上方意图下拉改），不当作普通字段输入；
			// owner_user_id 是内部账号 ID，不展示/不直接编辑（负责人用 owner_name 字段改）。
			if k == "" || k == "task_type" || k == "owner_user_id" || seen[k] {
				return
			}
			seen[k] = true
			val := ""
			if v, ok := displayFields[k]; ok {
				val = cosChatImportMaskPhone(cosChatImportFieldValueString(v))
			}
			st.editFields = append(st.editFields, cosChatImportEditField{Key: k, Label: cosChatImportFieldLabel(k), Value: val})
		}
		for _, k := range cosChatImportSortedKeys(displayFields) {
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
		st.mergeManual = ""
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
		Sender: cosChatImportMaskPhone(strings.TrimSpace(st.msgEditSender)),
		SentAt: cosChatImportMaskPhone(strings.TrimSpace(st.msgEditTime)),
		Text:   cosChatImportMaskPhone(text),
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
			wid := ""
			if resp.WorkItemID != nil {
				wid = strings.TrimSpace(*resp.WorkItemID)
			}
			if wid == "" {
				wid = cosChatImportLinkedWorkItemID(resp.Candidate)
			}
			if wid != "" {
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
				st.receiptNotes[id] = cosChatImportMaskPhone(resp.Message)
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
	body = cosChatImportMaskBodyMap(body)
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
