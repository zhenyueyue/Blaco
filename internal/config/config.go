package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Config holds runtime settings for a Blaco single-binary server.
type Config struct {
	Addr          string
	DataDir       string
	PublicURL     string
	DriveRootName string
	AdminPassword string // Optional env bootstrap override
	EncryptionKey []byte // 32-byte AES-256-GCM key
	OpenBrowser   bool
}

// Load initializes directories, reads environment overrides, and loads or generates
// the local AES-256-GCM encryption key without requiring any manual .env setup.
func Load(addrFlag, dataDirFlag string, openBrowser bool) (*Config, error) {
	dataDir := dataDirFlag
	if dataDir == "" {
		dataDir = envOr("BLACO_DATA_DIR", "./data")
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	if err := os.MkdirAll(absData, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	addr := addrFlag
	if addr == "" {
		addr = envOr("BLACO_ADDR", ":8788")
	}

	key, err := loadOrCreateKey(absData)
	if err != nil {
		return nil, err
	}

	return &Config{
		Addr:          addr,
		DataDir:       absData,
		PublicURL:     strings.TrimRight(os.Getenv("BLACO_PUBLIC_URL"), "/"),
		DriveRootName: envOr("BLACO_DRIVE_ROOT", "Blaco"),
		AdminPassword: strings.TrimSpace(os.Getenv("BLACO_ADMIN_PASSWORD")),
		EncryptionKey: key,
		OpenBrowser:   openBrowser,
	}, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadOrCreateKey(dataDir string) ([]byte, error) {
	if envKey := strings.TrimSpace(os.Getenv("BLACO_ENCRYPTION_KEY")); envKey != "" {
		if raw, err := hex.DecodeString(envKey); err == nil && len(raw) == 32 {
			return raw, nil
		}
		if raw, err := base64.StdEncoding.DecodeString(envKey); err == nil && len(raw) == 32 {
			return raw, nil
		}
		return nil, errors.New("BLACO_ENCRYPTION_KEY must be 32 bytes encoded as hex (64 chars) or base64")
	}

	keyPath := filepath.Join(dataDir, "secret.key")
	if b, err := os.ReadFile(keyPath); err == nil {
		raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(raw) == 32 {
			return raw, nil
		}
		return nil, fmt.Errorf("corrupted key file at %s", keyPath)
	}

	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write key file: %w", err)
	}
	return key, nil
}

// Encrypt encrypts plaintext using AES-256-GCM and returns a base64 string.
func (c *Config) Encrypt(plaintext []byte) (string, error) {
	block, err := aes.NewCipher(c.EncryptionKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decodes and decrypts a base64 AES-256-GCM payload.
func (c *Config) Decrypt(encoded string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(c.EncryptionKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, nil)
}
