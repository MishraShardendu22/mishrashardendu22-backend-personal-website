package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"github.com/gofiber/fiber/v2"
)

const (
	ReviewKeyHeader = "X-Review-Key"
	reviewMediaPath = "/api/review/media/"
)

// ValidReviewKey checks the sync client's key. The server only knows the
// SHA-256 of a random 256-bit key, so the stored value is useless to a reader.
func ValidReviewKey(c *fiber.Ctx, keyHash string) bool {
	want, err := hex.DecodeString(keyHash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	got := sha256.Sum256([]byte(c.Get(ReviewKeyHeader)))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

func ReviewKeyMiddleware(keyHash string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !ValidReviewKey(c, keyHash) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid review key"})
		}
		return c.Next()
	}
}

// SkipReviewLimit exempts two kinds of request from the per-IP limit: the sync
// client, and image reads, because one week of posts is about a hundred images.
func SkipReviewLimit(keyHash string) func(*fiber.Ctx) bool {
	return func(c *fiber.Ctx) bool {
		if !strings.HasPrefix(c.Path(), "/api/review/") {
			return false
		}
		read := c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead
		return (read && strings.HasPrefix(c.Path(), reviewMediaPath)) || ValidReviewKey(c, keyHash)
	}
}
