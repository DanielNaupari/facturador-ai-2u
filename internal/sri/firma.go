package sri

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // el SRI exige RSA-SHA1 y digest SHA1
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	nsDS     = "http://www.w3.org/2000/09/xmldsig#"
	nsETSI   = "http://uri.etsi.org/01903/v1.3.2#"
	algC14N  = "http://www.w3.org/TR/2001/REC-xml-c14n-20010315"
	algRSA   = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	algSHA1  = "http://www.w3.org/2000/09/xmldsig#sha1"
	algEnvel = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
	tipoSP   = "http://uri.etsi.org/01903#SignedProperties"
)

// Firmar agrega una firma XAdES-BES enveloped al comprobante, como la pide
// el SRI: RSA-SHA1, digest SHA1, C14N inclusivo y tres referencias
// (SignedProperties, KeyInfo y el comprobante con id="comprobante").
//
// comprobante tiene que venir en forma canónica (lo que devuelve
// Factura.XML). Devuelve el documento completo con su declaración XML.
func (c *Certificado) Firmar(comprobante string, ahora time.Time) (string, error) {
	if c == nil || c.Key == nil || c.Cert == nil {
		return "", errors.New("no hay certificado para firmar")
	}
	cierre := strings.LastIndex(comprobante, "</")
	if cierre < 0 || !strings.HasPrefix(comprobante, "<") {
		return "", errors.New("comprobante mal formado")
	}

	n := idAleatorio()
	idSig := "Signature" + n
	idSP := idSig + "-SignedProperties" + n
	idSPRef := "SignedPropertiesID" + n
	idCert := "Certificate" + n
	idRef := "Reference-ID-" + n
	idSI := "Signature-SignedInfo" + n
	idSV := "SignatureValue" + n
	idObj := idSig + "-Object" + n

	certB64 := base64.StdEncoding.EncodeToString(c.Cert.Raw)
	certDigest := sha1B64([]byte(c.Cert.Raw))
	digestComprobante := sha1B64([]byte(comprobante))

	// SignedProperties
	sp := &xw{}
	sp.open("etsi:SignedProperties", "Id", idSP)
	sp.open("etsi:SignedSignatureProperties")
	sp.el("etsi:SigningTime", ahora.Format("2006-01-02T15:04:05-07:00"))
	sp.open("etsi:SigningCertificate")
	sp.open("etsi:Cert")
	sp.open("etsi:CertDigest")
	sp.el("ds:DigestMethod", "", "Algorithm", algSHA1)
	sp.el("ds:DigestValue", certDigest)
	sp.close("etsi:CertDigest")
	sp.open("etsi:IssuerSerial")
	sp.el("ds:X509IssuerName", c.Cert.Issuer.String())
	sp.el("ds:X509SerialNumber", c.Cert.SerialNumber.String())
	sp.close("etsi:IssuerSerial")
	sp.close("etsi:Cert")
	sp.close("etsi:SigningCertificate")
	sp.close("etsi:SignedSignatureProperties")
	sp.open("etsi:SignedDataObjectProperties")
	sp.open("etsi:DataObjectFormat", "ObjectReference", "#"+idRef)
	sp.el("etsi:Description", "contenido comprobante")
	sp.el("etsi:MimeType", "text/xml")
	sp.close("etsi:DataObjectFormat")
	sp.close("etsi:SignedDataObjectProperties")
	sp.close("etsi:SignedProperties")
	signedProps := sp.String()

	// KeyInfo
	ki := &xw{}
	ki.open("ds:KeyInfo", "Id", idCert)
	ki.open("ds:X509Data")
	ki.el("ds:X509Certificate", certB64)
	ki.close("ds:X509Data")
	ki.open("ds:KeyValue")
	ki.open("ds:RSAKeyValue")
	ki.el("ds:Modulus", base64.StdEncoding.EncodeToString(c.Key.PublicKey.N.Bytes()))
	ki.el("ds:Exponent", base64.StdEncoding.EncodeToString(big.NewInt(int64(c.Key.PublicKey.E)).Bytes()))
	ki.close("ds:RSAKeyValue")
	ki.close("ds:KeyValue")
	ki.close("ds:KeyInfo")
	keyInfo := ki.String()

	// SignedInfo
	si := &xw{}
	si.open("ds:SignedInfo", "Id", idSI)
	si.el("ds:CanonicalizationMethod", "", "Algorithm", algC14N)
	si.el("ds:SignatureMethod", "", "Algorithm", algRSA)
	si.open("ds:Reference", "Id", idSPRef, "Type", tipoSP, "URI", "#"+idSP)
	si.el("ds:DigestMethod", "", "Algorithm", algSHA1)
	si.el("ds:DigestValue", sha1B64([]byte(enContexto(signedProps))))
	si.close("ds:Reference")
	si.open("ds:Reference", "URI", "#"+idCert)
	si.el("ds:DigestMethod", "", "Algorithm", algSHA1)
	si.el("ds:DigestValue", sha1B64([]byte(enContexto(keyInfo))))
	si.close("ds:Reference")
	si.open("ds:Reference", "Id", idRef, "URI", "#comprobante")
	si.open("ds:Transforms")
	si.el("ds:Transform", "", "Algorithm", algEnvel)
	si.close("ds:Transforms")
	si.el("ds:DigestMethod", "", "Algorithm", algSHA1)
	si.el("ds:DigestValue", digestComprobante)
	si.close("ds:Reference")
	si.close("ds:SignedInfo")
	signedInfo := si.String()

	h := sha1.Sum([]byte(enContexto(signedInfo))) //nolint:gosec
	firma, err := rsa.SignPKCS1v15(rand.Reader, c.Key, crypto.SHA1, h[:])
	if err != nil {
		return "", fmt.Errorf("no se pudo firmar: %w", err)
	}

	s := &xw{}
	s.open("ds:Signature", "xmlns:ds", nsDS, "xmlns:etsi", nsETSI, "Id", idSig)
	s.raw(signedInfo)
	s.el("ds:SignatureValue", base64.StdEncoding.EncodeToString(firma), "Id", idSV)
	s.raw(keyInfo)
	s.open("ds:Object", "Id", idObj)
	s.open("etsi:QualifyingProperties", "Target", "#"+idSig)
	s.raw(signedProps)
	s.close("etsi:QualifyingProperties")
	s.close("ds:Object")
	s.close("ds:Signature")

	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + comprobante[:cierre] + s.String() + comprobante[cierre:], nil
}

// enContexto devuelve la forma canónica de un subárbol de ds:Signature: en
// C14N inclusivo el elemento raíz del subárbol hereda las declaraciones de
// espacio de nombres de ds:Signature, que van antes que sus atributos.
func enContexto(elemento string) string {
	fin := strings.IndexAny(elemento, " >")
	return elemento[:fin] + ` xmlns:ds="` + nsDS + `" xmlns:etsi="` + nsETSI + `"` + elemento[fin:]
}

func sha1B64(b []byte) string {
	h := sha1.Sum(b) //nolint:gosec
	return base64.StdEncoding.EncodeToString(h[:])
}

func idAleatorio() string {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprint(n.Int64() + 100000)
}
