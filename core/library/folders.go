package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/encore-karaoke/encore/core/index"
)

// Folders are the music folders the library scans: the ones added in the app, kept in the index,
// and the pinned ones the host was started with (encore-server's -library-dir), which the app
// cannot remove.
type Folders struct {
	db     *sql.DB
	pinned []string
	wake   chan struct{} // a folder was added or removed: Watch scans now
}

// Folder is one music folder (openapi.yaml#/components/schemas/MusicFolder).
type Folder struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Pinned    bool   `json:"pinned"`
	Connected bool   `json:"connected"` // Reachable: false for an unplugged drive
	Songs     int    `json:"songs"`
}

var (
	// ErrNoFolder means no music folder has the id.
	ErrNoFolder = errors.New("library: no such music folder")
	// ErrFolderPinned means the folder is one the host was started with.
	ErrFolderPinned = errors.New("library: this folder is set when Encore starts, so it can't be removed here")
)

// FolderError is why a folder cannot be added, in a sentence for the user.
type FolderError string

func (e FolderError) Error() string { return string(e) }

// NewFolders returns the music folders of the index db, with pinned besides them.
func NewFolders(db *sql.DB, pinned []string) *Folders {
	f := &Folders{db: db, wake: make(chan struct{}, 1)}
	for _, p := range pinned {
		if p = folderPath(p); p != "" && !slices.Contains(f.pinned, p) {
			f.pinned = append(f.pinned, p)
		}
	}
	return f
}

// folderPath is p as the library keeps folders: absolute and clean, through its symlinks when it
// is there to resolve (macOS's /tmp is /private/tmp); "" when it cannot be made absolute.
func folderPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

// Paths returns every folder to scan, pinned ones first.
func (f *Folders) Paths(ctx context.Context) ([]string, error) {
	added, err := index.Folders(ctx, f.db)
	if err != nil {
		return nil, err
	}
	paths := slices.Clone(f.pinned)
	for _, p := range added {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// List returns every folder with whether it is connected and how many songs it holds.
func (f *Folders) List(ctx context.Context) ([]Folder, error) {
	paths, err := f.Paths(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]Folder, 0, len(paths))
	for _, p := range paths {
		n, err := index.CountSongsUnder(ctx, f.db, p)
		if err != nil {
			return nil, err
		}
		list = append(list, Folder{ID: folderID(p), Path: p, Pinned: slices.Contains(f.pinned, p), Connected: Reachable(ctx, f.db, p), Songs: n})
	}
	return list, nil
}

// Unreachable returns the folders that are not connected now, such as an unplugged drive: their
// songs stay in the library but cannot play.
func (f *Folders) Unreachable(ctx context.Context) ([]string, error) {
	paths, err := f.Paths(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(paths, func(p string) bool { return Reachable(ctx, f.db, p) }), nil
}

// Add adds the folder at path, which must be an absolute path to a folder that is not inside a
// folder of the library and holds none, and asks Watch to scan it now. Its error is a FolderError
// when the folder cannot be added.
func (f *Folders) Add(ctx context.Context, path string) (Folder, error) {
	if !filepath.IsAbs(path) {
		return Folder{}, FolderError("Use the folder's full path.")
	}
	path = folderPath(path)
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Folder{}, FolderError(fmt.Sprintf("There is no folder at %s.", path))
	case err != nil:
		return Folder{}, FolderError(fmt.Sprintf("Encore can't open %s: %v.", path, err))
	case !info.IsDir():
		return Folder{}, FolderError(fmt.Sprintf("%s is a file, not a folder.", path))
	case filepath.Dir(path) == path:
		return Folder{}, FolderError("Pick a folder rather than a whole disk.")
	}
	paths, err := f.Paths(ctx)
	if err != nil {
		return Folder{}, err
	}
	for _, p := range paths {
		switch {
		case p == path:
			return Folder{}, FolderError(fmt.Sprintf("Encore already scans %s.", path))
		case index.UnderAny(path, []string{p}):
			return Folder{}, FolderError(fmt.Sprintf("%s is inside %s, which Encore already scans.", path, p))
		case index.UnderAny(p, []string{path}):
			return Folder{}, FolderError(fmt.Sprintf("%s, which Encore already scans, is inside it: remove that folder first.", p))
		}
	}
	if _, err := index.AddFolder(ctx, f.db, path); err != nil {
		return Folder{}, err
	}
	f.Rescan()
	return Folder{ID: folderID(path), Path: path, Connected: true}, nil
}

// Remove takes the folder with id out of the library, with its songs; its files stay as they are.
func (f *Folders) Remove(ctx context.Context, id string) error {
	paths, err := f.Paths(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(paths, func(p string) bool { return folderID(p) == id })
	switch {
	case i < 0:
		return ErrNoFolder
	case slices.Contains(f.pinned, paths[i]):
		return ErrFolderPinned
	}
	if _, err := index.RemoveFolder(ctx, f.db, paths[i]); err != nil {
		return err
	}
	f.Rescan()
	return nil
}

// Rescan asks Watch to scan every folder now, rather than at its next round.
func (f *Folders) Rescan() {
	select {
	case f.wake <- struct{}{}:
	default: // one is pending already
	}
}

// folderID names a folder in URLs without its path.
func folderID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8])
}

// Place is a folder to start browsing from, or one inside the folder being browsed.
type Place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Listing is a folder's subfolders, for picking a music folder on the machine Encore runs on
// (openapi.yaml#/components/schemas/FolderListing).
type Listing struct {
	Path    string  `json:"path"` // "" for the places to start from
	Parent  string  `json:"parent,omitempty"`
	Folders []Place `json:"folders"`
}

// Browse lists the folders inside path, by name, leaving out hidden ones; with path "" it lists
// the places to start from: the home folder, the drives, and the whole computer.
func Browse(path string) (Listing, error) {
	if path == "" {
		return Listing{Folders: places()}, nil
	}
	if !filepath.IsAbs(path) {
		return Listing{}, FolderError("Use the folder's full path.")
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return Listing{}, FolderError(fmt.Sprintf("Encore can't open %s.", path))
	}
	l := Listing{Path: path, Folders: []Place{}}
	if parent := filepath.Dir(path); parent != path {
		l.Parent = parent
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(path, e.Name())
		if info, err := os.Stat(full); err == nil && info.IsDir() { // through symlinks, as Add takes them
			l.Folders = append(l.Folders, Place{Name: e.Name(), Path: full})
		}
	}
	slices.SortFunc(l.Folders, func(a, b Place) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return l, nil
}

// places are where browsing starts: the home folder, then each drive where the system mounts
// them, then the root of the computer.
func places() []Place {
	var list []Place
	if home, err := os.UserHomeDir(); err == nil {
		list = append(list, Place{Name: "Home", Path: home})
	}
	var mounts []string
	switch runtime.GOOS {
	case "darwin":
		mounts = []string{"/Volumes"}
	case "windows":
		for d := 'A'; d <= 'Z'; d++ {
			root := string(d) + `:\`
			if _, err := os.Stat(root); err == nil {
				list = append(list, Place{Name: root, Path: root})
			}
		}
		return list
	default:
		mounts = []string{"/media", "/mnt", "/run/media"}
		if u := os.Getenv("USER"); u != "" { // udisks mounts drives under the user's name
			mounts = append([]string{filepath.Join("/media", u), filepath.Join("/run/media", u)}, mounts...)
		}
	}
	seen := map[string]bool{}
	for _, m := range mounts {
		entries, err := os.ReadDir(m)
		if err != nil {
			continue
		}
		for _, e := range entries {
			full := filepath.Join(m, e.Name())
			if strings.HasPrefix(e.Name(), ".") || seen[full] || slices.Contains(mounts, full) {
				continue
			}
			if info, err := os.Stat(full); err == nil && info.IsDir() { //nolint:gosec // a mount point's entry, listed to pick from
				seen[full] = true
				list = append(list, Place{Name: e.Name(), Path: full})
			}
		}
	}
	return append(list, Place{Name: "Computer", Path: string(filepath.Separator)})
}

// logOverlaps warns about folders inside other folders of the library, which only a host's own
// settings can make (Add refuses them): their songs are scanned twice.
func logOverlaps(paths []string) {
	for _, p := range paths {
		for _, q := range paths {
			if p != q && index.UnderAny(p, []string{q}) {
				slog.Warn("library: a music folder is inside another one; remove one of them", "folder", p, "inside", q)
			}
		}
	}
}
