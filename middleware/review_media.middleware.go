package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// ReviewMediaParam carries the media pass in the address, because an <img> or a
// <video> cannot send an Authorization header.
const ReviewMediaParam = "t"

const reviewMediaDay = 24 * time.Hour

func signReviewMedia(secret string, expires int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "review-media:%d", expires)
	return hex.EncodeToString(mac.Sum(nil))
}

// ReviewMediaToken is a pass for reading draft media. It is handed out with the
// signed-in list and lasts one to two days. It only changes once a day, so the
// browser can keep the pictures it already has.
func ReviewMediaToken(secret string, now time.Time) string {
	expires := now.Truncate(reviewMediaDay).Add(2 * reviewMediaDay).Unix()
	return fmt.Sprintf("%d.%s", expires, signReviewMedia(secret, expires))
}

func validReviewMediaToken(secret, token string, now time.Time) bool {
	stamp, signature, _ := strings.Cut(token, ".")
	expires, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || now.Unix() >= expires {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(signature), []byte(signReviewMedia(secret, expires))) == 1
}

// ReviewMediaMiddleware lets a request through with a media pass or the sync key.
func ReviewMediaMiddleware(secret, keyHash string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if validReviewMediaToken(secret, c.Query(ReviewMediaParam), time.Now()) || ValidReviewKey(c, keyHash) {
			return c.Next()
		}
		return c.SendStatus(fiber.StatusUnauthorized)
	}
}
