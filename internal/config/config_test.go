package config

import (
	"bytes"
	"testing"
)

func TestLoadAndEncryptRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(":8788", dir, false)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	secret := []byte(`{"refresh_token":"demo-token-123"}`)
	enc, err := cfg.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	dec, err := cfg.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !bytes.Equal(secret, dec) {
		t.Fatalf("decrypted mismatch: got %q want %q", dec, secret)
	}

	// Reload from same dataDir should reuse persisted secret.key
	cfg2, err := Load(":8788", dir, false)
	if err != nil {
		t.Fatalf("second Load failed: %v", err)
	}
	dec2, err := cfg2.Decrypt(enc)
	if err != nil || !bytes.Equal(secret, dec2) {
		t.Fatalf("reloaded config failed to decrypt: %v", err)
	}
}
