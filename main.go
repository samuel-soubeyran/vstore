package main

import (
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/sethvargo/go-password/password"
)

func PrintUsage() {
	fmt.Println("Usage:")
	fmt.Println("vstore reset : delete the local store and settings")
	fmt.Println("vstore info : print vstore information")
	fmt.Println("vstore ls : list all files")
	fmt.Println("vstore get path/to/file : print content of file")
	fmt.Println("vstore get path/to/file [/]jsonpointer : print value at /jsonpointer and copy it to the clipboard")
	fmt.Println("vstore set path/to/file [/]jsonpointer [-g|-e] : set value at /jsonpointer from the clipboard, -g: generated, -e: typed")
	fmt.Println("vstore remove path/to/file : delete file")
	fmt.Println("vstore create path/to/file : create an empty file")
	fmt.Println()
	fmt.Println("Environment: VSTORE_PASSWORD (prompted if unset), VSTORE_GIT_USER, VSTORE_GIT_TOKEN,")
	fmt.Println("VSTORE_SSH_KEY, VSTORE_SSH_KEY_PASSPHRASE, VSTORE_DEBUG")
}

func PrintInfo() error {
	path, err := GetRootPath()
	if err != nil {
		return err
	}
	fmt.Println("Info")
	fmt.Printf("store path: %s\n", path)
	return nil
}

func Reset() error {
	path, err := GetRootPath()
	if err != nil {
		return err
	}
	fmt.Printf("Trying to delete: %s\n", path)
	if err = os.RemoveAll(path); err != nil {
		return err
	}
	fmt.Printf("Successfully deleted: %s\n", path)
	return nil
}

func ListFiles() error {
	files, err := ListStoreFiles()
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Println(f)
	}
	return nil
}

func GeneratePassword() (string, error) {
	return password.Generate(10, 3, 2, false, false)
}

// StdinSelector prints the candidates and reads an index from stdin.
func StdinSelector(target string, candidates []string, allowNew bool) (string, error) {
	for i, c := range candidates {
		fmt.Fprintf(os.Stderr, " %d => %s\n", i, c)
	}
	max := len(candidates) - 1
	if allowNew {
		max = len(candidates)
		fmt.Fprintf(os.Stderr, " %d => new file %s\n", max, target)
	}
	for try := 0; try < 3; try++ {
		fmt.Fprint(os.Stderr, "> ")
		line, err := ReadLine()
		if err != nil {
			return "", fmt.Errorf("couldn't read selection: %w", err)
		}
		i, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || i < 0 || i > max {
			Warn("enter a number between 0 and %d", max)
			continue
		}
		if i == len(candidates) {
			return target, nil
		}
		return candidates[i], nil
	}
	return "", errors.New("couldn't select file")
}

// ReadTypedValue reads stdin until end of input. Inner line breaks are kept;
// the final one is dropped.
func ReadTypedValue() (string, error) {
	eof := "Ctrl+D"
	if runtime.GOOS == "windows" {
		eof = "Ctrl+Z then Enter"
	}
	fmt.Fprintf(os.Stderr, "Enter the value, then a line break and %s:\n", eof)
	b, err := ioutil.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	value := strings.ReplaceAll(string(b), "\r\n", "\n")
	value = strings.TrimSuffix(value, "\n")
	fmt.Fprintln(os.Stderr, "-->Storing")
	return value, nil
}

// NormalizePointer accepts "login" for "/login". Git Bash rewrites "/login" to a
// Windows path such as "C:/Program Files/Git/login"; that case gets an explanation.
func NormalizePointer(p string) (string, error) {
	if len(p) >= 3 && p[1] == ':' && (p[2] == '/' || p[2] == '\\') {
		return "", fmt.Errorf("%q looks like a path rewritten by Git Bash; write the pointer without the leading slash (e.g. login) or set MSYS_NO_PATHCONV=1", p)
	}
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p, nil
}

func printAndCopy(value string) {
	if err := clipboard.WriteAll(value); err != nil {
		Warn("couldn't copy to clipboard: %v", err)
	}
	fmt.Println(value)
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		PrintUsage()
		os.Exit(1)
	}
	cmd := args[0]

	// Commands that don't need settings.
	switch cmd {
	case "info", "reset", "ls":
		if len(args) != 1 {
			PrintUsage()
			os.Exit(1)
		}
		var err error
		switch cmd {
		case "info":
			err = PrintInfo()
		case "reset":
			err = Reset()
		case "ls":
			err = ListFiles()
		}
		if err != nil {
			Fatal(err, cmd+" failed")
		}
		return
	}

	// Validate arguments before any prompt or network access.
	valid := false
	switch cmd {
	case "get":
		valid = len(args) == 2 || len(args) == 3
	case "create", "remove":
		valid = len(args) == 2
	case "set":
		valid = len(args) == 3 || (len(args) == 4 && (args[3] == "-g" || args[3] == "-e"))
	}
	if !valid {
		PrintUsage()
		os.Exit(1)
	}
	if _, err := CleanObjectPath(args[1]); err != nil {
		Fatal(err, "invalid file path")
	}
	if len(args) >= 3 {
		pointer, err := NormalizePointer(args[2])
		if err != nil {
			Fatal(err, "invalid JSON pointer")
		}
		args[2] = pointer
	}

	localPassword, err := GetLocalPassword()
	if err != nil {
		Fatal(err, "couldn't get the local password")
	}
	settings, err := GetSettings(localPassword)
	if err != nil {
		Fatal(err, "couldn't get the settings")
	}

	// Writes need an up-to-date store; reads can use the local copy.
	if err = SyncStore(settings.Remote); err != nil {
		if cmd != "get" {
			Fatal(err, "couldn't sync the store; nothing was changed")
		}
		HandleErr(err, "couldn't sync the store, reading local copy")
	}

	finish := func(err error, msg string) {
		if err != nil {
			Fatal(err, msg)
		}
	}

	switch cmd {
	case "create":
		path, err := ResolveObjectPath(args[1], false, func(target string, _ []string, _ bool) (string, error) {
			return target, nil
		})
		if err != nil {
			Fatal(err, "couldn't create file")
		}
		if exists, _ := PathExists(path); exists {
			Warn("%v already exists, nothing to do", args[1])
			return
		}
		finish(StoreWriteDocument(path, map[string]interface{}{}, settings.MasterKey, settings.Remote), "couldn't create file")

	case "remove":
		path, err := ResolveObjectPath(args[1], true, StdinSelector)
		if err != nil {
			Fatal(err, "couldn't find file")
		}
		if err = os.Remove(path); err != nil {
			Fatal(err, "couldn't remove file")
		}
		finish(StoreUpdateRemote(path, settings.Remote), "couldn't record removal")

	case "get":
		path, err := ResolveObjectPath(args[1], true, StdinSelector)
		if err != nil {
			Fatal(err, "couldn't find file")
		}
		if len(args) == 2 {
			rawjson, err := GetRawJsonContent(path, settings.MasterKey)
			if err != nil {
				Fatal(err, "couldn't read file")
			}
			fmt.Println(string(rawjson))
			return
		}
		value, err := StoreGetValue(path, args[2], settings.MasterKey)
		if err != nil {
			Fatal(err, "couldn't read value")
		}
		printAndCopy(value)

	case "set":
		path, err := ResolveObjectPath(args[1], false, StdinSelector)
		if err != nil {
			Fatal(err, "couldn't find file")
		}
		var value string
		switch {
		case len(args) == 4 && args[3] == "-g":
			value, err = GeneratePassword()
		case len(args) == 4 && args[3] == "-e":
			value, err = ReadTypedValue()
		default:
			value, err = clipboard.ReadAll()
		}
		if err != nil {
			Fatal(err, "couldn't get the value")
		}
		err = StoreSetValue(path, args[2], value, settings.MasterKey, settings.Remote)
		if err != nil && !errors.Is(err, ErrNotPushed) {
			Fatal(err, "couldn't set the value")
		}
		printAndCopy(value)
		finish(err, "value saved")
	}
}
