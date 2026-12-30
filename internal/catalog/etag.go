package catalog

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const sampleChunkSize int64 = 4096

var extensionMimeMap = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".webm": "video/webm",
	".ogv":  "video/ogg",
	".mov":  "video/quicktime",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".tiff": "image/tiff",
	".tif":  "image/tiff",
	".tga":  "image/x-tga",
	".heic": "image/heic",
	".heif": "image/heif",
	".svg":  "image/svg+xml",
	".html": "text/html",
	".htm":  "text/html",
	".xhtml": "application/xhtml+xml",
	".xml":  "application/xml",
	".js":   "application/javascript",
	".mjs":  "application/javascript",
	".mp3":  "audio/mpeg",
	".flac": "audio/flac",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".json": "application/json",
	".zip":  "application/zip",
}

var inlineAllowedMimes = map[string]struct{}{
	"video/mp4":       {},
	"video/webm":      {},
	"video/ogg":       {},
	"video/quicktime": {},
	"image/jpeg":      {},
	"image/png":       {},
	"image/gif":       {},
	"image/webp":      {},
	"image/avif":      {},
}

// ComputeETag derives a deterministic strong HTTP ETag from file ID, size, mtime,
// and head/tail content samples so mid-transfer edits invalidate stale resumes.
func ComputeETag(id string, f *os.File, info os.FileInfo) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte(id))
	_, _ = h.Write([]byte{0})

	var numBuf [8]byte
	size := info.Size()
	binary.BigEndian.PutUint64(numBuf[:], uint64(size))
	_, _ = h.Write(numBuf[:])
	binary.BigEndian.PutUint64(numBuf[:], uint64(info.ModTime().UTC().UnixNano()))
	_, _ = h.Write(numBuf[:])

	if size > 0 && f != nil {
		if size <= sampleChunkSize*2 {
			buf := make([]byte, size)
			n, err := f.ReadAt(buf, 0)
			if err != nil && err != io.EOF {
				return "", fmt.Errorf("catalog: read sample for etag: %w", err)
			}
			_, _ = h.Write(buf[:n])
		} else {
			head := make([]byte, sampleChunkSize)
			n, err := f.ReadAt(head, 0)
			if err != nil && err != io.EOF {
				return "", fmt.Errorf("catalog: read head sample for etag: %w", err)
			}
			_, _ = h.Write(head[:n])

			tail := make([]byte, sampleChunkSize)
			n, err = f.ReadAt(tail, size-sampleChunkSize)
			if err != nil && err != io.EOF {
				return "", fmt.Errorf("catalog: read tail sample for etag: %w", err)
			}
			_, _ = h.Write(tail[:n])
		}
	}

	return fmt.Sprintf("\"%x\"", h.Sum(nil)), nil
}

// ClassifyFile determines a clean MIME type and high-level media_type ("video", "image", "other").
func ClassifyFile(name string, f *os.File) (string, string) {
	ext := strings.ToLower(filepath.Ext(name))
	mimeType := ""
	if known, ok := extensionMimeMap[ext]; ok {
		mimeType = known
	} else if ext != "" {
		if detected := mime.TypeByExtension(ext); detected != "" {
			if mt, _, err := mime.ParseMediaType(detected); err == nil {
				mimeType = mt
			}
		}
	}
	if mimeType == "" && f != nil {
		var header [512]byte
		n, err := f.ReadAt(header[:], 0)
		if (err == nil || err == io.EOF) && n > 0 {
			detected := http.DetectContentType(header[:n])
			if mt, _, parseErr := mime.ParseMediaType(detected); parseErr == nil {
				mimeType = mt
			}
		}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	mediaType := "other"
	switch {
	case strings.HasPrefix(mimeType, "video/"):
		mediaType = "video"
	case strings.HasPrefix(mimeType, "image/") && mimeType != "image/svg+xml":
		mediaType = "image"
	}
	return mimeType, mediaType
}

// IsInlineAllowed reports whether mimeType is safe to render inline in a browser.
func IsInlineAllowed(mimeType string) bool {
	_, ok := inlineAllowedMimes[strings.ToLower(strings.TrimSpace(mimeType))]
	return ok
}

// IsPureGoThumbImage reports whether our pure-Go image resizer supports mimeType.
func IsPureGoThumbImage(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

// SafeContentDisposition builds a safe RFC 6266 / RFC 5987 Content-Disposition header value.
// Only allowlisted browser-playable video/image MIME types are served inline unless forceDownload is set.
func SafeContentDisposition(filename, mimeType string, forceDownload bool) string {
	cleanName := sanitizeFilename(filename)
	disposition := "attachment"
	if !forceDownload && IsInlineAllowed(mimeType) {
		disposition = "inline"
	}
	asciiFallback := asciiFilenameFallback(cleanName)
	encodedUTF8 := encodeRFC5987(cleanName)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, asciiFallback, encodedUTF8)
}

func sanitizeFilename(name string) string {
	base := filepath.Base(name)
	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "download"
	}
	return out
}

func asciiFilenameFallback(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteByte(byte(r))
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "download"
	}
	return out
}

func encodeRFC5987(name string) string {
	const upperHex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(name) * 2)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if isRFC5987AttrChar(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0f])
	}
	return b.String()
}

func isRFC5987AttrChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}
