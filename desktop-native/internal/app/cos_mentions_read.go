package app

// COS「提及我」未读角标（2'3 尾巴，2026-12-28 创始人点名）。
//
// 真值（读码钉死 2026-12-28）：后端**没有**提及已读端点——commitment-os
// slack_mentions.py 只有只读列表，全仓无 mention 的 read/seen/cursor
// （slack_prefs_presence 是通知偏好+在线心跳，不是已读）。所以：
//   - 已读回写：等后端（客户端不新造写操作，红线）；
//   - 未读角标：客户端本地已读记忆——进入分区不再自动标已读；只有用户真正
//     查看/操作某条（展开全文、对话、查订单、处理、查看底稿等）或显式点
//     「全部标为已读」才写入本地记忆；角标 = 当前已加载列表里的本地未读条数。
//
// 已读记忆：~/.alma-cos-reads.json（600，与会话文件同目录同风格；只存提及 id，
// 无密钥无凭据）。租户键控，每租户上限 cosReadsCap 条——溢出丢最旧：
// 最坏后果只是旧提及重新算未读多显示一次角标，不丢任何业务数据。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const cosReadsCap = 500

// cosReadsStore 已读记忆（包级单例；path 可注入供测试）。
type cosReadsStore struct {
	mu    sync.Mutex
	path  string
	reads map[string][]string // 租户 → 已读提及 id（时序，溢出丢最旧）
}

var cosReadsSt *cosReadsStore

func cosReadsFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".alma-cos-reads.json")
}

// cosReadsGet 懒建并读盘一次（渲染线程路径调用）。
func cosReadsGet() *cosReadsStore {
	if cosReadsSt == nil {
		cosReadsSt = &cosReadsStore{path: cosReadsFile(), reads: map[string][]string{}}
		cosReadsSt.load()
	}
	return cosReadsSt
}

func (s *cosReadsStore) load() {
	var b []byte
	if webBuild {
		// Web 版没有可写的 $HOME（WASM 里 os.UserHomeDir 为空）：已读记忆改存 localStorage，
		// 否则 markRead 早退、未读角标永远清不掉（2026-12-30 prod 实测通知归档打开后仍显示 6）。
		b, _ = webPrefRead("cos-reads.json")
	} else {
		if s.path == "" {
			return
		}
		var err error
		b, err = os.ReadFile(s.path)
		if err != nil {
			return // 读不到就当没读过：角标多显示一次，不编
		}
	}
	if len(b) == 0 {
		return
	}
	var out struct {
		Tenants map[string][]string `json:"tenants"`
	}
	if json.Unmarshal(b, &out) == nil && out.Tenants != nil {
		s.reads = out.Tenants
	}
}

func (s *cosReadsStore) save() {
	b, err := json.Marshal(struct {
		Tenants map[string][]string `json:"tenants"`
	}{Tenants: s.reads})
	if err != nil {
		return
	}
	if webBuild {
		webPrefWrite("cos-reads.json", b)
		return
	}
	if s.path == "" {
		return
	}
	_ = os.WriteFile(s.path, b, 0o600)
}

// readsFor 某租户已读 id（渲染线程读角标用）。
func (s *cosReadsStore) readsFor(tenant string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads[tenant]
}

// markRead 把当前提及 ids 记为已读（用户查看/操作某条或点「全部标为已读」后调；
// 有变化才写盘）。
func (s *cosReadsStore) markRead(tenant string, ids []string) {
	if tenant == "" || len(ids) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	have := make(map[string]bool, len(s.reads[tenant])+len(ids))
	for _, id := range s.reads[tenant] {
		have[id] = true
	}
	changed := false
	for _, id := range ids {
		if !have[id] {
			s.reads[tenant] = append(s.reads[tenant], id)
			have[id] = true
			changed = true
		}
	}
	if over := len(s.reads[tenant]) - cosReadsCap; over > 0 {
		s.reads[tenant] = s.reads[tenant][over:] // 丢最旧：见文件头
	}
	if changed {
		s.save()
	}
}

// cosUnreadCount 未读数 = ids 里不在已读集合的条数（纯函数，测试靶）。
func cosUnreadCount(reads, ids []string) int {
	have := make(map[string]bool, len(reads))
	for _, id := range reads {
		have[id] = true
	}
	n := 0
	for _, id := range ids {
		if !have[id] {
			n++
		}
	}
	return n
}
