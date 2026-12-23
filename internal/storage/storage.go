package storage

import (
	"io"
	"uuid"
)

// Store сохраняет содержимое нового объекта по UUID без перезаписи.
type Store interface {
	Save(id uuid.UUID, src io.Reader) error
	Open(id uuid.UUID) (io.ReadSeekCloser, error)
	// Remove удаляет объект при откате загрузки или окончательной очистке корзины.
	Remove(id uuid.UUID) error
}
