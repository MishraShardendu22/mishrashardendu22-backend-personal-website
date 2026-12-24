package middleware

import (
	"time"

	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

const (
	loginTries  = 10
	loginWindow = 15 * time.Minute
)

// LoginLimit stops password guessing: a visitor gets a few wrong tries, and a
// correct login does not use one up.
func LoginLimit() fiber.Handler {
	return limiter.New(limiter.Config{
		Max:                    loginTries,
		Expiration:             loginWindow,
		KeyGenerator:           util.ClientIP,
		SkipSuccessfulRequests: true,
		LimitReached: func(c *fiber.Ctx) error {
			return util.ResponseAPI(c, fiber.StatusTooManyRequests,
				"Too many wrong logins. Wait 15 minutes and try again.", nil, "")
		},
	})
}
