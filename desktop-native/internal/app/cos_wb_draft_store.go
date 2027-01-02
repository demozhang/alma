package app

// 工作台待发草稿落盘（Orca drafts keyed by scope）：
//   - 草稿按「租户 + 账号 + 岗位 + 会话」持久化到本机 JSON（桌面 0600 temp+rename 原子写，不做 fsync：
//     输入每次变化都会写盘，避免每键入同步刷盘卡住 UI，掉电最多丢最后一次输入；Web 走 localStorage），
//     重启/刷新后切回同一岗位与会话能恢复未发送的文字、通知引用与待发 @；
//   - 图片与 PDF/Excel 附件含 base64、体积大，不随草稿落盘；读取到这类旧草稿时如实提示需重新添加；
//   - 单条草稿文字上限 16 KiB（按 UTF-8 边界截断，不截坏多字节字符）；
//   - 上限：最多 48 个草稿槽、文件总大小 256 KiB；超出先淘汰最久未更新的槽；
//   - 读写失败不崩溃：返回错误由调用方在输入区显示「草稿未保存」提示，不冒充已保存；
//   - go test 默认禁用真实 home 落盘（与线程存储同规则），测试通过 cosWBDraftsPathOverride 注入临时路径。

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	cosWBDraftsStoreVersion  = 1
	cosWBDraftsFileName      = ".alma-cos-workbench-drafts.json"
	cosWBDraftsWebPref       = "cos-workbench-drafts.json"
	cosWBDraftsMaxEntries    = 48
	cosWBDraftsMaxFileBytes  = 256 << 10
	cosWBDraftsMaxInputBytes = 16 << 10
)

var (
	// cosWBDraftsPathOverride 测试注入的完整文件路径；非空时优先于默认 home 路径。
	cosWBDraftsPathOverride string
	// cosWBDraftsHomeDir 可注入的 home 解析（测试不依赖真实 home）；默认 os.UserHomeDir。
	cosWBDraftsHomeDir = os.UserHomeDir
	// cosWBDraftsNow 可注入时钟（测试淘汰顺序）；默认 time.Now。
	cosWBDraftsNow = time.Now
	// cosWBDraftsMu 保护文件读写；草稿内存池仍由 UI 线程访问。
	cosWBDraftsMu sync.Mutex
	// cosWBDraftsLastErr 最近一次读写错误（坏文件/权限失败只记这里，不崩溃）。
	cosWBDraftsLastErr error

	cosWBDraftsWebMode  = webBuild
	cosWBDraftsWebRead  = func() ([]byte, bool) { return webPrefRead(cosWBDraftsWebPref) }
	cosWBDraftsWebWrite = func(b []byte) bool { return webPrefWrite(cosWBDraftsWebPref, b) }
)

// cosWBStoredDraft 单个草稿槽的持久化形态：只存轻量文本/引用/待发 @，
// 不存图片 data URL 与附件 base64；HadAttachments 用于恢复时提示用户重新添加。
type cosWBStoredDraft struct {
	UpdatedAt      int64                `json:"updated_at"`
	Input          string               `json:"input,omitempty"`
	Notice         *cosWBChatQuote      `json:"notice,omitempty"`
	Mentions       []cosWBMentionMember `json:"mentions,omitempty"`
	HadAttachments bool                 `json:"had_attachments,omitempty"`
}

type cosWBDraftsFile struct {
	Version int                         `json:"version"`
	Drafts  map[string]cosWBStoredDraft `json:"drafts"`
}

func cosWBDraftsEmptyFile() *cosWBDraftsFile {
	return &cosWBDraftsFile{Version: cosWBDraftsStoreVersion, Drafts: map[string]cosWBStoredDraft{}}
}

func cosWBDraftsDefaultFilePath() string {
	home, err := cosWBDraftsHomeDir()
	if err != nil {
		return ""
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return ""
	}
	return filepath.Join(home, cosWBDraftsFileName)
}

func cosWBDraftsFilePath() string {
	if p := strings.TrimSpace(cosWBDraftsPathOverride); p != "" {
		return p
	}
	if flag.Lookup("test.v") != nil {
		return ""
	}
	return cosWBDraftsDefaultFilePath()
}

func cosWBDraftsUsesWebStore() bool {
	return cosWBDraftsWebMode && strings.TrimSpace(cosWBDraftsPathOverride) == ""
}

// cosWBDraftsReadLocked 读草稿文件；不存在视为空；坏 JSON/版本不支持返回错误。
func cosWBDraftsReadLocked() (*cosWBDraftsFile, error) {
	var b []byte
	if cosWBDraftsUsesWebStore() {
		b, _ = cosWBDraftsWebRead()
		if len(strings.TrimSpace(string(b))) == 0 {
			return cosWBDraftsEmptyFile(), nil
		}
	} else {
		p := cosWBDraftsFilePath()
		if p == "" {
			return cosWBDraftsEmptyFile(), nil
		}
		var err error
		b, err = os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				return cosWBDraftsEmptyFile(), nil
			}
			return nil, err
		}
	}
	if strings.TrimSpace(string(b)) == "" {
		return nil, errCosWBDrafts("草稿文件为空")
	}
	var f cosWBDraftsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Version != cosWBDraftsStoreVersion {
		return nil, errCosWBDrafts("不支持的草稿文件版本")
	}
	if f.Drafts == nil {
		f.Drafts = map[string]cosWBStoredDraft{}
	}
	return &f, nil
}

type cosWBDraftsError struct{ msg string }

func (e *cosWBDraftsError) Error() string { return e.msg }

func errCosWBDrafts(msg string) error { return &cosWBDraftsError{msg: msg} }

// cosWBStoredDraftFromRuntime 把运行时待发态压成可落盘草稿；空草稿返回 false。
func cosWBStoredDraftFromRuntime(wb *cosWBState) (cosWBStoredDraft, bool) {
	if wb == nil {
		return cosWBStoredDraft{}, false
	}
	input := wb.input
	if len(input) > cosWBDraftsMaxInputBytes {
		// cosWBTruncateUTF8 会在末尾加「…（已截断）」提示；给提示预留长度，保证落盘总长 ≤ 16 KiB。
		input = cosWBTruncateUTF8(input, cosWBDraftsMaxInputBytes-len("…（已截断）"))
	}
	notice := cosWBCloneQuote(wb.notice)
	if notice != nil {
		notice.RoleKey = "" // 角色由切回时按槽位补，不落盘
	}
	var mentions []cosWBMentionMember
	if len(wb.pendingMentions) > 0 {
		mentions = append([]cosWBMentionMember(nil), wb.pendingMentions...)
	}
	had := len(wb.images) > 0 || len(wb.attachments) > 0
	if strings.TrimSpace(input) == "" && notice == nil && len(mentions) == 0 && !had {
		return cosWBStoredDraft{}, false
	}
	return cosWBStoredDraft{
		UpdatedAt:      cosWBDraftsNow().UTC().UnixMilli(),
		Input:          input,
		Notice:         notice,
		Mentions:       mentions,
		HadAttachments: had,
	}, true
}

// cosWBDraftsWriteBudgetLocked 裁剪草稿槽上限与文件大小后原子写入。
func cosWBDraftsWriteBudgetLocked(f *cosWBDraftsFile, path string) error {
	if len(f.Drafts) > cosWBDraftsMaxEntries {
		keys := make([]string, 0, len(f.Drafts))
		for k := range f.Drafts {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := f.Drafts[keys[i]], f.Drafts[keys[j]]
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt < b.UpdatedAt
			}
			return keys[i] < keys[j]
		})
		for len(f.Drafts) > cosWBDraftsMaxEntries && len(keys) > 0 {
			delete(f.Drafts, keys[0])
			keys = keys[1:]
		}
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	for len(data) > cosWBDraftsMaxFileBytes && len(f.Drafts) > 0 {
		keys := make([]string, 0, len(f.Drafts))
		for k := range f.Drafts {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := f.Drafts[keys[i]], f.Drafts[keys[j]]
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt < b.UpdatedAt
			}
			return keys[i] < keys[j]
		})
		delete(f.Drafts, keys[0])
		data, err = json.Marshal(f)
		if err != nil {
			return err
		}
	}
	if cosWBDraftsUsesWebStore() {
		if !cosWBDraftsWebWrite(data) {
			return errCosWBDrafts("Web 本地存储写入失败")
		}
		return nil
	}
	return cosWBDraftsWriteFileAtomic(path, data)
}

// cosWBDraftsWriteFileAtomic 写草稿文件：0600 临时文件 + rename（原子替换，不留半截文件）。
// 刻意不做 fsync：草稿在每次键入都会保存，逐键同步刷盘会卡 UI；掉电最多丢最后一次输入，可接受。
func cosWBDraftsWriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".alma-cos-workbench-drafts-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// cosWBDraftSaveSlot 保存/删除一个草稿槽（写入失败返回 error，由 UI 如实显示未保存）。
func cosWBDraftSaveSlot(tenant, user, roleKey, sessionID string, wb *cosWBState) error {
	tenant, user = strings.TrimSpace(tenant), strings.TrimSpace(user)
	roleKey = strings.TrimSpace(roleKey)
	if tenant == "" || user == "" || roleKey == "" {
		return nil
	}
	cosWBDraftsMu.Lock()
	defer cosWBDraftsMu.Unlock()
	p := cosWBDraftsFilePath()
	if !cosWBDraftsUsesWebStore() && p == "" {
		return nil // 测试/无 home：不落盘，也不算写入失败
	}
	f, err := cosWBDraftsReadLocked()
	if err != nil {
		// 坏文件重建，和线程存储同口径（本地草稿可丢，不阻断输入）。
		cosWBDraftsLastErr = err
		f = cosWBDraftsEmptyFile()
	}
	key := cosWBThreadKey(tenant, user, roleKey, cosWBThreadsThreadKeyForSession(sessionID))
	d, ok := cosWBStoredDraftFromRuntime(wb)
	if !ok {
		delete(f.Drafts, key)
	} else {
		f.Drafts[key] = d
	}
	if err := cosWBDraftsWriteBudgetLocked(f, p); err != nil {
		cosWBDraftsLastErr = err
		return err
	}
	cosWBDraftsLastErr = nil
	return nil
}

// cosWBDraftLoadIdentity 读取某租户+账号下的全部草稿槽，键为「岗位\x00会话」（与内存草稿池同形）。
func cosWBDraftLoadIdentity(tenant, user string) map[string]cosWBDraft {
	tenant, user = strings.TrimSpace(tenant), strings.TrimSpace(user)
	if tenant == "" || user == "" {
		return nil
	}
	cosWBDraftsMu.Lock()
	defer cosWBDraftsMu.Unlock()
	f, err := cosWBDraftsReadLocked()
	if err != nil || f == nil {
		if err != nil {
			cosWBDraftsLastErr = err
		}
		return nil
	}
	out := map[string]cosWBDraft{}
	for key, sd := range f.Drafts {
		t, u, role, thread, ok := cosWBThreadKeySplit(key)
		if !ok || role == "" {
			continue
		}
		if strings.TrimSpace(t) != tenant || strings.TrimSpace(u) != user {
			continue
		}
		sessionID := ""
		if strings.HasPrefix(thread, "session:") {
			sessionID = strings.TrimPrefix(thread, "session:")
		} else if thread != cosWBThreadsHomeThread {
			continue
		}
		d := cosWBDraft{
			Input:           sd.Input,
			PendingMentions: append([]cosWBMentionMember(nil), sd.Mentions...),
			DroppedAttached: sd.HadAttachments,
		}
		if sd.Notice != nil {
			q := *sd.Notice
			q.RoleKey = role
			d.Notice = &q
		}
		out[cosWBDraftScopeKey(role, sessionID)] = d
	}
	return out
}

// cosWBDraftPersistFor 把当前输入区待发态写盘到当前「岗位+会话」槽，并更新未保存标记。
func cosWBDraftPersistFor(s *cosPanel, wb *cosWBState, roleKey string) {
	if wb == nil || s == nil || s.client == nil {
		return
	}
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		return
	}
	uid, email, _, _, _ := s.client.myIdentity()
	user := cosWBThreadsAccount(uid, email)
	if err := cosWBDraftSaveSlot(tenant, user, roleKey, wb.sessionID, wb); err != nil {
		wb.draftUnsaved = true
		return
	}
	wb.draftUnsaved = false
}

// cosWBDraftStorePersistFree 存储指定「岗位+会话」草稿槽并同步写盘（给无 App 的切换路径用）。
func cosWBDraftStorePersistFree(s *cosPanel, wb *cosWBState, roleKey, sessionID string) {
	if wb == nil {
		return
	}
	cosWBDraftStore(wb, roleKey, sessionID)
	if s != nil && s.client != nil {
		tenant, _ := s.client.tenantInfo()
		uid, email, _, _, _ := s.client.myIdentity()
		user := cosWBThreadsAccount(uid, email)
		if err := cosWBDraftSaveSlot(tenant, user, roleKey, sessionID, wb); err != nil {
			wb.draftUnsaved = true
		} else {
			wb.draftUnsaved = false
		}
	}
}

// cosWBDraftPersistCurrent 把当前输入区待发态落盘到当前「岗位+会话」槽，并更新未保存标记。
func (a *App) cosWBDraftPersistCurrent(s *cosPanel, wb *cosWBState, roleKey string) {
	cosWBDraftPersistFor(s, wb, roleKey)
}

// cosWBDraftStorePersist 存储当前「岗位+会话」草稿槽并同步写盘（切岗位/会话/通知来源会话前调用）。
func (a *App) cosWBDraftStorePersist(s *cosPanel, wb *cosWBState, roleKey, sessionID string) {
	cosWBDraftStorePersistFree(s, wb, roleKey, sessionID)
}

// cosWBDraftsSaveAllFor 在切租户/账号前把当前内存草稿池全部写回旧身份（含当前输入区）。
func cosWBDraftsSaveAllFor(wb *cosWBState, tenant, user string) {
	if wb == nil {
		return
	}
	tenant, user = strings.TrimSpace(tenant), strings.TrimSpace(user)
	if tenant == "" || user == "" {
		return
	}
	for key, d := range wb.drafts {
		role, sessionID, ok := cosWBDraftSplitScopeKey(key)
		if !ok || strings.TrimSpace(role) == "" {
			continue
		}
		tmp := &cosWBState{
			input:           d.Input,
			notice:          d.Notice,
			pendingMentions: d.PendingMentions,
			images:          d.Images,
			attachments:     d.Attachments,
		}
		_ = cosWBDraftSaveSlot(tenant, user, role, sessionID, tmp)
	}
}

func cosWBDraftSplitScopeKey(key string) (roleKey, sessionID string, ok bool) {
	parts := strings.Split(key, "\x00")
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}
