package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/sahilm/fuzzy"
	"golang.org/x/text/unicode/norm"
)

const (
	ROOT_FOLDER_NAME = "vstore"
)

// Selector picks one of the candidates. With allowNew it may return target as a new file.
type Selector func(target string, candidates []string, allowNew bool) (string, error)

// Store paths follow one rule on every OS, so a file written on macOS checks out on
// Windows and back: "/" separators ("\" accepted on input), NFC Unicode, no characters
// or names Windows rejects, no hidden names.
const invalidNameChars = `<>:"|?*`

var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// OS files that are not store entries.
var ignoredNames = map[string]bool{"desktop.ini": true, "thumbs.db": true, "icon\r": true}

// CleanObjectPath validates a user-supplied store path and returns it in slash form.
func CleanObjectPath(objectName string) (string, error) {
	s := norm.NFC.String(strings.ReplaceAll(objectName, `\`, "/"))
	if strings.TrimSpace(s) == "" {
		return "", errors.New("empty file path")
	}
	if strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		return "", fmt.Errorf("%v: file path must be relative to the store", objectName)
	}
	s = path.Clean(s)
	if s == "." || s == ".." || strings.HasPrefix(s, "../") {
		return "", fmt.Errorf("%v: file path must stay inside the store", objectName)
	}
	for _, name := range strings.Split(s, "/") {
		if err := checkName(name); err != nil {
			return "", fmt.Errorf("%v: %w", objectName, err)
		}
	}
	return s, nil
}

func checkName(name string) error {
	if strings.ContainsAny(name, invalidNameChars) {
		return fmt.Errorf("%q: names can't contain any of %s", name, invalidNameChars)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%q: names can't contain control characters", name)
		}
	}
	if strings.HasPrefix(name, ".") {
		return fmt.Errorf("%q: names can't start with a dot", name)
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.HasPrefix(name, " ") {
		return fmt.Errorf("%q: names can't start with a space or end with a dot or space", name)
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	if reservedNames[base] {
		return fmt.Errorf("%q: reserved name on Windows", name)
	}
	if ignoredNames[strings.ToLower(name)] {
		return fmt.Errorf("%q: reserved system file name", name)
	}
	return nil
}

// isStoreEntry reports whether a name found on disk is part of the store.
func isStoreEntry(name string) bool {
	return !strings.HasPrefix(name, ".") && !ignoredNames[strings.ToLower(name)]
}

// sameName compares store paths the way Windows and macOS file systems do.
func sameName(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

// ResolveObjectPath maps user input to a file in the store and returns its absolute path.
//   - an existing file matching regardless of case is used as is
//   - mustExist (get, remove): one fuzzy match is used; several go to the selector
//   - !mustExist (set): no match creates the file; any fuzzy match goes to the
//     selector, which also offers the typed path as a new file
//
// A new file reuses the spelling of folders that already exist, so git never
// records two paths that differ only by case.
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
	if f, ok := findFile(files, target); ok {
		return filepath.Join(storepath, filepath.FromSlash(f)), nil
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
	if _, ok := findFile(files, chosen); !ok {
		if chosen, err = canonicalNewPath(storepath, chosen); err != nil {
			return "", err
		}
	}
	return filepath.Join(storepath, filepath.FromSlash(chosen)), nil
}

func findFile(files []string, target string) (string, bool) {
	for _, f := range files {
		if sameName(f, target) {
			return f, true
		}
	}
	return "", false
}

// canonicalNewPath rewrites the folders of a new file path to the spelling already on
// disk, and fails when the path or one of its folders is taken by the other kind.
func canonicalNewPath(storepath, target string) (string, error) {
	parts := strings.Split(target, "/")
	dir := storepath
	for i, part := range parts {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return "", err
		}
		last := i == len(parts)-1
		for _, e := range entries {
			if !sameName(e.Name(), part) {
				continue
			}
			existing := path.Join(strings.Join(parts[:i], "/"), e.Name())
			if last && e.IsDir() {
				return "", fmt.Errorf("%v is a folder", existing)
			}
			if !last && !e.IsDir() {
				return "", fmt.Errorf("%v is a file", existing)
			}
			parts[i] = e.Name()
			break
		}
		dir = filepath.Join(dir, parts[i])
	}
	return strings.Join(parts, "/"), nil
}

// ListStoreFiles returns the files in the store as slash-separated relative paths.
// Hidden and OS system files are skipped.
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
	err = filepath.Walk(storepath, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if p == storepath {
			return nil
		}
		if !isStoreEntry(info.Name()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() {
			return nil
		}
		relpath, err := filepath.Rel(storepath, p)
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
		return filepath.Abs(home)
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
