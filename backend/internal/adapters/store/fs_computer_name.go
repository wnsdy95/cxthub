package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.ComputerNameStore = (*FSStore)(nil)

func (s *FSStore) computerKeysDir() string { return filepath.Join(s.dataDir, "computer-keys") }

// ComputerNameSettings reads each known user's computer name setting, and the
// user's key, which is made the first time it is needed and kept in a file of
// its own, outside the user's record.
func (s *FSStore) ComputerNameSettings(ctx context.Context, accounts []string) (map[string]domain.ComputerNameSetting, error) {
	settings := make(map[string]domain.ComputerNameSetting, len(accounts))
	for _, account := range accounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		user, err := s.GetUser(ctx, account)
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrValidation) {
			continue
		}
		if err != nil {
			return nil, err
		}
		key, err := s.computerKey(account)
		if err != nil {
			return nil, err
		}
		numbers, err := s.computerNumbers(account)
		if err != nil {
			return nil, err
		}
		settings[account] = domain.ComputerNameSetting{Shown: user.ComputerNameShown(), Key: key, Numbers: numbers}
	}
	return settings, nil
}

// computerKey returns the user's key, made once: of two readers that make it
// at the same time, the first one written is kept.
func (s *FSStore) computerKey(account string) ([]byte, error) {
	path := filepath.Join(s.computerKeysDir(), opaqueName(account)+".key")
	if key, err := os.ReadFile(path); err == nil && len(key) == 16 {
		return key, nil
	}
	if err := os.MkdirAll(s.computerKeysDir(), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		stored, err := os.ReadFile(path)
		if err == nil && len(stored) != 16 {
			err = domain.ErrIntegrity
		}
		return stored, err
	}
	if err != nil {
		return nil, err
	}
	if _, err := file.Write(key); err != nil {
		file.Close()
		return nil, err
	}
	return key, file.Close()
}

// fsComputerNumberLock orders the writers of the files of computer numbers.
var fsComputerNumberLock sync.Mutex

func (s *FSStore) computerNumbersPath(account string) string {
	return filepath.Join(s.computerKeysDir(), opaqueName(account)+".numbers.json")
}

// computerNumbers reads the numbers of the user's computers, by digest.
func (s *FSStore) computerNumbers(account string) (map[string]int, error) {
	raw, err := os.ReadFile(s.computerNumbersPath(account))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, err
	}
	numbers := map[string]int{}
	if err := json.Unmarshal(raw, &numbers); err != nil {
		return nil, err
	}
	return numbers, nil
}

// NumberComputer gives the user's computer the next number, unless it has one.
func (s *FSStore) NumberComputer(ctx context.Context, account, digest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := s.GetUser(ctx, account); errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrValidation) {
		return nil
	} else if err != nil {
		return err
	}
	fsComputerNumberLock.Lock()
	defer fsComputerNumberLock.Unlock()
	numbers, err := s.computerNumbers(account)
	if err != nil {
		return err
	}
	if _, numbered := numbers[digest]; numbered {
		return nil
	}
	numbers[digest] = len(numbers) + 1
	raw, err := json.Marshal(numbers)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.computerKeysDir(), 0o700); err != nil {
		return err
	}
	path := s.computerNumbersPath(account)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
