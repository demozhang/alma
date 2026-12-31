//go:build !windows

package sidecar

// 2026-12-31 Orca 第二轮第 1 批：lsof 无 file 参数查询必须带 -b（不阻塞死网络挂载）与 -w（静默 warning）。

import (
	"reflect"
	"testing"
)

func TestFa6LsofArgsIncludeNonBlockingFlags(t *testing.T) {
	got := fa6LsofArgs("-iTCP:23001", "-sTCP:LISTEN", "-t")
	want := []string{"-nP", "-a", "-b", "-w", "-iTCP:23001", "-sTCP:LISTEN", "-t"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fa6LsofArgs = %v, want %v", got, want)
	}
}
