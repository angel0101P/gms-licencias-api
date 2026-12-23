package controllers

import (
	"database/sql"
	"log"
	"strings"
	"time"

	"esphytechs-api/database"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
)

// ReportarPagoRequest representa el payload para reportar un pago manual desde GMS
type ReportarPagoRequest struct {
	UsuarioID   string  `json:"usuario_id"`
	MetodoPago  string  `json:"metodo_pago"`
	Duracion    string  `json:"duracion"`
	MontoUSD    float64 `json:"monto_usd"`
	Referencia  string  `json:"referencia"`
	DatosEmisor string  `json:"datos_emisor"`
}

// PagoResponse representa un pago registrado
type PagoResponse struct {
	ID            int64   `json:"id"`
	UsuarioID     string  `json:"usuario_id"`
	MetodoPago    string  `json:"metodo_pago"`
	Duracion      string  `json:"duracion"`
	MontoUSD      float64 `json:"monto_usd"`
	Referencia    string  `json:"referencia"`
	DatosEmisor   string  `json:"datos_emisor"`
	Estado        string  `json:"estado"`
	CreadoEn      string  `json:"creado_en"`
	ActualizadoEn *string `json:"actualizado_en,omitempty"`
}

// ReportarPago registra un comprobante de pago manual en estado PENDIENTE
// Endpoint: POST /api/v1/pagos
func ReportarPago(c *fiber.Ctx) error {
	var req ReportarPagoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El cuerpo de la petición debe ser un JSON válido",
		})
	}

	req.UsuarioID = strings.TrimSpace(req.UsuarioID)
	req.MetodoPago = strings.TrimSpace(req.MetodoPago)
	req.Duracion = strings.ToLower(strings.TrimSpace(req.Duracion))
	req.Referencia = strings.TrimSpace(req.Referencia)
	req.DatosEmisor = strings.TrimSpace(req.DatosEmisor)

	if req.UsuarioID == "" || req.MetodoPago == "" || req.Duracion == "" || req.Referencia == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Los campos usuario_id, metodo_pago, duracion y referencia son obligatorios",
		})
	}

	if req.Duracion != "1_mes" && req.Duracion != "1_anio" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "duracion inválida; valores permitidos: 1_mes, 1_anio",
		})
	}

	if req.MontoUSD <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El monto_usd debe ser mayor a 0",
		})
	}

	var (
		resp     PagoResponse
		creadoEn time.Time
	)

	err := database.DB.QueryRow(`
		INSERT INTO pagos (usuario_id, metodo_pago, duracion, monto_usd, referencia, datos_emisor, estado)
		VALUES ($1, $2, $3, $4, $5, $6, 'PENDIENTE')
		RETURNING id, usuario_id::text, metodo_pago, duracion, monto_usd, referencia, COALESCE(datos_emisor, ''), estado, creado_en;
	`, req.UsuarioID, req.MetodoPago, req.Duracion, req.MontoUSD, req.Referencia, req.DatosEmisor).Scan(
		&resp.ID,
		&resp.UsuarioID,
		&resp.MetodoPago,
		&resp.Duracion,
		&resp.MontoUSD,
		&resp.Referencia,
		&resp.DatosEmisor,
		&resp.Estado,
		&creadoEn,
	)

	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok {
			// 22P02 = formato UUID inválido, 23503 = FK usuario_id no existe
			if pqErr.Code == "22P02" || pqErr.Code == "23503" {
				return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
					"error": "Usuario no encontrado",
				})
			}
		}
		log.Printf("❌ Error al registrar pago en ReportarPago: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	resp.CreadoEn = creadoEn.UTC().Format(time.RFC3339)

	return c.Status(fiber.StatusCreated).JSON(resp)
}

// GetPagosUsuario consulta el historial de pagos reportados por un usuario
// Endpoint: GET /api/v1/pagos/:usuario_id
func GetPagosUsuario(c *fiber.Ctx) error {
	usuarioIDParam := strings.TrimSpace(c.Params("usuario_id"))
	if usuarioIDParam == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "El parámetro usuario_id es obligatorio",
		})
	}

	rows, err := database.DB.Query(`
		SELECT
			id,
			usuario_id::text,
			metodo_pago,
			duracion,
			monto_usd,
			referencia,
			COALESCE(datos_emisor, ''),
			estado,
			creado_en,
			actualizado_en
		FROM pagos
		WHERE usuario_id = $1
		ORDER BY creado_en DESC, id DESC;
	`, usuarioIDParam)

	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "22P02" {
			return c.Status(fiber.StatusOK).JSON([]PagoResponse{})
		}
		log.Printf("❌ Error al consultar pagos en GetPagosUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}
	defer rows.Close()

	pagos := make([]PagoResponse, 0)
	for rows.Next() {
		var (
			p             PagoResponse
			creadoEn      time.Time
			actualizadoEn sql.NullTime
		)
		if err := rows.Scan(
			&p.ID,
			&p.UsuarioID,
			&p.MetodoPago,
			&p.Duracion,
			&p.MontoUSD,
			&p.Referencia,
			&p.DatosEmisor,
			&p.Estado,
			&creadoEn,
			&actualizadoEn,
		); err != nil {
			log.Printf("❌ Error al escanear pago en GetPagosUsuario: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Error interno del servidor",
			})
		}
		p.CreadoEn = creadoEn.UTC().Format(time.RFC3339)
		p.ActualizadoEn = formatNullTime(actualizadoEn)
		pagos = append(pagos, p)
	}

	if err := rows.Err(); err != nil {
		log.Printf("❌ Error al iterar filas en GetPagosUsuario: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error interno del servidor",
		})
	}

	return c.Status(fiber.StatusOK).JSON(pagos)
}
