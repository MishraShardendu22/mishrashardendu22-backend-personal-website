package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestLoginLimit(t *testing.T) {
	app := fiber.New()
	app.Post("/login", LoginLimit(), func(c *fiber.Ctx) error {
		if c.Query("pass") == "right" {
			return c.SendStatus(fiber.StatusAccepted)
		}
		return c.SendStatus(fiber.StatusUnauthorized)
	})
	login := func(ip, pass string) int {
		req := httptest.NewRequest("POST", "/login?pass="+pass, nil)
		req.Header.Set("CF-Connecting-IP", ip)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}
	want := func(what string, got, want int) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: got %d, want %d", what, got, want)
		}
	}

	for range loginTries * 2 {
		want("a correct login never counts", login("192.0.2.1", "right"), 202)
	}
	for range loginTries {
		want("a wrong try", login("192.0.2.1", "wrong"), 401)
	}
	want("one try too many", login("192.0.2.1", "wrong"), 429)
	want("a lucky guess after that", login("192.0.2.1", "right"), 429)
	want("another visitor", login("192.0.2.2", "right"), 202)
}
