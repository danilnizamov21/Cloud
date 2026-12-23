package media

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"time"
)

// EXIFDate читает только заголовки контейнера и ограниченный участок EXIF.
// Отсутствие или повреждение метаданных оставляет выбор даты вызывающему коду.
func EXIFDate(src io.ReadSeeker, size int64, mime string) (time.Time, error) {
	const maxEXIF = 512 << 10
	read := func(pos, n int64) ([]byte, error) {
		if pos < 0 || pos > size || n < 0 || n > size-pos {
			return nil, nil
		}
		if _, err := src.Seek(pos, io.SeekStart); err != nil {
			return nil, err
		}
		data := make([]byte, n)
		_, err := io.ReadFull(src, data)
		return data, err
	}
	var pos int64
	switch mime {
	case "image/jpeg":
		pos = 2
	case "image/png":
		pos = 8
	case "image/webp":
		pos = 12
	case "image/heic":
		// В HEIC блок Exif обычно расположен до или после данных изображения.
		for _, start := range []int64{0, size - maxEXIF} {
			data, err := read(start, min(size, maxEXIF))
			if err != nil {
				return time.Time{}, err
			}
			// Имя элемента Exif в каталоге HEIF может предшествовать самому
			// блоку данных. Ищем начало TIFF обоих порядков байтов.
			for _, magic := range []string{"II\x2a\x00", "MM\x00\x2a"} {
				i := bytes.Index(data, []byte(magic))
				if i < 0 {
					continue
				}
				if stamp := tiffDate(data[i:]); !stamp.IsZero() {
					return stamp, nil
				}
			}
			if size <= maxEXIF {
				break
			}
		}
		return time.Time{}, nil
	default:
		return time.Time{}, nil
	}

	for range 256 {
		header, err := read(pos, 8)
		if err != nil || header == nil {
			return time.Time{}, err
		}
		var payload, length int64
		var candidate bool
		switch mime {
		case "image/jpeg":
			if header[0] != 0xff || header[1] == 0xda || header[1] == 0xd9 {
				return time.Time{}, nil
			}
			length = int64(binary.BigEndian.Uint16(header[2:4])) - 2
			if length < 0 {
				return time.Time{}, nil
			}
			payload = pos + 4
			pos = payload + length
			candidate = header[1] == 0xe1
		case "image/png":
			length = int64(binary.BigEndian.Uint32(header))
			payload = pos + 8
			pos = payload + length + 4 // CRC
			candidate = string(header[4:]) == "eXIf"
		case "image/webp":
			length = int64(binary.LittleEndian.Uint32(header[4:]))
			payload = pos + 8
			pos = payload + length + length%2
			candidate = string(header[:4]) == "EXIF"
		}
		if !candidate {
			continue
		}
		data, err := read(payload, min(length, maxEXIF))
		if err != nil {
			return time.Time{}, err
		}
		if mime == "image/jpeg" && !bytes.HasPrefix(data, []byte("Exif\x00\x00")) {
			continue
		}
		return tiffDate(bytes.TrimPrefix(data, []byte("Exif\x00\x00"))), nil
	}
	return time.Time{}, nil
}

func tiffDate(data []byte) time.Time {
	if len(data) < 8 {
		return time.Time{}
	}
	var order binary.ByteOrder
	switch string(data[:4]) {
	case "II\x2a\x00":
		order = binary.LittleEndian
	case "MM\x00\x2a":
		order = binary.BigEndian
	default:
		return time.Time{}
	}
	// Все смещения TIFF относительны началу этого блока. Обходим только
	// основную директорию и один ExifIFD, не следуем произвольным ссылкам.
	tags := map[uint16]string{}
	var exif uint32
	readIFD := func(offset uint32) {
		if offset < 8 || offset > uint32(len(data)-2) {
			return
		}
		dir := data[offset:]
		count := int(order.Uint16(dir))
		if count > (len(dir)-2)/12 {
			return
		}
		for i := 0; i < count; i++ {
			entry := dir[2+i*12:]
			tag, kind := order.Uint16(entry), order.Uint16(entry[2:])
			n, at := order.Uint32(entry[4:]), order.Uint32(entry[8:])
			switch tag {
			case 0x8769:
				if kind == 4 && n == 1 {
					exif = at
				}
			case 0x9003, 0x9004, 0x0132, 0x9010, 0x9011, 0x9012:
				if kind == 2 && n > 4 && n <= 32 && uint64(at)+uint64(n) <= uint64(len(data)) {
					tags[tag] = strings.Trim(string(data[at:at+n]), " \x00")
				}
			}
		}
	}
	readIFD(order.Uint32(data[4:8]))
	readIFD(exif)
	for _, pair := range [][2]uint16{{0x9003, 0x9011}, {0x9004, 0x9012}, {0x0132, 0x9010}} {
		const layout = "2006:01:02 15:04:05"
		date, zone := tags[pair[0]], tags[pair[1]]
		if date == "" {
			continue
		}
		stamp, err := time.Parse(layout+"-07:00", date+zone)
		if err != nil {
			// Старые камеры часто не записывают часовой пояс. Используем UTC.
			stamp, err = time.Parse(layout, date)
		}
		if err == nil && stamp.UTC().Year() > 0 && stamp.UTC().Year() <= 9999 {
			return stamp.UTC()
		}
	}
	return time.Time{}
}
