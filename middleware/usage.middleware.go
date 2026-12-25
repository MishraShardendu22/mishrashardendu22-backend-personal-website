package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"

	"github.com/gofiber/fiber/v2"
)

const UsageKeyHeader = "X-Usage-Key"

func validKey(key, keyHash string) bool {
	want, err := hex.DecodeString(keyHash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	got := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

// UsageKeyMiddleware lets in only the nightly usage job.
func UsageKeyMiddleware(keyHash string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !validKey(c.Get(UsageKeyHeader), keyHash) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid usage key"})
		}
		return c.Next()
	}
}
