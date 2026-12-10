package main

import (
	"bytes"
	"testing"
)

func TestMakeKey(t *testing.T) {
	var salt [PW_SALT_BYTES]byte
	copy(salt[:], "sdqfghjfdsfsdfgsdfgfsdfgsdgsdfgs")
	k1 := MakeKey([]byte("password"), salt, 1000)
	k2 := MakeKey([]byte("password"), salt, 1000)
	k3 := MakeKey([]byte("other"), salt, 1000)
	if k1 != k2 {
		t.Error("expected same key for same input")
	}
	if k1 == k3 {
		t.Error("expected different key for different password")
	}
}

func TestEncryptRoundTrip(t *testing.T) {
	plain := []byte(`{"login":"a"}`)
	enc, err := EncryptWithPassword(plain, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(enc, fileMagic) {
		t.Error("expected magic prefix")
	}
	got, legacy, err := DecryptWithPassword(enc, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if legacy || !bytes.Equal(got, plain) {
		t.Errorf("expected %q legacy=false, got %q legacy=%v", plain, got, legacy)
	}
	if _, _, err = DecryptWithPassword(enc, "wrong"); err != ErrDecrypt {
		t.Errorf("expected ErrDecrypt for wrong password, got %v", err)
	}
}

func TestDecryptLegacyFormat(t *testing.T) {
	plain := []byte(`{"login":"a"}`)
	salt, _ := GenerateSalt()
	key := MakeKey([]byte("pw"), salt, LEGACY_KDF_ITERATIONS)
	enc, err := Encrypt(plain, &key)
	if err != nil {
		t.Fatal(err)
	}
	got, legacy, err := DecryptWithPassword(append(salt[:], enc...), "pw")
	if err != nil {
		t.Fatal(err)
	}
	if !legacy || !bytes.Equal(got, plain) {
		t.Errorf("expected %q legacy=true, got %q legacy=%v", plain, got, legacy)
	}
}

func TestDecryptShortInput(t *testing.T) {
	for _, in := range [][]byte{nil, []byte("abc"), append([]byte(nil), fileMagic...)} {
		if _, _, err := DecryptWithPassword(in, "pw"); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}
