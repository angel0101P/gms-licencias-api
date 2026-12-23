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

	// Obtener la licencia más reciente actual del usuario
	var (
		licenciaID    int64
		curPlan       string
		curEstado     string
		curInicio     sql.NullTime
		curVenc       sql.NullTime
	)

	err := database.DB.QueryRow(`
		SELECT id, COALESCE(tipo_plan, 'FREE'), COALESCE(estado, 'ACTIVA'), fecha_inicio_pro, fecha_vencimiento
		FROM licencias
		WHERE usuario_id = $1
		ORDER BY id DESC
		LIMIT 1;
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

	if req.Duracion != "" {
		var dias int
		switch req.Duracion {
		case "1_mes":
			dias = 30
		case "1_anio":
			dias = 365
		default:
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "duracion inválida; valores permitidos: 1_mes, 1_anio",
			})
		}

		now := time.Now().UTC()
		newPlan = "PRO"
		newEstado = "ACTIVA"

		// Regla de acumulación: si ya era PRO ACTIVA con fecha futura, suma días sobre la fecha actual de vencimiento
		if curPlan == "PRO" && curEstado == "ACTIVA" && curVenc.Valid && curVenc.Time.UTC().After(now) {
			newVenc = sql.NullTime{Time: curVenc.Time.UTC().AddDate(0, 0, dias), Valid: true}
			if !curInicio.Valid {
				newInicio = sql.NullTime{Time: now, Valid: true}
			}
		} else {
			newInicio = sql.NullTime{Time: now, Valid: true}
			newVenc = sql.NullTime{Time: now.AddDate(0, 0, dias), Valid: true}
		}
	} else {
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
	}

	var (
		resp        LicenciaResponse
		savedInicio sql.NullTime
		savedVenc   sql.NullTime
	)

	err = database.DB.QueryRow(`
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
