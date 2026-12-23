package media

import "testing"

func TestDetectType(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n"
	const mp4 = "\x00\x00\x00\x14ftypisom\x00\x00\x00\x00mp42"
	const heic = "\x00\x00\x00\x14ftypheic\x00\x00\x00\x00mif1"
	const mov = "\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00qt  "
	for _, tc := range []struct{ name, data, want string }{
		{"photo.JPEG", "\xff\xd8\xff\xe0", "image/jpeg"},
		{"photo.png", png, "image/png"},
		{"photo.webp", "RIFF\x18\x00\x00\x00WEBPVP8 ", "image/webp"},
		{"photo.HEIC", heic, "image/heic"},
		{"compatible.heic", "\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00heic", "image/heic"},
		{"movie.MOV", mov, "video/quicktime"},
		{"movie.mp4", mp4, "video/mp4"},
		{"movie.webm", "\x1a\x45\xdf\xa3\x87\x42\x82\x84webm", "video/webm"},
		{"fake.webm", "\x1a\x45\xdf\xa3\x8b\x42\x82\x88matroska", ""},
		{"fake.mov", mp4, ""},
		{"fake.jpg", png, ""},
		{"fake.mp4", heic, ""},
		{"text.heic", "not a photo", ""},
		{"invalid.heic", "\x00\x00\x00\x10ftypmif1heic", ""},
		{"truncated.mov", mov[:12], ""},
		{"invalid.mp4", "\xff\xff\xff\xffftypmp42\x00\x00\x00\x00", ""},
	} {
		if got := DetectType([]byte(tc.data), tc.name); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
