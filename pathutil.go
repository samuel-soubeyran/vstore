package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sahilm/fuzzy"
)

const (
	ROOT_FOLDER_NAME = "vstore"
)

// Selector picks one of the candidates. With allowNew it may return target as a new file.
type Selector func(target string, candidates []string, allowNew bool) (string, error)

// CleanObjectPath validates a user-supplied store path and returns it in slash form.
// It rejects absolute paths and paths escaping the store.
func CleanObjectPath(objectName string) (string, error) {
	if strings.TrimSpace(objectName) == "" {
		return "", errors.New("empty file path")
	}
	clean := filepath.Clean(filepath.FromSlash(objectName))
	if filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" || strings.HasPrefix(clean, string(filepath.Separator)) {
		return "", fmt.Errorf("%v: file path must be relative to the store", objectName)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%v: file path must stay inside the store", objectName)
	}
	return filepath.ToSlash(clean), nil
}

// ResolveObjectPath maps user input to a file in the store and returns its absolute path.
//   - an exact match is used as is
//   - mustExist (get, remove): one fuzzy match is used; several go to the selector
//   - !mustExist (set): no match creates the file; any fuzzy match goes to the
//     selector, which also offers the typed path as a new file
func ResolveObjectPath(objectName string, mustExist bool, selector Selector) (string, error) {
	target, err := CleanObjectPath(objectName)
	if err != nil {
		return "", err
	}
	storepath, err := GetStorePath()
	if err != nil {
		return "", err
	}
	files, err := ListStoreFiles()
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if f == target {
			return filepath.Join(storepath, filepath.FromSlash(f)), nil
		}
	}
	matches := fuzzy.Find(target, files)
	candidates := make([]string, len(matches))
	for i, m := range matches {
		candidates[i] = m.Str
	}
	var chosen string
	switch {
	case mustExist && len(candidates) == 0:
		return "", fmt.Errorf("no file matches %v", target)
	case mustExist && len(candidates) == 1:
		chosen = candidates[0]
		Warn("using %v", chosen)
	case !mustExist && len(candidates) == 0:
		chosen = target
	default:
		chosen, err = selector(target, candidates, !mustExist)
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(storepath, filepath.FromSlash(chosen)), nil
}

// ListStoreFiles returns the files in the store as slash-separated relative paths.
func ListStoreFiles() ([]string, error) {
	storepath, err := GetStorePath()
	if err != nil {
		return nil, err
	}
	exists, err := PathExists(storepath)
	if err != nil {
		return nil, err
	}
	if !exists {
		return []string{}, nil
	}
	files := []string{}
	err = filepath.Walk(storepath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		relpath, err := filepath.Rel(storepath, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(relpath))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("couldn't list files in %v: %w", storepath, err)
	}
	return files, nil
}

// GetRootPath returns VSTORE_HOME, or <user cache dir>/vstore.
func GetRootPath() (string, error) {
	if home := os.Getenv("VSTORE_HOME"); home != "" {
		return home, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ROOT_FOLDER_NAME), nil
}

func CreateRootDir() (string, error) {
	dirPath, err := GetRootPath()
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dirPath, 0700); err != nil {
		return "", fmt.Errorf("couldn't create %v: %w", dirPath, err)
	}
	return dirPath, nil
}

func PathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}
