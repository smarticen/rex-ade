// Package atomicfile publishes complete local configuration documents.
// Callers that edit an existing document still serialize the read-modify-write.
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
)

// Replace preserves an existing file's mode and final symlink. A dangling link
// or a non-regular file is an error, never an invitation to replace the link.
func Replace(path string, data []byte) error {
	_, err := publish(path, data, true)
	return err
}

// Create publishes only if the file is still missing. Readers cannot observe
// partial contents, even when two CLI invocations bootstrap at the same time.
func Create(path string, data []byte) (bool, error) {
	return publish(path, data, false)
}

func publish(path string, data []byte, replace bool) (bool, error) {
	mode := os.FileMode(0600)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(path)
			if err != nil {
				return false, fmt.Errorf("resolve symlink %s: %w", path, err)
			}
			path = target
			info, err = os.Stat(path)
			if err != nil {
				return false, err
			}
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("not a regular file: %s", path)
		}
		if !replace {
			return false, nil
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return false, err
	} else if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return false, err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".ade-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if replace {
		err = os.Rename(file.Name(), path)
	} else {
		err = os.Link(file.Name(), path)
		if os.IsExist(err) {
			if info, check := os.Stat(path); check == nil && info.Mode().IsRegular() {
				return false, nil
			}
		}
	}
	return err == nil, err
}
