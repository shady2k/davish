package panel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type filePath struct {
	Path string `json:"path"`
}

func checkPath(name string) error {
	if !path.IsAbs(name) || path.Clean(name) != name || strings.ContainsRune(name, 0) ||
		!utf8.ValidString(name) || utf8.RuneCountInString(name) > 4096 {
		return fs.ErrInvalid
	}
	return nil
}

func fileCall[T any](ctx context.Context, b *Bridge, op string, args any) (T, error) {
	const approvalTimeout = 15 * time.Minute
	ctx, cancel := context.WithTimeout(ctx, approvalTimeout)
	defer cancel()
	var value T
	frame, err := b.request(ctx, op, args)
	if err != nil {
		return value, err
	}
	var reply bridgeReply
	if json.Unmarshal(frame, &reply) != nil || reply.Op != op ||
		(reply.Error != "") == (reply.Value != nil) {
		return value, errors.New("invalid reply from the panel file service")
	}
	if reply.Error != "" {
		return value, reply.Error
	}
	if string(reply.Value) == "null" {
		return value, errors.New("missing value from the panel file service")
	}
	err = json.Unmarshal(reply.Value, &value)
	return value, err
}

func fileEffect(ctx context.Context, b *Bridge, op string, args any) error {
	ok, err := fileCall[bool](ctx, b, op, args)
	if err == nil && !ok {
		return errors.New("panel file effect did not report success")
	}
	return err
}

// FilesMkdir asks the host's file service to create an absent directory.
func (b *Bridge) FilesMkdir(ctx context.Context, name string) error {
	if err := checkPath(name); err != nil {
		return err
	}
	return fileEffect(ctx, b, "file.mkdir", filePath{name})
}

// FilesRename asks the host's file service to move the source to a free name.
func (b *Bridge) FilesRename(ctx context.Context, from, to string) error {
	if err := checkPath(from); err != nil {
		return err
	}
	if err := checkPath(to); err != nil {
		return err
	}
	return fileEffect(ctx, b, "file.rename", struct {
		From string `json:"from"`
		To   string `json:"to"`
	}{from, to})
}

const maxFileBytes = 1 << 20

var errFileVersion = errors.New("a whole-file version is required")

// FileMetadata describes a path as reported by the selected host.
type FileMetadata struct {
	Path    string `json:"path"`
	Mode    uint32 `json:"mode"`
	UID     uint32 `json:"uid"`
	GID     uint32 `json:"gid"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

// FileContents carries the version and bytes from the same host read.
type FileContents struct {
	File    FileMetadata `json:"file"`
	Version string       `json:"version"`
	Data    []byte       `json:"data"`
}

// SavedFile carries the newly installed version and optional backup path.
type SavedFile struct {
	File    FileMetadata `json:"file"`
	Version string       `json:"version"`
	Backup  string       `json:"backup"`
}

func wholeVersion(token string) bool {
	sizeText, tail, ok := strings.Cut(token, ":")
	if !ok {
		return false
	}
	mtimeText, hash, ok := strings.Cut(tail, ":")
	if !ok || len(hash) != sha256.Size*2 {
		return false
	}
	size, sizeErr := strconv.ParseInt(sizeText, 10, 64)
	mtime, timeErr := strconv.ParseInt(mtimeText, 10, 64)
	digest, hashErr := hex.DecodeString(hash)
	return sizeErr == nil && size >= 0 && timeErr == nil && hashErr == nil &&
		strconv.FormatInt(size, 10) == sizeText &&
		strconv.FormatInt(mtime, 10) == mtimeText && hex.EncodeToString(digest) == hash
}

// FilesRead reads a complete file within the wire's size limit. Only a
// version from this full read can authorize a subsequent replacement.
func (b *Bridge) FilesRead(ctx context.Context, name string) (FileContents, error) {
	content, err := b.readRange(ctx, name, 0, maxFileBytes)
	if err != nil {
		return FileContents{}, err
	}
	if content.File.Size > maxFileBytes {
		return FileContents{}, Failure("limit_exceeded")
	}
	if content.File.Size != int64(len(content.Data)) || !wholeVersion(content.Version) {
		return FileContents{}, errFileVersion
	}
	return content, nil
}

// FilesSave replaces the exact version originally read by the editor.
func (b *Bridge) FilesSave(ctx context.Context, name string, data []byte, expect string, backup bool) (SavedFile, error) {
	if !wholeVersion(expect) {
		return SavedFile{}, errFileVersion
	}
	return b.writeFile(ctx, name, data, expect, backup)
}

// FilesCreate creates a file only if the path is absent on the host.
func (b *Bridge) FilesCreate(ctx context.Context, name string) error {
	_, err := b.writeFile(ctx, name, nil, "", false)
	return err
}

func (b *Bridge) writeFile(ctx context.Context, name string, data []byte, expect string, backup bool) (SavedFile, error) {
	if err := checkPath(name); err != nil {
		return SavedFile{}, err
	}
	if len(data) > maxFileBytes {
		return SavedFile{}, Failure("limit_exceeded")
	}
	if data == nil {
		data = []byte{}
	}
	return fileCall[SavedFile](ctx, b, "file.write", struct {
		Path   string `json:"path"`
		Data   []byte `json:"data"`
		Expect string `json:"expect"`
		Backup bool   `json:"backup"`
	}{name, data, expect, backup})
}

// FileListEntry adds the host's symlink information to a directory row.
type FileListEntry struct {
	FileMetadata
	LinkTarget  string `json:"linkTarget"`
	TargetIsDir bool   `json:"targetIsDir"`
}

// FilesHome returns the current home directory of the bound host.
func (b *Bridge) FilesHome(ctx context.Context) (string, error) {
	home, err := fileCall[string](ctx, b, "file.home", struct{}{})
	if err == nil {
		err = checkPath(home)
	}
	return home, err
}

// FilesList returns the entries of a directory on the bound host.
func (b *Bridge) FilesList(ctx context.Context, name string) ([]FileListEntry, error) {
	if err := checkPath(name); err != nil {
		return nil, err
	}
	return fileCall[[]FileListEntry](ctx, b, "file.list", filePath{name})
}

// FilesStat returns the metadata of a path on the bound host.
func (b *Bridge) FilesStat(ctx context.Context, name string) (FileMetadata, error) {
	return b.fileStat(ctx, "file.stat", name)
}

func (b *Bridge) fileStat(ctx context.Context, op, name string) (FileMetadata, error) {
	if err := checkPath(name); err != nil {
		return FileMetadata{}, err
	}
	return fileCall[FileMetadata](ctx, b, op, filePath{name})
}

// FilesAccess reports whether the bound host can replace the named file.
func (b *Bridge) FilesAccess(ctx context.Context, name string) (bool, error) {
	if err := checkPath(name); err != nil {
		return false, err
	}
	return fileCall[bool](ctx, b, "file.access", filePath{name})
}

func (b *Bridge) readRange(ctx context.Context, name string, offset, length int64) (FileContents, error) {
	if err := checkPath(name); err != nil {
		return FileContents{}, err
	}
	return fileCall[FileContents](ctx, b, "file.read", struct {
		Path   string `json:"path"`
		Offset int64  `json:"offset"`
		Length int64  `json:"length"`
	}{name, offset, length})
}

// FileRemovePlan carries the snapshot taken before the user confirms a delete.
type FileRemovePlan struct {
	File     FileMetadata `json:"file"`
	Version  string       `json:"version"`
	NonEmpty bool         `json:"nonEmpty"`
}

// FilesPlanRemove reads the snapshot displayed before a delete.
func (b *Bridge) FilesPlanRemove(ctx context.Context, name string) (FileRemovePlan, error) {
	if err := checkPath(name); err != nil {
		return FileRemovePlan{}, err
	}
	return fileCall[FileRemovePlan](ctx, b, "file.planRemove", filePath{name})
}

// FilesRemove submits the confirmed snapshot to nocx for authorization.
func (b *Bridge) FilesRemove(ctx context.Context, name, version string) error {
	if err := checkPath(name); err != nil {
		return err
	}
	return fileEffect(ctx, b, "file.remove", struct {
		Path    string `json:"path"`
		Version string `json:"version"`
	}{name, version})
}

// FileSearchQuery selects a directory and match mode on the bound host.
type FileSearchQuery struct {
	Dir       string `json:"dir"`
	Query     string `json:"query"`
	Mode      string `json:"mode"`
	MatchCase bool   `json:"matchCase"`
}

// FileSearchHit names one entry or a matching line.
type FileSearchHit struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

// FileSearchResult reports the matches and the limits encountered.
type FileSearchResult struct {
	Hits      []FileSearchHit `json:"hits"`
	Truncated bool            `json:"truncated"`
	Denied    int             `json:"denied"`
	TimedOut  bool            `json:"timedOut"`
}

// FilesSearch reads name or text matches through the host filesystem bridge.
func (b *Bridge) FilesSearch(ctx context.Context, query FileSearchQuery) (FileSearchResult, error) {
	if err := checkPath(query.Dir); err != nil {
		return FileSearchResult{}, err
	}
	return fileCall[FileSearchResult](ctx, b, "file.search", query)
}
