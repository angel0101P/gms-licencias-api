package middleware

import (
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

const userTokenTTL = 30 * 24 * time.Hour

// ValidateJWTSecret verifica al arranque que JWT_SECRET esté configurada
func ValidateJWTSecret() {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		log.Fatal("❌ ERROR: La variable de entorno JWT_SECRET no está configurada")
	}
}

func getJWTSecret() ([]byte, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return nil, errors.New("JWT_SECRET no configurada")
	}
	return []byte(secret), nil
}

// GenerateUserToken genera un JWT HS256 con sub = usuarioID y expiración de 30 días
func GenerateUserToken(usuarioID string) (string, error) {
	secret, err := getJWTSecret()
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	claims := jwt.RegisteredClaims{
		Subject:   usuarioID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(userTokenTTL)),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(secret)
}

// UserAuth valida el header Authorization: Bearer <token> y guarda usuario_id en c.Locals("usuario_id")
func UserAuth() fiber.Handler {
	return func(c *fiber.Ctx) error {
		authHeader := strings.TrimSpace(c.Get("Authorization"))
		if authHeader == "" || !strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Token de autenticación requerido",
			})
		}

		tokenStr := strings.TrimSpace(authHeader[7:])
		if tokenStr == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Token de autenticación requerido",
			})
		}

		secret, err := getJWTSecret()
		if err != nil {
			log.Printf("❌ ERROR: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		var claims jwt.RegisteredClaims
		parsed, err := jwt.ParseWithClaims(tokenStr, &claims, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, errors.New("método de firma inválido")
			}
			return secret, nil
		})

		if err != nil || !parsed.Valid || strings.TrimSpace(claims.Subject) == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Token inválido o expirado",
			})
		}

		c.Locals("usuario_id", claims.Subject)
		return c.Next()
	}
}
