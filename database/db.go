package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

// DB es el pool de conexiones global a PostgreSQL (Neon)
var DB *sql.DB

// ConnectDB inicializa y valida la conexión a la base de datos Neon
func ConnectDB() {
	// Intentar cargar .env si no se ha cargado previamente
	_ = godotenv.Load()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("❌ ERROR: La variable de entorno DATABASE_URL no está configurada en el archivo .env")
	}

	var err error
	DB, err = sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatalf("❌ ERROR: Fallo al abrir el pool de conexiones: %v", err)
	}

	// Configuración de pool recomendada para Neon (Serverless Postgres)
	DB.SetMaxOpenConns(25)
	DB.SetMaxIdleConns(5)
	DB.SetConnMaxLifetime(5 * time.Minute)

	// Verificar la conectividad con un Ping
	if err = DB.Ping(); err != nil {
		log.Printf("⚠️ AVISO: No se pudo verificar la conexión con Neon (revisa DATABASE_URL): %v", err)
	} else {
		fmt.Println(" Conexión exitosa a la base de datos PostgreSQL en Neon")
		runMigrations()
	}
}

// runMigrations ejecuta migraciones idempotentes necesarias al arrancar la API
func runMigrations() {
	usuariosMigration := `
		ALTER TABLE usuarios
		  ADD COLUMN IF NOT EXISTS reset_code TEXT,
		  ADD COLUMN IF NOT EXISTS reset_code_expires_at TIMESTAMP WITH TIME ZONE;
	`
	if _, err := DB.Exec(usuariosMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en usuarios: %v", err)
	}

	licenciasMigration := `
		ALTER TABLE licencias
		  ADD COLUMN IF NOT EXISTS fecha_inicio_pro TIMESTAMP WITH TIME ZONE,
		  ADD COLUMN IF NOT EXISTS fecha_vencimiento TIMESTAMP WITH TIME ZONE;
	`
	if _, err := DB.Exec(licenciasMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en licencias: %v", err)
	}

	pagosMigration := `
		CREATE TABLE IF NOT EXISTS pagos (
			id BIGSERIAL PRIMARY KEY,
			usuario_id UUID NOT NULL REFERENCES usuarios(id) ON DELETE CASCADE,
			metodo_pago VARCHAR(50) NOT NULL,
			duracion VARCHAR(20) NOT NULL CHECK (duracion IN ('1_mes', '1_anio')),
			monto_usd NUMERIC(10, 2) NOT NULL,
			referencia VARCHAR(120) NOT NULL,
			datos_emisor TEXT NOT NULL DEFAULT '',
			estado VARCHAR(20) NOT NULL DEFAULT 'PENDIENTE' CHECK (estado IN ('PENDIENTE', 'APROBADO', 'RECHAZADO')),
			creado_en TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			actualizado_en TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);
	`
	if _, err := DB.Exec(pagosMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en pagos: %v", err)
	}

	configPagosMigration := `
		CREATE TABLE IF NOT EXISTS configuracion_pagos (
			id INT PRIMARY KEY DEFAULT 1,
			precio_mensual_usd NUMERIC(10,2) NOT NULL DEFAULT 15.00,
			precio_anual_usd NUMERIC(10,2) NOT NULL DEFAULT 150.00,
			actualizado_en TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);

		INSERT INTO configuracion_pagos (id, precio_mensual_usd, precio_anual_usd)
		VALUES (1, 15.00, 150.00)
		ON CONFLICT (id) DO NOTHING;

		ALTER TABLE configuracion_pagos
		  ADD COLUMN IF NOT EXISTS telefono_soporte TEXT NOT NULL DEFAULT '';
	`
	if _, err := DB.Exec(configPagosMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en configuracion_pagos: %v", err)
	}

	metodosPagoMigration := `
		CREATE TABLE IF NOT EXISTS metodos_pago (
			id SERIAL PRIMARY KEY,
			codigo VARCHAR(30) UNIQUE NOT NULL,
			nombre VARCHAR(80) NOT NULL,
			datos JSONB NOT NULL DEFAULT '[]'::jsonb,
			etiqueta_emisor VARCHAR(120) NOT NULL DEFAULT 'Datos del emisor',
			activo BOOLEAN NOT NULL DEFAULT TRUE,
			orden INT NOT NULL DEFAULT 0,
			actualizado_en TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);
	`
	if _, err := DB.Exec(metodosPagoMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en metodos_pago: %v", err)
	} else {
		seedMetodosPagoIfEmpty()
	}

	notificacionesMigration := `
		CREATE TABLE IF NOT EXISTS notificaciones (
			id SERIAL PRIMARY KEY,
			usuario_id UUID NOT NULL REFERENCES usuarios(id) ON DELETE CASCADE,
			titulo VARCHAR(120) NOT NULL,
			mensaje TEXT NOT NULL,
			tipo VARCHAR(20) NOT NULL DEFAULT 'INFO',
			leida BOOLEAN NOT NULL DEFAULT FALSE,
			creado_en TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);
	`
	if _, err := DB.Exec(notificacionesMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en notificaciones: %v", err)
	}

	indexesMigration := `
		CREATE UNIQUE INDEX IF NOT EXISTS idx_pagos_metodo_referencia_activa
		ON pagos (metodo_pago, referencia)
		WHERE estado <> 'RECHAZADO';

		CREATE INDEX IF NOT EXISTS idx_licencias_usuario_id_desc
		ON licencias (usuario_id, id DESC);

		CREATE INDEX IF NOT EXISTS idx_pagos_usuario_creado_desc
		ON pagos (usuario_id, creado_en DESC, id DESC);

		CREATE INDEX IF NOT EXISTS idx_notificaciones_usuario_leida_creado
		ON notificaciones (usuario_id, leida, creado_en DESC, id DESC);
	`
	if _, err := DB.Exec(indexesMigration); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración de índices: %v", err)
	}
}

// seedMetodosPagoIfEmpty inserta métodos de pago iniciales de ejemplo si la tabla está vacía
func seedMetodosPagoIfEmpty() {
	var count int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM metodos_pago;`).Scan(&count); err != nil {
		log.Printf("⚠️ AVISO: Error al verificar cantidad de metodos_pago: %v", err)
		return
	}
	if count > 0 {
		return
	}

	seedQuery := `
		INSERT INTO metodos_pago (codigo, nombre, datos, etiqueta_emisor, activo, orden)
		VALUES
			(
				'PAGO_MOVIL',
				'Pago Móvil (BDV)',
				'[{"etiqueta":"Banco","valor":"Banco de Venezuela (0102)"},{"etiqueta":"Teléfono","valor":"0414-0000000"},{"etiqueta":"Cédula / RIF","valor":"V-00000000"}]'::jsonb,
				'Teléfono y banco emisor',
				TRUE,
				1
			),
			(
				'BINANCE',
				'Binance Pay (USDT)',
				'[{"etiqueta":"Binance ID","valor":"000000000"},{"etiqueta":"Correo","valor":"pagos@esphytechs.com"},{"etiqueta":"Moneda","valor":"USDT"}]'::jsonb,
				'Correo o Binance ID emisor',
				TRUE,
				2
			),
			(
				'ZELLE',
				'Zelle (USD)',
				'[{"etiqueta":"Correo","valor":"pagos@esphytechs.com"},{"etiqueta":"Titular","valor":"Esphytechs LLC"}]'::jsonb,
				'Nombre del titular o correo Zelle',
				TRUE,
				3
			)
		ON CONFLICT (codigo) DO NOTHING;
	`
	if _, err := DB.Exec(seedQuery); err != nil {
		log.Printf("⚠️ AVISO: Error al sembrar metodos_pago iniciales: %v", err)
	}
}

// CloseDB cierra el pool de conexiones
func CloseDB() {
	if DB != nil {
		_ = DB.Close()
	}
}
