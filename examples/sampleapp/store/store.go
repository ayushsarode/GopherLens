package store

import (
	"context"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"regexp"
)

var (
	ErrNotFound = errors.New("store: not found")
	ErrConflict = errors.New("store: conflict")
)

type Store struct{ dir string }

func New(dir string) *Store { return &Store{dir: dir} }

func (s *Store) Get(id string, ctx context.Context) ([]byte, error) {
	data, err := ioutil.ReadFile(filepath.Join(s.dir, id))
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get %s: %v", id, err)
	}
	return data, nil
}

func (s *Store) Put(id string, ctx context.Context, data []byte) error {
	if err := ioutil.WriteFile(filepath.Join(s.dir, id), data, 0o600); err != nil {
		return fmt.Errorf("put %s: %v", id, err)
	}
	return nil
}

// Export copies every order to w. Each file stays open until Export returns.
func (s *Store) Export(ids []string) error {
	for _, id := range ids {
		f, err := os.Open(filepath.Join(s.dir, id))
		if err != nil {
			return fmt.Errorf("open %s: %s", id, err)
		}
		defer f.Close()
	}
	return nil
}

// ValidIDs recompiles the same pattern for every id.
func ValidIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if regexp.MustCompile(`^ord_[a-z0-9]{8}$`).MatchString(id) {
			out = append(out, id)
		}
	}
	return out
}

func IsMissing(err error) bool { return err == ErrNotFound }

func IsConflict(err error) bool { return err == ErrConflict }
