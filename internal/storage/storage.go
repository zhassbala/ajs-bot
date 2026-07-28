package storage

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// Store manages local CV PDF files under DataDir/cvs/{userID}/{cvID}.pdf
type Store struct {
	DataDir string
}

func New(dataDir string) *Store {
	return &Store{DataDir: dataDir}
}

func (s *Store) AbsolutePath(rel string) string {
	return filepath.Join(s.DataDir, rel)
}

// RelativePath returns the path stored in the DB (relative to DataDir).
func RelativePath(userID, cvID uuid.UUID) string {
	return filepath.ToSlash(filepath.Join("cvs", userID.String(), cvID.String()+".pdf"))
}

func (s *Store) EnsureDir(userID uuid.UUID) error {
	dir := filepath.Join(s.DataDir, "cvs", userID.String())
	return os.MkdirAll(dir, 0o755)
}

// SavePDF writes PDF bytes to the canonical path and returns the relative path.
func (s *Store) SavePDF(userID, cvID uuid.UUID, r io.Reader) (string, error) {
	if err := s.EnsureDir(userID); err != nil {
		return "", err
	}
	rel := RelativePath(userID, cvID)
	abs := s.AbsolutePath(rel)

	f, err := os.Create(abs)
	if err != nil {
		return "", fmt.Errorf("create file: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, r); err != nil {
		_ = os.Remove(abs)
		return "", fmt.Errorf("write file: %w", err)
	}
	return rel, nil
}

func (s *Store) Delete(rel string) error {
	if rel == "" {
		return nil
	}
	abs := s.AbsolutePath(rel)
	err := os.Remove(abs)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Store) Exists(rel string) bool {
	_, err := os.Stat(s.AbsolutePath(rel))
	return err == nil
}
