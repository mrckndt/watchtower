package util

import (
	"crypto/rand"
	"encoding/hex"
)

// GenerateRandomSHA256 generates a random 64 character SHA 256 hash string
func GenerateRandomSHA256() string {
	return randomHexString()
}

// GenerateRandomPrefixedSHA256 generates a random 64 character SHA 256 hash string, prefixed with `sha256:`
func GenerateRandomPrefixedSHA256() string {
	return "sha256:" + randomHexString()
}

func randomHexString() string {
	hash := make([]byte, 32)
	if _, err := rand.Read(hash); err != nil {
		return ""
	}
	return hex.EncodeToString(hash)
}
