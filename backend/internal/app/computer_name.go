package app

import (
	"context"
	"sort"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// computerNameStore is where the accounts' computer name settings are read:
// the account store, or the metadata store when it holds the accounts.
func (s *Service) computerNameStore() outbound.ComputerNameStore {
	if store, ok := s.repositories.(outbound.ComputerNameStore); ok {
		return store
	}
	if store, ok := s.meta.(outbound.ComputerNameStore); ok {
		return store
	}
	return nil
}

// computerNames says how reader is told of the computers of accounts. Without
// a store no account is known: no other reader is told a computer, not even
// hidden.
func (s *Service) computerNames(ctx context.Context, reader string, accounts map[string]struct{}) (domain.ComputerNames, error) {
	names := domain.ComputerNames{Reader: reader, Settings: map[string]domain.ComputerNameSetting{}}
	store := s.computerNameStore()
	if store == nil || len(accounts) == 0 {
		return names, nil
	}
	list := make([]string, 0, len(accounts))
	for account := range accounts {
		list = append(list, account)
	}
	sort.Strings(list)
	settings, err := store.ComputerNameSettings(ctx, list)
	if err != nil {
		return domain.ComputerNames{}, err
	}
	names.Settings = settings
	return names, nil
}

// numberComputer gives the account's computer named machine its number the
// first time the account uploads from it (domain.ComputerNameSetting), so
// that a reader who is not told its name can still tell it apart by a number
// that never changes.
func (s *Service) numberComputer(ctx context.Context, account, machine string) error {
	store := s.computerNameStore()
	if store == nil || machine == "" {
		return nil
	}
	settings, err := store.ComputerNameSettings(ctx, []string{account})
	if err != nil {
		return err
	}
	setting, known := settings[account]
	digest := domain.ComputerDigest(setting.Key, machine)
	if !known || digest == "" || setting.Numbers[digest] >= 1 {
		return nil
	}
	return store.NumberComputer(ctx, account, digest)
}

// computerShown is what a reader who is not its uploader is told of the
// computer a session was worked on: the label in place of the machine label,
// and whether the computer's name where each part was worked is told too.
func (r anchoredReader) computerShown(ctx context.Context, session domain.AnchoredSession) (string, bool, error) {
	if r.computers == nil {
		return "", false, nil
	}
	if err := r.computers.load(ctx, map[string]struct{}{session.Uploader: {}}); err != nil {
		return "", false, err
	}
	return r.computers.names.Label(session.Uploader, session.Body.Machine), r.computers.names.Shows(session.Uploader), nil
}

// anchoredComputers holds, for one reader, the computer name settings of the
// uploaders it has read, each read once.
type anchoredComputers struct {
	service *Service
	names   domain.ComputerNames
	asked   map[string]struct{}
}

// load reads the settings of the accounts not read yet, in one read.
func (c *anchoredComputers) load(ctx context.Context, accounts map[string]struct{}) error {
	missing := map[string]struct{}{}
	for account := range accounts {
		if _, asked := c.asked[account]; !asked && !c.names.Own(account) {
			missing[account] = struct{}{}
			c.asked[account] = struct{}{}
		}
	}
	if len(missing) == 0 || c.service == nil {
		return nil
	}
	got, err := c.service.computerNames(ctx, c.names.Reader, missing)
	if err != nil {
		for account := range missing {
			delete(c.asked, account)
		}
		return err
	}
	for account, setting := range got.Settings {
		c.names.Settings[account] = setting
	}
	return nil
}
