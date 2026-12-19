package secretstore

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/EbadiDev/anahix-server/pkg/crypto"
)

const cipherPrefix = "enc:v1:"

var (
	mu    sync.RWMutex
	vault *crypto.Vault
)

// SetVault registers the process-wide vault used by model hooks and helpers.
func SetVault(v *crypto.Vault) {
	mu.Lock()
	vault = v
	mu.Unlock()
}

func getVault() *crypto.Vault {
	mu.RLock()
	v := vault
	mu.RUnlock()
	return v
}

func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, cipherPrefix)
}

// Encrypt encrypts a non-empty plaintext value with the registered vault.
// If no vault is registered (e.g. isolated unit tests) it returns plaintext.
func Encrypt(plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	v := getVault()
	if v == nil {
		return plaintext, nil
	}
	enc, err := v.Encrypt(plaintext)
	if err != nil {
		return "", err
	}
	return cipherPrefix + enc, nil
}

// Decrypt decrypts a prefixed ciphertext; plaintext values are returned as-is.
func Decrypt(value string) (string, error) {
	if !IsEncrypted(value) {
		return value, nil
	}
	v := getVault()
	if v == nil {
		return "", errors.New("secret store vault is not initialized")
	}
	return v.Decrypt(strings.TrimPrefix(value, cipherPrefix))
}

// ShouldEncryptKey reports whether a system setting key stores a secret.
func ShouldEncryptKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	for _, token := range []string{"api_key", "apikey", "secret", "password", "token", "private_key"} {
		if strings.Contains(k, token) {
			return true
		}
	}
	return false
}

func isSensitiveField(key string) bool {
	k := strings.ToLower(key)
	for _, token := range []string{"token", "api_key", "apikey", "secret", "password", "merchant_id", "card_number", "private_key"} {
		if strings.Contains(k, token) {
			return true
		}
	}
	return false
}

func maskValue(v string) string {
	if len(v) <= 8 {
		return "••••••••"
	}
	return v[:4] + "••••••••" + v[len(v)-4:]
}

// MaskJSON returns a JSON string with sensitive fields masked. Non-JSON input is
// returned unchanged (e.g. plain token strings are masked by callers if needed).
func MaskJSON(configJSON string) string {
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(configJSON), &obj); err != nil {
		return configJSON
	}
	for k, v := range obj {
		if !isSensitiveField(k) {
			continue
		}
		if s, ok := v.(string); ok && s != "" {
			obj[k] = maskValue(s)
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return configJSON
	}
	return string(b)
}

// MergeMaskedJSON merges an incoming (possibly masked) JSON config with the
// existing plaintext config, preserving the existing secret when the incoming
// field contains the mask marker or is empty.
func MergeMaskedJSON(incomingJSON, existingJSON string) string {
	var incoming, existing map[string]interface{}
	if err := json.Unmarshal([]byte(incomingJSON), &incoming); err != nil {
		return incomingJSON
	}
	_ = json.Unmarshal([]byte(existingJSON), &existing)
	for k, v := range incoming {
		if !isSensitiveField(k) {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		if strings.Contains(s, "••••") || s == "" {
			if prev, exists := existing[k]; exists {
				incoming[k] = prev
			}
		}
	}
	b, err := json.Marshal(incoming)
	if err != nil {
		return incomingJSON
	}
	return string(b)
}
