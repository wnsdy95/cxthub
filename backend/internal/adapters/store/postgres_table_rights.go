//go:build postgres

package store

import (
	"context"
	"errors"
)

type tableRight struct{ table, privilege string }

// everyTableRight is the right to read, insert, update and delete on each of
// the tables.
func everyTableRight(tables ...string) []tableRight {
	var rights []tableRight
	for _, table := range tables {
		for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			rights = append(rights, tableRight{table, privilege})
		}
	}
	return rights
}

// tableRightsMissing names the rights the account of this connection does not
// hold, in the order given; it holds none on a table that does not exist.
// schema is "public." or, to look along the account's search path, empty.
func (s *PostgresStore) tableRightsMissing(ctx context.Context, schema string, rights []tableRight) ([]string, error) {
	var missing []string
	for _, right := range rights {
		var held bool
		err := s.db(ctx).QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, schema+right.table, right.privilege).Scan(&held)
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "42P01" {
			held, err = false, nil
		}
		if err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, right.privilege+" on "+right.table)
		}
	}
	return missing, nil
}
