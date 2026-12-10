package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

const (
	ENCRYPTED_SETTINGS_FILE = "settings.json.enc"
)

type usersettings struct {
	Remote    string `json:"remote"`
	MasterKey string `json:"master_key"`
}

// One shared reader: mixing bufio and fmt.Scan on os.Stdin loses buffered input.
var stdin = bufio.NewReader(os.Stdin)

// ReadLine reads one line without its line ending ("\n" or "\r\n").
func ReadLine() (string, error) {
	line, err := stdin.ReadString('\n')
	if err == io.EOF && line != "" {
		err = nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// ReadSecret reads a line without echo when stdin is a terminal.
func ReadSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	return ReadLine()
}

// GetLocalPassword returns VSTORE_PASSWORD, or prompts for it.
func GetLocalPassword() (string, error) {
	password := os.Getenv("VSTORE_PASSWORD")
	if password == "" {
		var err error
		password, err = ReadSecret("local password: ")
		if err != nil {
			return "", err
		}
	}
	if password == "" {
		return "", errors.New("empty local password; set VSTORE_PASSWORD or type it at the prompt")
	}
	return password, nil
}

func GetSettingsFilePath() (string, error) {
	path, err := GetRootPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(path, ENCRYPTED_SETTINGS_FILE), nil
}

func GetSettings(password string) (usersettings, error) {
	settingsPath, err := GetSettingsFilePath()
	if err != nil {
		return usersettings{}, err
	}
	b, err := ioutil.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return CreateSettings(password)
		}
		return usersettings{}, fmt.Errorf("couldn't read settings file: %w", err)
	}
	rawSettings, legacy, err := DecryptWithPassword(b, password)
	if err != nil {
		return usersettings{}, fmt.Errorf("settings file %v: %w", settingsPath, err)
	}
	var userSettings usersettings
	if err = json.Unmarshal(rawSettings, &userSettings); err != nil {
		return usersettings{}, fmt.Errorf("couldn't read settings as JSON object: %w", err)
	}
	if legacy {
		// Re-encrypt with the current format and iteration count.
		if err := WriteSettingsFile(password, userSettings); err != nil {
			Warn("couldn't upgrade settings file encryption: %v", err)
		}
	}
	return userSettings, nil
}

func CreateSettings(password string) (usersettings, error) {
	fmt.Fprintln(os.Stderr, "Could not find settings file. Creating a new one.")
	masterKey, err := ReadSecret("master key: ")
	if err != nil {
		return usersettings{}, err
	}
	if masterKey == "" {
		return usersettings{}, errors.New("empty master key")
	}
	confirm, err := ReadSecret("master key (again): ")
	if err != nil {
		return usersettings{}, err
	}
	if confirm != masterKey {
		return usersettings{}, errors.New("master keys don't match")
	}
	fmt.Fprint(os.Stderr, "remote: ")
	remote, err := ReadLine()
	if err != nil {
		return usersettings{}, err
	}
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return usersettings{}, errors.New("empty remote")
	}
	settings := usersettings{Remote: remote, MasterKey: masterKey}
	if err = WriteSettingsFile(password, settings); err != nil {
		return usersettings{}, err
	}
	return settings, nil
}

func WriteSettingsFile(password string, settings usersettings) error {
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	encrypted, err := EncryptWithPassword(b, password)
	if err != nil {
		return fmt.Errorf("couldn't encrypt user settings: %w", err)
	}
	if _, err = CreateRootDir(); err != nil {
		return err
	}
	path, err := GetSettingsFilePath()
	if err != nil {
		return err
	}
	if err = ioutil.WriteFile(path, encrypted, 0600); err != nil {
		return fmt.Errorf("couldn't write settings file: %w", err)
	}
	return nil
}
