package sri

import (
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"software.sslmate.com/src/go-pkcs12"
)

// Certificado es la firma electrónica del emisor ya abierta.
type Certificado struct {
	Key  *rsa.PrivateKey
	Cert *x509.Certificate
}

type InfoCertificado struct {
	Titular       string    `json:"titular"`
	Emisor        string    `json:"emisor"`
	Serial        string    `json:"serial"`
	ValidoDesde   time.Time `json:"valido_desde"`
	ValidoHasta   time.Time `json:"valido_hasta"`
	DiasRestantes int       `json:"dias_restantes"`
}

// CargarP12 abre un archivo .p12/.pfx. Primero intenta la lectura estándar
// (una clave y una cadena); si el archivo trae varias claves, como algunos
// certificados de entidades ecuatorianas, elige el par clave-certificado
// apto para firmar.
func CargarP12(data []byte, clave string) (*Certificado, error) {
	key, cert, _, err := pkcs12.DecodeChain(data, clave)
	if err == nil {
		rk, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("la firma no usa una clave RSA; el SRI exige RSA")
		}
		return &Certificado{Key: rk, Cert: cert}, nil
	}
	if errors.Is(err, pkcs12.ErrIncorrectPassword) {
		return nil, errors.New("la contraseña de la firma es incorrecta")
	}
	blocks, err2 := pkcs12.ToPEM(data, clave) //nolint:staticcheck // necesario para archivos con varias claves
	if err2 != nil {
		return nil, fmt.Errorf("no se pudo abrir el .p12: %v", err)
	}
	var keys []*rsa.PrivateKey
	var certs []*x509.Certificate
	for _, b := range blocks {
		switch b.Type {
		case "PRIVATE KEY":
			if k, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
				keys = append(keys, k)
			}
		case "CERTIFICATE":
			if c, err := x509.ParseCertificate(b.Bytes); err == nil {
				certs = append(certs, c)
			}
		}
	}
	var mejor *Certificado
	for _, c := range certs {
		pub, ok := c.PublicKey.(*rsa.PublicKey)
		if !ok {
			continue
		}
		for _, k := range keys {
			if k.PublicKey.N.Cmp(pub.N) != 0 {
				continue
			}
			cand := &Certificado{Key: k, Cert: c}
			if c.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) != 0 {
				return cand, nil
			}
			if mejor == nil {
				mejor = cand
			}
		}
	}
	if mejor == nil {
		return nil, errors.New("el .p12 no trae un certificado que corresponda a su clave privada")
	}
	return mejor, nil
}

func (c *Certificado) Info(ahora time.Time) InfoCertificado {
	return InfoCertificado{
		Titular:       c.Cert.Subject.CommonName,
		Emisor:        c.Cert.Issuer.CommonName,
		Serial:        c.Cert.SerialNumber.String(),
		ValidoDesde:   c.Cert.NotBefore,
		ValidoHasta:   c.Cert.NotAfter,
		DiasRestantes: int(c.Cert.NotAfter.Sub(ahora).Hours() / 24),
	}
}

// Vigente devuelve un error si el certificado no sirve para firmar hoy.
func (c *Certificado) Vigente(ahora time.Time) error {
	if ahora.Before(c.Cert.NotBefore) {
		return fmt.Errorf("la firma todavía no es válida (desde %s)", c.Cert.NotBefore.Format("2006-01-02"))
	}
	if ahora.After(c.Cert.NotAfter) {
		return fmt.Errorf("la firma venció el %s", c.Cert.NotAfter.Format("2006-01-02"))
	}
	return nil
}
