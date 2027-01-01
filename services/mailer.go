package services

import (
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"os"
	"strings"
)

// SendResetCodeEmail envía el código OTP de recuperación de contraseña por SMTP.
// Si SMTP_HOST no está configurado, registra un log claro en desarrollo sin fallar.
func SendResetCodeEmail(toEmail, nombreGimnasio, code string) error {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	user := strings.TrimSpace(os.Getenv("SMTP_USER"))
	pass := os.Getenv("SMTP_PASS")
	from := strings.TrimSpace(os.Getenv("SMTP_FROM"))

	if host == "" {
		log.Printf("📧 [DEV - SMTP no configurado] Código de recuperación para %s (%s): %s (válido por 15 minutos)", toEmail, nombreGimnasio, code)
		return nil
	}

	if port == "" {
		port = "587"
	}
	if from == "" {
		from = user
	}

	subject := "Código de recuperación de contraseña — GymManager (GMS)"
	saludo := "Hola"
	if strings.TrimSpace(nombreGimnasio) != "" {
		saludo = fmt.Sprintf("Hola, %s", nombreGimnasio)
	}

	body := fmt.Sprintf(
		"%s:\r\n\r\n"+
			"Recibimos una solicitud para restablecer la contraseña de tu cuenta en GymManager.\r\n\r\n"+
			"Tu código de verificación es: %s\r\n\r\n"+
			"Este código es válido por 15 minutos. Si no solicitaste este cambio, puedes ignorar este correo.\r\n\r\n"+
			"— Equipo de Soporte GMS",
		saludo, code,
	)

	msg := []byte(
		"From: " + from + "\r\n" +
			"To: " + toEmail + "\r\n" +
			"Subject: " + subject + "\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
			"\r\n" +
			body + "\r\n",
	)

	addr := net.JoinHostPort(host, port)
	var auth smtp.Auth
	if user != "" {
		auth = smtp.PlainAuth("", user, pass, host)
	}

	// Puerto 465 usa TLS implícito; 587/25 usan STARTTLS mediante smtp.SendMail
	if port == "465" {
		return sendMailTLS(addr, host, auth, from, toEmail, msg)
	}

	return smtp.SendMail(addr, auth, from, []string{toEmail}, msg)
}

func sendMailTLS(addr, host string, auth smtp.Auth, from, to string, msg []byte) error {
	tlsConfig := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}

	conn, err := tls.Dial("tcp", addr, tlsConfig)
	if err != nil {
		return err
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Quit()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	return w.Close()
}
