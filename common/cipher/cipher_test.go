package cipher

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func newTestCipher(t *testing.T) *Cipher {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate key: %v", err)
	}
	c, err := New(key)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return c
}

func TestRoundTrip(t *testing.T) {
	c := newTestCipher(t)
	plain := "s3cr3t-password-with-unicode-€"
	enc, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	if !c.Encrypted(enc) {
		t.Fatalf("Encrypt() = %q, want strangle: prefix", enc)
	}
	if enc == plain {
		t.Fatal("Encrypt() returned the plaintext")
	}
	got, err := c.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt() error: %v", err)
	}
	if got != plain {
		t.Errorf("Decrypt() = %q, want %q", got, plain)
	}
}

func TestEncryptNonDeterministic(t *testing.T) {
	c := newTestCipher(t)
	a, err := c.Encrypt("value")
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	b, err := c.Encrypt("value")
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	if a == b {
		t.Error("Encrypt() of the same value is deterministic, want fresh nonce each time")
	}
}

func TestPlaintextPassthrough(t *testing.T) {
	c := newTestCipher(t)
	got, err := c.Decrypt("legacy-plaintext")
	if err != nil {
		t.Fatalf("Decrypt() error: %v", err)
	}
	if got != "legacy-plaintext" {
		t.Errorf("Decrypt() = %q, want plaintext passthrough", got)
	}
	if c.Encrypted("legacy-plaintext") {
		t.Error("Encrypted() = true for a plaintext value")
	}
}

func TestEmpty(t *testing.T) {
	c := newTestCipher(t)
	enc, err := c.Encrypt("")
	if err != nil {
		t.Fatalf("Encrypt(\"\") error: %v", err)
	}
	if enc != "" {
		t.Errorf("Encrypt(\"\") = %q, want empty passthrough", enc)
	}
}

func TestWrongKey(t *testing.T) {
	c := newTestCipher(t)
	enc, err := c.Encrypt("value")
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	other := newTestCipher(t)
	if _, err := other.Decrypt(enc); err == nil {
		t.Error("Decrypt() with the wrong key = nil error, want failure")
	}
}

func TestNewKeySizes(t *testing.T) {
	for _, size := range []int{16, 24, 32} {
		key := bytes.Repeat([]byte("k"), size)
		if _, err := New(key); err != nil {
			t.Errorf("New() with %d-byte key error: %v", size, err)
		}
	}
	if _, err := New(make([]byte, 15)); err == nil {
		t.Error("New() with 15-byte key = nil error, want failure")
	}
}

func TestNewFromBase64(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate key: %v", err)
	}
	enc, err := New(key)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	b, err := NewFromBase64(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatalf("NewFromBase64() error: %v", err)
	}
	v, err := enc.Encrypt("value")
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	got, err := b.Decrypt(v)
	if err != nil {
		t.Fatalf("Decrypt() error: %v", err)
	}
	if got != "value" {
		t.Errorf("Decrypt() = %q, want value", got)
	}
	if _, err := NewFromBase64("!!!not-base64!!!"); err == nil {
		t.Error("NewFromBase64() with invalid input = nil error, want failure")
	}
}
