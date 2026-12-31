package controllers

import (
	"database/sql"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"time"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
)

// DatoMetodoPago representa un par clave-valor informativo de un método de pago
type DatoMetodoPago struct {
	Etiqueta string `json:"etiqueta"`
	Valor    string `json:"valor"`
}

// MetodoPago representa un método de pago configurado en PostgreSQL
type MetodoPago struct {
	ID             int64            `json:"id"`
	Codigo         string           `json:"codigo"`
	Nombre         string           `json:"nombre"`
	Datos          []DatoMetodoPago `json:"datos"`
	EtiquetaEmisor string           `json:"etiqueta_emisor"`
	Activo         bool             `json:"activo"`
	Orden          int              `json:"orden"`
	ActualizadoEn  *string          `json:"actualizado_en,omitempty"`
}

// ConfigPagosResponse representa la configuración de precios, soporte y métodos de pago
type ConfigPagosResponse struct {
	PrecioMensualUSD float64      `json:"precio_mensual_usd"`
	PrecioAnualUSD   float64      `json:"precio_anual_usd"`
	TelefonoSoporte  string       `json:"telefono_soporte"`
	Metodos          []MetodoPago `json:"metodos"`
}

// Notificacion representa una notificación in-app para un gimnasio
type Notificacion struct {
	ID        int64  `json:"id"`
	UsuarioID string `json:"usuario_id"`
	Titulo    string `json:"titulo"`
	Mensaje   string `json:"mensaje"`
	Tipo      string `json:"tipo"`
	Leida     bool   `json:"leida"`
	CreadoEn  string `json:"creado_en"`
}

func fetchConfigPagos(onlyActive bool) (*ConfigPagosResponse, error) {
	resp := &ConfigPagosResponse{
		PrecioMensualUSD: 15.00,
		PrecioAnualUSD:   150.00,
		Metodos:          make([]MetodoPago, 0),
	}

	err := database.DB.QueryRow(`
		SELECT precio_mensual_usd, precio_anual_usd, COALESCE(telefono_soporte, '')
		FROM configuracion_pagos
		WHERE id = 1;
	`).Scan(&resp.PrecioMensualUSD, &resp.PrecioAnualUSD, &resp.TelefonoSoporte)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}

	query := `
		SELECT id, codigo, nombre, datos, etiqueta_emisor, activo, orden, actualizado_en
		FROM metodos_pago
	`
	if onlyActive {
		query += ` WHERE activo = true `
	}
	query += ` ORDER BY orden ASC, id ASC;`

	rows, err := database.DB.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			m             MetodoPago
			datosRaw      []byte
			actualizadoEn sql.NullTime
		)
		if err := rows.Scan(
			&m.ID,
			&m.Codigo,
			&m.Nombre,
			&datosRaw,
			&m.EtiquetaEmisor,
			&m.Activo,
			&m.Orden,
			&actualizadoEn,
		); err != nil {
			return nil, err
		}

		m.Datos = make([]DatoMetodoPago, 0)
		if len(datosRaw) > 0 {
			if err := json.Unmarshal(datosRaw, &m.Datos); err != nil {
				log.Printf("⚠️ Error deserializando datos JSON de metodo_pago %d: %v", m.ID, err)
				m.Datos = make([]DatoMetodoPago, 0)
			}
		}
		m.ActualizadoEn = formatNullTime(actualizadoEn)
		resp.Metodos = append(resp.Metodos, m)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return resp, nil
}

// GetConfigPagos devuelve precios del plan PRO, teléfono de soporte y los métodos de pago activos para el cliente Wails
// Endpoint: GET /api/v1/config/pagos
func GetConfigPagos(c *fiber.Ctx) error {
	resp, err := fetchConfigPagos(true)
	if err != nil {
		log.Printf("❌ Error al consultar configuración de pagos: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	return c.Status(fiber.StatusOK).JSON(resp)
}

// GetConfigSoporte devuelve el número de teléfono de soporte técnico configurado
// Endpoint: GET /api/v1/config/soporte
func GetConfigSoporte(c *fiber.Ctx) error {
	var telefonoSoporte string
	err := database.DB.QueryRow(`
		SELECT COALESCE(telefono_soporte, '')
		FROM configuracion_pagos
		WHERE id = 1;
	`).Scan(&telefonoSoporte)
	if err != nil && err != sql.ErrNoRows {
		log.Printf("❌ Error al consultar teléfono de soporte: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"telefono_soporte": telefonoSoporte,
	})
}

// GetNotificaciones devuelve las últimas 20 notificaciones de un usuario (soporta ?no_leidas=true)
// Endpoint: GET /api/v1/notificaciones/:usuario_id (protegido por JWT)
func GetNotificaciones(c *fiber.Ctx) error {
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

	onlyUnread := strings.EqualFold(strings.TrimSpace(c.Query("no_leidas")), "true")

	query := `
		SELECT id, usuario_id::text, titulo, mensaje, tipo, leida, creado_en
		FROM notificaciones
		WHERE usuario_id = $1
	`
	if onlyUnread {
		query += ` AND leida = false `
	}
	query += ` ORDER BY creado_en DESC, id DESC LIMIT 20;`

	rows, err := database.DB.Query(query, usuarioIDParam)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return c.Status(fiber.StatusOK).JSON([]Notificacion{})
		}
		log.Printf("❌ Error al consultar notificaciones en GetNotificaciones: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer rows.Close()

	notifs := make([]Notificacion, 0)
	for rows.Next() {
		var (
			n        Notificacion
			creadoEn time.Time
		)
		if err := rows.Scan(
			&n.ID,
			&n.UsuarioID,
			&n.Titulo,
			&n.Mensaje,
			&n.Tipo,
			&n.Leida,
			&creadoEn,
		); err != nil {
			log.Printf("❌ Error al escanear notificación: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
		n.CreadoEn = creadoEn.UTC().Format(time.RFC3339)
		notifs = append(notifs, n)
	}

	if err := rows.Err(); err != nil {
		log.Printf("❌ Error al iterar notificaciones: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(notifs)
}

// MarcarNotificacionLeida marca una notificación como leída verificando propiedad con token.sub
// Endpoint: PATCH /api/v1/notificaciones/:id/leer (protegido por JWT)
func MarcarNotificacionLeida(c *fiber.Ctx) error {
	authUserID, _ := c.Locals("usuario_id").(string)
	if authUserID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "No autorizado",
		})
	}

	notifID, err := strconv.ParseInt(strings.TrimSpace(c.Params("id")), 10, 64)
	if err != nil || notifID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "ID de notificación inválido",
		})
	}

	res, err := database.DB.Exec(`
		UPDATE notificaciones
		SET leida = true
		WHERE id = $1 AND usuario_id = $2;
	`, notifID, authUserID)
	if err != nil {
		log.Printf("❌ Error al marcar notificación como leída: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Notificación no encontrada",
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"id":    notifID,
		"leida": true,
	})
}
