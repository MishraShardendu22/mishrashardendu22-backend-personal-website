package route

import (
	"github.com/MishraShardendu22/controller"
	"github.com/MishraShardendu22/middleware"
	"github.com/gofiber/fiber/v2"
)

// SetupUsageRoutes mounts the Claude Code usage: anyone may read it, only the
// nightly job on the owner's machine may update it.
func SetupUsageRoutes(router fiber.Router, store controller.UsageStore, keyHash string) {
	u := controller.UsageController{Store: store}
	router.Get("/claude/usage", u.Get)
	router.Put("/claude/usage", middleware.UsageKeyMiddleware(keyHash), u.Put)
}
