package controller

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/MishraShardendu22/database"
	"github.com/MishraShardendu22/models"
	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
)

const usageTimeout = 10 * time.Second

// UsageStore is the storage the Claude Code usage needs.
type UsageStore interface {
	Get(ctx context.Context) (*models.ClaudeUsage, error)
	Put(ctx context.Context, u models.ClaudeUsage, old *models.ClaudeUsage) error
}

type UsageController struct{ Store UsageStore }

func usageFail(c *fiber.Ctx, err error) error {
	slog.Error("claude usage", "path", c.Path(), "error", err)
	return util.ResponseAPI(c, fiber.StatusInternalServerError, "The usage could not be read or stored", nil, "")
}

func (u UsageController) Get(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), usageTimeout)
	defer cancel()
	usage, err := u.Store.Get(ctx)
	if errors.Is(err, database.ErrUsageNotFound) {
		return util.ResponseAPI(c, fiber.StatusNotFound, err.Error(), nil, "")
	}
	if err != nil {
		return usageFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Claude usage fetched", usage, "")
}

type usageUpdate struct {
	// Previous is the updatedAt of the record the caller added to, or empty when
	// there was none.
	Previous *time.Time         `json:"previous"`
	Usage    models.ClaudeUsage `json:"usage"`
}

// Put stores a new version of the one usage record. It refuses a version that
// was built on an older record or that would lower anything already counted.
func (u UsageController) Put(c *fiber.Ctx) error {
	var body usageUpdate
	if err := c.BodyParser(&body); err != nil {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "The body is not valid JSON", nil, "")
	}
	// MongoDB keeps milliseconds. Cutting here makes both sides compare equal.
	next := body.Usage
	next.UpdatedAt = next.UpdatedAt.UTC().Truncate(time.Millisecond)
	if err := next.Validate(); err != nil {
		return util.ResponseAPI(c, fiber.StatusBadRequest, err.Error(), nil, "")
	}
	next.Totals.Tokens = next.TotalTokens()

	ctx, cancel := context.WithTimeout(c.Context(), usageTimeout)
	defer cancel()
	old, err := u.Store.Get(ctx)
	if err != nil && !errors.Is(err, database.ErrUsageNotFound) {
		return usageFail(c, err)
	}
	if (old == nil) != (body.Previous == nil) || (old != nil && !old.UpdatedAt.Equal(*body.Previous)) {
		return util.ResponseAPI(c, fiber.StatusConflict, database.ErrUsageStale.Error(), nil, "")
	}
	if old != nil && !next.Covers(*old) {
		return util.ResponseAPI(c, fiber.StatusUnprocessableEntity, "The update would lower usage already counted", nil, "")
	}
	err = u.Store.Put(ctx, next, old)
	if errors.Is(err, database.ErrUsageStale) {
		return util.ResponseAPI(c, fiber.StatusConflict, err.Error(), nil, "")
	}
	if err != nil {
		return usageFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Claude usage stored", next.Totals, "")
}
