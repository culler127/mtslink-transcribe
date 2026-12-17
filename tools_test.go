package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSHA256Line(t *testing.T) {
	got, err := parseSHA256Line("1f66e9a690a7f1c9e60b012379f8869c11818d1797f45b21dbb2f2564ba61ae1  ffmpeg.zip\n")
	if err != nil || len(got) != 64 {
		t.Fatal(got, err)
	}
	if _, err := parseSHA256Line("nope"); err == nil {
		t.Fatal("want error")
	}
}

func TestCacheBaseUsesSystemDir(t *testing.T) {
	sys, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := cacheBase()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(sys, "mtslink-transcribe") {
		t.Fatalf("%s", got)
	}
}

func TestFindTool(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if findTool("ffmpeg", dir) != p {
		t.Fatal("miss")
	}
	if findTool("ffmpeg", t.TempDir()) != "" {
		t.Fatal("empty dir")
	}
}
