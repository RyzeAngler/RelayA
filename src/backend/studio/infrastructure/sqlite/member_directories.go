package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var safeMemberDir = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ReserveMemberDirectory is used inside the same transaction that creates a
// membership (or upgrades its metadata). Deleted members retain their names.
func ReserveMemberDirectory(ctx context.Context, tx *sql.Tx, room, member, kind string) error {
	base := strings.ToLower(kind)
	if !safeMemberDir.MatchString(base) || !filepath.IsLocal(base) {
		base = "agent"
	}
	switch base {
	case "antigravity":
		base = "agy"
	case "deepseek-harness":
		base = "dsh"
	}
	for suffix := 1; ; suffix++ {
		name := base
		if suffix > 1 {
			name = fmt.Sprintf("%s-%d", base, suffix)
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO studio_member_directories(room_id,member_id,directory) VALUES(?,?,?) ON CONFLICT(room_id,directory) DO NOTHING", room, member, name)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 1 {
			return err
		}
	}
}

func backfillMemberDirectories(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT room_id,id,agent_type FROM room_agents ORDER BY room_id,display_order,id")
	if err != nil {
		return err
	}
	var members [][3]string
	for rows.Next() {
		var row [3]string
		if err = rows.Scan(&row[0], &row[1], &row[2]); err != nil {
			return errors.Join(err, rows.Close())
		}
		members = append(members, row)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, row := range members {
		if err = ReserveMemberDirectory(ctx, tx, row[0], row[1], row[2]); err != nil {
			return err
		}
	}
	return nil
}
