package controllers

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"log"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"esphytechs-api/database"
	"esphytechs-api/middleware"
	"esphytechs-api/services"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// LoginRequest representa los datos de entrada recibidos desde el cliente Wails
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// LoginResponse representa la respuesta exitosa con la licencia del cliente y su JWT
type LoginResponse struct {
	Token            string  `json:"token"`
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
	Token            string  `json:"token,omitempty"`
	UsuarioID        string  `json:"usuario_id"`
	TipoPlan         string  `json:"tipo_plan"`
	EstadoLicencia   string  `json:"estado_licencia"`
	FechaInicioPro   *string `json:"fecha_inicio_pro"`
	FechaVencimiento *string `json:"fecha_vencimiento"`
}

// ForgotPasswordRequest representa la solicitud de código OTP por correo
type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

// ResetPasswordRequest representa la solicitud de cambio de contraseña mediante OTP
type ResetPasswordRequest struct {
	Email       string `json:"email"`
	Code        string `json:"code"`
	NewPassword string `json:"new_password"`
}

// CambiarCorreoRequest representa la solicitud autenticada para cambiar el correo electrónico
type CambiarCorreoRequest struct {
	CurrentPassword string `json:"current_password"`
	NewEmail        string `json:"new_email"`
}

// CambiarPasswordRequest representa la solicitud autenticada para cambiar la contraseña
type CambiarPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// formatNullTime convierte un sql.NullTime a puntero string ISO 8601 (RFC3339) o nil
func formatNullTime(nt sql.NullTime) *string {
	if !nt.Valid {
		return nil
	}
	formatted := nt.Time.UTC().Format(time.RFC3339)
	return &formatted
}

// isValidEmail valida el formato RFC 5322 de un correo electrónico sin nombres embebidos
func isValidEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email
}

// evaluarVencimientoLicencia verifica al vuelo si una licencia PRO activa ya venció.
// Usa un UPDATE condicional para evitar condiciones de carrera con renovaciones concurrentes.
func evaluarVencimientoLicencia(licenciaID int64, tipoPlan, estado string, fechaVencimiento sql.NullTime) string {
	if tipoPlan == "PRO" && estado == "ACTIVA" && fechaVencimiento.Valid && fechaVencimiento.Time.UTC().Before(time.Now().UTC()) {
		res, err := database.DB.Exec(
			`UPDATE licencias SET estado = 'VENCIDA', actualizado_en = NOW() WHERE id = $1 AND estado = 'ACTIVA' AND fecha_vencimiento IS NOT NULL AND fecha_vencimiento < NOW()`,
			licenciaID,
		)
		if err != nil {
			log.Printf("⚠️ Error al actualizar estado a VENCIDA para licencia %d: %v", licenciaID, err)
			return "VENCIDA"
		}
		if rows, err := res.RowsAffected(); err == nil && rows == 0 {
			var currentEstado string
			if err := database.DB.QueryRow(`SELECT COALESCE(estado, 'ACTIVA') FROM licencias WHERE id = $1`, licenciaID).Scan(&currentEstado); err == nil {
				return currentEstado
			}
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

	if req.Email == "" || req.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El email y la contraseña son obligatorios",
		})
	}

	if !isValidEmail(req.Email) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El formato del correo electrónico no es válido",
		})
	}

	if len([]byte(req.Password)) > 72 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña no puede superar los 72 bytes",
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

	token, err := middleware.GenerateUserToken(usuarioID)
	if err != nil {
		log.Printf("❌ Error al generar JWT en Login: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	// Retornar los datos requeridos de la licencia junto al JWT
	return c.Status(fiber.StatusOK).JSON(LoginResponse{
		Token:            token,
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

	if req.NombreGimnasio == "" || req.Email == "" || req.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Todos los campos (nombre_gimnasio, email, password) son obligatorios",
		})
	}

	if !isValidEmail(req.Email) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El formato del correo electrónico no es válido",
		})
	}

	if len(req.Password) < 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña debe tener al menos 6 caracteres",
		})
	}

	if len([]byte(req.Password)) > 72 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña no puede superar los 72 bytes",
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

	token, err := middleware.GenerateUserToken(usuarioID)
	if err != nil {
		log.Printf("❌ Error al generar JWT en Register: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(LoginResponse{
		Token:          token,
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

	authUserID, _ := c.Locals("usuario_id").(string)
	if authUserID != usuarioIDParam {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "No tienes permiso para acceder a este recurso",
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

	// Sliding session: si al JWT le quedan menos de 30 días, emitir un token renovado por 90 días
	if renewedToken := middleware.MaybeRenewUserToken(c); renewedToken != "" {
		resp.Token = renewedToken
	}

	return c.Status(fiber.StatusOK).JSON(resp)
}

func generateOTPCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// ForgotPassword genera un código OTP de 6 dígitos válido por 15 minutos, lo guarda hasheado y lo envía por SMTP.
// Siempre responde 200 OK genérico para no filtrar si un correo existe.
// Endpoints: POST /api/auth/forgot-password y POST /api/v1/forgot-password
func ForgotPassword(c *fiber.Ctx) error {
	var req ForgotPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.Email = strings.TrimSpace(req.Email)
	if req.Email == "" || !isValidEmail(req.Email) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Debes proporcionar un correo electrónico válido",
		})
	}

	genericResp := fiber.Map{
		"message": "Si el correo está registrado, recibirás un código de recuperación en breve.",
	}

	var (
		usuarioID      string
		userEmail      string
		nombreGimnasio string
	)
	err := database.DB.QueryRow(`
		SELECT id::text, email, COALESCE(nombre_gimnasio, '')
		FROM usuarios
		WHERE LOWER(email) = LOWER($1)
		LIMIT 1;
	`, req.Email).Scan(&usuarioID, &userEmail, &nombreGimnasio)

	if err == sql.ErrNoRows {
		// No revelar que el correo no existe
		return c.Status(fiber.StatusOK).JSON(genericResp)
	} else if err != nil {
		log.Printf("❌ Error al consultar usuario en ForgotPassword: %v", err)
		return c.Status(fiber.StatusOK).JSON(genericResp)
	}

	code, err := generateOTPCode()
	if err != nil {
		log.Printf("❌ Error al generar código OTP en ForgotPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	codeHash, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al hashear código OTP en ForgotPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	expiresAt := time.Now().UTC().Add(15 * time.Minute)
	if _, err := database.DB.Exec(`
		UPDATE usuarios
		SET reset_code = $1,
		    reset_code_expires_at = $2
		WHERE id = $3;
	`, string(codeHash), expiresAt, usuarioID); err != nil {
		log.Printf("❌ Error al guardar código OTP en ForgotPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if err := services.SendResetCodeEmail(userEmail, nombreGimnasio, code); err != nil {
		log.Printf("⚠️ Error al enviar correo OTP a %s: %v", userEmail, err)
	}

	return c.Status(fiber.StatusOK).JSON(genericResp)
}

// ResetPassword valida el código OTP y su expiración, actualiza la contraseña y limpia el código.
// Endpoints: POST /api/auth/reset-password y POST /api/v1/reset-password
func ResetPassword(c *fiber.Ctx) error {
	var req ResetPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.Email = strings.TrimSpace(req.Email)
	req.Code = strings.TrimSpace(req.Code)

	if req.Email == "" || req.Code == "" || req.NewPassword == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos email, code y new_password son obligatorios",
		})
	}

	if !isValidEmail(req.Email) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El formato del correo electrónico no es válido",
		})
	}

	if len(req.Code) != 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Código inválido o expirado",
		})
	}

	if len(req.NewPassword) < 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La nueva contraseña debe tener al menos 6 caracteres",
		})
	}

	if len([]byte(req.NewPassword)) > 72 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña no puede superar los 72 bytes",
		})
	}

	var (
		usuarioID string
		resetCode sql.NullString
		expiresAt sql.NullTime
	)

	err := database.DB.QueryRow(`
		SELECT id::text, reset_code, reset_code_expires_at
		FROM usuarios
		WHERE LOWER(email) = LOWER($1)
		LIMIT 1;
	`, req.Email).Scan(&usuarioID, &resetCode, &expiresAt)

	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Código inválido o expirado",
		})
	} else if err != nil {
		log.Printf("❌ Error al consultar usuario en ResetPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if !resetCode.Valid || resetCode.String == "" || !expiresAt.Valid || time.Now().UTC().After(expiresAt.Time.UTC()) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Código inválido o expirado",
		})
	}

	if err := bcrypt.CompareHashAndPassword([]byte(resetCode.String), []byte(req.Code)); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Código inválido o expirado",
		})
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al hashear nueva contraseña en ResetPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if _, err := database.DB.Exec(`
		UPDATE usuarios
		SET password_hash = $1,
		    reset_code = NULL,
		    reset_code_expires_at = NULL
		WHERE id = $2;
	`, string(newHash), usuarioID); err != nil {
		log.Printf("❌ Error al actualizar contraseña en ResetPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Contraseña actualizada correctamente",
	})
}

// CambiarCorreo permite al usuario autenticado actualizar su correo electrónico validando su contraseña actual
// Endpoint: PUT /api/v1/auth/cambiar-correo (protegido por JWT)
func CambiarCorreo(c *fiber.Ctx) error {
	authUserID, _ := c.Locals("usuario_id").(string)
	if authUserID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "No autorizado",
		})
	}

	var req CambiarCorreoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	newEmail := strings.ToLower(strings.TrimSpace(req.NewEmail))
	if req.CurrentPassword == "" || newEmail == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos current_password y new_email son obligatorios",
		})
	}

	if !isValidEmail(newEmail) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El formato del nuevo correo electrónico no es válido",
		})
	}

	if len([]byte(req.CurrentPassword)) > 72 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña actual no puede superar los 72 bytes",
		})
	}

	var (
		dbPasswordHash string
		nombreGimnasio string
	)
	err := database.DB.QueryRow(`
		SELECT password_hash, COALESCE(nombre_gimnasio, '')
		FROM usuarios
		WHERE id = $1
		LIMIT 1;
	`, authUserID).Scan(&dbPasswordHash, &nombreGimnasio)
	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Usuario no encontrado",
		})
	} else if err != nil {
		log.Printf("❌ Error al consultar usuario en CambiarCorreo: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if !verifyPassword(dbPasswordHash, req.CurrentPassword) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "La contraseña actual es incorrecta",
		})
	}

	var exists bool
	if err := database.DB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM usuarios WHERE LOWER(email) = LOWER($1) AND id <> $2);
	`, newEmail, authUserID).Scan(&exists); err != nil {
		log.Printf("❌ Error al verificar duplicado de correo en CambiarCorreo: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	if exists {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "Este correo ya está registrado por otro usuario",
		})
	}

	if _, err := database.DB.Exec(`
		UPDATE usuarios
		SET email = $1,
		    reset_code = NULL,
		    reset_code_expires_at = NULL
		WHERE id = $2;
	`, newEmail, authUserID); err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": "Este correo ya está registrado por otro usuario",
			})
		}
		log.Printf("❌ Error al actualizar correo en CambiarCorreo: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	newToken, err := middleware.GenerateUserToken(authUserID)
	if err != nil {
		log.Printf("❌ Error al generar JWT en CambiarCorreo: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"token":           newToken,
		"usuario_id":      authUserID,
		"email":           newEmail,
		"nombre_gimnasio": nombreGimnasio,
		"message":         "Correo electrónico actualizado correctamente",
	})
}

// CambiarPassword permite al usuario autenticado cambiar su contraseña validando la contraseña actual
// Endpoint: PUT /api/v1/auth/cambiar-password (protegido por JWT)
func CambiarPassword(c *fiber.Ctx) error {
	authUserID, _ := c.Locals("usuario_id").(string)
	if authUserID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "No autorizado",
		})
	}

	var req CambiarPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	if req.CurrentPassword == "" || req.NewPassword == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos current_password y new_password son obligatorios",
		})
	}

	if len(req.NewPassword) < 6 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La nueva contraseña debe tener al menos 6 caracteres",
		})
	}

	if len([]byte(req.CurrentPassword)) > 72 || len([]byte(req.NewPassword)) > 72 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "La contraseña no puede superar los 72 bytes",
		})
	}

	var dbPasswordHash string
	err := database.DB.QueryRow(`
		SELECT password_hash
		FROM usuarios
		WHERE id = $1
		LIMIT 1;
	`, authUserID).Scan(&dbPasswordHash)
	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Usuario no encontrado",
		})
	} else if err != nil {
		log.Printf("❌ Error al consultar usuario en CambiarPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if !verifyPassword(dbPasswordHash, req.CurrentPassword) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "La contraseña actual es incorrecta",
		})
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al hashear nueva contraseña en CambiarPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if _, err := database.DB.Exec(`
		UPDATE usuarios
		SET password_hash = $1,
		    reset_code = NULL,
		    reset_code_expires_at = NULL
		WHERE id = $2;
	`, string(newHash), authUserID); err != nil {
		log.Printf("❌ Error al actualizar contraseña en CambiarPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	newToken, err := middleware.GenerateUserToken(authUserID)
	if err != nil {
		log.Printf("❌ Error al generar JWT en CambiarPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"token":   newToken,
		"message": "Contraseña actualizada correctamente",
	})
}
