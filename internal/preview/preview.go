// Package preview classifies workspace files for the preview panel.
package preview

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const maxInline = 8 << 20

type Kind uint8

const (
	Text Kind = iota
	Markdown
	Image
	Meta
)

// File is the decoded preview payload.
type File struct {
	Kind    Kind
	Name    string
	MIME    string
	Size    int64
	ModTime time.Time
	Width   int
	Height  int
	Bytes   []byte
	Note    string
}

// Load reads a file for preview. Oversized or unreadable files still return
// metadata so the panel never goes blank.
func Load(path string) (File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return File{}, err
	}
	f := File{Name: filepath.Base(path), Size: info.Size(), ModTime: info.ModTime(), Kind: Meta}
	f.MIME = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if f.MIME == "" {
		f.MIME = "application/octet-stream"
	}
	if info.Size() > maxInline {
		f.Note = fmt.Sprintf("文件较大（%s），仅显示元数据", humanSize(info.Size()))
		return f, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		f.Kind, f.Width, f.Height, f.Bytes = Image, cfg.Width, cfg.Height, data
		if f.MIME == "application/octet-stream" || strings.HasPrefix(f.MIME, "image/") {
			f.MIME = "image/" + format
		}
		return f, nil
	}
	if ext == ".md" || ext == ".markdown" {
		f.Kind, f.Bytes = Markdown, normalizeNewlines(data)
		return f, nil
	}
	if isTextExt(ext) || isText(data) {
		f.Kind, f.Bytes = Text, []byte(strings.ToValidUTF8(string(normalizeNewlines(data)), "\uFFFD"))
		if f.MIME == "application/octet-stream" {
			f.MIME = "text/plain; charset=utf-8"
		}
	}
	return f, nil
}

func normalizeNewlines(b []byte) []byte {
	if bytes.Contains(b, []byte{'\r'}) {
		out := bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		return bytes.ReplaceAll(out, []byte{'\r'}, []byte("\n"))
	}
	return b
}

// isTextExt treats known source/config extensions as text even when a file
// contains legacy non-UTF-8 bytes; ToValidUTF8 keeps the view readable.
func isTextExt(ext string) bool {
	switch ext {
	case ".go", ".c", ".h", ".cc", ".cpp", ".hpp", ".rs", ".java", ".kt",
		".js", ".jsx", ".ts", ".tsx", ".py", ".rb", ".php", ".cs", ".swift",
		".json", ".jsonc", ".xml", ".yaml", ".yml", ".toml", ".ini", ".cfg",
		".sh", ".bash", ".bat", ".cmd", ".ps1", ".sql", ".css", ".scss",
		".html", ".htm", ".txt", ".log", ".env", ".gitignore", ".mod", ".sum":
		return true
	}
	return false
}

func isText(b []byte) bool {
	head := b
	if len(head) > 4096 {
		head = head[:4096]
	}
	if !utf8.Valid(head) {
		return false
	}
	for _, c := range head {
		if c == 0 {
			return false
		}
	}
	return true
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, s := range []string{"KB", "MB", "GB"} {
		v /= unit
		if v < unit {
			return fmt.Sprintf("%.1f %s", v, s)
		}
	}
	return fmt.Sprintf("%.1f TB", v/unit)
}

// Metadata returns a human-readable block for unsupported formats.
func Metadata(f File) string {
	var b strings.Builder
	fmt.Fprintf(&b, "名称：%s\n", f.Name)
	fmt.Fprintf(&b, "类型：%s\n", f.MIME)
	fmt.Fprintf(&b, "大小：%s\n", humanSize(f.Size))
	fmt.Fprintf(&b, "修改时间：%s\n", f.ModTime.Format("2006-01-02 15:04:05"))
	if f.Kind == Image {
		fmt.Fprintf(&b, "尺寸：%d × %d\n", f.Width, f.Height)
	}
	if f.Note != "" {
		b.WriteString("\n" + f.Note + "\n")
	}
	return b.String()
}
