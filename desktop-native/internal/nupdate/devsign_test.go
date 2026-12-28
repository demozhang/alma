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

// teamlessValue: codesign -dv prints the literal "not set" (measured on our
// dev-signed Orvia.app), not an empty value — the check must not miss it.
func TestTeamlessValue(t *testing.T) {
	for _, in := range []string{"", " ", "not set", "Not Set"} {
		if !teamlessValue(in) {
			t.Fatalf("teamlessValue(%q) want true", in)
		}
	}
	for _, in := range []string{"LY7MVTUDZG", "ABCDE12345"} {
		if teamlessValue(in) {
			t.Fatalf("teamlessValue(%q) want false", in)
		}
	}
}

// 2026-12-28 事故回归：打包后的 Orvia.app（本地开发签名）在真实机器上被 macOS 打了
// com.apple.provenance xattr，`codesign --verify --deep --strict` 报 detritus → 旧代码
// devSignedNoTeam 返回 false → 官方 0.4.3155 又被下载/准备替换 dev 包（「重启更新」徽标）。
// 这里直接对已打包产物做真机守卫（没打包过就跳过）。
func TestDevSignedNoTeamPackagedOrviaIfPresent(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign is macOS-only")
	}
	app := filepath.Join("..", "..", "build", "package", "app", "darwin-arm64", "Orvia.app")
	if _, err := os.Stat(app); err != nil {
		t.Skip("packaged Orvia.app not present")
	}
	if !devSignedNoTeam(app) {
		t.Fatal("packaged dev-signed Orvia.app must be treated as dev-signed (auto-update disabled)")
	}
}
