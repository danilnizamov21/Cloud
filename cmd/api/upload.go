package main

import (
	"bufio"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"uuid"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/media"
	"cloud/internal/storage"
)

type uploadHandler struct {
	store storage.Store
	repo  db.Repository
	limit int64
}

type uploadResponse struct {
	ID           uuid.UUID `json:"id"`
	OriginalName string    `json:"original_name"`
	ContentType  string    `json:"content_type"`
	Size         int64     `json:"size"`
	TakenAt      time.Time `json:"taken_at"`
	CreatedAt    time.Time `json:"created_at"`
}

func clientDate(value string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		ms, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return time.Time{}
		}
		t = time.UnixMilli(ms)
	}
	t = t.UTC()
	if t.Year() < 1 || t.Year() > 9999 {
		return time.Time{}
	}
	return t
}

// multipart-заголовки и folder_id не уменьшают лимит размера самого файла.
const multipartOverhead = 1 << 20

func (h uploadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	maxBody := h.limit + multipartOverhead
	if r.ContentLength > maxBody {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected multipart/form-data", http.StatusBadRequest)
		return
	}

	id := uuid.NewV4()
	item := db.MediaItem{ID: id.String(), StorageKey: id.String(), OwnerID: auth.CurrentUser(r.Context()).ID, Visibility: db.VisibilityAll}
	saved := false
	defer func() {
		// folder_id и ошибки multipart могут прийти после файла.
		if saved {
			if err := h.store.Remove(id); err != nil {
				log.Printf("rollback upload %s: %v", id, err)
			}
		}
	}()

	fields := make(map[string]string)
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			multipartError(w, err)
			return
		}
		field := part.FormName()
		switch field {
		case "folder_id", "client_created_at", "lastModified":
			if _, seen := fields[field]; seen || part.FileName() != "" {
				http.Error(w, "invalid "+field, http.StatusBadRequest)
				return
			}
			value, err := io.ReadAll(io.LimitReader(part, 257))
			if err != nil {
				multipartError(w, err)
				return
			}
			if len(value) > 256 {
				http.Error(w, "invalid "+field, http.StatusBadRequest)
				return
			}
			text := strings.TrimSpace(string(value))
			fields[field] = text
			if field == "folder_id" && text != "" {
				item.FolderID = &text
			}
		case "file":
			if saved {
				http.Error(w, "expected one file", http.StatusBadRequest)
				return
			}
			saved = h.saveFile(w, r, part, id, &item)
			if !saved {
				return
			}
			if item.SizeBytes > h.limit {
				http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
				return
			}
		default:
			http.Error(w, "unexpected multipart field", http.StatusBadRequest)
			return
		}
	}
	if !saved {
		http.Error(w, "missing file", http.StatusBadRequest)
		return
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		multipartError(w, err)
		return
	}
	item.CreatedAt = time.Now().UTC()
	var taken time.Time
	if item.MediaType == "image" {
		file, err := h.store.Open(id)
		if err != nil {
			uploadFailure(w, err)
			return
		}
		taken, err = media.EXIFDate(file, item.SizeBytes, item.MimeType)
		if err := errors.Join(err, file.Close()); err != nil {
			uploadFailure(w, err)
			return
		}
	}
	if taken.IsZero() {
		taken = clientDate(fields["client_created_at"])
	}
	if taken.IsZero() {
		taken = clientDate(fields["lastModified"])
	}
	if taken.IsZero() {
		taken = item.CreatedAt
	}
	item.TakenAt = &taken
	if err := h.repo.CreateUpload(r.Context(), item, item.MimeType); err != nil {
		resourceError(w, r, err)
		return
	}
	saved = false
	reply(w, http.StatusCreated, uploadResponse{
		ID: id, OriginalName: item.OriginalName, ContentType: item.MimeType, Size: item.SizeBytes,
		TakenAt: taken, CreatedAt: item.CreatedAt,
	})
}

// saveFile возвращает true, когда в хранилище создан объект, требующий
// отката при последующей ошибке. Peek не забирает префикс из потока.
func (h uploadHandler) saveFile(w http.ResponseWriter, r *http.Request, part *multipart.Part, id uuid.UUID, item *db.MediaItem) bool {
	name := path.Base(strings.ReplaceAll(part.FileName(), `\`, "/"))
	if name == "." || name == ".." || name == "/" {
		http.Error(w, "invalid file name", http.StatusBadRequest)
		return false
	}
	file := bufio.NewReader(part)
	prefix, err := file.Peek(int(min(h.limit+1, 4096)))
	if err != nil && err != io.EOF {
		multipartError(w, err)
		return false
	}
	if len(prefix) == 0 {
		http.Error(w, "empty file", http.StatusBadRequest)
		return false
	}
	if int64(len(prefix)) > h.limit {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return false
	}
	item.OriginalName = name
	item.MimeType = media.DetectType(prefix, name)
	if item.FolderID != nil {
		if err := h.repo.CheckUpload(r.Context(), *item.FolderID, item.OwnerID, item.MimeType); err != nil {
			resourceError(w, r, err)
			return false
		}
	}
	if item.MimeType == "" {
		resourceError(w, r, db.ErrUnsupportedMedia)
		return false
	}
	item.MediaType, _, _ = strings.Cut(item.MimeType, "/")
	stream := &io.LimitedReader{R: file, N: h.limit + 1}
	if err := h.store.Save(id, stream); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || tooLarge(err) {
			multipartError(w, err)
		} else {
			uploadFailure(w, err)
		}
		return false
	}
	item.SizeBytes = h.limit + 1 - stream.N
	return true
}

func tooLarge(err error) bool {
	_, limitExceeded := errors.AsType[*http.MaxBytesError](err)
	return limitExceeded || errors.Is(err, multipart.ErrMessageTooLarge)
}

func multipartError(w http.ResponseWriter, err error) {
	if tooLarge(err) {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "invalid multipart/form-data", http.StatusBadRequest)
}

func uploadFailure(w http.ResponseWriter, err error) {
	log.Printf("upload: %v", err)
	http.Error(w, "failed to save file", http.StatusInternalServerError)
}
