package app

// 对话转任务 M0 守卫（2027-01-02）：
//   - 客户端契约：POST /、/upload multipart、/{id}/extract、GET /candidates、PATCH /candidates/{id}、
//     POST /candidates/{id}/accept；错误中文；401/403 状态保留；不触达 /platform；
//   - 导入粘贴（含微信常见格式提示/低置信消息修正忽略）、文件上传（txt/csv/json/md/docx/xlsx）、
//     会议纪要/转写来源与会议 meta；
//   - 解析预览、候选收件箱、证据展开、状态/领域/candidate_kind 筛选；
//   - 人审：accept（work_item_id 非空真实任务卡 / null「已接受，待生成任务（M1）」）、
//     编辑 candidate_kind/task_type/fields PATCH +「已记录纠正，用于后续优化」+ 反馈记录、
//     ignore 原因、merge、needs_info；
//   - viewer 只读（隐藏写按钮，handler 也拒绝）；错误中文/部分失败/403 无重试；重复点击不重复写、不自动重试；
//   - 共享 UI 底座守卫：图标唯一、无新 hex、无旧按钮/胶囊、44 触控、1440/1024/768/390 无横向溢出；
//   - 侧栏「对话转任务」入口 + 能力 chat_imports=false 裁剪。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

// ---- 测试 HTTP mock（记录所有请求；可注入各端点响应）----

type cosChatImportTestCall struct {
	Method      string
	Path        string
	Query       string
	ContentType string
	Body        string
	Form        map[string]string
	Filename    string
	FileData    []byte
}

type cosChatImportTestSrv struct {
	t   *testing.T
	mu  sync.Mutex
	srv *httptest.Server

	calls []cosChatImportTestCall

	create        func(body map[string]any) (int, string)
	upload        func(form map[string]string, filename string, data []byte) (int, string)
	exportPackage func(form map[string]string, filename string, data []byte) (int, string)
	dictionary    func() (int, string)
	extract       func(batchID string, body map[string]any) (int, string)
	list          func(q url.Values) (int, string)
	patch         func(id string, body map[string]any) (int, string)
	accept        func(id string, body map[string]any) (int, string)
}

func newCosChatImportTestSrv(t *testing.T) *cosChatImportTestSrv {
	t.Helper()
	m := &cosChatImportTestSrv{t: t}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() { m.srv.Close() })
	return m
}

func (m *cosChatImportTestSrv) handle(w http.ResponseWriter, r *http.Request) {
	call := cosChatImportTestCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, ContentType: r.Header.Get("Content-Type")}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var bodyMap map[string]any
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "multipart/form-data") {
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		if err := r.ParseMultipartForm(8 << 20); err == nil && r.MultipartForm != nil {
			call.Form = map[string]string{}
			for k, vs := range r.MultipartForm.Value {
				if len(vs) > 0 {
					call.Form[k] = vs[0]
				}
			}
			if fhs := r.MultipartForm.File["file"]; len(fhs) > 0 {
				if f, err := fhs[0].Open(); err == nil {
					data, _ := io.ReadAll(f)
					_ = f.Close()
					call.Filename = fhs[0].Filename
					call.FileData = data
				}
			}
		}
	} else if len(raw) > 0 {
		call.Body = string(raw)
		_ = json.Unmarshal(raw, &bodyMap)
	}
	m.mu.Lock()
	m.calls = append(m.calls, call)
	m.mu.Unlock()

	prefix := "/v1/tenants/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, `{"detail":"bad path"}`, 404)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	i := strings.Index(rest, "/")
	if i < 0 {
		http.Error(w, `{"detail":"not found"}`, 404)
		return
	}
	rest = rest[i:]
	if !strings.HasPrefix(rest, "/chat-imports") {
		http.Error(w, `{"detail":"not found"}`, 404)
		return
	}
	suffix := strings.TrimPrefix(rest, "/chat-imports")
	status, resp := 404, `{"detail":"未找到请求的内容"}`
	switch {
	case suffix == "" && r.Method == http.MethodPost:
		if m.create != nil {
			status, resp = m.create(bodyMap)
		}
	case suffix == "/upload" && r.Method == http.MethodPost:
		if m.upload != nil {
			status, resp = m.upload(call.Form, call.Filename, call.FileData)
		}
	case suffix == "/export-package" && r.Method == http.MethodPost:
		if m.exportPackage != nil {
			status, resp = m.exportPackage(call.Form, call.Filename, call.FileData)
		}
	case suffix == "/dictionary" && r.Method == http.MethodGet:
		if m.dictionary != nil {
			status, resp = m.dictionary()
		}
	case strings.HasSuffix(suffix, "/extract") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(suffix, "/"), "/extract")
		if m.extract != nil {
			status, resp = m.extract(id, bodyMap)
		}
	case suffix == "/candidates" && r.Method == http.MethodGet:
		if m.list != nil {
			status, resp = m.list(r.URL.Query())
		}
	case strings.HasPrefix(suffix, "/candidates/") && strings.HasSuffix(suffix, "/accept") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(suffix, "/candidates/"), "/accept")
		if m.accept != nil {
			status, resp = m.accept(id, bodyMap)
		}
	case strings.HasPrefix(suffix, "/candidates/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(suffix, "/candidates/")
		if m.patch != nil {
			status, resp = m.patch(id, bodyMap)
		}
	default:
		status, resp = 405, `{"detail":"method not allowed"}`
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp)
}

func (m *cosChatImportTestSrv) snapshot() []cosChatImportTestCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosChatImportTestCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *cosChatImportTestSrv) count(method, pathSub string) int {
	n := 0
	for _, c := range m.snapshot() {
		if c.Method == method && strings.Contains(c.Path, pathSub) {
			n++
		}
	}
	return n
}

func (m *cosChatImportTestSrv) last(method, pathSub string) (cosChatImportTestCall, bool) {
	cs := m.snapshot()
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].Method == method && strings.Contains(cs[i].Path, pathSub) {
			return cs[i], true
		}
	}
	return cosChatImportTestCall{}, false
}

func (m *cosChatImportTestSrv) assertOnlyChatImports(t *testing.T) {
	t.Helper()
	for _, c := range m.snapshot() {
		if !strings.HasPrefix(c.Path, "/v1/tenants/") || !strings.Contains(c.Path, "/chat-imports") {
			t.Errorf("出现了 chat-imports 之外的请求：%s %s", c.Method, c.Path)
		}
		if strings.Contains(c.Path, "/platform") {
			t.Errorf("M0 不得出现平台写调用：%s %s", c.Method, c.Path)
		}
	}
}

// ---- 通用测试助手 ----

func cosChatImportTestReset(t *testing.T) {
	t.Helper()
	oldSt := cosChatImportSt
	oldHdr := cosOrcaHeaderMenuOpen
	oldEmb := cosWBEmbeddedModule
	oldFrameW := cosOrcaHeaderFrameW
	cosChatImportSt = nil
	cosOrcaHeaderMenuOpen = map[string]bool{}
	cosWBEmbeddedModule = false
	cosOrcaHeaderFrameW = 0
	cosChatImportFeedbackReset()
	cosUXCopyReset()
	cosTenantCapReset()
	t.Cleanup(func() {
		cosChatImportSt = oldSt
		cosOrcaHeaderMenuOpen = oldHdr
		cosWBEmbeddedModule = oldEmb
		cosOrcaHeaderFrameW = oldFrameW
		cosChatImportFeedbackReset()
		cosTenantCapReset()
	})
}

func cosChatImportTestPanel(srv *httptest.Server, tenant, role, roleLabel string) *cosPanel {
	return &cosPanel{
		client: &cosClient{
			base: srv.URL, hc: srv.Client(), cookie: "COS_SESSION=test",
			tenant: tenant, tenantName: "盛包", role: role, roleLabel: roleLabel, userID: "USR-TEST",
		},
		prefix: "cit-" + tenant + "-", section: cosSecChatImport,
	}
}

func cosChatImportRender(t *testing.T, a *App, panel *cosPanel, width, height int) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(width)).Height(float32(height)).Children(func() {
			a.cosChatImportContent(c, panel, themeLightForTest())
		})
	}, width, height)
	tt.Frame()
	return tt
}

func cosChatImportSeed(st *cosChatImportState, tenant string, cands []cosChatImportCandidate) {
	cosChatImportResetState(st)
	st.tenant = tenant
	st.loaded = true
	st.candidates = cands
}

func cosChatImportTestCandidate(id, kind, domain, taskType, title, status string) cosChatImportCandidate {
	return cosChatImportCandidate{
		ID: id, BatchID: "batch-internal-1", Domain: domain, CandidateKind: kind,
		TaskType: taskType, Title: title, Summary: "摘要 " + title, Status: status,
		Fields: map[string]any{
			"plate": "鲁B30054T", "owner_name": "王运营", "due_at": "2027-01-05T09:00:00+08:00",
			"acceptance_criteria": "照片回执齐全", "owner_user_id": "USR-000000000123456789",
		},
		MissingFields: []string{"vin"},
		Priority:      "high", Confidence: 0.86, RiskLevel: "read_only",
		SuggestedAction: cosChatImportSuggestedAction{Kind: "read_only_check", Label: "核对卸货照片"},
		Evidence: []cosChatImportEvidence{
			{MessageID: "msg-internal-1", Seq: 1, Sender: "张三", SentAt: "2027-01-02T09:15:00+08:00", Quote: "鲁B30054T 到站了，确认卸货"},
		},
	}
}

func cosChatImportAssertNoRawIDs(t *testing.T, texts string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if id == "" {
			continue
		}
		if strings.Contains(texts, id) {
			t.Errorf("界面不应显示内部 id %q\n%s", id, texts)
		}
	}
}

func cosChatImportFindMaxRect(tt *ui.Tester, label string) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, r := range tt.FindAll(label) {
		if !found || r.H > best.H || (r.H == best.H && r.W > best.W) {
			best, found = r, true
		}
	}
	return best, found
}

// =========================================================================
// 1) 客户端契约（真实 API 路径 / multipart / 查询参数 / 错误中文 / 不触平台）
// =========================================================================

func TestCosChatImportClientContract(t *testing.T) {
	srv := newCosChatImportTestSrv(t)
	created := `{"batch":{"id":"batch-1","status":"parsed","source":"wechat","chat_name":"测试群","message_count":2,"parsed_count":2,"unparsed_count":0,"created_at":"2027-01-02T09:15:00+08:00"},"messages":[{"id":"m1","seq":1,"sender":"测试甲","sent_at":"2027-01-02T09:15:00+08:00","text":"测试车辆A1 到站","quoted_text":"引用"},{"id":"m2","seq":2,"sender":"测试乙","sent_at":"2027-01-02T09:16:00+08:00","text":"收到"}]}`
	srv.create = func(body map[string]any) (int, string) {
		if body["source"] != "meeting_minutes" || body["chat_name"] != "测试例会" {
			t.Errorf("create body = %+v", body)
		}
		if _, bad := body["meeting_title"]; bad {
			t.Errorf("create 不应再发顶层 meeting_title：%+v", body)
		}
		mm, ok := body["meeting_meta"].(map[string]any)
		if !ok || mm["title"] != "测试例会" || mm["date"] != "2027-01-04" {
			t.Errorf("create meeting_meta = %+v", body["meeting_meta"])
		}
		if parts, ok := mm["participants"].([]any); !ok || len(parts) != 2 {
			t.Errorf("create meeting_meta.participants = %+v", mm["participants"])
		}
		return 201, created
	}
	srv.upload = func(form map[string]string, filename string, data []byte) (int, string) {
		if form["source"] != "wechat" || form["chat_name"] != "群聊文件" || filename != "聊天记录.txt" || string(data) != "测试甲 09:15\n测试车辆A1 到站" {
			t.Errorf("upload form=%+v file=%q data=%q", form, filename, string(data))
		}
		mm := map[string]any{}
		if err := json.Unmarshal([]byte(form["meeting_meta"]), &mm); err != nil || mm["title"] != "测试纪要" {
			t.Errorf("upload meeting_meta = %q err=%v", form["meeting_meta"], err)
		}
		return 201, created
	}
	srv.extract = func(batchID string, body map[string]any) (int, string) {
		if batchID != "batch-1" || body["domain"] != "auto" {
			t.Errorf("extract batch=%q body=%+v", batchID, body)
		}
		return 200, `{"batch_id":"batch-1","status":"extracted","candidate_count":1,"extraction_mode":"rules","candidates":[{"id":"cand-1","batch_id":"batch-1","domain":"uvd","candidate_kind":"task","task_type":"uvd.unload_confirm","title":"卸货确认","summary":"","fields":{"owner_name":"测试负责人"},"missing_fields":["vin"],"priority":"high","confidence":0.9,"task_type_confidence":0.95,"overall_confidence":0.91,"risk_level":"read_only","suggested_action":{"kind":"read_only_check","label":"核对照片"},"evidence":[{"message_id":"m1","seq":1,"sender":"测试甲","sent_at":"2027-01-02T09:15:00+08:00","quote":"测试车辆A1 到站"}],"entity_matches":[{"kind":"vehicle","value":"TEST-A1","matched":true,"match_status":"matched"}],"owner_name":"测试负责人","owner_user_id":"USR-INTERNAL-1","owner_status":"matched","due_at":"2027-01-03T09:00:00+08:00","needs_clarification":false,"linked_work_item_id":"WI-LINK-1","status":"pending","extraction_mode":"rules","created_at":"2027-01-02T09:15:00+08:00","updated_at":"2027-01-02T09:15:00+08:00"}]}`
	}
	srv.list = func(q url.Values) (int, string) {
		if q.Get("batch_id") != "batch-1" || q.Get("status") != "pending" || q.Get("domain") != "uvd" {
			t.Errorf("query = %v", q)
		}
		return 200, `{"items":[{"id":"cand-1","batch_id":"batch-1","domain":"uvd","candidate_kind":"decision","task_type":"uvd.order","title":"t","fields":{},"missing_fields":[],"priority":"normal","confidence":0.5,"task_type_confidence":0.4,"overall_confidence":0.5,"risk_level":"needs_review","suggested_action":{"kind":"create_todo","label":"l"},"evidence":[],"entity_matches":[{"kind":"area","value":"测试网点","matched":false,"match_status":"pending"}],"needs_clarification":true,"owner_status":"unassigned","linked_work_item_id":null,"status":"pending","extraction_mode":"rules","created_at":"","updated_at":"","segment":"议题 A","matched_entity_status":"matched"}]}`
	}
	srv.patch = func(id string, body map[string]any) (int, string) {
		if id != "cand-1" || body["status"] != "needs_info" || body["task_type"] != "uvd.incident" || body["candidate_kind"] != "task" || body["merged_into"] != "cand-2" || body["note"] != "补充" {
			t.Errorf("patch id=%q body=%+v", id, body)
		}
		fields, _ := body["fields"].(map[string]any)
		if n, ok := fields["amount_cents"].(float64); !ok || n != 12345 {
			t.Errorf("patch amount_cents 应为数字 12345: %#v", fields["amount_cents"])
		}
		return 200, `{"id":"cand-1","batch_id":"batch-1","domain":"uvd","candidate_kind":"task","task_type":"uvd.incident","title":"t2","fields":{},"missing_fields":[],"priority":"normal","confidence":0.6,"risk_level":"needs_review","suggested_action":{"kind":"create_todo","label":"l"},"evidence":[],"status":"needs_info","extraction_mode":"rules","created_at":"","updated_at":""}`
	}
	srv.accept = func(id string, body map[string]any) (int, string) {
		if id != "cand-2" {
			t.Errorf("accept id=%q", id)
		}
		return 200, `{"candidate":{"id":"cand-2","batch_id":"batch-1","domain":"shengbao","candidate_kind":"task","task_type":"shengbao.order","title":"跟单","fields":{},"missing_fields":[],"priority":"normal","confidence":0.7,"risk_level":"read_only","suggested_action":{"kind":"create_todo","label":"确认"},"evidence":[],"status":"accepted","extraction_mode":"rules","linked_work_item_id":"wi-internal-9f8a7b6c","created_at":"","updated_at":""},"work_item_id":"wi-internal-9f8a7b6c","work_item_url":"/v1/tenants/TEN-X/runtime/work-items/wi-internal-9f8a7b6c","task_created":true,"sink":"runtime","message":"已生成"}`
	}
	srv.dictionary = func() (int, string) {
		return 200, `{"active_version":"tenant-v2","source":"tenant","entries":[{"task_type":"uvd.order","domain":"uvd","label":"用车需求(租户)"},{"task_type":"other","domain":"unknown","label":"其他"}]}`
	}
	var exportCalls []map[string]string
	srv.exportPackage = func(form map[string]string, filename string, data []byte) (int, string) {
		exportCalls = append(exportCalls, form)
		if strings.TrimSpace(form["dry_run"]) == "true" {
			return 201, `{"source_format":"zip","source_tool":"wechat-export-tool","adapter":"wechat","file_name":"export.zip","file_sha256":"abc","chats":[{"index":0,"chat_key":"chat-a","chat_name":"测试会话甲","file_name":"a.txt","source_format":"txt","message_count":10,"date_min":"2027-01-01","date_max":"2027-01-02","selected":false},{"index":1,"chat_key":"chat-b","chat_name":"测试会话乙","file_name":"b.txt","source_format":"txt","message_count":5,"date_min":"2027-01-02","date_max":"2027-01-02","selected":false}],"selected":null,"duplicate":false,"dry_run":true,"batch":null,"messages":[]}`
		}
		if form["chat_selector"] != "chat-a" {
			t.Errorf("export formal form=%v", form)
		}
		return 201, `{"import_id":"batch-e1","batch_id":"batch-e1","source_format":"txt","source_tool":"wechat-export-tool","adapter":"wechat","file_name":"export.zip","file_sha256":"abc","chats":[{"index":0,"chat_key":"chat-a","chat_name":"测试会话甲","file_name":"a.txt","source_format":"txt","message_count":10,"date_min":"2027-01-01","date_max":"2027-01-02","selected":true}],"selected":0,"duplicate":false,"dry_run":false,"batch":{"id":"batch-e1","status":"parsed","source":"wechat","chat_name":"测试会话甲","message_count":10,"parsed_count":9,"unparsed_count":1,"created_at":"2027-01-02T09:15:00+08:00"},"messages":[{"id":"em1","seq":1,"sender":"测试甲","sent_at":"2027-01-02T09:15:00+08:00","text":"测试"}]}`
	}
	c := &cosClient{base: srv.srv.URL, hc: srv.srv.Client(), cookie: "COS_SESSION=abc", tenant: "TEN-X"}

	// POST / 创建（会议纪要来源 + 嵌套 meeting_meta）
	imp, err := c.cosChatImportCreate("TEN-X", cosChatImportInput{
		Source: "meeting_minutes", ChatName: "测试例会", RawText: "会议正文",
		MeetingMeta: &cosChatImportMeetingMeta{Title: "测试例会", Date: "2027-01-04", Participants: []string{"测试甲", "测试乙"}},
	})
	if err != nil {
		t.Fatalf("create err = %v", err)
	}
	if imp.Batch.ID != "batch-1" || imp.Batch.ParsedCount != 2 || len(imp.Messages) != 2 || imp.Messages[0].QuotedText != "引用" {
		t.Fatalf("create resp = %+v", imp)
	}
	if call, _ := srv.last("POST", "/chat-imports"); !strings.HasSuffix(call.Path, "/chat-imports") || call.ContentType != "application/json" {
		t.Errorf("create call = %+v", call)
	}
	// upload multipart（meeting_meta JSON 字段）
	if _, err := c.cosChatImportUpload("TEN-X", cosChatImportInput{
		Source: "wechat", ChatName: "群聊文件", RawText: "ignored",
		MeetingMeta: &cosChatImportMeetingMeta{Title: "测试纪要"},
	}, "聊天记录.txt", []byte("测试甲 09:15\n测试车辆A1 到站")); err != nil {
		t.Fatalf("upload err = %v", err)
	}
	// extract
	ex, err := c.cosChatImportExtract("TEN-X", "batch-1", "")
	if err != nil {
		t.Fatalf("extract err = %v", err)
	}
	cand1 := ex.Candidates[0]
	if ex.CandidateCount != 1 || cand1.CandidateKind != "task" || cand1.SuggestedAction.Label != "核对照片" || len(cand1.EntityMatches) != 1 || !cand1.EntityMatches[0].Matched || cand1.OwnerName != "测试负责人" || cand1.OwnerStatus != "matched" || cand1.LinkedWorkItemID == nil || *cand1.LinkedWorkItemID != "WI-LINK-1" || cand1.OverallConfidence != 0.91 {
		t.Fatalf("extract resp = %+v", cand1)
	}
	// candidates 查询参数 + 新字段
	list, err := c.cosChatImportCandidates("TEN-X", "batch-1", "pending", "uvd")
	if err != nil {
		t.Fatalf("candidates err = %v", err)
	}
	if len(list) != 1 || list[0].Segment != "议题 A" || len(list[0].EntityMatches) != 1 || list[0].EntityMatches[0].Kind != "area" || list[0].NeedsClarification == nil || !*list[0].NeedsClarification || list[0].OwnerStatus != "unassigned" || list[0].TaskTypeConfidence != 0.4 {
		t.Fatalf("candidates = %+v", list)
	}
	// patch（amount_cents 数字 + task_type/candidate_kind）
	upd, err := c.cosChatImportPatchCandidate("TEN-X", "cand-1", map[string]any{
		"status": "needs_info", "task_type": "uvd.incident", "candidate_kind": "task",
		"merged_into": "cand-2", "note": "补充", "fields": map[string]any{"amount_cents": int64(12345)},
	})
	if err != nil || upd.Status != "needs_info" || upd.TaskType != "uvd.incident" {
		t.Fatalf("patch upd=%+v err=%v", upd, err)
	}
	// accept（后端真实字段：work_item_id/work_item_url/task_created/sink；无 work_item 对象）
	acc, err := c.cosChatImportAccept("TEN-X", "cand-2", nil)
	if err != nil {
		t.Fatalf("accept err = %v", err)
	}
	if acc.WorkItemID == nil || *acc.WorkItemID != "wi-internal-9f8a7b6c" || acc.WorkItemURL != "/v1/tenants/TEN-X/runtime/work-items/wi-internal-9f8a7b6c" || !acc.TaskCreated || acc.Sink != "runtime" || acc.WorkItem != nil || acc.Message != "已生成" {
		t.Fatalf("accept resp = %+v", acc)
	}
	if acc.Candidate.LinkedWorkItemID == nil || *acc.Candidate.LinkedWorkItemID != "wi-internal-9f8a7b6c" {
		t.Fatalf("accept candidate linked_work_item_id = %+v", acc.Candidate.LinkedWorkItemID)
	}
	// accept null work_item_id
	srv.accept = func(id string, body map[string]any) (int, string) {
		return 200, `{"candidate":{"id":"cand-3","status":"accepted","title":"x"},"work_item_id":null,"work_item_url":null,"task_created":false,"sink":"none","message":"待生成"}`
	}
	acc2, err := c.cosChatImportAccept("TEN-X", "cand-3", nil)
	if err != nil || acc2.WorkItemID != nil || acc2.TaskCreated || acc2.Message != "待生成" {
		t.Fatalf("accept null resp=%+v err=%v", acc2, err)
	}
	// accept 兼容可选 work_item 对象（以后后端提供）
	srv.accept = func(id string, body map[string]any) (int, string) {
		return 200, `{"candidate":{"id":"cand-4","status":"accepted"},"work_item_id":"wi-9","work_item_url":"/v1/x","task_created":true,"sink":"runtime","message":"ok","work_item":{"id":"wi-9","number":"任务-1001","title":"任务","owner_name":"负责人","status":"open","route":"/cos/work-item/WI-1"}}`
	}
	acc3, err := c.cosChatImportAccept("TEN-X", "cand-4", nil)
	if err != nil || acc3.WorkItem == nil || acc3.WorkItem.Number != "任务-1001" || acc3.WorkItem.Route != "/cos/work-item/WI-1" {
		t.Fatalf("accept work_item compat = %+v err=%v", acc3, err)
	}
	// dictionary GET
	dict, err := c.cosChatImportDictionary("TEN-X")
	if err != nil || dict.ActiveVersion != "tenant-v2" || len(dict.Entries) != 2 || dict.Entries[0].Label != "用车需求(租户)" {
		t.Fatalf("dictionary = %+v err=%v", dict, err)
	}
	// export-package：dry_run 列会话 → chat_selector 正式导入同一文件
	pkgDry, err := c.cosChatImportExportPackage("TEN-X", "export.zip", []byte("PKzip"), "", true)
	if err != nil || !pkgDry.DryRun || len(pkgDry.Chats) != 2 || pkgDry.Chats[0].ChatKey != "chat-a" || pkgDry.SourceTool != "wechat-export-tool" {
		t.Fatalf("export dry_run = %+v err=%v", pkgDry, err)
	}
	pkgImp, err := c.cosChatImportExportPackage("TEN-X", "export.zip", []byte("PKzip"), "chat-a", false)
	if err != nil || pkgImp.Batch == nil || pkgImp.BatchID != "batch-e1" || pkgImp.Selected == nil || *pkgImp.Selected != 0 || len(pkgImp.Messages) != 1 {
		t.Fatalf("export import = %+v err=%v", pkgImp, err)
	}
	if len(exportCalls) != 2 || exportCalls[0]["dry_run"] != "true" || exportCalls[0]["chat_selector"] != "" || exportCalls[1]["chat_selector"] != "chat-a" || exportCalls[1]["dry_run"] != "" {
		t.Fatalf("export forms = %+v", exportCalls)
	}
	// 错误中文：403 detail 中文 / 422 Pydantic 英文数组 / 500 detail 中文
	srv.create = func(body map[string]any) (int, string) { return 403, `{"detail":"只读角色不能导入"}` }
	if _, err := c.cosChatImportCreate("TEN-X", cosChatImportInput{Source: "wechat", ChatName: "x", RawText: "y"}); err == nil || !strings.Contains(err.Error(), "只读角色不能导入") {
		t.Errorf("403 err = %v", err)
	} else if he, ok := err.(*cosHTTPError); !ok || he.Status != 403 {
		t.Errorf("403 status = %#v", err)
	}
	srv.create = func(body map[string]any) (int, string) {
		return 422, `{"detail":[{"type":"list_type","loc":["body","participants"],"msg":"Input should be a valid list"}]}`
	}
	if _, err := c.cosChatImportCreate("TEN-X", cosChatImportInput{Source: "wechat", ChatName: "x", RawText: "y"}); err == nil || strings.Contains(err.Error(), "Input should") {
		t.Errorf("422 err 应中文 = %v", err)
	}
	srv.create = func(body map[string]any) (int, string) {
		return 500, `{"detail":"解析服务繁忙，请稍后再试"}`
	}
	if _, err := c.cosChatImportCreate("TEN-X", cosChatImportInput{Source: "wechat", ChatName: "x", RawText: "y"}); err == nil || !strings.Contains(err.Error(), "解析服务繁忙") {
		t.Errorf("500 err = %v", err)
	}
	srv.assertOnlyChatImports(t)

	// 未登录 / 无 base 报错
	if _, err := (&cosClient{}).cosChatImportCandidates("TEN-X", "", "", ""); err == nil {
		t.Error("无 base 应报错")
	}
	if _, err := c.cosChatImportCandidates("", "", "", ""); err == nil {
		t.Error("空租户应报错")
	}
}

// =========================================================================
// 2) 粘贴导入 → 预览 → 候选 → 审阅（accept 返回真实任务卡）
// =========================================================================

func TestCosChatImportPastePreviewReviewAndAccept(t *testing.T) {
	cosChatImportTestReset(t)
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	var createBody map[string]any
	srv.create = func(body map[string]any) (int, string) {
		createBody = body
		return 201, `{"batch":{"id":"batch-internal-777abc","status":"imported","source":"wechat","chat_name":"盛包订单群","message_count":3,"parsed_count":2,"unparsed_count":1,"created_at":"2027-01-02T09:20:00+08:00"},"messages":[
			{"id":"msg-internal-1","seq":1,"sender":"张三","sent_at":"2027-01-02T09:15:00+08:00","text":"鲁B30054T 到站了，谁去确认卸货","quoted_text":"昨天的排布"},
			{"id":"msg-internal-2","seq":2,"sender":"","sent_at":"2027-01-02T09:16:00+08:00","text":"[图片]","parsed":false},
			{"id":"msg-internal-3","seq":3,"sender":"李四","sent_at":"2027-01-02T09:17:00+08:00","text":"收到，我先核对照片","confidence":0.3}
		]}`
	}
	srv.extract = func(batchID string, body map[string]any) (int, string) {
		if batchID != "batch-internal-777abc" || body["domain"] != "auto" {
			t.Errorf("extract batch=%q body=%+v", batchID, body)
		}
		return 200, `{"batch_id":"batch-internal-777abc","status":"extracted","candidate_count":1,"extraction_mode":"hybrid","candidates":[{
			"id":"cand_internal_aaaa111111","batch_id":"batch-internal-777abc","domain":"uvd","candidate_kind":"task","task_type":"uvd.unload_confirm",
			"title":"确认卸货 鲁B30054T","summary":"张三反馈车辆到站，需要确认卸货。",
			"fields":{"plate":"鲁B30054T","owner_name":"王运营","due_at":"2027-01-02T12:00:00+08:00","acceptance_criteria":"卸货照片齐全"},
			"missing_fields":["vin"],"priority":"high","confidence":0.92,"risk_level":"read_only",
			"suggested_action":{"kind":"read_only_check","label":"核对卸货照片"},
			"evidence":[
				{"message_id":"msg-internal-1","seq":1,"sender":"张三","sent_at":"2027-01-02T09:15:00+08:00","quote":"鲁B30054T 到站了，谁去确认卸货"},
				{"message_id":"msg-internal-3","seq":3,"sender":"李四","sent_at":"2027-01-02T09:17:00+08:00","quote":"收到，我先核对照片"}
			],"status":"pending","extraction_mode":"hybrid","created_at":"2027-01-02T09:20:00+08:00","updated_at":"2027-01-02T09:20:00+08:00"}]}`
	}
	srv.accept = func(id string, body map[string]any) (int, string) {
		if id != "cand_internal_aaaa111111" {
			t.Errorf("accept id = %q", id)
		}
		return 200, `{"candidate":{"id":"cand_internal_aaaa111111","batch_id":"batch-internal-777abc","domain":"uvd","candidate_kind":"task","task_type":"uvd.unload_confirm","title":"确认卸货 鲁B30054T","summary":"张三反馈车辆到站，需要确认卸货。","fields":{"plate":"鲁B30054T","owner_name":"王运营"},"missing_fields":["vin"],"priority":"high","confidence":0.92,"risk_level":"read_only","suggested_action":{"kind":"read_only_check","label":"核对卸货照片"},"evidence":[],"status":"accepted","extraction_mode":"hybrid","linked_work_item_id":"wi_internal_777abc123","created_at":"","updated_at":""},"work_item_id":"wi_internal_777abc123","work_item_url":"/v1/tenants/TEN-X/runtime/work-items/wi_internal_777abc123","task_created":true,"sink":"runtime","message":"已生成真实待办"}`
	}

	panel := cosChatImportTestPanel(srv.srv, "TEN-X", "ops", "运营经理")
	a := &App{}
	tt := cosChatImportRender(t, a, panel, 1440, 3200)
	cosWaitFor(t, "候选初始加载", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "对话转任务") || !strings.Contains(texts, "聊天/会议记录→候选任务，不会自动写入平台") {
		t.Fatalf("页面标题/边界提示缺失：\n%s", texts)
	}
	if !strings.Contains(texts, "暂无候选") {
		t.Errorf("空候选态缺失：\n%s", texts)
	}
	// 格式说明（ⓘ）：明确支持常见微信复制格式与会议、多粘贴样本提示。
	if err := tt.Click("格式说明"); err != nil {
		t.Fatalf("点击格式说明失败: %v", err)
	}
	tt.Frame()
	help := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"合并转发样式", "昵称+时间", "昵称: 内容", "多行消息", "引用/回复/@", "系统消息/图片/文件占位",
		"会议纪要/转写", "录音转写留 M2", "粘贴更多样本", "不可信输入处理",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("格式说明缺 %q\n%s", want, help)
		}
	}
	// 填群名 + 粘贴聊天内容（真实输入控件路径）。
	if err := tt.Click("群名输入框"); err != nil {
		t.Fatalf("点击群名输入框失败: %v", err)
	}
	tt.Frame()
	tt.Type("盛包订单群")
	if err := tt.Click("聊天内容输入框"); err != nil {
		t.Fatalf("点击聊天内容输入框失败: %v", err)
	}
	tt.Frame()
	tt.Type("张三 09:15\n鲁B30054T 到站了，谁去确认卸货\n李四: 收到")
	tt.Frame()
	st := cosChatImportGet()
	if st.chatName != "盛包订单群" || !strings.Contains(st.rawText, "鲁B30054T") {
		t.Fatalf("输入未写入状态：chatName=%q raw=%q", st.chatName, st.rawText)
	}
	// 解析并提取（第一次点击只发一轮：导入 → 提取）。
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("点击解析并提取失败: %v", err)
	}
	cosWaitFor(t, "导入+提取完成", func() bool { return !cosChatImportGet().busy && len(cosChatImportGet().candidates) == 1 })
	tt.Frame()
	if createBody["source"] != "wechat" || createBody["chat_name"] != "盛包订单群" || !strings.Contains(createBody["raw_text"].(string), "鲁B30054T") {
		t.Errorf("create body = %+v", createBody)
	}
	if srv.count("POST", "/chat-imports") != 2 { // create + extract
		t.Errorf("应恰好 1 次导入 + 1 次提取，got %d calls: %+v", len(srv.snapshot()), srv.snapshot())
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"导入完成", "解析完成", "提取完成",
		"解析预览", "消息 3 · 已解析 2 · 未解析 1",
		"候选收件箱", "共 1 条",
		"任务", "无人车", "待确认", "意图：卸货确认",
		"确认卸货 鲁B30054T", "张三反馈车辆到站，需要确认卸货。",
		"置信 92%", "风险 · 只读检查", "优先级 高",
		"车牌号", "鲁B30054T", "负责人", "王运营", "截止时间", "2027-01-02 12:00", "验收标准", "卸货照片齐全",
		"缺失字段：车架号",
		"建议：核对卸货照片（仅提示，不执行）",
		"证据 2", "短码 #" + cosChatImportShortCode("cand_internal_aaaa111111"),
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("提取后缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	cosChatImportAssertNoRawIDs(t, texts, "cand_internal_aaaa111111", "batch-internal-777abc", "msg-internal-1")

	// 解析预览：展开 → 消息列表（低置信/占位提示）→ 修正第 2 条 → 保存 → 已修正；忽略第 3 条 → 已忽略。
	if err := tt.Click("展开预览"); err != nil {
		t.Fatalf("展开预览失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"消息列表", "原文", "批次", "发言人未知", "[图片]", "待修正", "占位", "待修正 2 条：可修正消息，或粘贴更多样本后重试提取"} {
		if !strings.Contains(texts, want) {
			t.Errorf("解析预览缺 %q\n%s", want, texts)
		}
	}
	// 切到「原文」看到粘贴原文，再切回消息列表。
	if err := tt.Click("原文"); err != nil {
		t.Fatalf("切原文 tab 失败: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "李四: 收到") {
		t.Errorf("原文 tab 应显示粘贴原文\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if err := tt.Click("消息列表"); err != nil {
		t.Fatalf("切回消息列表失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("修正 #2"); err != nil {
		t.Fatalf("点修正 #2 失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"消息发送人 #2", "消息时间 #2", "消息文本 #2", "保存修正", "取消"} {
		_, found := tt.Find(want)
		if !found {
			for _, t2 := range tt.Texts() {
				if strings.Contains(t2, want) {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("消息修正表单缺 %q\n%s", want, strings.Join(tt.Texts(), "\n"))
		}
	}
	if err := tt.Click("消息发送人 #2"); err != nil {
		t.Fatalf("点消息发送人输入框失败: %v", err)
	}
	tt.Frame()
	tt.Type("张三")
	if err := tt.Click("消息时间 #2"); err != nil {
		t.Fatalf("点消息时间输入框失败: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("2027-01-02T09:18:00+08:00")
	tt.Frame()
	if err := tt.Click("消息文本 #2"); err != nil {
		t.Fatalf("点消息文本输入框失败: %v", err)
	}
	tt.Frame()
	tt.Type("（修正）张三发的图片：卸货回执")
	tt.Frame()
	if err := tt.Click("保存修正"); err != nil {
		t.Fatalf("点保存修正失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "（修正）张三发的图片：卸货回执") || !strings.Contains(texts, "已修正") || !strings.Contains(texts, "2027-01-02 09:18") {
		t.Errorf("消息本地修正未生效\n%s", texts)
	}
	if err := tt.Click("忽略 #3"); err != nil {
		t.Fatalf("点忽略 #3 失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已忽略") || !strings.Contains(texts, "恢复 #3") {
		t.Errorf("消息忽略未生效\n%s", texts)
	}
	fb := cosChatImportFeedbackSnapshot()
	hasAction := func(action string) bool {
		for _, e := range fb {
			if e.Action == action {
				return true
			}
		}
		return false
	}
	if !hasAction("message_fix") || !hasAction("message_ignore") {
		t.Errorf("消息修正/忽略应记录反馈，got %+v", fb)
	}

	// 证据展开 → 查看原消息 #1 → 消息列表定位。
	if err := tt.Click("收起预览"); err != nil {
		t.Fatalf("收起预览失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("证据 2"); err != nil {
		t.Fatalf("展开证据失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "鲁B30054T 到站了，谁去确认卸货") || !strings.Contains(texts, "收到，我先核对照片") {
		t.Errorf("证据内容缺失\n%s", texts)
	}
	if err := tt.Click("查看原消息 #1"); err != nil {
		t.Fatalf("点查看原消息失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "定位") || !cosChatImportGet().previewOpen {
		t.Errorf("查看原消息应打开预览并定位\n%s", texts)
	}

	// accept 两击：第一击只展开确认，不发请求；确认后显示真实任务卡。
	if err := tt.Click("确认并生成待办"); err != nil {
		t.Fatalf("点确认并生成待办失败: %v", err)
	}
	tt.Frame()
	if n := srv.count("POST", "/accept"); n != 0 {
		t.Fatalf("第一次点击不应发 accept，got %d", n)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认接受") || !strings.Contains(texts, "仅写 COS 待办，不写平台") {
		t.Errorf("应展开确认条\n%s", texts)
	}
	if err := tt.Click("确认接受"); err != nil {
		t.Fatalf("点确认接受失败: %v", err)
	}
	cosWaitFor(t, "accept 完成", func() bool {
		return cosChatImportGet().receipts["cand_internal_aaaa111111"] != "" && !cosChatImportGet().actBusy["cand_internal_aaaa111111"]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	wiCode := cosChatImportShortCode("wi_internal_777abc123")
	for _, want := range []string{
		"已生成待办 #" + wiCode, "已生成任务",
		"编号", "#" + wiCode,
		"已生成真实待办",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("accept 后真实任务卡缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"打开任务", "任务-1001", "/v1/tenants/TEN-X/runtime/work-items/"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无 work_item 对象/API 路径不应展示或导航 %q\n%s", bad, texts)
		}
	}
	cosChatImportAssertNoRawIDs(t, texts, "wi_internal_777abc123", "cand_internal_aaaa111111")
	if srv.count("POST", "/accept") != 1 {
		t.Errorf("accept 应恰好 1 次，got %d", srv.count("POST", "/accept"))
	}
	// 接受成功后主按钮消失（状态 accepted）。
	if strings.Contains(texts, "确认并生成待办") {
		t.Errorf("已接受候选不应再显示确认并生成待办")
	}
	if fb := cosChatImportFeedbackSnapshot(); len(fb) == 0 || fb[len(fb)-1].Action != "accept" {
		t.Errorf("accept 应记反馈，got %+v", fb)
	}
	srv.assertOnlyChatImports(t)
}

// =========================================================================
// 3) 文件上传 / 会议来源 / 校验 / 错误与部分失败重试
// =========================================================================

func TestCosChatImportFileMeetingValidationAndErrors(t *testing.T) {
	cosChatImportTestReset(t)
	// 纯校验：格式/空/超限/MD 支持/会议日期。
	if err := cosChatImportAcceptFile(cosChatImportGet(), "a.pdf", []byte("x")); err == nil || !strings.Contains(err.Error(), "不支持该文件格式") {
		t.Errorf("pdf 应拒绝: %v", err)
	}
	if err := cosChatImportAcceptFile(cosChatImportGet(), "empty.txt", nil); err == nil || !strings.Contains(err.Error(), "文件为空") {
		t.Errorf("空文件应拒绝: %v", err)
	}
	if err := cosChatImportAcceptFile(cosChatImportGet(), "big.xlsx", make([]byte, cosChatImportMaxFileBytes+1)); err == nil || !strings.Contains(err.Error(), "超过 10MB") {
		t.Errorf("超限应拒绝: %v", err)
	}
	for _, name := range []string{"a.txt", "a.csv", "a.json", "a.md", "a.docx", "a.xlsx"} {
		if !cosChatImportFileExtAllowed(name) {
			t.Errorf("%s 应被允许", name)
		}
	}
	if err := cosChatImportAcceptFile(cosChatImportGet(), "会议纪要.md", []byte("# 周一例会\n张三：确认排班")); err != nil {
		t.Fatalf("md 应允许: %v", err)
	}
	if got := cosChatImportGet().file; got == nil || got.Name != "会议纪要.md" || got.Size == 0 || !strings.Contains(got.Text, "周一例会") {
		t.Fatalf("attach md = %+v", got)
	}

	// 文件上传流程（mock /upload multipart）。
	srv := newCosChatImportTestSrv(t)
	srv.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	var uploadForm map[string]string
	var uploadName string
	var uploadData []byte
	srv.upload = func(form map[string]string, filename string, data []byte) (int, string) {
		uploadForm, uploadName, uploadData = form, filename, data
		return 201, `{"batch":{"id":"batch-file-1","status":"imported","source":"manual","chat_name":"群聊文件","message_count":1,"parsed_count":1,"unparsed_count":0,"created_at":"2027-01-02T09:30:00+08:00"},"messages":[{"id":"fm1","seq":1,"sender":"张三","sent_at":"2027-01-02T09:30:00+08:00","text":"文件里的消息"}]}`
	}
	srv.extract = func(batchID string, body map[string]any) (int, string) {
		return 200, `{"batch_id":"batch-file-1","status":"extracted","candidate_count":0,"extraction_mode":"rule","candidates":[]}`
	}
	panel := cosChatImportTestPanel(srv.srv, "TEN-X", "owner", "所有者")
	a := &App{}
	st := cosChatImportGet()
	st.tenant = "TEN-X"
	if err := cosChatImportAcceptFile(st, "群聊.xlsx", []byte("fake-xlsx-bytes")); err != nil {
		t.Fatalf("attach xlsx: %v", err)
	}
	tt := cosChatImportRender(t, a, panel, 1200, 1400)
	cosWaitFor(t, "初始加载", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"群聊.xlsx", "15 B", "移除"} {
		if !strings.Contains(texts, want) {
			t.Errorf("文件 chip 缺 %q\n%s", want, texts)
		}
	}
	// 空校验：未填群名点提交。
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit: %v", err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "请填写群/会话名") {
		t.Errorf("空群名应报错\n%s", texts)
	}
	if srv.count("POST", "/chat-imports") != 0 {
		t.Fatalf("校验失败不应发请求")
	}
	// 移除文件 → 校验空内容。
	if err := tt.Click("移除"); err != nil {
		t.Fatalf("click remove: %v", err)
	}
	tt.Frame()
	if cosChatImportGet().file != nil {
		t.Fatal("移除应清掉文件")
	}
	if err := tt.Click("群名输入框"); err != nil {
		t.Fatalf("click 群名: %v", err)
	}
	tt.Frame()
	tt.Type("群聊文件")
	tt.Frame()
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit2: %v", err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "请粘贴聊天/会议内容或上传文件") {
		t.Errorf("空内容应报错\n%s", texts)
	}
	// 文件上传（mock /upload multipart）：带群名 + 已选 xlsx → 只走 upload，不走 JSON create。
	st = cosChatImportGet()
	if err := cosChatImportAcceptFile(st, "群聊.xlsx", []byte("fake-xlsx-bytes")); err != nil {
		t.Fatalf("attach xlsx again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit file: %v", err)
	}
	cosWaitFor(t, "文件上传提取", func() bool { return !cosChatImportGet().busy && cosChatImportGet().batch != nil })
	tt.Frame()
	if uploadName != "群聊.xlsx" || string(uploadData) != "fake-xlsx-bytes" || uploadForm["source"] != "wechat" || uploadForm["chat_name"] != "群聊文件" {
		t.Errorf("upload 请求不对：form=%v name=%q data=%q", uploadForm, uploadName, string(uploadData))
	}
	if srv.count("POST", "/upload") != 1 {
		t.Errorf("应走 /upload 1 次，got %d", srv.count("POST", "/upload"))
	}
	for _, c := range srv.snapshot() {
		if c.Method == "POST" && strings.HasSuffix(c.Path, "/chat-imports") {
			t.Errorf("选文件时不应发 JSON create: %+v", c)
		}
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "导入完成") || !strings.Contains(texts, "提取完成") {
		t.Errorf("文件流程步骤状态缺失\n%s", texts)
	}
	// 移除文件，继续校验/会议流程。
	if err := tt.Click("移除"); err != nil {
		t.Fatalf("click remove2: %v", err)
	}
	tt.Frame()
	st = cosChatImportGet()
	st.chatName = "群聊文件"
	st.rawText = ""
	// 超限粘贴（后端 200KiB 上限）。
	st.rawText = strings.Repeat("a", cosChatImportMaxRawBytes+1)
	tt.Frame()
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit3: %v", err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "内容超过 200KB，请分段导入") {
		t.Errorf("超限应报错\n%s", texts)
	}
	st.rawText = ""
	st.chatName = ""

	// 会议纪要来源：会议标题/日期/参会人可选输入 + 留空群名 + 日期校验。
	if err := tt.Click("会议纪要"); err != nil {
		t.Fatalf("click 会议纪要: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"会议标题（可选）", "会议日期（可选）", "参会人（可选）", "会议纪要/转写内容"} {
		if !strings.Contains(texts, want) {
			t.Errorf("会议来源缺字段 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("会议标题输入框"); err != nil {
		t.Fatalf("click 会议标题: %v", err)
	}
	tt.Frame()
	tt.Type("周一运营例会")
	if err := tt.Click("会议日期输入框"); err != nil {
		t.Fatalf("click 会议日期: %v", err)
	}
	tt.Frame()
	tt.Type("2027/01/04")
	if err := tt.Click("参会人输入框"); err != nil {
		t.Fatalf("click 参会人: %v", err)
	}
	tt.Frame()
	tt.Type("张三, 李四")
	if err := tt.Click("聊天内容输入框"); err != nil {
		t.Fatalf("click meeting text: %v", err)
	}
	tt.Frame()
	tt.Type("议题：排班\n张三：下周一确认卸货排班")
	tt.Frame()
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit meeting: %v", err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "会议日期格式需 YYYY-MM-DD") {
		t.Errorf("会议日期格式错误应报错\n%s", texts)
	}
	// 修正日期。
	if err := tt.Click("会议日期输入框"); err != nil {
		t.Fatalf("click date2: %v", err)
	}
	tt.Frame()
	// 清空原日期（全选删除）后重填：直接改状态模拟（输入控件已由前面用例覆盖）。
	st = cosChatImportGet()
	st.meetingDate = "2027-01-04"
	tt.Frame()
	srv.create = func(body map[string]any) (int, string) {
		if body["source"] != "meeting_minutes" || body["chat_name"] != "周一运营例会" {
			t.Errorf("meeting create body = %+v", body)
		}
		if _, bad := body["meeting_title"]; bad {
			t.Errorf("不应再发顶层 meeting_title: %+v", body)
		}
		mm, _ := body["meeting_meta"].(map[string]any)
		if mm["title"] != "周一运营例会" || mm["date"] != "2027-01-04" {
			t.Errorf("meeting_meta = %+v", body["meeting_meta"])
		}
		parts, _ := mm["participants"].([]any)
		if len(parts) != 2 || parts[0] != "张三" || parts[1] != "李四" {
			t.Errorf("meeting participants = %+v", mm["participants"])
		}
		return 201, `{"batch":{"id":"batch-meeting-1","status":"parsed","source":"meeting_minutes","chat_name":"周一运营例会","source_format":"text","source_tool":"paste","date_min":"2027-01-01","date_max":"2027-01-02","message_count":2,"parsed_count":2,"unparsed_count":0,"created_at":"2027-01-02T09:40:00+08:00","meeting_meta":{"title":"周一运营例会","date":"2027-01-04","participants":["张三","李四"],"agenda":"确认下周一排班"}},"messages":[{"id":"mm1","seq":1,"sender":"张三","sent_at":"2027-01-02T09:40:00+08:00","text":"议题：排班"}]}`
	}
	srv.extract = func(batchID string, body map[string]any) (int, string) {
		return 200, `{"batch_id":"batch-meeting-1","status":"extracted","candidate_count":1,"extraction_mode":"llm","candidates":[{"id":"cand_meeting_abc123","batch_id":"batch-meeting-1","domain":"uvd","candidate_kind":"task","task_type":"uvd.dispatch_plan","title":"排班确认","summary":"","fields":{"owner_name":"测试甲"},"missing_fields":[],"priority":"normal","confidence":0.8,"risk_level":"needs_review","suggested_action":{"kind":"create_todo","label":"确认后生成待办"},"entity_matches":[{"kind":"area","value":"测试网点","matched":false,"match_status":"pending"}],"evidence":[],"status":"pending","extraction_mode":"llm","created_at":"","updated_at":"","segment":"议题：排班"}]}`
	}
	if err := tt.Click("解析并提取"); err != nil {
		t.Fatalf("click submit meeting2: %v", err)
	}
	cosWaitFor(t, "会议导入提取完成", func() bool { return !cosChatImportGet().busy && len(cosChatImportGet().candidates) == 1 })
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"会议", "周一运营例会", "议题：排班", "网点 待确认"} {
		if !strings.Contains(texts, want) {
			t.Errorf("会议候选缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("展开预览"); err != nil {
		t.Fatalf("展开预览（会议）失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("批次"); err != nil {
		t.Fatalf("切批次 tab 失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"会议标题", "会议日期", "2027-01-04", "参会人", "张三、李四", "确认下周一排班", "日期范围", "2027-01-01 ~ 2027-01-02", "大模型提取"} {
		if !strings.Contains(texts, want) {
			t.Errorf("会议批次 meta 缺 %q\n%s", want, texts)
		}
	}
	// 会议转写来源入口存在并可选中；切回微信应清空会议输入（不携带残留 meeting_meta）。
	if err := tt.Click("会议转写"); err != nil {
		t.Fatalf("click 会议转写: %v", err)
	}
	tt.Frame()
	if cosChatImportGet().source != "meeting_transcript" {
		t.Errorf("会议转写来源未选中: %q", cosChatImportGet().source)
	}
	if err := tt.Click("微信"); err != nil {
		t.Fatalf("click 微信: %v", err)
	}
	tt.Frame()
	stm := cosChatImportGet()
	if stm.meetingTitle != "" || stm.meetingDate != "" || stm.meetingParticipants != "" {
		t.Errorf("切回微信应清空会议字段: %q/%q/%q", stm.meetingTitle, stm.meetingDate, stm.meetingParticipants)
	}

	// 错误：导入 500 中文 → 只发 1 次（不自动重试）→ 步状态失败；不假成功。
	cosChatImportTestReset(t)
	srv2 := newCosChatImportTestSrv(t)
	srv2.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	srv2.create = func(body map[string]any) (int, string) {
		return 500, `{"detail":"解析服务繁忙，请稍后再试"}`
	}
	panel2 := cosChatImportTestPanel(srv2.srv, "TEN-X", "ops", "运营经理")
	tt2 := cosChatImportRender(t, a, panel2, 1200, 1200)
	cosWaitFor(t, "init2", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	tt2.Frame()
	st2 := cosChatImportGet()
	st2.chatName = "群"
	st2.rawText = "张三：鲁B30054T 到站"
	tt2.Frame()
	if err := tt2.Click("解析并提取"); err != nil {
		t.Fatalf("click submit err: %v", err)
	}
	cosWaitFor(t, "导入失败", func() bool { return !cosChatImportGet().busy && cosChatImportGet().err != "" })
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts2, "解析服务繁忙，请稍后再试") || !strings.Contains(texts2, "导入失败") {
		t.Errorf("导入失败提示缺失\n%s", texts2)
	}
	if n := srv2.count("POST", "/chat-imports"); n != 1 {
		t.Errorf("POST 写失败不得自动重试，got %d", n)
	}
	if len(cosChatImportGet().candidates) != 0 {
		t.Errorf("失败不应有候选")
	}

	// 部分失败：导入成功、提取失败 → 保留批次预览 + 重试提取（不重复导入）。
	srv3 := newCosChatImportTestSrv(t)
	srv3.list = func(q url.Values) (int, string) { return 200, `{"items":[]}` }
	srv3.create = func(body map[string]any) (int, string) {
		return 201, `{"batch":{"id":"batch-p-1","status":"imported","source":"wechat","chat_name":"群P","message_count":1,"parsed_count":1,"unparsed_count":0,"created_at":"2027-01-02T10:00:00+08:00"},"messages":[{"id":"pm1","seq":1,"sender":"张三","sent_at":"2027-01-02T10:00:00+08:00","text":"确认卸货"}]}`
	}
	failExtract := true
	srv3.extract = func(batchID string, body map[string]any) (int, string) {
		if failExtract {
			return 500, `{"detail":"提取超时，请稍后重试"}`
		}
		return 200, `{"batch_id":"batch-p-1","status":"extracted","candidate_count":1,"extraction_mode":"rule","candidates":[{"id":"cand_p_1","batch_id":"batch-p-1","domain":"uvd","candidate_kind":"task","task_type":"unload_confirm","title":"重试成功候选","summary":"","fields":{},"missing_fields":[],"priority":"normal","confidence":0.7,"risk_level":"read_only","suggested_action":{"kind":"create_todo","label":"确认后生成待办"},"evidence":[],"status":"pending","extraction_mode":"rule","created_at":"","updated_at":""}]}`
	}
	cosChatImportTestReset(t)
	panel3 := cosChatImportTestPanel(srv3.srv, "TEN-X", "ops", "运营经理")
	tt3 := cosChatImportRender(t, a, panel3, 1200, 1200)
	cosWaitFor(t, "init3", func() bool { return cosChatImportGet().loaded && !cosChatImportGet().loadingCandidates })
	st3 := cosChatImportGet()
	st3.chatName = "群P"
	st3.rawText = "张三：确认卸货"
	tt3.Frame()
	if err := tt3.Click("解析并提取"); err != nil {
		t.Fatalf("click submit3: %v", err)
	}
	cosWaitFor(t, "提取失败", func() bool { return !cosChatImportGet().busy && cosChatImportGet().extractErr != "" })
	tt3.Frame()
	texts3 := strings.Join(tt3.Texts(), "\n")
	for _, want := range []string{"导入完成", "解析完成", "提取失败", "提取超时，请稍后重试", "解析预览", "重试提取"} {
		if !strings.Contains(texts3, want) {
			t.Errorf("提取失败态缺 %q\n%s", want, texts3)
		}
	}
	if srv3.count("POST", "/chat-imports") != 2 { // create + extract(首次失败)
		t.Errorf("提取失败不得自动重试，calls=%d", srv3.count("POST", "/chat-imports"))
	}
	failExtract = false
	if err := tt3.Click("重试提取"); err != nil {
		t.Fatalf("click 重试提取: %v", err)
	}
	cosWaitFor(t, "重试成功", func() bool { return !cosChatImportGet().busy && len(cosChatImportGet().candidates) == 1 })
	tt3.Frame()
	if srv3.count("POST", "/chat-imports") != 3 { // create + 2 extracts，没有重复 create
		t.Errorf("重试提取不应重新导入：calls=%d", srv3.count("POST", "/chat-imports"))
	}
	if !strings.Contains(strings.Join(tt3.Texts(), "\n"), "重试成功候选") {
		t.Errorf("重试后候选未显示")
	}

	// 刷新部分失败：保留旧候选 + 中文提示 + 重试；403 无重试。
	failList := true
	srv3.list = func(q url.Values) (int, string) {
		if failList {
			return 500, `{"detail":"服务暂时不可用"}`
		}
		return 200, `{"items":[]}`
	}
	if err := tt3.Click("刷新"); err != nil {
		t.Fatalf("click 刷新: %v", err)
	}
	cosWaitFor(t, "刷新失败", func() bool { return !cosChatImportGet().loadingCandidates && cosChatImportGet().candidatesErr != "" })
	tt3.Frame()
	texts3 = strings.Join(tt3.Texts(), "\n")
	for _, want := range []string{"重试成功候选", "候选刷新失败", "已显示上次结果", "重试"} {
		if !strings.Contains(texts3, want) {
			t.Errorf("刷新部分失败缺 %q\n%s", want, texts3)
		}
	}
	failList = false
	if err := tt3.Click("重试"); err != nil {
		t.Fatalf("click 重试刷新: %v", err)
	}
	cosWaitFor(t, "刷新成功", func() bool { return !cosChatImportGet().loadingCandidates && cosChatImportGet().candidatesErr == "" })
	tt3.Frame()
	if strings.Contains(strings.Join(tt3.Texts(), "\n"), "重试成功候选") {
		t.Errorf("刷新成功应替换为新列表")
	}

	// 403 候选加载：中文无权限提示、无重试按钮。
	cosChatImportTestReset(t)
	srv4 := newCosChatImportTestSrv(t)
	srv4.list = func(q url.Values) (int, string) { return 403, `{"detail":"forbidden"}` }
	panel4 := cosChatImportTestPanel(srv4.srv, "TEN-Y", "viewer", "销售经理")
	tt4 := cosChatImportRender(t, a, panel4, 1000, 900)
	cosWaitFor(t, "403 加载", func() bool { return !cosChatImportGet().loadingCandidates && cosChatImportGet().candidatesForbidden })
	tt4.Frame()
	texts4 := strings.Join(tt4.Texts(), "\n")
	if !strings.Contains(texts4, "没有权限查看聊天候选") {
		t.Errorf("403 应中文提示\n%s", texts4)
	}
	if _, ok := tt4.Find("重试"); ok {
		t.Errorf("403 不应提供重试按钮\n%s", texts4)
	}
	srv.assertOnlyChatImports(t)
	srv2.assertOnlyChatImports(t)
	srv3.assertOnlyChatImports(t)
	srv4.assertOnlyChatImports(t)
	_ = panel
}
