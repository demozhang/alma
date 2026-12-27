package nupdate

// devSignedNoTeam 守卫（2026-12-28 创始人「本地开发构建跳过更新检查」）：
// 未签名文件绝不能被当成开发签名构建（那会把所有未签名/普通安装误停更）。
// 开发签名（有效但无团队）的正路径在真机验（本地打包的 Orvia 就属这类）。

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDevSignedNoTeamUnsignedFile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign is macOS-only")
	}
	f := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(f, []byte("not an app"), 0o644); err != nil {
		t.Fatal(err)
	}
	if devSignedNoTeam(f) {
		t.Fatal("an unsigned plain file must not be treated as a dev-signed build")
	}
}
