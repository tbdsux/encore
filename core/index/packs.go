package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// packFile is a song pack as ksong reads it (`ksong get --pack FILE`): the file the app's pack
// Export wrote, and the shape of ksong's curated packs.
type packFile struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Songs       []packSong `json:"songs"`
}

type packSong struct {
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Year     int      `json:"year,omitempty"`
	Genres   []string `json:"genres"`
	Language string   `json:"language,omitempty"`
	Duet     bool     `json:"duet"`
}

// exportPacks saves the packs the user made in the app, and the songs they added (My songs), as
// pack files in dir/packs, before migration 9 drops the catalog they lived in. Packs with no
// songs are left out: ksong reads none.
func exportPacks(ctx context.Context, tx *sql.Tx, dir string) error {
	packs := [][2]string{{"mine", "My songs"}} // id, title
	rows, err := tx.QueryContext(ctx, `SELECT id, title FROM user_packs ORDER BY title COLLATE NOCASE`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			_ = rows.Close()
			return err
		}
		packs = append(packs, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, p := range packs {
		file, err := packSongs(ctx, tx, p[0], p[1])
		if err != nil {
			return err
		}
		if len(file.Songs) == 0 {
			continue
		}
		path, err := writePackFile(filepath.Join(dir, "packs"), file)
		if err != nil {
			return err
		}
		slog.Info("index: saved a pack you made as a file for ksong", "pack", p[1], "path", path)
	}
	return nil
}

// packSongs reads one pack's songs from the catalog, by artist and title.
func packSongs(ctx context.Context, tx *sql.Tx, id, title string) (packFile, error) {
	file := packFile{ID: packSlug(title), Title: title, Songs: []packSong{}}
	rows, err := tx.QueryContext(ctx, `SELECT title, artist, entry FROM catalog
		WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?)
		ORDER BY artist COLLATE NOCASE, title COLLATE NOCASE`, id)
	if err != nil {
		return file, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s packSong
		var entry string
		if err := rows.Scan(&s.Title, &s.Artist, &entry); err != nil {
			return file, err
		}
		_ = json.Unmarshal([]byte(entry), &s) // year, genres, language, duet; a damaged entry keeps the title and artist
		if s.Genres == nil {
			s.Genres = []string{}
		}
		file.Songs = append(file.Songs, s)
	}
	return file, rows.Err()
}

// writePackFile writes file into dir as <id>.json, or <id>-2.json and so on when that is taken,
// and returns its path.
func writePackFile(dir string, file packFile) (string, error) {
	b, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := file.ID
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		path := filepath.Join(dir, name+".json")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // the user's own pack, to read and share
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(append(b, '\n'))
		return path, errors.Join(err, f.Close())
	}
}

// packSlug is a pack title as a file name: lower-case letters and digits, words joined by "-".
func packSlug(title string) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return "pack"
	}
	return strings.Join(words, "-")
}
