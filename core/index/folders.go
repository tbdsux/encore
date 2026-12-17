package index

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
)

// Folders returns the music folders added in the app (not the ones a host is started with), by
// path.
func Folders(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT path FROM folders ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// AddFolder adds a music folder by its absolute path; false when it is one already.
func AddFolder(ctx context.Context, db *sql.DB, path string) (bool, error) {
	res, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO folders (path) VALUES (?)`, path)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RemoveFolder removes a music folder and the songs indexed under it; false when it is not one.
func RemoveFolder(ctx context.Context, db *sql.DB, path string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE path = ?`, path)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	lo, hi := under(path)
	if _, err := tx.ExecContext(ctx, `DELETE FROM songs_fts WHERE id IN (SELECT id FROM songs WHERE path > ? AND path < ?)`, lo, hi); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM songs WHERE path > ? AND path < ?`, lo, hi); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// CountSongsUnder returns how many songs are indexed under the folder dir.
func CountSongsUnder(ctx context.Context, db *sql.DB, dir string) (int, error) {
	lo, hi := under(dir)
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM songs WHERE path > ? AND path < ?`, lo, hi).Scan(&n)
	return n, err
}

// SongIDsUnder returns the ids of the songs indexed under the folder dir.
func SongIDsUnder(ctx context.Context, db *sql.DB, dir string) (map[string]bool, error) {
	lo, hi := under(dir)
	rows, err := db.QueryContext(ctx, `SELECT id FROM songs WHERE path > ? AND path < ?`, lo, hi)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// DeleteSongsOutside removes every song indexed under none of the folders dirs, such as the songs
// of a folder a host is no longer started with.
func DeleteSongsOutside(ctx context.Context, db *sql.DB, dirs []string) error {
	stamps, err := SongStamps(ctx, db)
	if err != nil {
		return err
	}
	for path, s := range stamps {
		if !UnderAny(path, dirs) {
			if err := DeleteSong(ctx, db, s.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// UnderAny reports whether path is inside one of the folders dirs.
func UnderAny(path string, dirs []string) bool {
	for _, d := range dirs {
		if lo, hi := under(d); path > lo && path < hi {
			return true
		}
	}
	return false
}

// under returns the bounds the paths inside the folder dir sort between: dir and its separator,
// and dir and the character after the separator.
func under(dir string) (lo, hi string) {
	lo = dir
	if !strings.HasSuffix(lo, string(filepath.Separator)) {
		lo += string(filepath.Separator)
	}
	return lo, lo[:len(lo)-1] + string(filepath.Separator+1)
}
