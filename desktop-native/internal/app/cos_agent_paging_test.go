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
