package controllers

import (
	"database/sql"
	"log"
	"strings"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/crypto/bcrypt"
)

// LoginRequest representa los datos de entrada recibidos desde el cliente Wails
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// LoginResponse representa la respuesta exitosa con la licencia del cliente
type LoginResponse struct {
	UsuarioID      string `json:"usuario_id"`
	NombreGimnasio string `json:"nombre_gimnasio"`
	TipoPlan       string `json:"tipo_plan"`
	EstadoLicencia string `json:"estado_licencia"`
}

// verifyPassword valida la contraseña únicamente contra un hash bcrypt
func verifyPassword(storedHash, providedPassword string) bool {
	return bcrypt.CompareHashAndPassword([]byte(storedHash), []byte(providedPassword)) == nil
}

// Login maneja la autenticación y validación de licencias para clientes GMS
// Endpoint: POST /api/v1/login
func Login(c *fiber.Ctx) error {
	var req LoginRequest

	// Validar y parsear el cuerpo JSON
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)

	if req.Email == "" || req.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El email y la contraseña son obligatorios",
		})
	}

	// Consulta adaptada a las columnas reales de Neon:
	// - usuarios: id (uuid), email, password_hash, nombre_gimnasio
	// - licencias: usuario_id (uuid), tipo_plan, estado
	query := `
		SELECT 
			u.id::text,
			u.password_hash,
			COALESCE(u.nombre_gimnasio, ''),
			COALESCE(l.tipo_plan, 'FREE'),
			COALESCE(l.estado, 'ACTIVA')
		FROM usuarios u
		INNER JOIN licencias l ON u.id = l.usuario_id
		WHERE LOWER(u.email) = LOWER($1)
		ORDER BY l.id DESC
		LIMIT 1;
	`

	var (
		usuarioID      string
		dbPasswordHash string
		nombreGimnasio string
		tipoPlan       string
		estadoLicencia string
	)

	err := database.DB.QueryRow(query, req.Email).Scan(
		&usuarioID,
		&dbPasswordHash,
		&nombreGimnasio,
		&tipoPlan,
		&estadoLicencia,
	)

	if err == sql.ErrNoRows {
		// Usuario no encontrado o no tiene licencia asociada
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "Credenciales inválidas",
		})
	} else if err != nil {
		log.Printf("❌ Error al consultar la base de datos en Login: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	// Verificar la contraseña proporcionada contra el hash en base de datos
	if !verifyPassword(dbPasswordHash, req.Password) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "Credenciales inválidas",
		})
	}

	// Retornar los datos requeridos de la licencia
	return c.Status(fiber.StatusOK).JSON(LoginResponse{
		UsuarioID:      usuarioID,
		NombreGimnasio: nombreGimnasio,
		TipoPlan:       tipoPlan,
		EstadoLicencia: estadoLicencia,
	})
}
