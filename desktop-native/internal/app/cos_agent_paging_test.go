package app

// 抽屉分页守卫：尾页与已加载列表的边界拼接纯函数（分页语义见 cos_agent.go
// cosMergeLoaded；ThreadWindow 真值 api/client.go:174）。

import (
	"reflect"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func msg(id string) api.Message { return api.Message{ID: id} }

func TestCosMergeLoaded(t *testing.T) {
	cases := []struct {
		name       string
		loaded, pg []api.Message
		want       []api.Message
	}{
		{"首次加载（空列表）", nil, []api.Message{msg("b"), msg("c")}, []api.Message{msg("b"), msg("c")}},
		{"边界重合保留更早页", []api.Message{msg("a"), msg("b"), msg("c")}, []api.Message{msg("b"), msg("c"), msg("d")},
			[]api.Message{msg("a"), msg("b"), msg("c"), msg("d")}},
		{"边界=已加载头", []api.Message{msg("a"), msg("b")}, []api.Message{msg("a"), msg("b"), msg("c")},
			[]api.Message{msg("a"), msg("b"), msg("c")}},
		{"找不到边界整体替换（如实不编）", []api.Message{msg("x"), msg("y")}, []api.Message{msg("b"), msg("c")},
			[]api.Message{msg("b"), msg("c")}},
		{"空尾页不动", []api.Message{msg("a")}, nil, []api.Message{msg("a")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosMergeLoaded(tc.loaded, tc.pg)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func intp(v int) *int { return &v }

func msgWithText(id, role, text string) api.Message {
	parts := []api.Part{}
	if text != "" {
		parts = append(parts, api.Part{Type: "text", Text: text})
	}
	return api.Message{ID: id, Message: api.UIMessage{ID: id, Role: role, Parts: parts}}
}

// 2026-12-28 真机「抽屉只显示 user 气泡」根因回归：流式生成时助手消息先以空 text
// 壳存在（同 id、同 total），text 到齐后 total/尾 id 都不变——旧 noNew 短路会跳过
// 合并、抽屉永远停在 [user, 助手空壳]（空壳被过滤只剩 user）。cosAskMergePage 必须
// 用新页覆盖尾部，同时保留更早页。
func TestCosAskMergePageStreamingTextArrives(t *testing.T) {
	pg := &cosAskPage{
		msgs:  []api.Message{msgWithText("u1", "user", "问"), msgWithText("a1", "assistant", "")},
		total: intp(2),
	}
	cosAskMergePage(pg, []api.Message{msgWithText("u1", "user", "问"), msgWithText("a1", "assistant", "建议：批准\n依据：ok")}, intp(2))
	if got := cosAskTextOf(pg.msgs[1]); got != "建议：批准\n依据：ok" {
		t.Fatalf("助手 text 到齐后应更新：%q", got)
	}
	if len(pg.msgs) != 2 {
		t.Fatalf("不该多出消息：%d", len(pg.msgs))
	}
	// 更早页保留 + 尾部更新
	pg2 := &cosAskPage{
		msgs:  []api.Message{msg("old1"), msgWithText("u1", "user", "问"), msgWithText("a1", "assistant", "")},
		total: intp(3),
	}
	cosAskMergePage(pg2, []api.Message{msgWithText("u1", "user", "问"), msgWithText("a1", "assistant", "完整回复")}, intp(3))
	if len(pg2.msgs) != 3 || pg2.msgs[0].ID != "old1" {
		t.Fatalf("更早页应保留：%v", pg2.msgs)
	}
	if cosAskTextOf(pg2.msgs[2]) != "完整回复" {
		t.Fatalf("尾部应更新：%q", cosAskTextOf(pg2.msgs[2]))
	}
	if pg2.oldest != "" {
		t.Fatalf("覆盖全路径 oldest 应为空：%q", pg2.oldest)
	}
}
