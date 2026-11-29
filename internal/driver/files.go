package driver

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/internal/mimeinfo"
)

// The system's file and folder pickers and save dialog, which NSH has
// not: the user picks files of any type or folders, which reach the app
// as paths on disk, or chooses where a file the app made goes. The
// platform answers each with EventFiles.

// FilesRequest is a file pick as the platform carries it out.
type FilesRequest struct {
	// Limit is the most files the user picks: 1 for a single pick, at
	// most MaxPicked.
	Limit int
	// Title is the dialog's title or message where the target has one.
	Title string
	// Button is the dialog's accept button label where the target has one.
	Button string
	// TypesName names Types in the filter menu where the target has one.
	TypesName string
	// Start is the folder the dialog opens in when it exists.
	Start string
	// Types are the files offered: lower-case media types
	// (application/pdf), families (image/*) and extensions (.zip). None
	// offers every file.
	Types []string
}

// File is a file the user picked.
type File struct {
	// Name is its name as the user saw it.
	Name string
	// MIME is its media type, application/octet-stream when nothing says.
	MIME string
	Size int64
	// Modified is when it last changed, zero when the platform does not
	// say.
	Modified time.Time
	// Path is where it is on disk, "" on the web, where Opener reads it.
	Path string
	// Temporary says Path is a copy the platform made in the app's own
	// storage, as iOS and Android do, which the app deletes once it is
	// done with it; elsewhere Path is the user's file.
	Temporary bool
	// Opener opens a file that has no Path.
	Opener func() (io.ReadCloser, error)
}

// BlobFile, set by the web backend, is the file the page's blob: URL url (without its fragment) stands for, named name: the Blob a drop made it for, with its size, type and time, or else one read by fetching url.
var BlobFile func(url, name string) File

// Open opens the file for reading.
func (f File) Open() (io.ReadCloser, error) {
	if f.Opener != nil {
		return f.Opener()
	}
	return os.Open(f.Path)
}

// DirectoriesRequest is a folder pick as the platform carries it out.
type DirectoriesRequest struct {
	// Limit is the most folders the user picks: 1 for a single pick, at
	// most MaxPicked.
	Limit int
	// Title is the dialog's title or message where the target has one.
	Title string
	// Button is the dialog's accept button label where the target has one.
	Button string
	// Start is the folder the dialog opens in when it exists.
	Start string
	// Persist asks the platform to persist read access across app restarts
	// where supported, populating Directory.Token.
	Persist bool
}

// Directory is a folder the user picked, which reads what it holds as
// an fs.FS: names are slash-separated inside it, "." for itself.
type Directory struct {
	// Name is its name as the user saw it.
	Name string
	// Path is where it is on disk, "" on Android and the web, where FS
	// reads it.
	Path string
	// FS reads a folder that has no Path.
	FS fs.FS
	// Token is an opaque, serializable handle for reopening this folder
	// across app restarts with core.Scope.OpenDirectory and releasing the
	// grant with core.Scope.ReleaseDirectory. It is populated when
	// PickDirectories runs with Persist set on a platform that supports
	// persistent directory grants, and by OpenDirectory; it is empty
	// otherwise.
	Token string
}

// ErrNoMediaURI is returned by Directory.MediaURI when the directory cannot
// expose a direct read-only playback URI for core.Video (for example on the
// web or for an in-memory test FS).
var ErrNoMediaURI = errors.New("core: directory has no direct media URI")

// Open opens the file or folder at name inside d.
func (d Directory) Open(name string) (fs.File, error) { return d.fsys().Open(name) }

// ReadDir reads the folder at name inside d, sorted by name.
func (d Directory) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(d.fsys(), name) }

// Stat describes the file or folder at name inside d.
func (d Directory) Stat(name string) (fs.FileInfo, error) { return fs.Stat(d.fsys(), name) }

// MediaURI returns a read-only URI for the file at name inside d that
// core.Video can stream directly without copying it: a content:// document
// URI on Android, or a file:// URL on macOS, iOS, Windows and Linux.
// Returns ErrNoMediaURI when d cannot expose a direct playback URI.
//
// Like Open and Stat, name is slash-separated inside d. For pathless
// directories, call MediaURI off the engine's goroutine since resolving an
// uncached path may list folders through the platform.
func (d Directory) MediaURI(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", &fs.PathError{Op: "mediauri", Path: name, Err: fs.ErrInvalid}
	}
	if d.FS != nil {
		if ms, ok := d.FS.(interface{ MediaURI(string) (string, error) }); ok {
			return ms.MediaURI(name)
		}
		info, err := fs.Stat(d.FS, name)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", &fs.PathError{Op: "mediauri", Path: name, Err: errors.New("is a directory")}
		}
		return "", &fs.PathError{Op: "mediauri", Path: name, Err: ErrNoMediaURI}
	}
	if d.Path != "" {
		info, err := fs.Stat(os.DirFS(d.Path), name)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", &fs.PathError{Op: "mediauri", Path: name, Err: errors.New("is a directory")}
		}
		abs, err := filepath.Abs(filepath.Join(d.Path, filepath.FromSlash(name)))
		if err != nil {
			return "", &fs.PathError{Op: "mediauri", Path: name, Err: err}
		}
		return FilePathURL(abs), nil
	}
	return "", &fs.PathError{Op: "mediauri", Path: name, Err: fs.ErrNotExist}
}

func (d Directory) fsys() fs.FS {
	switch {
	case d.FS != nil:
		return d.FS
	case d.Path != "":
		return os.DirFS(d.Path)
	}
	return noFS{}
}

// noFS is a Directory with neither a path nor an FS, which holds nothing.
type noFS struct{}

func (noFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// NoDirectoryPicker is what a platform without a folder picker answers
// ItemPickDirectories with.
const NoDirectoryPicker = "this platform has no folder picker"

// NoDirectoryPersistence is what a platform without persistent folder grants
// answers ItemOpenDirectory and ItemReleaseDirectory with.
const NoDirectoryPersistence = "this platform does not persist directory access"

// SaveRequest is a save as the platform carries it out: the file the
// dialog suggests and what goes in it, the file at Path or else Data.
type SaveRequest struct {
	// Photo adds the image to the device's photo library instead of
	// asking where to save it (mobile.SavePhoto).
	Photo bool
	// Name is a file name without directories, never empty.
	Name string
	MIME string
	// Start is the absolute starting directory, or empty for the system's.
	Start string
	Path  string
	Data  []byte
	// Preflight asks the platform to report the destination before writing.
	Preflight bool
}

const (
	// SavePreflightTimeout bounds the time a platform holds a chosen
	// destination awaiting the app's answer.
	SavePreflightTimeout  = 5 * time.Second
	SavePreflightTimedOut = "the app did not approve the save before the deadline"
	NoSavePreflight       = "this platform cannot check a destination before saving"
)

// Open opens what r saves.
func (r SaveRequest) Open() (io.ReadCloser, error) {
	if r.Path != "" {
		return os.Open(r.Path)
	}
	return io.NopCloser(bytes.NewReader(r.Data)), nil
}

// SaveTo writes what r saves to path through a temporary file beside
// it, so a write that fails leaves path as it was.
func (r SaveRequest) SaveTo(path string) error {
	src, err := r.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, src)
	if err == nil {
		err = tmp.Chmod(0o644) // CreateTemp's file is the owner's alone
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// Stage returns a file named r.Name, in a new directory under dir, that
// holds what r saves, for platforms that save only files on disk under
// the name they show: a link to Path where the system allows one, else
// a copy. The caller removes the directory once the save ended.
func (r SaveRequest) Stage(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, "save")
	if err != nil {
		return "", err
	}
	path := filepath.Join(tmp, r.Name)
	if r.Path != "" && os.Link(r.Path, path) == nil {
		return path, nil
	}
	if err := r.SaveTo(path); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	return path, nil
}

// SharedFile is a file the app hands another app: one it opens in the
// app the system associates with it, or one of a share.
type SharedFile struct {
	// URI is an existing content URI the Android app has permission to hand
	// to another app. Other platforms do not take it.
	URI string
	// Path is where it is on disk, absolute once the core resolved it.
	Path string
	// Data holds the file's bytes for Share when it is not on disk, such as
	// on the web; Path takes precedence when set.
	Data []byte
	// Name is the file name the other app sees, Path's own unless the app
	// gave another; the core fills it in.
	Name string
	// MIME is its media type, which the core fills in from Name.
	MIME string
}

// ShareRequest is a share as the platform carries it out: files, text,
// or both, for the system's share sheet.
type ShareRequest struct {
	Files []SharedFile
	Text  string
	// From is the area the sheet points at where it shows as a popover,
	// as on macOS and iPads, in the root's points; zero for the root's
	// center.
	From Bounds
}

// Reasons a platform gives when a file service is unavailable.
const (
	NoFileOpener   = "this platform opens no files in other apps"
	NoShareSheet   = "this platform has no share sheet"
	NoFileRevealer = "this platform has no file manager"
	NoTrash        = "the volume has no trash"
	NoInstaller    = "core: update installer is unavailable"
)

// NoPackageInstaller answers a package install on a platform without one.
func NoPackageInstaller(id uint32) Event {
	return Event{Kind: EventFiles, Count: id, Text: NoInstaller}
}

// ShareStageAge is how long a file Stage made stays before a later stage
// in the same directory removes it: long enough for the app the user
// chose to read it.
const ShareStageAge = time.Hour

// Stage returns a path to f under its Name, for platforms that hand
// files on by path and show a file's own name: Path itself when its name
// is Name, else a link to it, or a copy of Path or Data where the system
// allows none, in a new directory under dir. Directories a stage made
// over ShareStageAge ago go first.
func (f SharedFile) Stage(dir string) (string, error) {
	name := f.Name
	if name == "" {
		if f.Path != "" {
			name = filepath.Base(f.Path)
		} else {
			name = "file"
		}
	}
	if f.Path != "" && filepath.Base(f.Path) == name {
		return f.Path, nil
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.IsDir() && time.Since(info.ModTime()) > ShareStageAge {
				os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
	return SaveRequest{Name: name, Path: f.Path, Data: f.Data}.Stage(dir)
}

// FinishFiles returns files as the app gets them: at most r.Limit, each
// with a name, a type and, for one on disk, its size and modification
// time.
func FinishFiles(r FilesRequest, files []File) []File {
	if n := max(r.Limit, 1); len(files) > n {
		files = files[:n]
	}
	for i := range files {
		f := &files[i]
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
		if f.Path != "" {
			if info, err := os.Stat(f.Path); err == nil {
				f.Size, f.Modified = info.Size(), info.ModTime()
			}
		}
		if f.MIME == "" {
			f.MIME = MIMEForFile(f.Name)
		}
	}
	return files
}

// FinishDirectory fills a reopened Directory's Name from Path when empty.
func FinishDirectory(d Directory) Directory {
	if d.Name == "" && d.Path != "" {
		d.Name = filepath.Base(d.Path)
	}
	return d
}

// FinishDirectories returns dirs as the app gets them: at most r.Limit,
// each with a name.
func FinishDirectories(r DirectoriesRequest, dirs []Directory) []Directory {
	if n := max(r.Limit, 1); len(dirs) > n {
		dirs = dirs[:n]
	}
	for i := range dirs {
		dirs[i] = FinishDirectory(dirs[i])
	}
	return dirs
}

// mimeForExtension returns the media type of ext (zip, without a dot),
// or "".
func mimeForExtension(ext string) string {
	if t := mimeinfo.ForExtension(ext); t != "" {
		return t
	}
	t, _, _ := strings.Cut(sysTypeByExtension("."+strings.ToLower(ext)), ";")
	return strings.TrimSpace(t)
}

// MIMEForFile returns the media type a file name's extension says,
// application/octet-stream for one it does not know.
func MIMEForFile(name string) string {
	if ext := strings.TrimPrefix(filepath.Ext(name), "."); ext != "" {
		if t := mimeForExtension(ext); t != "" {
			return t
		}
	}
	return "application/octet-stream"
}

// MIMETypes returns r's types as media types, for pickers that filter
// only by them: an extension becomes its type, and any reports that one
// has none, so the picker must offer every file.
func (r FilesRequest) MIMETypes() (types []string, any bool) {
	for _, t := range r.Types {
		if ext, ok := strings.CutPrefix(t, "."); ok {
			if t = mimeForExtension(ext); t == "" {
				return nil, true
			}
		}
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	return types, len(types) == 0
}

// Extensions returns r's types as extensions without dots, for dialogs
// that filter only by them: a media type becomes the extensions of its
// files, and any reports that one has none, so the dialog must offer
// every file.
func (r FilesRequest) Extensions() (exts []string, any bool) {
	add := func(e string) {
		if !slices.Contains(exts, e) {
			exts = append(exts, e)
		}
	}
	for _, t := range r.Types {
		if ext, ok := strings.CutPrefix(t, "."); ok {
			add(ext)
			continue
		}
		n := len(exts)
		_, wild := strings.CutSuffix(t, "/*")
		for _, ext := range mimeinfo.Extensions(t) {
			add(ext)
		}
		if !wild {
			for _, e := range sysExtensionsByType(t) {
				add(strings.TrimPrefix(e, "."))
			}
		}
		if len(exts) == n {
			return nil, true
		}
	}
	slices.Sort(exts)
	return exts, len(exts) == 0
}
