package util

import "github.com/gofiber/fiber/v2"

// ClientIP is the visitor's own address. In production every request arrives
// through Cloudflare, so c.IP() is a proxy shared by all visitors. Cloudflare
// sets this header itself and refuses requests that try to bring their own.
func ClientIP(c *fiber.Ctx) string {
	if ip := c.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	return c.IP()
}
