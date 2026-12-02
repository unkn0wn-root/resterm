package fsx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// WriteAtomic writes data to a temp file and renames it over path, so readers never see a partial file.
// The file gets perm even if path already existed.
// A symlink at path is replaced, not followed.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := writeTempFile(filepath.Dir(path), data, perm)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	return os.Rename(tmp, path)
}

// WriteAtomicExclusive writes like WriteAtomic but fails with fs.ErrExist instead of replacing path.
func WriteAtomicExclusive(path string, data []byte, perm os.FileMode) error {
	tmp, err := writeTempFile(filepath.Dir(path), data, perm)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()

	err = os.Link(tmp, path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return err
	}
	// Without hard links, as on FAT, O_EXCL still never replaces path, but a reader can see a partial file.
	return writeFileExclusive(path, data, perm)
}

func writeTempFile(dir string, data []byte, perm os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, ".resterm-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}

	if _, err := f.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

func writeFileExclusive(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// WriteInPlace writes data to path like os.WriteFile, but keeps the file itself.
// A symlink at path is followed, and the inode, links, owner and mode do not change.
// perm is used only when the file is created. It needs read access to the file.
// The file is never truncated first. It grows before the old contents are overwritten and shrinks last,
// and after a failed write it makes a best effort to write the old contents back.
// It is not crash safe: a crash during the write can leave old, new or mixed bytes.
func WriteInPlace(path string, data []byte, perm os.FileMode) (err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, perm)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()

	old, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if len(data) > len(old) {
		// Grow first, so a full disk fails before the old contents are overwritten.
		if _, err := f.WriteAt(data[len(old):], int64(len(old))); err != nil {
			_ = f.Truncate(int64(len(old)))
			return err
		}
	}
	defer func() {
		if err != nil {
			if _, werr := f.WriteAt(old, 0); werr == nil {
				_ = f.Truncate(int64(len(old)))
			}
		}
	}()
	if _, err := f.WriteAt(data[:min(len(data), len(old))], 0); err != nil {
		return err
	}
	if len(data) < len(old) {
		return f.Truncate(int64(len(data)))
	}
	return nil
}
