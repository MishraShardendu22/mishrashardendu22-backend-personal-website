package controller

import (
	"crypto/subtle"
	"errors"

	"github.com/MishraShardendu22/models"
	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
	"github.com/kamva/mgm/v3"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func AdminRegisterAndLogin(c *fiber.Ctx, adminPass string, secret string) error {
	var req models.User

	if err := c.BodyParser(&req); err != nil {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Invalid request body", nil, "")
	}

	// One answer for every wrong login, so nobody learns which part was right.
	wrong := func() error {
		return util.ResponseAPI(c, fiber.StatusUnauthorized, "Wrong email or password", nil, "")
	}
	if adminPass == "" || subtle.ConstantTimeCompare([]byte(req.AdminPass), []byte(adminPass)) != 1 {
		return wrong()
	}
	req.AdminPass = ""

	if req.Email == "" || req.Password == "" {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "email and password are required", nil, "")
	}

	existing := &models.User{}
	err := mgm.Coll(existing).First(bson.M{"email": req.Email}, existing)
	if err == nil {
		if !util.CheckPassword(req.Password, existing.Password) {
			return wrong()
		}
		return adminSession(c, fiber.StatusAccepted, "User already exists", existing, secret)
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return util.ResponseAPI(c, fiber.StatusInternalServerError, "Failed to look up the admin", nil, "")
	}

	// The first login on an empty database creates the owner's account. After
	// that an unknown email is a wrong login, not a new admin.
	accounts, err := mgm.Coll(existing).CountDocuments(c.Context(), bson.M{}, options.Count().SetLimit(1))
	if err != nil {
		return util.ResponseAPI(c, fiber.StatusInternalServerError, "Failed to look up the admin", nil, "")
	}
	if accounts > 0 {
		return wrong()
	}
	req.Password = util.HashPassword(req.Password)
	if err := mgm.Coll(&req).Create(&req); err != nil {
		return util.ResponseAPI(c, fiber.StatusInternalServerError, "Failed to register admin", nil, "")
	}
	return adminSession(c, fiber.StatusCreated, "Admin registered successfully", &req, secret)
}

func adminSession(c *fiber.Ctx, status int, message string, user *models.User, secret string) error {
	token, err := util.GenerateJWT(user.ID.Hex(), user.Email, secret)
	if err != nil {
		return util.ResponseAPI(c, fiber.StatusInternalServerError, "Failed to sign in", nil, "")
	}
	user.Password = "" // never send the hash
	return util.ResponseAPI(c, status, message, user, token)
}

func AdminGet(c *fiber.Ctx) error {
	userId := c.Locals("user_id").(string)
	if userId == "" {
		return util.ResponseAPI(c, fiber.StatusUnauthorized, "Unauthorized", nil, "")
	}

	user := &models.User{}
	err := mgm.Coll(user).FindByID(userId, user)
	if err != nil {
		return util.ResponseAPI(c, fiber.StatusNotFound, "User not found", nil, "")
	}

	user.Password = "" // Don't return password hash
	return util.ResponseAPI(c, fiber.StatusOK, "User profile fetched successfully", user, "")
}
