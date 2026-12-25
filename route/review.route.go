package route

import (
	"log/slog"
	"time"

	"github.com/MishraShardendu22/controller"
	"github.com/MishraShardendu22/middleware"
	"github.com/MishraShardendu22/models"
	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

// SetupReviewRoutes mounts the content review desk under /review.
//
// Two callers, two credentials: the owner's browser uses the admin login (JWT),
// and the sync client on the owner's machine uses the review key. Neither can
// do the other's job, so the client cannot approve anything.
func SetupReviewRoutes(router fiber.Router, store controller.ReviewStore, config *models.Config) {
	if config.JWT_SECRET == "" || config.AdminPass == "" {
		slog.Warn("review desk is off: JWT_SECRET and ADMIN_PASS must both be set")
		return
	}
	r := controller.ReviewController{Store: store, Secret: config.JWT_SECRET}
	owner := middleware.JWTMiddleware(config.JWT_SECRET)
	client := middleware.ReviewKeyMiddleware(config.ReviewKeyHash)
	mediaLimit := limiter.New(limiter.Config{Max: 1500, Expiration: time.Minute, KeyGenerator: util.ClientIP})

	g := router.Group("/review")
	g.Get("/media/:hash", mediaLimit, middleware.ReviewMediaMiddleware(config.JWT_SECRET, config.ReviewKeyHash), r.GetMedia)

	g.Get("/posts", owner, r.List)
	g.Put("/posts/:id/decision", owner, r.Decide)

	g.Get("/decisions", client, r.Decisions)
	g.Post("/sync", client, r.Sync)
	g.Post("/remove", client, r.Remove)
	g.Get("/usage", client, r.Usage)
	g.Post("/media/missing", client, r.MissingMedia)
	g.Put("/media/:hash", client, r.PutMedia)
}
