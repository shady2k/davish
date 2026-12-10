package fs

import (
	"context"
	"io"
	"os"
	"path"
	"strconv"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
)

// Write replaces the file at p atomically, preserving owner, mode and links.
func (s *Service) Write(ctx context.Context, serverID, p string, data []byte) (Entry, error) {
	if err := CheckPath(p); err != nil {
		return Entry{}, err
	}
	files, err := s.filesystem(ctx, serverID)
	if err != nil {
		return Entry{}, err
	}
	info, err := files.Replace(ctx, p, data)
	if err != nil {
		return Entry{}, mapErr("write", err)
	}
	return entryFromTransport(info), nil
}

// SaveOptions tunes Save.
type SaveOptions struct {
	// Backup keeps a copy of the current file as <name>.bak-<UTC time>
	// next to it before replacing it.
	Backup bool `json:"backup"`
	// Expect, when set, is the file as the editor read it. If the server
	// copy no longer matches (someone else saved it, or it was deleted),
	// Save fails with FS_CHANGED and writes nothing.
	Expect *Expect `json:"expect,omitempty"`
}

// Expect identifies a version of a file. SFTP times have one-second
// precision, so the size is compared too.
type Expect struct {
	ModTime int64  `json:"modTime"`
	Size    int64  `json:"size"`
	Version string `json:"version,omitempty"`
}

// SaveResult is the saved file, and the backup made, if any.
type SaveResult struct {
	Entry  Entry  `json:"entry"`
	Backup string `json:"backup,omitempty"`
}

// Save writes data to p like Write, first keeping a backup when asked and
// the file exists. The backup never replaces an earlier one.
func (s *Service) Save(ctx context.Context, serverID, p string, data []byte, opts SaveOptions) (SaveResult, error) {
	if err := CheckPath(p); err != nil {
		return SaveResult{}, err
	}
	files, err := conn.FilesFor(s.conns, serverID)
	if err != nil {
		return SaveResult{}, err
	}
	if versioned, ok := files.(conn.VersionedFileOps); ok {
		if opts.Expect == nil || opts.Expect.Version == "" {
			return SaveResult{}, apperr.New(apperr.InvalidInput, "read the file before saving")
		}
		info, backupPath, err := versioned.Commit(ctx, p, data, opts.Expect.Version, opts.Backup)
		if err != nil {
			return SaveResult{}, mapErr("write", err)
		}
		return SaveResult{Entry: entryFromTransport(info), Backup: backupPath}, nil
	}
	var res SaveResult
	if opts.Backup {
		sc, err := s.filesystem(ctx, serverID)
		if err != nil {
			return SaveResult{}, err
		}
		target, orig, err := sc.ResolveReplacement(p)
		if err != nil {
			return SaveResult{}, mapErr("write", err)
		}
		if e := opts.Expect; e != nil && (orig == nil || orig.ModTime().Unix() != e.ModTime || orig.Size() != e.Size) {
			return SaveResult{}, apperr.New(apperr.FSChanged, "the file changed on the server since it was opened")
		}
		if orig != nil {
			if res.Backup, err = backup(ctx, sc, target, time.Now()); err != nil {
				return SaveResult{}, err
			}
		}
	}
	if e := opts.Expect; e != nil {
		info, err := files.Write(ctx, p, data, conn.FileVersion{ModTime: e.ModTime, Size: e.Size})
		if err != nil {
			return SaveResult{}, mapErr("write", err)
		}
		res.Entry = entryFromTransport(info)
		return res, nil
	}
	e, err := s.Write(ctx, serverID, p, data)
	if err != nil {
		return SaveResult{}, err
	}

	res.Entry = e
	return res, nil
}

// backupName is "<name>.bak-20261027T081000Z" next to p.
func backupName(p string, at time.Time) string {
	return p + ".bak-" + at.UTC().Format("20060102T150405Z")
}

type backupFS interface {
	Lstat(string) (os.FileInfo, error)
	RealPath(string) (string, error)
	Open(string) (conn.FileReader, error)
	OpenFile(string, int) (conn.FileWriter, error)
	Chtimes(string, time.Time, time.Time) error
	Remove(string) error
}

// backup copies p to its backup name, keeping its mode, and its times only
// in a folder where no one but root and the login can rename things on the
// way (times can be set only by path). It returns the backup's path. Two
// saves in the same second get "-2", "-3"…
func backup(ctx context.Context, sc backupFS, p string, at time.Time) (string, error) {
	src, err := sc.Open(p)
	if err != nil {
		return "", mapErr("backup", err)
	}
	defer src.Close() //nolint:errcheck // read only
	fi, err := src.Stat()
	if err != nil {
		return "", mapErr("backup", err)
	}

	base := backupName(p, at)
	var dst conn.FileWriter
	name := base
	for n := 2; ; n++ {
		dst, err = sc.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			break
		}
		if _, serr := sc.Lstat(name); serr != nil || n > 100 {
			return "", mapErr("backup", err) // not a name clash: permission and the like
		}
		name = base + "-" + strconv.Itoa(n)
	}
	// Closed to everyone else before any content goes in: a new file gets the
	// server's default mode, and this one may hold what only its owner reads.
	err = dst.Chmod(0o600)
	if err == nil {
		_, err = io.Copy(dst, ctxReader{ctx, src})
	}
	if err == nil {
		// On the open file, not by name: the name is easy to guess, and a link
		// put there after the file was made would take the mode instead.
		err = dst.Chmod(fi.Mode().Perm())
	}
	var made os.FileInfo
	if err == nil {
		made, err = dst.Stat()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	// Times can only be set by path, so only where no one else can rename
	// things on the way, and by the real path that was checked.
	if err == nil {
		err = keepBackupTimes(sc, name, made, fi.ModTime())
	}
	if err != nil {
		sc.Remove(name) //nolint:errcheck,gosec // best effort cleanup
		return "", mapErr("backup", err)
	}
	return name, nil
}

// keepBackupTimes gives the backup at name the times at, when no one but root
// and the login can rename things in its folder or on the way to it, and
// does nothing otherwise. The login is the owner of the backup just made
// through this session (made, read through its handle).
func keepBackupTimes(sc backupFS, name string, made os.FileInfo, at time.Time) error {
	st, ok := fileStat(made)
	if !ok {
		return nil
	}
	dir, err := trustedDir(backupDirFiles(sc), path.Dir(name), func(string) (uint32, error) { return st.UID, nil })
	if err != nil {
		// A folder others can change, or one that cannot be checked: the
		// backup keeps its own times.
		return nil
	}
	return setBackupTimes(sc, path.Join(dir, path.Base(name)), made, at)
}

// setBackupTimes gives the backup the times of the original. SFTP can set
// times only by path, so the name is first looked at without following a link,
// and left alone unless it is still the file just made. Times are the only
// thing that path could still change, and never a mode or an owner.
func setBackupTimes(sc backupFS, name string, made os.FileInfo, at time.Time) error {
	now, err := sc.Lstat(name)
	if err != nil {
		return err
	}
	if !now.Mode().IsRegular() || now.Size() != made.Size() {
		return apperr.New(apperr.FSChanged, "the backup was replaced while it was being made")
	}
	if a, aok := fileStat(made); aok {
		if b, bok := fileStat(now); bok && (a.UID != b.UID || a.GID != b.GID) {
			return apperr.New(apperr.FSChanged, "the backup was replaced while it was being made")
		}
	}
	return sc.Chtimes(name, at, at)
}
