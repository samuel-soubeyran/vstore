package main

import (
	"io/ioutil"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	t.Setenv("VSTORE_HOME", t.TempDir())
	want := usersettings{Remote: "testremote", MasterKey: "testmasterkey"}
	if err := WriteSettingsFile("testpassword", want); err != nil {
		t.Fatal(err)
	}
	got, err := GetSettings("testpassword")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("expected %+v, got %+v", want, got)
	}
	if _, err = GetSettings("wrong"); err == nil {
		t.Error("expected error for wrong password")
	}
}

func TestSettingsLegacyUpgrade(t *testing.T) {
	t.Setenv("VSTORE_HOME", t.TempDir())
	if _, err := CreateRootDir(); err != nil {
		t.Fatal(err)
	}
	salt, _ := GenerateSalt()
	key := MakeKey([]byte("pw"), salt, LEGACY_KDF_ITERATIONS)
	enc, _ := Encrypt([]byte(`{"remote":"r","master_key":"m"}`), &key)
	path, _ := GetSettingsFilePath()
	if err := ioutil.WriteFile(path, append(salt[:], enc...), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := GetSettings("pw")
	if err != nil || got.Remote != "r" || got.MasterKey != "m" {
		t.Fatalf("expected legacy settings to load, got %+v, %v", got, err)
	}
	b, _ := ioutil.ReadFile(path)
	if _, legacy, err := DecryptWithPassword(b, "pw"); err != nil || legacy {
		t.Errorf("expected settings rewritten in current format, legacy=%v err=%v", legacy, err)
	}
}

func TestSettingsEmptyFile(t *testing.T) {
	t.Setenv("VSTORE_HOME", t.TempDir())
	CreateRootDir()
	path, _ := GetSettingsFilePath()
	ioutil.WriteFile(path, nil, 0600)
	if _, err := GetSettings("pw"); err == nil {
		t.Error("expected error for empty settings file")
	}
}
