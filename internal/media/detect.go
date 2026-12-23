package media

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"path"
	"slices"
	"strings"
)

// DetectType распознаёт формат по ограниченному префиксу. Расширение может
// подтвердить формат или привести к отказу, но не определяет MIME-тип.
func DetectType(prefix []byte, name string) string {
	mime := http.DetectContentType(prefix)
	if len(prefix) >= 8 && string(prefix[4:8]) == "ftyp" {
		mime = containerType(prefix)
	}
	ext := strings.ToLower(path.Ext(name))
	switch mime {
	case "video/webm":
		// net/http узнаёт только заголовок EBML. Проверяем также DocType.
		if !bytes.Contains(prefix, []byte("\x42\x82\x84webm")) {
			return ""
		}
		return match(mime, ext, ".webm")
	case "image/heic":
		return match(mime, ext, ".heic", ".heif")
	case "video/quicktime":
		return match(mime, ext, ".mov", ".qt")
	case "video/mp4":
		return match(mime, ext, ".mp4", ".m4v")
	case "image/jpeg":
		return match(mime, ext, ".jpg", ".jpeg", ".jpe", ".jfif")
	case "image/webp":
		return match(mime, ext, ".webp")
	case "image/png":
		return match(mime, ext, ".png")
	default:
		// В личных папках сохраняется поддержка других распознаваемых форматов.
		if strings.HasPrefix(mime, "image/") || strings.HasPrefix(mime, "video/") {
			return mime
		}
		return ""
	}
}

func match(mime, ext string, allowed ...string) string {
	if ext == "" || slices.Contains(allowed, ext) {
		return mime
	}
	return ""
}

// ftyp содержит основной бренд, версию и последовательность совместимых брендов.
func containerType(b []byte) string {
	n := int(binary.BigEndian.Uint32(b))
	if n < 16 || n > len(b) || n%4 != 0 {
		return ""
	}
	brand := string(b[8:12])
	switch brand {
	case "qt  ":
		return "video/quicktime"
	case "avif", "avis", "M4A ", "M4B ":
		return ""
	}
	for i := 8; i < n; i += 4 {
		if i == 12 {
			continue
		}
		switch string(b[i : i+4]) {
		case "heic", "heix", "hevc", "hevx":
			return "image/heic"
		case "qt  ":
			return "video/quicktime"
		}
	}
	switch brand {
	case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "mp41", "mp42", "avc1", "M4V ", "dash":
		return "video/mp4"
	}
	return ""
}
