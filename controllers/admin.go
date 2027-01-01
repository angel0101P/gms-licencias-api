package controllers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

var (
	// ErrDuracionInvalida se retorna cuando la duración no es "1_mes" ni "1_anio"
	ErrDuracionInvalida = errors.New("duracion inválida; valores permitidos: 1_mes, 1_anio")
	// ErrLicenciaNoEncontrada se retorna cuando el usuario no tiene una licencia registrada
	ErrLicenciaNoEncontrada = errors.New("licencia no encontrada para este usuario")
)

// AdminPagoItem representa un pago con datos del gimnasio para el panel de administración
type AdminPagoItem struct {
	ID             int64   `json:"id"`
	UsuarioID      string  `json:"usuario_id"`
	NombreGimnasio string  `json:"nombre_gimnasio"`
	Email          string  `json:"email"`
	MetodoPago     string  `json:"metodo_pago"`
	Duracion       string  `json:"duracion"`
	MontoUSD       float64 `json:"monto_usd"`
	Referencia     string  `json:"referencia"`
	DatosEmisor    string  `json:"datos_emisor"`
	Estado         string  `json:"estado"`
	CreadoEn       string  `json:"creado_en"`
	ActualizadoEn  *string `json:"actualizado_en"`
}

// UpdatePagoRequest representa la acción del administrador sobre un pago pendiente
type UpdatePagoRequest struct {
	Accion string `json:"accion"`
}

// AdminUsuarioItem representa un usuario junto con su licencia más reciente para el panel admin
type AdminUsuarioItem struct {
	UsuarioID        string  `json:"usuario_id"`
	NombreGimnasio   string  `json:"nombre_gimnasio"`
	Email            string  `json:"email"`
	TipoPlan         string  `json:"tipo_plan"`
	EstadoLicencia   string  `json:"estado_licencia"`
	FechaInicioPro   *string `json:"fecha_inicio_pro"`
	FechaVencimiento *string `json:"fecha_vencimiento"`
}

// UpdateLicenciaRequest representa el payload para actualizar el plan, estado o duración de una licencia
type UpdateLicenciaRequest struct {
	TipoPlan string `json:"tipo_plan"`
	Estado   string `json:"estado"`
	Duracion string `json:"duracion"`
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

// formatFechaLegible convierte un puntero RFC3339 a DD/MM/YYYY para mensajes de notificación
func formatFechaLegible(isoPtr *string) string {
	if isoPtr == nil || *isoPtr == "" {
		return "sin fecha"
	}
	t, err := time.Parse(time.RFC3339, *isoPtr)
	if err != nil {
		return *isoPtr
	}
	return t.UTC().Format("02/01/2006")
}

// crearNotificacion inserta una notificación in-app para un usuario dentro de una transacción SQL.
// Nota: usuarioID es string (UUID) para coincidir con el tipo real de usuarios.id en Neon.
func crearNotificacion(tx *sql.Tx, usuarioID string, titulo, mensaje, tipo string) error {
	tipo = strings.ToUpper(strings.TrimSpace(tipo))
	if tipo != "EXITO" && tipo != "ALERTA" && tipo != "INFO" {
		tipo = "INFO"
	}
	_, err := tx.Exec(`
		INSERT INTO notificaciones (usuario_id, titulo, mensaje, tipo)
		VALUES ($1, $2, $3, $4);
	`, usuarioID, titulo, mensaje, tipo)
	return err
}

// ExtenderLicenciaProTx activa o extiende la licencia PRO más reciente de un usuario dentro de una transacción SQL.
// "1_mes" = +30 días, "1_anio" = +365 días.
// Si ya estaba en PRO ACTIVA con fecha futura, acumula días sobre su fecha_vencimiento actual conservando fecha_inicio_pro.
// En cualquier otro caso (FREE, VENCIDA, SUSPENDIDA o sin fecha), inicia desde NOW().
func ExtenderLicenciaProTx(tx *sql.Tx, usuarioID string, duracion string) (*LicenciaResponse, error) {
	duracion = strings.ToLower(strings.TrimSpace(duracion))
	var dias int
	switch duracion {
	case "1_mes":
		dias = 30
	case "1_anio":
		dias = 365
	default:
		return nil, ErrDuracionInvalida
	}

	var (
		licenciaID int64
		curPlan    string
		curEstado  string
		curInicio  sql.NullTime
		curVenc    sql.NullTime
	)

	err := tx.QueryRow(`
		SELECT id, COALESCE(tipo_plan, 'FREE'), COALESCE(estado, 'ACTIVA'), fecha_inicio_pro, fecha_vencimiento
		FROM licencias
		WHERE usuario_id = $1
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE;
	`, usuarioID).Scan(&licenciaID, &curPlan, &curEstado, &curInicio, &curVenc)

	if err == sql.ErrNoRows {
		return nil, ErrLicenciaNoEncontrada
	} else if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return nil, ErrLicenciaNoEncontrada
		}
		return nil, err
	}

	now := time.Now().UTC()
	var (
		newInicio sql.NullTime
		newVenc   sql.NullTime
	)

	if curPlan == "PRO" && curEstado == "ACTIVA" && curVenc.Valid && curVenc.Time.UTC().After(now) {
		newVenc = sql.NullTime{Time: curVenc.Time.UTC().AddDate(0, 0, dias), Valid: true}
		if curInicio.Valid {
			newInicio = curInicio
		} else {
			newInicio = sql.NullTime{Time: now, Valid: true}
		}
	} else {
		newInicio = sql.NullTime{Time: now, Valid: true}
		newVenc = sql.NullTime{Time: now.AddDate(0, 0, dias), Valid: true}
	}

	var (
		resp        LicenciaResponse
		savedInicio sql.NullTime
		savedVenc   sql.NullTime
	)

	err = tx.QueryRow(`
		UPDATE licencias
		SET tipo_plan = 'PRO',
		    estado = 'ACTIVA',
		    fecha_inicio_pro = $1,
		    fecha_vencimiento = $2,
		    actualizado_en = NOW()
		WHERE id = $3
		RETURNING usuario_id::text, tipo_plan, estado, fecha_inicio_pro, fecha_vencimiento;
	`, newInicio, newVenc, licenciaID).Scan(
		&resp.UsuarioID,
		&resp.TipoPlan,
		&resp.EstadoLicencia,
		&savedInicio,
		&savedVenc,
	)
	if err != nil {
		return nil, err
	}

	resp.FechaInicioPro = formatNullTime(savedInicio)
	resp.FechaVencimiento = formatNullTime(savedVenc)

	return &resp, nil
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
			COALESCE(l.estado, 'ACTIVA'),
			l.id,
			l.fecha_inicio_pro,
			l.fecha_vencimiento
		FROM usuarios u
		LEFT JOIN LATERAL (
			SELECT id, tipo_plan, estado, fecha_inicio_pro, fecha_vencimiento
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

	type expiredCheck struct {
		index      int
		licenciaID int64
		tipoPlan   string
		estado     string
		venc       sql.NullTime
	}

	usuarios := make([]AdminUsuarioItem, 0)
	var toCheck []expiredCheck

	for rows.Next() {
		var (
			item             AdminUsuarioItem
			licenciaID       sql.NullInt64
			fechaInicioPro   sql.NullTime
			fechaVencimiento sql.NullTime
		)
		if err := rows.Scan(
			&item.UsuarioID,
			&item.NombreGimnasio,
			&item.Email,
			&item.TipoPlan,
			&item.EstadoLicencia,
			&licenciaID,
			&fechaInicioPro,
			&fechaVencimiento,
		); err != nil {
			rows.Close()
			log.Printf("❌ Error al escanear usuario en AdminListUsuarios: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		item.FechaInicioPro = formatNullTime(fechaInicioPro)
		item.FechaVencimiento = formatNullTime(fechaVencimiento)

		if licenciaID.Valid {
			toCheck = append(toCheck, expiredCheck{
				index:      len(usuarios),
				licenciaID: licenciaID.Int64,
				tipoPlan:   item.TipoPlan,
				estado:     item.EstadoLicencia,
				venc:       fechaVencimiento,
			})
		}

		usuarios = append(usuarios, item)
	}

	if err := rows.Err(); err != nil {
		rows.Close()
		log.Printf("❌ Error al iterar filas en AdminListUsuarios: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	rows.Close()

	// Evaluar vencimiento automático al vuelo tras cerrar el cursor
	for _, chk := range toCheck {
		usuarios[chk.index].EstadoLicencia = evaluarVencimientoLicencia(
			chk.licenciaID,
			chk.tipoPlan,
			chk.estado,
			chk.venc,
		)
	}

	return c.Status(fiber.StatusOK).JSON(usuarios)
}

// AdminUpdateLicencia actualiza el plan, estado y fechas de suscripción de la licencia más reciente de un usuario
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
	req.Duracion = strings.ToLower(strings.TrimSpace(req.Duracion))

	// Si se envía duración ("1_mes" o "1_anio"), delegar en la función reutilizable dentro de una transacción
	if req.Duracion != "" {
		tx, err := database.DB.Begin()
		if err != nil {
			log.Printf("❌ Error al iniciar transacción en AdminUpdateLicencia: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
		defer tx.Rollback()

		resp, err := ExtenderLicenciaProTx(tx, usuarioIDParam, req.Duracion)
		if err != nil {
			if errors.Is(err, ErrDuracionInvalida) {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"error": err.Error(),
				})
			}
			if errors.Is(err, ErrLicenciaNoEncontrada) {
				return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
					"error": "Licencia no encontrada para este usuario",
				})
			}
			log.Printf("❌ Error al extender licencia PRO en AdminUpdateLicencia: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		msg := fmt.Sprintf(
			"Tu plan PRO ha sido activado/extendido. Nueva fecha de vencimiento: %s.",
			formatFechaLegible(resp.FechaVencimiento),
		)
		if err := crearNotificacion(tx, resp.UsuarioID, "Plan PRO activado", msg, "EXITO"); err != nil {
			log.Printf("❌ Error al crear notificación de extensión PRO: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		if err := tx.Commit(); err != nil {
			log.Printf("❌ Error al confirmar transacción en AdminUpdateLicencia: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		return c.Status(fiber.StatusOK).JSON(resp)
	}

	if req.TipoPlan == "" && req.Estado == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Debes especificar al menos tipo_plan, estado o duracion",
		})
	}

	if req.TipoPlan != "" && !isValidTipoPlan(req.TipoPlan) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "tipo_plan inválido; valores permitidos: FREE, PRO",
		})
	}

	if req.Estado != "" && !isValidEstadoLicencia(req.Estado) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "estado inválido; valores permitidos: ACTIVA, VENCIDA, SUSPENDIDA",
		})
	}

	tx, err := database.DB.Begin()
	if err != nil {
		log.Printf("❌ Error al iniciar transacción en AdminUpdateLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer tx.Rollback()

	// Obtener la licencia más reciente actual del usuario
	var (
		licenciaID int64
		curPlan    string
		curEstado  string
		curInicio  sql.NullTime
		curVenc    sql.NullTime
	)

	err = tx.QueryRow(`
		SELECT id, COALESCE(tipo_plan, 'FREE'), COALESCE(estado, 'ACTIVA'), fecha_inicio_pro, fecha_vencimiento
		FROM licencias
		WHERE usuario_id = $1
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE;
	`, usuarioIDParam).Scan(&licenciaID, &curPlan, &curEstado, &curInicio, &curVenc)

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
		log.Printf("❌ Error al consultar licencia en AdminUpdateLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	newPlan := curPlan
	newEstado := curEstado
	newInicio := curInicio
	newVenc := curVenc

	if req.TipoPlan == "FREE" {
		// Al cambiar a FREE, se limpian las fechas PRO y el estado pasa a ACTIVA
		newPlan = "FREE"
		newEstado = "ACTIVA"
		newInicio = sql.NullTime{Valid: false}
		newVenc = sql.NullTime{Valid: false}
	} else {
		if req.TipoPlan != "" {
			newPlan = req.TipoPlan
		}
		if req.Estado != "" {
			newEstado = req.Estado
		}
		// Si cambia a SUSPENDIDA o VENCIDA, se conservan las fechas actuales intactas
	}

	var (
		resp        LicenciaResponse
		savedInicio sql.NullTime
		savedVenc   sql.NullTime
	)

	err = tx.QueryRow(`
		UPDATE licencias
		SET tipo_plan = $1,
		    estado = $2,
		    fecha_inicio_pro = $3,
		    fecha_vencimiento = $4,
		    actualizado_en = NOW()
		WHERE id = $5
		RETURNING usuario_id::text, tipo_plan, estado, fecha_inicio_pro, fecha_vencimiento;
	`, newPlan, newEstado, newInicio, newVenc, licenciaID).Scan(
		&resp.UsuarioID,
		&resp.TipoPlan,
		&resp.EstadoLicencia,
		&savedInicio,
		&savedVenc,
	)

	if err != nil {
		log.Printf("❌ Error al actualizar licencia en AdminUpdateLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if newEstado == "SUSPENDIDA" && curEstado != "SUSPENDIDA" {
		if err := crearNotificacion(
			tx,
			resp.UsuarioID,
			"Licencia suspendida",
			"Tu licencia ha sido suspendida. Si crees que se trata de un error, por favor contacta a soporte.",
			"ALERTA",
		); err != nil {
			log.Printf("❌ Error al crear notificación de suspensión: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
	}

	if err := tx.Commit(); err != nil {
		log.Printf("❌ Error al confirmar transacción en AdminUpdateLicencia: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	resp.FechaInicioPro = formatNullTime(savedInicio)
	resp.FechaVencimiento = formatNullTime(savedVenc)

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
		UsuarioID:        usuarioID,
		NombreGimnasio:   req.NombreGimnasio,
		Email:            emailNormalized,
		TipoPlan:         req.TipoPlan,
		EstadoLicencia:   req.Estado,
		FechaInicioPro:   nil,
		FechaVencimiento: nil,
	})
}

// AdminResetPasswordRequest representa el payload para cambiar la contraseña de un usuario desde /admin
type AdminResetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

// AdminResetPassword permite al administrador asignar una nueva contraseña temporal a un usuario
// Endpoint: PATCH /api/v1/admin/usuarios/:usuario_id/password
func AdminResetPassword(c *fiber.Ctx) error {
	usuarioIDParam := strings.TrimSpace(c.Params("usuario_id"))
	if usuarioIDParam == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El parámetro usuario_id es obligatorio",
		})
	}

	var req AdminResetPasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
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

	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("❌ Error al hashear nueva contraseña en AdminResetPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	res, err := database.DB.Exec(`
		UPDATE usuarios
		SET password_hash = $1,
		    reset_code = NULL,
		    reset_code_expires_at = NULL
		WHERE id = $2;
	`, string(newHash), usuarioIDParam)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Usuario no encontrado",
			})
		}
		log.Printf("❌ Error al actualizar contraseña en AdminResetPassword: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Usuario no encontrado",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"usuario_id": usuarioIDParam,
		"message":    "Contraseña actualizada correctamente",
	})
}

// AdminListPagos lista todos los pagos con datos del gimnasio, mostrando PENDIENTE primero y luego por creado_en DESC
// Endpoint: GET /api/v1/admin/pagos
func AdminListPagos(c *fiber.Ctx) error {
	query := `
		SELECT
			p.id,
			p.usuario_id::text,
			COALESCE(u.nombre_gimnasio, ''),
			u.email,
			p.metodo_pago,
			p.duracion,
			p.monto_usd,
			p.referencia,
			COALESCE(p.datos_emisor, ''),
			p.estado,
			p.creado_en,
			p.actualizado_en
		FROM pagos p
		INNER JOIN usuarios u ON u.id = p.usuario_id
		ORDER BY CASE WHEN p.estado = 'PENDIENTE' THEN 0 ELSE 1 END, p.creado_en DESC, p.id DESC;
	`

	rows, err := database.DB.Query(query)
	if err != nil {
		log.Printf("❌ Error al listar pagos en AdminListPagos: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer rows.Close()

	pagos := make([]AdminPagoItem, 0)
	for rows.Next() {
		var (
			item          AdminPagoItem
			creadoEn      time.Time
			actualizadoEn sql.NullTime
		)
		if err := rows.Scan(
			&item.ID,
			&item.UsuarioID,
			&item.NombreGimnasio,
			&item.Email,
			&item.MetodoPago,
			&item.Duracion,
			&item.MontoUSD,
			&item.Referencia,
			&item.DatosEmisor,
			&item.Estado,
			&creadoEn,
			&actualizadoEn,
		); err != nil {
			log.Printf("❌ Error al escanear pago en AdminListPagos: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
		item.CreadoEn = creadoEn.UTC().Format(time.RFC3339)
		item.ActualizadoEn = formatNullTime(actualizadoEn)
		pagos = append(pagos, item)
	}

	if err := rows.Err(); err != nil {
		log.Printf("❌ Error al iterar filas en AdminListPagos: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(pagos)
}

// AdminUpdatePago aprueba o rechaza un pago pendiente. Al aprobar, extiende/activa la licencia PRO en la misma transacción.
// Endpoint: PATCH /api/v1/admin/pagos/:id
func AdminUpdatePago(c *fiber.Ctx) error {
	pagoID, err := strconv.ParseInt(strings.TrimSpace(c.Params("id")), 10, 64)
	if err != nil || pagoID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "ID de pago inválido",
		})
	}

	var req UpdatePagoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	accion := strings.ToUpper(strings.TrimSpace(req.Accion))
	if accion != "APROBAR" && accion != "RECHAZAR" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "accion inválida; valores permitidos: APROBAR, RECHAZAR",
		})
	}

	tx, err := database.DB.Begin()
	if err != nil {
		log.Printf("❌ Error al iniciar transacción en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer tx.Rollback()

	var (
		usuarioID string
		duracion  string
		estado    string
	)
	err = tx.QueryRow(`
		SELECT usuario_id::text, duracion, estado
		FROM pagos
		WHERE id = $1
		FOR UPDATE;
	`, pagoID).Scan(&usuarioID, &duracion, &estado)

	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Pago no encontrado",
		})
	} else if err != nil {
		log.Printf("❌ Error al consultar pago en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if estado != "PENDIENTE" {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "Este pago ya fue procesado anteriormente",
		})
	}

	if accion == "RECHAZAR" {
		if _, err := tx.Exec(`
			UPDATE pagos
			SET estado = 'RECHAZADO', actualizado_en = NOW()
			WHERE id = $1;
		`, pagoID); err != nil {
			log.Printf("❌ Error al rechazar pago en AdminUpdatePago: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		if err := crearNotificacion(
			tx,
			usuarioID,
			"Reporte de pago rechazado",
			"La referencia de tu pago no pudo ser verificada. Por favor revisa los datos del comprobante y vuelve a reportar el pago.",
			"ALERTA",
		); err != nil {
			log.Printf("❌ Error al crear notificación de rechazo en AdminUpdatePago: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		if err := tx.Commit(); err != nil {
			log.Printf("❌ Error al confirmar rechazo en AdminUpdatePago: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"id":     pagoID,
			"estado": "RECHAZADO",
		})
	}

	// Acción APROBAR: marcar pago como APROBADO y activar/extender licencia PRO en la misma transacción
	if _, err := tx.Exec(`
		UPDATE pagos
		SET estado = 'APROBADO', actualizado_en = NOW()
		WHERE id = $1;
	`, pagoID); err != nil {
		log.Printf("❌ Error al aprobar pago en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	licencia, err := ExtenderLicenciaProTx(tx, usuarioID, duracion)
	if err != nil {
		if errors.Is(err, ErrLicenciaNoEncontrada) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Licencia no encontrada para este usuario",
			})
		}
		if errors.Is(err, ErrDuracionInvalida) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": err.Error(),
			})
		}
		log.Printf("❌ Error al activar licencia PRO en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	msgAprobado := fmt.Sprintf(
		"Tu plan PRO ha sido activado/extendido correctamente. Nueva fecha de vencimiento: %s.",
		formatFechaLegible(licencia.FechaVencimiento),
	)
	if err := crearNotificacion(tx, usuarioID, "¡Pago aprobado!", msgAprobado, "EXITO"); err != nil {
		log.Printf("❌ Error al crear notificación de aprobación en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	if err := tx.Commit(); err != nil {
		log.Printf("❌ Error al confirmar aprobación en AdminUpdatePago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"id":       pagoID,
		"estado":   "APROBADO",
		"licencia": licencia,
	})
}

// UpdatePreciosRequest representa el payload para actualizar precios del plan PRO
type UpdatePreciosRequest struct {
	PrecioMensualUSD float64 `json:"precio_mensual_usd"`
	PrecioAnualUSD   float64 `json:"precio_anual_usd"`
}

// UpdateSoporteRequest representa el payload para actualizar el teléfono de soporte técnico
type UpdateSoporteRequest struct {
	TelefonoSoporte string `json:"telefono_soporte"`
}

// MetodoPagoRequest representa el payload para crear o editar un método de pago
type MetodoPagoRequest struct {
	Codigo         string           `json:"codigo"`
	Nombre         string           `json:"nombre"`
	Datos          []DatoMetodoPago `json:"datos"`
	EtiquetaEmisor string           `json:"etiqueta_emisor"`
	Activo         *bool            `json:"activo"`
	Orden          int              `json:"orden"`
}

// AdminGetConfigPagos devuelve los precios y todos los métodos de pago (activos e inactivos)
// Endpoint: GET /api/v1/admin/config/pagos
func AdminGetConfigPagos(c *fiber.Ctx) error {
	resp, err := fetchConfigPagos(false)
	if err != nil {
		log.Printf("❌ Error al consultar configuración de pagos (admin): %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	return c.Status(fiber.StatusOK).JSON(resp)
}

// AdminUpdatePrecios actualiza precio_mensual_usd y precio_anual_usd
// Endpoint: PUT /api/v1/admin/config/precios
func AdminUpdatePrecios(c *fiber.Ctx) error {
	var req UpdatePreciosRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	if req.PrecioMensualUSD <= 0 || req.PrecioAnualUSD <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los precios mensual y anual deben ser mayores a 0",
		})
	}

	_, err := database.DB.Exec(`
		INSERT INTO configuracion_pagos (id, precio_mensual_usd, precio_anual_usd, actualizado_en)
		VALUES (1, $1, $2, NOW())
		ON CONFLICT (id) DO UPDATE
		SET precio_mensual_usd = EXCLUDED.precio_mensual_usd,
		    precio_anual_usd = EXCLUDED.precio_anual_usd,
		    actualizado_en = NOW();
	`, req.PrecioMensualUSD, req.PrecioAnualUSD)
	if err != nil {
		log.Printf("❌ Error al actualizar precios en AdminUpdatePrecios: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"precio_mensual_usd": req.PrecioMensualUSD,
		"precio_anual_usd":   req.PrecioAnualUSD,
	})
}

// AdminUpdateSoporte actualiza telefono_soporte en configuracion_pagos
// Endpoint: PUT /api/v1/admin/config/soporte
func AdminUpdateSoporte(c *fiber.Ctx) error {
	var req UpdateSoporteRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.TelefonoSoporte = strings.TrimSpace(req.TelefonoSoporte)
	if len(req.TelefonoSoporte) > 30 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El teléfono de soporte no puede superar los 30 caracteres",
		})
	}

	_, err := database.DB.Exec(`
		INSERT INTO configuracion_pagos (id, telefono_soporte, actualizado_en)
		VALUES (1, $1, NOW())
		ON CONFLICT (id) DO UPDATE
		SET telefono_soporte = EXCLUDED.telefono_soporte,
		    actualizado_en = NOW();
	`, req.TelefonoSoporte)
	if err != nil {
		log.Printf("❌ Error al actualizar teléfono de soporte en AdminUpdateSoporte: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"telefono_soporte": req.TelefonoSoporte,
	})
}

// AdminCreateMetodoPago crea un nuevo método de pago
// Endpoint: POST /api/v1/admin/config/metodos
func AdminCreateMetodoPago(c *fiber.Ctx) error {
	var req MetodoPagoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.Codigo = strings.ToUpper(strings.TrimSpace(req.Codigo))
	req.Nombre = strings.TrimSpace(req.Nombre)
	req.EtiquetaEmisor = strings.TrimSpace(req.EtiquetaEmisor)
	if req.EtiquetaEmisor == "" {
		req.EtiquetaEmisor = "Datos del emisor"
	}

	if req.Codigo == "" || req.Nombre == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos codigo y nombre son obligatorios",
		})
	}

	activo := true
	if req.Activo != nil {
		activo = *req.Activo
	}

	if req.Datos == nil {
		req.Datos = make([]DatoMetodoPago, 0)
	}
	datosJSON, err := json.Marshal(req.Datos)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Formato inválido para datos",
		})
	}

	var (
		created       MetodoPago
		actualizadoEn sql.NullTime
	)
	err = database.DB.QueryRow(`
		INSERT INTO metodos_pago (codigo, nombre, datos, etiqueta_emisor, activo, orden, actualizado_en)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6, NOW())
		RETURNING id, codigo, nombre, etiqueta_emisor, activo, orden, actualizado_en;
	`, req.Codigo, req.Nombre, string(datosJSON), req.EtiquetaEmisor, activo, req.Orden).Scan(
		&created.ID,
		&created.Codigo,
		&created.Nombre,
		&created.EtiquetaEmisor,
		&created.Activo,
		&created.Orden,
		&actualizadoEn,
	)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": "Ya existe un método de pago con ese código",
			})
		}
		log.Printf("❌ Error al crear método de pago en AdminCreateMetodoPago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	created.Datos = req.Datos
	created.ActualizadoEn = formatNullTime(actualizadoEn)

	return c.Status(fiber.StatusCreated).JSON(created)
}

// AdminUpdateMetodoPago edita nombre, datos JSON, etiqueta_emisor, orden o estado activo de un método de pago
// Endpoint: PUT /api/v1/admin/config/metodos/:id
func AdminUpdateMetodoPago(c *fiber.Ctx) error {
	metodoID, err := strconv.ParseInt(strings.TrimSpace(c.Params("id")), 10, 64)
	if err != nil || metodoID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "ID de método de pago inválido",
		})
	}

	var req MetodoPagoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.Codigo = strings.ToUpper(strings.TrimSpace(req.Codigo))
	req.Nombre = strings.TrimSpace(req.Nombre)
	req.EtiquetaEmisor = strings.TrimSpace(req.EtiquetaEmisor)

	if req.Nombre == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El campo nombre es obligatorio",
		})
	}
	if req.EtiquetaEmisor == "" {
		req.EtiquetaEmisor = "Datos del emisor"
	}

	activo := true
	if req.Activo != nil {
		activo = *req.Activo
	}

	if req.Datos == nil {
		req.Datos = make([]DatoMetodoPago, 0)
	}
	datosJSON, err := json.Marshal(req.Datos)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Formato inválido para datos",
		})
	}

	var (
		updated       MetodoPago
		actualizadoEn sql.NullTime
	)

	if req.Codigo != "" {
		err = database.DB.QueryRow(`
			UPDATE metodos_pago
			SET codigo = $1,
			    nombre = $2,
			    datos = $3::jsonb,
			    etiqueta_emisor = $4,
			    activo = $5,
			    orden = $6,
			    actualizado_en = NOW()
			WHERE id = $7
			RETURNING id, codigo, nombre, etiqueta_emisor, activo, orden, actualizado_en;
		`, req.Codigo, req.Nombre, string(datosJSON), req.EtiquetaEmisor, activo, req.Orden, metodoID).Scan(
			&updated.ID,
			&updated.Codigo,
			&updated.Nombre,
			&updated.EtiquetaEmisor,
			&updated.Activo,
			&updated.Orden,
			&actualizadoEn,
		)
	} else {
		err = database.DB.QueryRow(`
			UPDATE metodos_pago
			SET nombre = $1,
			    datos = $2::jsonb,
			    etiqueta_emisor = $3,
			    activo = $4,
			    orden = $5,
			    actualizado_en = NOW()
			WHERE id = $6
			RETURNING id, codigo, nombre, etiqueta_emisor, activo, orden, actualizado_en;
		`, req.Nombre, string(datosJSON), req.EtiquetaEmisor, activo, req.Orden, metodoID).Scan(
			&updated.ID,
			&updated.Codigo,
			&updated.Nombre,
			&updated.EtiquetaEmisor,
			&updated.Activo,
			&updated.Orden,
			&actualizadoEn,
		)
	}

	if err == sql.ErrNoRows {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Método de pago no encontrado",
		})
	} else if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": "Ya existe un método de pago con ese código",
			})
		}
		log.Printf("❌ Error al actualizar método de pago en AdminUpdateMetodoPago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	updated.Datos = req.Datos
	updated.ActualizadoEn = formatNullTime(actualizadoEn)

	return c.Status(fiber.StatusOK).JSON(updated)
}

// AdminDeleteMetodoPago elimina un método de pago por ID
// Endpoint: DELETE /api/v1/admin/config/metodos/:id
func AdminDeleteMetodoPago(c *fiber.Ctx) error {
	metodoID, err := strconv.ParseInt(strings.TrimSpace(c.Params("id")), 10, 64)
	if err != nil || metodoID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "ID de método de pago inválido",
		})
	}

	res, err := database.DB.Exec(`DELETE FROM metodos_pago WHERE id = $1;`, metodoID)
	if err != nil {
		log.Printf("❌ Error al eliminar método de pago en AdminDeleteMetodoPago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Método de pago no encontrado",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"deleted": true,
		"id":      metodoID,
	})
}
