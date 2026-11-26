package sri

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"time"

	"software.sslmate.com/src/go-pkcs12"
)

// GenerarCertificadoPrueba crea un certificado autofirmado para desarrollo.
// Sirve para probar la firma localmente; el SRI lo rechaza porque no viene
// de una entidad de certificación acreditada.
func GenerarCertificadoPrueba(titular string, dias int) (*Certificado, error) {
	ahora := time.Now()
	return CertificadoPruebaEntre(titular, ahora.AddDate(0, 0, -1), ahora.AddDate(0, 0, dias))
}

// CertificadoPruebaEntre crea un certificado autofirmado vigente entre desde y hasta.
func CertificadoPruebaEntre(titular string, desde, hasta time.Time) (*Certificado, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: titular, Country: []string{"EC"}},
		Issuer:       pkix.Name{CommonName: "AC DE PRUEBA FACTURADOR", Country: []string{"EC"}},
		NotBefore:    desde,
		NotAfter:     hasta,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Certificado{Key: key, Cert: cert}, nil
}

// P12 exporta el certificado y su clave como .p12 protegido con contraseña.
func (c *Certificado) P12(clave string) ([]byte, error) {
	return pkcs12.Modern.Encode(c.Key, c.Cert, nil, clave)
}
