package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var keyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// LoadKey returns the dashboard's key from configDir/dashboard.key: 32 hex characters. A missing file is made
// (mode 0600) from crypto/rand; a file that holds anything else is an error, never overwritten.
func LoadKey(configDir string) (string, error) {
	path := filepath.Join(configDir, "dashboard.key")
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return RotateKey(configDir)
	}
	if err != nil {
		return "", err
	}
	k := strings.TrimSpace(string(data))
	if !keyRe.MatchString(k) {
		return "", fmt.Errorf("%s does not hold a key of 32 hex characters; delete the file to make a new key", path)
	}
	if st, err := os.Stat(filepath.Clean(path)); err == nil && st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(filepath.Clean(path), 0o600); err != nil {
			return "", err
		}
	}
	return k, nil
}

// RotateKey writes a new key to configDir/dashboard.key and returns it.
func RotateKey(configDir string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	k := hex.EncodeToString(b)
	if err := writeAtomic(configDir, "dashboard.key", []byte(k+"\n"), 0o600); err != nil {
		return "", err
	}
	return k, nil
}
