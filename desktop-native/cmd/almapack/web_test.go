package main

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/yetone/alma/desktop-native/internal/webfiles"
)

// Every big file of the web app is beside the page and listed in it, in
// quotes, as Wb1PruneWeb looks for what the page still loads.
func TestWebPageListsItsFiles(t *testing.T) {
	files := map[string][]byte{}
	names, err := addWebFiles("../..", files)
	if err != nil {
		t.Fatal(err)
	}
	page := webPage("alma.aabbccddeeff.wasm", "wasm_exec.aabbccddeeff.js", names)
	hashed := regexp.MustCompile(`^[a-z-]+\.[0-9a-f]{12}\.(bin|ttf|wav)$`)
	for name := range webfiles.Paths {
		file := names[name]
		if !hashed.MatchString(file) {
			t.Errorf("%s is named %q", name, file)
		}
		b := files[file]
		if strings.HasSuffix(file, ".ttf") {
			b = files[file+".gz"]
		}
		if len(b) == 0 {
			t.Errorf("%s is not among the files", file)
		}
		if !strings.Contains(page, `"`+name+`":"`+file+`"`) {
			t.Errorf("the page does not list %s", file)
		}
	}
	if !strings.Contains(page, `"alma.aabbccddeeff.wasm"`) {
		t.Error("the page does not name the wasm")
	}
	if len(files) != len(webfiles.Paths) {
		t.Errorf("%d files, want %d", len(files), len(webfiles.Paths))
	}
}

func TestBrotliCompressedDecodesBack(t *testing.T) {
	data := []byte(strings.Repeat("alma web buff ", 1000))
	out, err := brotliCompressed(data, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) >= len(data) {
		t.Fatalf("brotli made %d bytes of %d", len(out), len(data))
	}
	got, err := io.ReadAll(brotli.NewReader(bytes.NewReader(out)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("brotli round trip changed the bytes")
	}
}

func TestBrotliQualityEnv(t *testing.T) {
	t.Setenv("ALMAPACK_BROTLI_QUALITY", "")
	if got := brotliQuality(); got != 9 {
		t.Fatalf("default quality = %d, want 9", got)
	}
	t.Setenv("ALMAPACK_BROTLI_QUALITY", "0")
	if got := brotliQuality(); got != 0 {
		t.Fatalf("quality off = %d, want 0", got)
	}
	t.Setenv("ALMAPACK_BROTLI_QUALITY", "11")
	if got := brotliQuality(); got != 11 {
		t.Fatalf("quality 11 = %d, want 11", got)
	}
	t.Setenv("ALMAPACK_BROTLI_QUALITY", "99")
	if got := brotliQuality(); got != 9 {
		t.Fatalf("out of range quality = %d, want 9", got)
	}
}
