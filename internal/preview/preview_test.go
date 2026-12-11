package preview

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadKinds(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		data []byte
		want Kind
	}{
		{"a.txt", []byte("hello 世界"), Text},
		{"a.md", []byte("# Title\n\n$x^2$"), Markdown},
		{"blob.bin", []byte{0, 1, 2, 3}, Meta},
		{"legacy.go", []byte("package main\r\n// \xff\xfe\n"), Text},
	}
	for _, tc := range cases {
		path := filepath.Join(dir, tc.name)
		if err := os.WriteFile(path, tc.data, 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if f.Kind != tc.want {
			t.Errorf("%s: kind=%d want %d", tc.name, f.Kind, tc.want)
		}
		if strings.ContainsRune(string(f.Bytes), '\r') {
			t.Errorf("%s: CR survived normalization: %q", tc.name, f.Bytes)
		}
	}
	crPath := filepath.Join(dir, "legacy.txt")
	if err := os.WriteFile(crPath, []byte("a\rb"), 0o644); err != nil {
		t.Fatal(err)
	}
	cr, err := Load(crPath)
	if err != nil || cr.Kind != Text || string(cr.Bytes) != "a\nb" {
		t.Fatalf("legacy CR: %+v, %v", cr, err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil || f.Kind != Image || f.Width != 3 || f.Height != 2 || len(f.Bytes) == 0 {
		t.Fatalf("image: kind=%d size=%dx%d bytes=%d err=%v", f.Kind, f.Width, f.Height, len(f.Bytes), err)
	}
	if meta := Metadata(f); meta == "" {
		t.Fatal("metadata is empty")
	}
}
