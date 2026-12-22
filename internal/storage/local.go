package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"uuid"
)

type Local struct {
	dir string
}

func NewLocal(dir string) (*Local, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Local{dir: dir}, nil
}

func (s *Local) Save(id uuid.UUID, src io.Reader) error {
	path := filepath.Join(s.dir, id.String())
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, src)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func (s *Local) Remove(id uuid.UUID) error {
	return os.Remove(filepath.Join(s.dir, id.String()))
}

func (s *Local) Open(id uuid.UUID) (io.ReadSeekCloser, error) {
	return os.Open(filepath.Join(s.dir, id.String()))
}
