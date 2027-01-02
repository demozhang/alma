package app

// COS 后台提醒的突发冷却与去重（对齐 Orca notification-burst-cooldown.ts）：
//   - 同一来源、同一内容 5 秒内只放行一次：轮询重复触发、切租户来回切、重启补发
//     不会把同一条审批/报警连弹多次；
//   - 时间窗双侧（abs 差）：时钟往回调超过窗口就释放 key，不会把 key 锁到时钟追上；
//   - 最近 key 有界 50 条：先清冷却已过的，再按写入顺序裁最旧，内存不随运行时长增长；
//   - 来源分开（approvals / alert_rules / ops_alerts）：一类提醒的冷却不能吞掉另一类 L2，
//     审批与报警是「需要你」的打断，宁可多弹一次也不能丢。

import (
	"hash/fnv"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	cosNotifyCooldown  = 5 * time.Second
	cosNotifyRecentMax = 50
)

// cosNotifyNow 时钟（测试注入假时间，避免真实 sleep）。
var cosNotifyNow = time.Now

type cosNotifyGate struct {
	mu    sync.Mutex
	sent  map[string]time.Time
	order []string // 写入顺序，最旧在前；重写同一 key 时挪到尾部（同 Map.delete+set）
}

var cosNotifyGateSt = &cosNotifyGate{}

// cosNotifyCooldownActive 冷却中：last 存在且 |now-last| < 5s。
func cosNotifyCooldownActive(last time.Time, ok bool, now time.Time) bool {
	if !ok {
		return false
	}
	d := now.Sub(last)
	if d < 0 {
		d = -d
	}
	return d < cosNotifyCooldown
}

// prune 超上限时先删冷却已过的 key，仍超则按写入顺序从最旧裁到 limit。
func (g *cosNotifyGate) prune(now time.Time, limit int) {
	if len(g.sent) <= limit {
		return
	}
	kept := make([]string, 0, len(g.order))
	for _, k := range g.order {
		t, ok := g.sent[k]
		if ok && cosNotifyCooldownActive(t, ok, now) {
			kept = append(kept, k)
			continue
		}
		delete(g.sent, k)
	}
	g.order = kept
	if extra := len(g.order) - limit; extra > 0 {
		for _, k := range g.order[:extra] {
			delete(g.sent, k)
		}
		g.order = append([]string(nil), g.order[extra:]...)
	}
}

// reserve 冷却中返回 false；否则记下本次时间并返回 true。
func (g *cosNotifyGate) reserve(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sent == nil {
		g.sent = map[string]time.Time{}
	}
	if t, ok := g.sent[key]; cosNotifyCooldownActive(t, ok, now) {
		return false
	}
	if _, had := g.sent[key]; had {
		for i, k := range g.order {
			if k == key {
				g.order = append(g.order[:i], g.order[i+1:]...)
				break
			}
		}
	}
	g.sent[key] = now
	g.order = append(g.order, key)
	g.prune(now, cosNotifyRecentMax)
	return true
}

// cosNotifyReserve 放行一次（key 冷却中则返回 false，调用方静默跳过本次提醒）。
func cosNotifyReserve(key string) bool {
	return cosNotifyGateSt.reserve(key, cosNotifyNow())
}

// cosNotifyReset 清空冷却状态（测试/切租户辅助）。
func cosNotifyReset() {
	cosNotifyGateSt.mu.Lock()
	cosNotifyGateSt.sent = nil
	cosNotifyGateSt.order = nil
	cosNotifyGateSt.mu.Unlock()
}

// cosNotifyKey 组装去重 key：来源 | 租户 | 内容签名（对条目集合排序后哈希，与顺序无关）。
// 同一集合 → 同一 key（冷却内去重）；集合变了 → 新 key（新的审批/报警不会被上一条冷却吞掉）。
func cosNotifyKey(scope, tenant string, parts ...string) string {
	sorted := append([]string(nil), parts...)
	sort.Strings(sorted)
	h := fnv.New64a()
	for _, p := range sorted {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return scope + "|" + tenant + "|" + strconv.FormatUint(h.Sum64(), 16)
}
