package middleware

import (
	"crypto/subtle"
	"os"

	"github.com/gofiber/fiber/v2"
)

// AdminAuth protege las rutas de administración exigiendo el header X-Admin-Key
// coincidente con la variable de entorno ADMIN_KEY.
func AdminAuth() fiber.Handler {
	return func(c *fiber.Ctx) error {
		adminKey := os.Getenv("ADMIN_KEY")
		if adminKey == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "No autorizado",
			})
		}

		providedKey := c.Get("X-Admin-Key")
		if subtle.ConstantTimeCompare([]byte(providedKey), []byte(adminKey)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "No autorizado",
			})
		}

		return c.Next()
	}
}
