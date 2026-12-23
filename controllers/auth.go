package controllers

import (
	"database/sql"
	"log"
	"strings"
	"time"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// LoginRequest representa los datos de entrada recibidos desde el cliente Wails
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// LoginResponse representa la respuesta exitosa con la licencia del cliente
type LoginResponse struct {
	UsuarioID        string  `json:"usuario_id"`
	NombreGimnasio   string  `json:"nombre_gimnasio"`
	TipoPlan         string  `json:"tipo_plan"`
	EstadoLicencia   string  `json:"estado_licencia"`
	FechaInicioPro   *string `json:"fecha_inicio_pro"`
	FechaVencimiento *string `json:"fecha_vencimiento"`
}

// RegisterRequest representa los datos de entrada para registrar un nuevo gimnasio
type RegisterRequest struct {
	NombreGimnasio string `json:"nombre_gimnasio"`
	Email          string `json:"email"`
	Password       string `json:"password"`
}

// LicenciaResponse representa la respuesta al consultar el estado de licencia de un usuario
type LicenciaResponse struct {
	UsuarioID        string  `json:"usuario_id"`
	TipoPlan         string  `json:"tipo_plan"`
	EstadoLicencia   string  `json:"estado_licencia"`
	FechaInicioPro   *string `json:"fecha_inicio_pro"`
	FechaVencimiento *string `json:"fecha_vencimiento"`
}

// formatNullTime convierte un sql.NullTime a puntero string ISO 8601 (RFC3339) o nil
func formatNullTime(nt sql.NullTime) *string {
	if !nt.Valid {
		return nil
	}
	formatted := nt.Time.UTC().Format(time.RFC3339)
	return &formatted
}

// evaluarVencimientoLicencia verifica al vuelo si una licencia PRO activa ya venció.
// Si venció, actualiza la fila en Neon a 'VENCIDA' y retorna "VENCIDA".
func evaluarVencimientoLicencia(licenciaID int64, tipoPlan, estado string, fechaVencimiento sql.NullTime) string {
	if tipoPlan == "PRO" && estado == "ACTIVA" && fechaVencimiento.Valid && fechaVencimiento.Time.UTC().Before(time.Now().UTC()) {
		if _, err := database.DB.Exec(
			`UPDATE licencias SET estado = 'VENCIDA', actualizado_en = NOW() WHERE id = $1`,
			licenciaID,
		); err != nil {
			log.Printf("⚠️ Error al actualizar estado a VENCIDA para licencia %d: %v", licenciaID, err)
		}
		return "VENCIDA"
	}
	return estado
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
			l.id,
			u.id::text,
			u.password_hash,
			COALESCE(u.nombre_gimnasio, ''),
			COALESCE(l.tipo_plan, 'FREE'),
			COALESCE(l.estado, 'ACTIVA'),
			l.fecha_inicio_pro,
			l.fecha_vencimiento
		FROM usuarios u
		INNER JOIN licencias l ON u.id = l.usuario_id
		WHERE LOWER(u.email) = LOWER($1)
		ORDER BY l.id DESC
		LIMIT 1;
	`

	var (
		licenciaID       int64
		usuarioID        string
		dbPasswordHash   string
		nombreGimnasio   string
		tipoPlan         string
		estadoLicencia   string
		fechaInicioPro   sql.NullTime
		fechaVencimiento sql.NullTime
	)

	err := database.DB.QueryRow(query, req.Email).Scan(
		&licenciaID,
		&usuarioID,
		&dbPasswordHash,
		&nombreGimnasio,
		&tipoPlan,
		&estadoLicencia,
		&fechaInicioPro,
		&fechaVencimiento,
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

	// Evaluar vencimiento automático al vuelo
	estadoLicencia = evaluarVencimientoLicencia(licenciaID, tipoPlan, estadoLicencia, fechaVencimiento)

	// Retornar los datos requeridos de la licencia
	return c.Status(fiber.StatusOK).JSON(LoginResponse{
		UsuarioID:        usuarioID,
		NombreGimnasio:   nombreGimnasio,
		TipoPlan:         tipoPlan,
		EstadoLicencia:   estadoLicencia,
		FechaInicioPro:   formatNullTime(fechaInicioPro),
		FechaVencimiento: formatNullTime(fechaVencimiento),
	})
}

// Register crea una cuenta gratuita de gimnasio junto con su licencia inicial FREE/ACTIVA
// Endpoint: POST /api/v1/register
func Register(c *fiber.Ctx) error {
	var req RegisterRequest

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.NombreGimnasio = strings.TrimSpace(req.NombreGimnasio)
	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)

	if req.NombreGimnasio == "" || req.Email == "" || req.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Todos los campos (nombre_gimnasio, email, password) son obligatorios",
		})
	}

	if len(req.Password) < 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña debe tener al menos 6 caracteres",
		})
	}

	// Verificar si el correo ya existe (insensible a mayúsculas/minúsculas)
	var exists bool
	if err := database.DB.QueryRow(
		`SELECT EXISTS(SELECT 1 FROM usuarios WHERE LOWER(email) = LOWER($1))`,
		req.Email,
	).Scan(&exists); err != nil {
		log.Printf("❌ Error al verificar correo existente en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if exists {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "Este correo ya está registrado",
		})
	}

	// Hashear contraseña con bcrypt
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al generar hash bcrypt en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	// Insertar usuario y licencia inicial dentro de una transacción atómica
	tx, err := database.DB.Begin()
	if err != nil {
		log.Printf("❌ Error al iniciar transacción en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer tx.Rollback()

	var usuarioID string
	err = tx.QueryRow(`
		INSERT INTO usuarios (id, email, password_hash, nombre_gimnasio)
		VALUES (gen_random_uuid(), $1, $2, $3)
		RETURNING id::text;
	`, strings.ToLower(req.Email), string(hashedPassword), req.NombreGimnasio).Scan(&usuarioID)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": "Este correo ya está registrado",
			})
		}
		log.Printf("❌ Error al insertar usuario en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	const (
		tipoPlanDefault = "FREE"
		estadoDefault   = "ACTIVA"
	)

	if _, err := tx.Exec(`
		INSERT INTO licencias (usuario_id, tipo_plan, estado)
		VALUES ($1, $2, $3);
	`, usuarioID, tipoPlanDefault, estadoDefault); err != nil {
		log.Printf("❌ Error al crear licencia inicial en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if err := tx.Commit(); err != nil {
		log.Printf("❌ Error al confirmar transacción en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(LoginResponse{
		UsuarioID:      usuarioID,
		NombreGimnasio: req.NombreGimnasio,
		TipoPlan:       tipoPlanDefault,
		EstadoLicencia: estadoDefault,
	})
}

// GetLicencia consulta la licencia más reciente de un usuario para sincronización silenciosa
// Endpoint: GET /api/v1/licencia/:usuario_id
func GetLicencia(c *fiber.Ctx) error {
	usuarioIDParam := strings.TrimSpace(c.Params("usuario_id"))
	if usuarioIDParam == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El parámetro usuario_id es obligatorio",
		})
	}

	query := `
		SELECT 
			id,
			usuario_id::text,
			COALESCE(tipo_plan, 'FREE'),
			COALESCE(estado, 'ACTIVA'),
			fecha_inicio_pro,
			fecha_vencimiento
		FROM licencias
		WHERE usuario_id = $1
		ORDER BY id DESC
		LIMIT 1;
	`

	var (
		licenciaID       int64
		resp             LicenciaResponse
		fechaInicioPro   sql.NullTime
		fechaVencimiento sql.NullTime
	)
	err := database.DB.QueryRow(query, usuarioIDParam).Scan(
		&licenciaID,
		&resp.UsuarioID,
		&resp.TipoPlan,
		&resp.EstadoLicencia,
		&fechaInicioPro,
		&fechaVencimiento,
	)

	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Licencia no encontrada",
		})
	} else if err != nil {
		// Manejar formato de UUID inválido como 404 para no exponer detalles SQL
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Licencia no encontrada",
			})
		}
		log.Printf("❌ Error al consultar licencia en GetLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	// Evaluar vencimiento automático al vuelo
	resp.EstadoLicencia = evaluarVencimientoLicencia(licenciaID, resp.TipoPlan, resp.EstadoLicencia, fechaVencimiento)
	resp.FechaInicioPro = formatNullTime(fechaInicioPro)
	resp.FechaVencimiento = formatNullTime(fechaVencimiento)

	return c.Status(fiber.StatusOK).JSON(resp)
}
