package app

import (
	"os"
	"strings"
	"testing"
)

// 切流后每租户独立 Alma 实例没有全局 bot_6c4a78679a：COS 助手必须按 slug=cos
// 动态解析；缺失时给明确「尚未配置」提示，不能回退硬编码 id。
func TestCosBotMissingMessagesAreExplicit(t *testing.T) {
	if got := errAlmaBotMissing("cos").Error(); !strings.Contains(got, "当前租户尚未配置 COS 助手") || !strings.Contains(got, "slug=cos") {
		t.Fatalf("cos missing = %q", got)
	}
	if got := errAlmaBotMissing("cos-duty").Error(); !strings.Contains(got, "当前租户尚未配置 COS 值班") || !strings.Contains(got, "slug=cos-duty") {
		t.Fatalf("cos-duty missing = %q", got)
	}
	if got := errAlmaBotMissing("other").Error(); !strings.Contains(got, "没找到小诺机器人：other") {
		t.Fatalf("other missing = %q", got)
	}
}

func TestCosAskAndDigestNoHardcodedBotID(t *testing.T) {
	for _, fn := range []string{"cos_agent.go", "cos_digest.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatalf("read %s: %v", fn, err)
		}
		s := string(b)
		if strings.Contains(s, "bot_6c4a78679a") || strings.Contains(s, "cosAskBotID") {
			t.Errorf("%s 仍含写死的 COS 助手 bot id/常量，应走 slugs=cos 动态解析", fn)
		}
	}
	// digest 创建房间必须用动态解析结果作为 memberBotIds。
	b, err := os.ReadFile("cos_digest.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `cosAlmaBotIDBySlug("cos")`) {
		t.Error("cos_digest.go 未按 slug=cos 解析 bot id")
	}
	if !strings.Contains(string(b), "尚未配置 COS 助手") {
		t.Error("cos_digest.go 缺少缺失提示")
	}
	// agent 创建 DM 也必须走 slug 解析 + 明确错误。
	b, err = os.ReadFile("cos_agent.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `cosAlmaBotIDBySlug("cos")`) {
		t.Error("cos_agent.go 未按 slug=cos 解析 bot id")
	}
}
