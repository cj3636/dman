package storage

import (
	"bytes"
	"fmt"
	"io"
	"os"
)

type mirroredBackend struct {
	primary Backend
	mirror  Backend
}

func NewMirroredBackend(primary, mirror Backend) Backend {
	return &mirroredBackend{primary: primary, mirror: mirror}
}

func (m *mirroredBackend) BackendName() string { return "flatfile-with-mariadb-backup" }

func (m *mirroredBackend) Save(user, rel string, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := m.primary.Save(user, rel, bytes.NewReader(data)); err != nil {
		return err
	}
	if err := m.mirror.Save(user, rel, bytes.NewReader(data)); err != nil {
		return fmt.Errorf("primary saved but MariaDB backup write failed: %w", err)
	}
	return nil
}

func (m *mirroredBackend) Open(user, rel string) (*os.File, error) {
	return m.primary.Open(user, rel)
}

func (m *mirroredBackend) List() ([]string, error) {
	return m.primary.List()
}

func (m *mirroredBackend) Delete(user, rel string) error {
	if err := m.primary.Delete(user, rel); err != nil {
		return err
	}
	if err := m.mirror.Delete(user, rel); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("primary deleted but MariaDB backup delete failed: %w", err)
	}
	return nil
}

func (m *mirroredBackend) Mirror() Backend { return m.mirror }
