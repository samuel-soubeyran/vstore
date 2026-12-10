package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/pbkdf2"
)

const (
	PW_SALT_BYTES = 32
	PW_KEY_BYTES  = 32

	// Files written by older versions: salt|nonce|ciphertext|tag, 4096 iterations.
	LEGACY_KDF_ITERATIONS = 4096
	// Current format: magic|salt|nonce|ciphertext|tag. OWASP minimum for PBKDF2-SHA512.
	KDF_ITERATIONS = 210000
)

var fileMagic = []byte("VST2")

var ErrDecrypt = errors.New("couldn't decrypt: wrong password or corrupted file")

func MakeKey(password []byte, salt [PW_SALT_BYTES]byte, iterations int) [PW_KEY_BYTES]byte {
	dk := pbkdf2.Key(password, salt[:], iterations, PW_KEY_BYTES, sha512.New)
	var arr [PW_KEY_BYTES]byte
	copy(arr[:], dk)
	return arr
}

// EncryptWithPassword returns magic|salt|nonce|ciphertext|tag.
func EncryptWithPassword(plaintext []byte, password string) ([]byte, error) {
	salt, err := GenerateSalt()
	if err != nil {
		return nil, err
	}
	key := MakeKey([]byte(password), salt, KDF_ITERATIONS)
	encrypted, err := Encrypt(plaintext, &key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(fileMagic)+PW_SALT_BYTES+len(encrypted))
	out = append(out, fileMagic...)
	out = append(out, salt[:]...)
	return append(out, encrypted...), nil
}

// DecryptWithPassword reads both the current and the legacy format.
// legacy is true when the data was in the legacy format and should be rewritten.
func DecryptWithPassword(data []byte, password string) (plaintext []byte, legacy bool, err error) {
	if bytes.HasPrefix(data, fileMagic) {
		if plaintext, err = decryptSalted(data[len(fileMagic):], password, KDF_ITERATIONS); err == nil {
			return plaintext, false, nil
		}
		// A legacy file whose random salt starts with the magic bytes: fall through.
	}
	plaintext, err = decryptSalted(data, password, LEGACY_KDF_ITERATIONS)
	if err != nil {
		return nil, false, err
	}
	return plaintext, true, nil
}

func decryptSalted(data []byte, password string, iterations int) ([]byte, error) {
	if len(data) < PW_SALT_BYTES {
		return nil, ErrDecrypt
	}
	var salt [PW_SALT_BYTES]byte
	copy(salt[:], data[:PW_SALT_BYTES])
	key := MakeKey([]byte(password), salt, iterations)
	plaintext, err := Decrypt(data[PW_SALT_BYTES:], &key)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

// https://github.com/gtank/cryptopasta/blob/master/encrypt.go
// Decrypt decrypts data using 256-bit AES-GCM.  This both hides the content of
// the data and provides a check that it hasn't been altered. Expects input
// form nonce|ciphertext|tag where '|' indicates concatenation.
func Decrypt(ciphertext []byte, key *[PW_KEY_BYTES]byte) (plaintext []byte, err error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("couldn't create cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("couldn't create GCM: %w", err)
	}

	if len(ciphertext) < gcm.NonceSize() {
		return nil, errors.New("malformed ciphertext")
	}

	return gcm.Open(nil,
		ciphertext[:gcm.NonceSize()],
		ciphertext[gcm.NonceSize():],
		nil,
	)
}

// https://github.com/gtank/cryptopasta/blob/master/encrypt.go
// Encrypt encrypts data using 256-bit AES-GCM.  This both hides the content of
// the data and provides a check that it hasn't been altered. Output takes the
// form nonce|ciphertext|tag where '|' indicates concatenation.
func Encrypt(plaintext []byte, key *[PW_KEY_BYTES]byte) (ciphertext []byte, err error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("couldn't create cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("couldn't create GCM: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("couldn't get enough entropy: %w", err)
	}

	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

func GenerateSalt() ([PW_SALT_BYTES]byte, error) {
	var salt [PW_SALT_BYTES]byte
	if _, err := io.ReadFull(rand.Reader, salt[:]); err != nil {
		return salt, fmt.Errorf("couldn't get enough entropy: %w", err)
	}
	return salt, nil
}
