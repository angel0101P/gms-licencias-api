package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	_ = godotenv.Load()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL no configurada en .env")
	}

	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatalf("Error abriendo conexión: %v", err)
	}
	defer db.Close()

	email := "test@gms.com"
	rawPassword := "admin123"
	nombreGimnasio := "Power Gym"
	tipoPlan := "PRO"
	estado := "ACTIVA"

	// Hashear contraseña con bcrypt
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(rawPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Fatalf("Error hasheando contraseña: %v", err)
	}

	// 1. Insertar usuario
	var usuarioID string
	queryUser := `
		INSERT INTO usuarios (id, email, password_hash, nombre_gimnasio)
		VALUES (gen_random_uuid(), $1, $2, $3)
		ON CONFLICT (email) DO UPDATE 
		SET password_hash = EXCLUDED.password_hash,
		    nombre_gimnasio = EXCLUDED.nombre_gimnasio
		RETURNING id;
	`
	err = db.QueryRow(queryUser, email, string(hashedPassword), nombreGimnasio).Scan(&usuarioID)
	if err != nil {
		log.Fatalf("Error insertando usuario: %v", err)
	}

	// 2. Insertar o actualizar licencia
	queryLicencia := `
		INSERT INTO licencias (usuario_id, tipo_plan, estado)
		VALUES ($1, $2, $3);
	`
	_, err = db.Exec(queryLicencia, usuarioID, tipoPlan, estado)
	if err != nil {
		log.Fatalf("Error insertando licencia: %v", err)
	}

	fmt.Println(" Usuario y Licencia de prueba creados exitosamente en Neon:")
	fmt.Printf("   - Email: %s\n", email)
	fmt.Printf("   - Password: %s\n", rawPassword)
	fmt.Printf("   - Usuario ID: %s\n", usuarioID)
	fmt.Printf("   - Gimnasio: %s\n", nombreGimnasio)
	fmt.Printf("   - Plan: %s | Estado: %s\n", tipoPlan, estado)
}
