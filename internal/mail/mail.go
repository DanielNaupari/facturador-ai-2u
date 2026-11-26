// Package mail envía correos por SMTP con adjuntos (RIDE y XML).
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

type Adjunto struct {
	Nombre string
	Tipo   string
	Datos  []byte
}

type Mensaje struct {
	Para     []string
	Asunto   string
	HTML     string
	Adjuntos []Adjunto
}

type SMTP struct {
	Host      string
	Port      int
	Usuario   string
	Clave     string
	Remitente string
}

// ParseDestinatarios separa una lista "a@x.com, b@y.com; c@z.com" y valida cada correo.
func ParseDestinatarios(s string) ([]string, error) {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		a, err := mail.ParseAddress(p)
		if err != nil {
			return nil, fmt.Errorf("correo inválido: %q", p)
		}
		out = append(out, a.Address)
	}
	return out, nil
}

func (s *SMTP) Enviar(ctx context.Context, m Mensaje) error {
	if len(m.Para) == 0 {
		return errors.New("no hay destinatarios")
	}
	from, err := mail.ParseAddress(s.Remitente)
	if err != nil {
		return fmt.Errorf("SMTP_REMITENTE inválido: %w", err)
	}
	cuerpo, err := construir(from, m)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	d := net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	if s.Port == 465 {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: s.Host})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("no se pudo conectar a %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl) //nolint:errcheck
	} else {
		conn.SetDeadline(time.Now().Add(60 * time.Second)) //nolint:errcheck
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if s.Port != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.Host}); err != nil {
				return fmt.Errorf("STARTTLS: %w", err)
			}
		}
	}
	if s.Usuario != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Usuario, s.Clave, s.Host)); err != nil {
			return fmt.Errorf("autenticación SMTP: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, p := range m.Para {
		if err := c.Rcpt(p); err != nil {
			return fmt.Errorf("destinatario %s: %w", p, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(cuerpo); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func construir(from *mail.Address, m Mensaje) ([]byte, error) {
	var b bytes.Buffer
	limite := frontera()
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	h("From", from.String())
	h("To", strings.Join(m.Para, ", "))
	h("Subject", mime.QEncoding.Encode("utf-8", m.Asunto))
	h("Date", time.Now().Format(time.RFC1123Z))
	h("Message-ID", fmt.Sprintf("<%s@%s>", frontera(), dominio(from.Address)))
	h("MIME-Version", "1.0")
	h("Content-Type", `multipart/mixed; boundary="`+limite+`"`)
	b.WriteString("\r\n")

	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", limite)
	escribirB64(&b, []byte(m.HTML))
	for _, a := range m.Adjuntos {
		nombre := mime.QEncoding.Encode("utf-8", a.Nombre)
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; name=\"%s\"\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=\"%s\"\r\n\r\n",
			limite, a.Tipo, nombre, nombre)
		escribirB64(&b, a.Datos)
	}
	fmt.Fprintf(&b, "--%s--\r\n", limite)
	return b.Bytes(), nil
}

func escribirB64(b *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	b.WriteString("\r\n")
}

func frontera() string {
	buf := make([]byte, 12)
	rand.Read(buf) //nolint:errcheck
	return fmt.Sprintf("fact-%x", buf)
}

func dominio(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return "localhost"
}
