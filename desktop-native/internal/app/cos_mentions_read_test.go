package app

// 「提及我」未读角标守卫：未读计数纯函数 + 已读记忆存取往返（tmp 路径注入，
// 不碰真实 ~/.alma-cos-reads.json）。

import (
	"path/filepath"
	"testing"
)

func TestCosUnreadCount(t *testing.T) {
	cases := []struct {
		name       string
		reads, ids []string
		want       int
	}{
		{"全新未读", nil, []string{"m1", "m2"}, 2},
		{"全已读", []string{"m1", "m2"}, []string{"m1", "m2"}, 0},
		{"部分未读", []string{"m1"}, []string{"m1", "m2", "m3"}, 2},
		{"已读里有旧 id 不影响", []string{"old", "m1"}, []string{"m1"}, 0},
		{"空列表", nil, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cosUnreadCount(tc.reads, tc.ids); got != tc.want {
				t.Fatalf("cosUnreadCount(%v,%v)=%d want %d", tc.reads, tc.ids, got, tc.want)
			}
		})
	}
}

func TestCosReadsStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reads.json")
	s1 := &cosReadsStore{path: path, reads: map[string][]string{}}
	s1.markRead("TEN-A", []string{"m1", "m2"})
	s1.markRead("TEN-A", []string{"m2", "m3"}) // m2 去重
	s1.markRead("TEN-B", []string{"x1"})

	s2 := &cosReadsStore{path: path, reads: map[string][]string{}}
	s2.load()
	if got := s2.readsFor("TEN-A"); len(got) != 3 || got[2] != "m3" {
		t.Fatalf("TEN-A reads = %v", got)
	}
	if cosUnreadCount(s2.readsFor("TEN-A"), []string{"m1", "m3", "m9"}) != 1 {
		t.Fatal("回读后未读计数应只算 m9")
	}
	if len(s2.readsFor("TEN-B")) != 1 {
		t.Fatal("租户键控应隔离")
	}
}

func TestCosReadsStoreCapDropsOldest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reads.json")
	s := &cosReadsStore{path: path, reads: map[string][]string{}}
	ids := make([]string, 0, cosReadsCap+10)
	for i := 0; i < cosReadsCap+10; i++ {
		ids = append(ids, string(rune('a'+i%26))+string(rune('0'+i/26))+string(rune(i)))
	}
	s.markRead("TEN-A", ids)
	got := s.readsFor("TEN-A")
	if len(got) != cosReadsCap {
		t.Fatalf("cap 后应剩 %d 条，实为 %d", cosReadsCap, len(got))
	}
	if got[0] != ids[10] {
		t.Fatal("溢出应丢最旧的 10 条")
	}
}
