package controllers

import (
	"database/sql"
	"log"
	"strings"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// AdminUsuarioItem representa un usuario junto con su licencia más reciente para el panel admin
type AdminUsuarioItem struct {
	UsuarioID      string `json:"usuario_id"`
	NombreGimnasio string `json:"nombre_gimnasio"`
	Email          string `json:"email"`
	TipoPlan       string `json:"tipo_plan"`
	EstadoLicencia string `json:"estado_licencia"`
}

// UpdateLicenciaRequest representa el payload para actualizar el plan y estado de una licencia
type UpdateLicenciaRequest struct {
	TipoPlan string `json:"tipo_plan"`
	Estado   string `json:"estado"`
}

// AdminCreateUsuarioRequest representa el payload para crear un gimnasio desde el panel admin
type AdminCreateUsuarioRequest struct {
	NombreGimnasio string `json:"nombre_gimnasio"`
	Email          string `json:"email"`
	Password       string `json:"password"`
	TipoPlan       string `json:"tipo_plan"`
	Estado         string `json:"estado"`
}

func isValidTipoPlan(plan string) bool {
	return plan == "FREE" || plan == "PRO"
}

func isValidEstadoLicencia(estado string) bool {
	return estado == "ACTIVA" || estado == "VENCIDA" || estado == "SUSPENDIDA"
}

// AdminListUsuarios lista todos los usuarios con su licencia más reciente, ordenados por más recientes primero
// Endpoint: GET /api/v1/admin/usuarios
func AdminListUsuarios(c *fiber.Ctx) error {
	query := `
		SELECT
			u.id::text,
			COALESCE(u.nombre_gimnasio, ''),
			u.email,
			COALESCE(l.tipo_plan, 'FREE'),
			COALESCE(l.estado, 'ACTIVA')
		FROM usuarios u
		LEFT JOIN LATERAL (
			SELECT tipo_plan, estado
			FROM licencias
			WHERE usuario_id = u.id
			ORDER BY id DESC
			LIMIT 1
		) l ON true
		ORDER BY u.creado_en DESC NULLS LAST, u.id DESC;
	`

	rows, err := database.DB.Query(query)
	if err != nil {
		log.Printf("❌ Error al listar usuarios en AdminListUsuarios: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer rows.Close()

	usuarios := make([]AdminUsuarioItem, 0)
	for rows.Next() {
		var item AdminUsuarioItem
		if err := rows.Scan(
			&item.UsuarioID,
			&item.NombreGimnasio,
			&item.Email,
			&item.TipoPlan,
			&item.EstadoLicencia,
		); err != nil {
			log.Printf("❌ Error al escanear usuario en AdminListUsuarios: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
		usuarios = append(usuarios, item)
	}

	if err := rows.Err(); err != nil {
		log.Printf("❌ Error al iterar filas en AdminListUsuarios: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(usuarios)
}

// AdminUpdateLicencia actualiza el tipo_plan y estado de la licencia más reciente de un usuario
// Endpoint: PATCH /api/v1/admin/licencias/:usuario_id
func AdminUpdateLicencia(c *fiber.Ctx) error {
	usuarioIDParam := strings.TrimSpace(c.Params("usuario_id"))
	if usuarioIDParam == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El parámetro usuario_id es obligatorio",
		})
	}

	var req UpdateLicenciaRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.TipoPlan = strings.ToUpper(strings.TrimSpace(req.TipoPlan))
	req.Estado = strings.ToUpper(strings.TrimSpace(req.Estado))

	if !isValidTipoPlan(req.TipoPlan) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "tipo_plan inválido; valores permitidos: FREE, PRO",
		})
	}

	if !isValidEstadoLicencia(req.Estado) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "estado inválido; valores permitidos: ACTIVA, VENCIDA, SUSPENDIDA",
		})
	}

	query := `
		UPDATE licencias
		SET tipo_plan = $1,
		    estado = $2,
		    actualizado_en = NOW()
		WHERE id = (
			SELECT id
			FROM licencias
			WHERE usuario_id = $3
			ORDER BY id DESC
			LIMIT 1
		)
		RETURNING usuario_id::text, tipo_plan, estado;
	`

	var resp LicenciaResponse
	err := database.DB.QueryRow(query, req.TipoPlan, req.Estado, usuarioIDParam).Scan(
		&resp.UsuarioID,
		&resp.TipoPlan,
		&resp.EstadoLicencia,
	)

	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Licencia no encontrada para este usuario",
		})
	} else if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Licencia no encontrada para este usuario",
			})
		}
		log.Printf("❌ Error al actualizar licencia en AdminUpdateLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(resp)
}

// AdminCreateUsuario permite crear un gimnasio manualmente desde el panel con plan y estado elegidos
// Endpoint: POST /api/v1/admin/usuarios
func AdminCreateUsuario(c *fiber.Ctx) error {
	var req AdminCreateUsuarioRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.NombreGimnasio = strings.TrimSpace(req.NombreGimnasio)
	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)
	req.TipoPlan = strings.ToUpper(strings.TrimSpace(req.TipoPlan))
	req.Estado = strings.ToUpper(strings.TrimSpace(req.Estado))

	if req.TipoPlan == "" {
		req.TipoPlan = "FREE"
	}
	if req.Estado == "" {
		req.Estado = "ACTIVA"
	}

	if req.NombreGimnasio == "" || req.Email == "" || req.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos nombre_gimnasio, email y password son obligatorios",
		})
	}

	if len(req.Password) < 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña debe tener al menos 6 caracteres",
		})
	}

	if !isValidTipoPlan(req.TipoPlan) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "tipo_plan inválido; valores permitidos: FREE, PRO",
		})
	}

	if !isValidEstadoLicencia(req.Estado) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "estado inválido; valores permitidos: ACTIVA, VENCIDA, SUSPENDIDA",
		})
	}

	var exists bool
	if err := database.DB.QueryRow(
		`SELECT EXISTS(SELECT 1 FROM usuarios WHERE LOWER(email) = LOWER($1))`,
		req.Email,
	).Scan(&exists); err != nil {
		log.Printf("❌ Error al verificar correo existente en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if exists {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "Este correo ya está registrado",
		})
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al generar hash bcrypt en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	tx, err := database.DB.Begin()
	if err != nil {
		log.Printf("❌ Error al iniciar transacción en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer tx.Rollback()

	emailNormalized := strings.ToLower(req.Email)
	var usuarioID string
	err = tx.QueryRow(`
		INSERT INTO usuarios (id, email, password_hash, nombre_gimnasio)
		VALUES (gen_random_uuid(), $1, $2, $3)
		RETURNING id::text;
	`, emailNormalized, string(hashedPassword), req.NombreGimnasio).Scan(&usuarioID)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": "Este correo ya está registrado",
			})
		}
		log.Printf("❌ Error al insertar usuario en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if _, err := tx.Exec(`
		INSERT INTO licencias (usuario_id, tipo_plan, estado)
		VALUES ($1, $2, $3);
	`, usuarioID, req.TipoPlan, req.Estado); err != nil {
		log.Printf("❌ Error al crear licencia en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if err := tx.Commit(); err != nil {
		log.Printf("❌ Error al confirmar transacción en AdminCreateUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(AdminUsuarioItem{
		UsuarioID:      usuarioID,
		NombreGimnasio: req.NombreGimnasio,
		Email:          emailNormalized,
		TipoPlan:       req.TipoPlan,
		EstadoLicencia: req.Estado,
	})
}
