package media

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func tiffFixture(order binary.ByteOrder) []byte {
	// IFD0: DateTime и указатель на ExifIFD с DateTimeOriginal и OffsetTimeOriginal.
	data := make([]byte, 115)
	if order == binary.LittleEndian {
		copy(data, "II")
	} else {
		copy(data, "MM")
	}
	order.PutUint16(data[2:], 42)
	order.PutUint32(data[4:], 8)
	entry := func(pos int, tag, kind uint16, count, value uint32) {
		order.PutUint16(data[pos:], tag)
		order.PutUint16(data[pos+2:], kind)
		order.PutUint32(data[pos+4:], count)
		order.PutUint32(data[pos+8:], value)
	}
	order.PutUint16(data[8:], 2)
	entry(10, 0x0132, 2, 20, 68)
	entry(22, 0x8769, 4, 1, 38)
	order.PutUint16(data[38:], 2)
	entry(40, 0x9003, 2, 20, 88)
	entry(52, 0x9011, 2, 7, 108)
	copy(data[68:], "2025:08:04 15:04:05")
	copy(data[88:], "2018:07:06 12:34:56")
	copy(data[108:], "+04:00")
	return data
}

func TestEXIFDate(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := string(tiffFixture(order))
		for mime, raw := range map[string]string{
			"image/jpeg": "\xff\xd8\xff\xe0\x00\x06JFIF\xff\xe1\x00\x7bExif\x00\x00" + data,
			"image/png":  "\x89PNG\r\n\x1a\n\x00\x00\x00\x73eXIf" + data + "0000",
			"image/webp": "RIFF\x80\x00\x00\x00WEBPEXIF\x73\x00\x00\x00" + data + "\x00",
			"image/heic": "\x00\x00\x00\x10ftypheic\x00\x00\x00\x00Exif\x00\x00" + data,
		} {
			got, err := EXIFDate(bytes.NewReader([]byte(raw)), int64(len(raw)), mime)
			want := time.Date(2018, 7, 6, 8, 34, 56, 0, time.UTC)
			if err != nil || !got.Equal(want) {
				t.Fatalf("%v %s: %v %v", order, mime, got, err)
			}
		}
	}
}

func TestDamagedEXIF(t *testing.T) {
	bad := tiffFixture(binary.LittleEndian)
	binary.LittleEndian.PutUint32(bad[48:], 0xffffffff)
	if got := tiffDate(bad); got.Year() != 2025 {
		t.Fatalf("expected fallback to DateTime, got %v", got)
	}
	binary.LittleEndian.PutUint32(bad[18:], 0xffffffff)
	for n := 0; n <= len(bad); n++ {
		if got := tiffDate(bad[:n]); !got.IsZero() {
			t.Fatalf("invalid block produced %v", got)
		}
	}
}
