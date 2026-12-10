package cache

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadMissingIsEmpty(t *testing.T) {
	f, err := Read(filepath.Join(t.TempDir(), ".terralink.cache"))
	if err != nil || len(f.Links) != 0 {
		t.Fatalf("got %v, %v", f, err)
	}
}

func TestReadRejectsOversizedFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".terralink.cache")
	if err := os.WriteFile(p, make([]byte, MaxFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(p); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt", err)
	}
}

func TestWriteRefusesSymlinkAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	_ = os.WriteFile(target, []byte("keep"), 0o644)
	link := filepath.Join(dir, ".terralink.cache")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink:", err)
	}
	if err := Write(link, New()); err == nil {
		t.Fatal("wrote through a symlink")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatal("symlink target modified")
	}

	p := filepath.Join(dir, "real.cache")
	if err := Write(p, New()); err != nil {
		t.Fatal(err)
	}
	f, err := Read(p)
	if err != nil || !Equal(f, New()) {
		t.Fatalf("round trip: %v %v", f, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(p); info.Mode().Perm() != 0o644 {
			t.Fatalf("mode %v", info.Mode().Perm())
		}
	}
}

func TestReadRejectsUnknownFieldsAndFormat(t *testing.T) {
	for name, content := range map[string]string{
		"unknown field": `{"format":"terralink.cache/v1","links":{},"extra":1}`,
		"wrong format":  `{"format":"terralink.cache/v9","links":{}}`,
		"not json":      `{`,
	} {
		p := filepath.Join(t.TempDir(), ".terralink.cache")
		_ = os.WriteFile(p, []byte(content), 0o644)
		if _, err := Read(p); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
