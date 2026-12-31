package app

// 2026-12-31 第 2 批：图片粘贴/拖入复用同一添加口径（≤3 张、单张 ≤5MB、png/jpg/webp/gif），
// 超限/格式不支持/空文件如实写 attachErr；不把半截图片塞进待发。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCosWBAddImageBytesLimitsAndFormats(t *testing.T) {
	wb := &cosWBState{}
	if !cosWBAddImageBytes(wb, "截图.png", []byte{1, 2, 3}) {
		t.Fatalf("合法 png 应加入: %q", wb.attachErr)
	}
	if len(wb.images) != 1 || !strings.HasPrefix(wb.images[0], "data:image/png;base64,") || wb.imageNames[0] != "截图.png" {
		t.Fatalf("图片加入形态不对: images=%v names=%v", wb.images, wb.imageNames)
	}
	if len(wb.imageThumbs) != 1 {
		t.Fatalf("应追加一个缩略位置（解码失败可为零值）: %d", len(wb.imageThumbs))
	}
	for _, n := range []string{"a.jpg", "b.jpeg", "c.webp", "d.gif"} {
		if cosWBImageMimeType(n) == "" {
			t.Fatalf("%s 应被识别为图片", n)
		}
	}
	if cosWBImageMimeType("a.txt") != "" || cosWBImageMimeType("a.pdf") != "" {
		t.Fatal("非图片扩展名不应被当图片")
	}

	// 上限 3 张。
	for i := 1; i < cosWBMaxImages; i++ {
		if !cosWBAddImageBytes(wb, "b.jpg", []byte{1}) {
			t.Fatalf("第 %d 张应加入: %q", i+1, wb.attachErr)
		}
	}
	if cosWBAddImageBytes(wb, "a-4.png", []byte{1}) {
		t.Fatal("超过 3 张不应加入")
	}
	if !strings.Contains(wb.attachErr, "最多 3 张图片") {
		t.Fatalf("超张数提示不对: %q", wb.attachErr)
	}

	// 单张 >5MB / 空文件 / 非图片格式。
	big := &cosWBState{}
	if cosWBAddImageBytes(big, "big.png", make([]byte, cosWBMaxImageBytes+1)) {
		t.Fatal("超 5MB 不应加入")
	}
	if !strings.Contains(big.attachErr, "超过 5MB") {
		t.Fatalf("超限提示不对: %q", big.attachErr)
	}
	if cosWBAddImageBytes(big, "empty.png", nil) {
		t.Fatal("空文件不应加入")
	}
	if cosWBAddImageBytes(big, "readme.txt", []byte{1}) {
		t.Fatal("非图片不应加入")
	}
	if !strings.Contains(big.attachErr, "不是支持的图片格式") {
		t.Fatalf("格式提示不对: %q", big.attachErr)
	}
	if len(big.images) != 0 {
		t.Fatalf("失败的添加不应塞入任何图片: %v", big.images)
	}
}

func TestCosWBAppendImageFilesAndDrop(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "拖入.png")
	txt := filepath.Join(dir, "说明.txt")
	if err := os.WriteFile(img, []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txt, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbdrop-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	a.cosWBDropFiles(panel, []string{img, txt})
	if len(wb.images) != 1 || wb.imageNames[0] != "拖入.png" {
		t.Fatalf("拖入图片应进入待发: images=%v names=%v", wb.images, wb.imageNames)
	}
	if !strings.Contains(wb.attachErr, "只支持图片") {
		t.Fatalf("拖入非图片应如实提示: %q", wb.attachErr)
	}
	added, warn := cosWBAppendImageFiles(&cosWBState{}, []string{filepath.Join(dir, "不存在.png")})
	if added != 0 || !strings.Contains(warn, "读图失败") {
		t.Fatalf("读图失败应如实返回: added=%d warn=%q", added, warn)
	}
}
