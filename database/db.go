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
	migrationQuery := `
		ALTER TABLE licencias
		  ADD COLUMN IF NOT EXISTS fecha_inicio_pro TIMESTAMP WITH TIME ZONE,
		  ADD COLUMN IF NOT EXISTS fecha_vencimiento TIMESTAMP WITH TIME ZONE;
	`
	if _, err := DB.Exec(migrationQuery); err != nil {
		log.Printf("⚠️ AVISO: Error al ejecutar migración automática en licencias: %v", err)
	}
}

// CloseDB cierra el pool de conexiones
func CloseDB() {
	if DB != nil {
		_ = DB.Close()
	}
}
