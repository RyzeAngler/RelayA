package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var safeMemberDir = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ReserveMemberDirectory is used inside the same transaction that creates a
// membership. Deleted members retain their names.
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
