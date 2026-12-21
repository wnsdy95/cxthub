//go:build postgres

package store

import (
	"context"
	"encoding/json"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.ComputerNameStore = (*PostgresStore)(nil)

// ComputerNameSettings reads users.show_computer_name, users.computer_key and
// users.computer_numbers (0205) of the accounts. The key is a random UUID each
// user was given; it never leaves the server.
func (s *PostgresStore) ComputerNameSettings(ctx context.Context, accounts []string) (map[string]domain.ComputerNameSetting, error) {
	settings := make(map[string]domain.ComputerNameSetting, len(accounts))
	if len(accounts) == 0 {
		return settings, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT id, show_computer_name, uuid_send(computer_key), computer_numbers FROM users WHERE id = ANY($1)`, accounts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var setting domain.ComputerNameSetting
		var numbers []byte
		if err := rows.Scan(&id, &setting.Shown, &setting.Key, &numbers); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(numbers, &setting.Numbers); err != nil {
			return nil, err
		}
		settings[id] = setting
	}
	return settings, rows.Err()
}

// NumberComputer adds the digest to users.computer_numbers with the next
// number. The row lock of the update orders two writers: the second one sees
// the first one's number and gives the next, or none when it is the same
// computer.
func (s *PostgresStore) NumberComputer(ctx context.Context, account, digest string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE users
SET computer_numbers = computer_numbers || jsonb_build_object($2::text, (SELECT count(*) + 1 FROM jsonb_object_keys(computer_numbers)))
WHERE id = $1 AND NOT computer_numbers ? $2`, account, digest)
	return err
}
