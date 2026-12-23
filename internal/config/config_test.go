package config

import "testing"

func TestRutaVisible(t *testing.T) {
	const p = "/datos/out/1790011674001/f.pdf"
	for anfitrion, quiero := range map[string]string{
		"":                   p,
		"/Users/ana/fac/out": "/Users/ana/fac/out/1790011674001/f.pdf",
		"C:/fac/out/":        "C:/fac/out/1790011674001/f.pdf",
		"./out":              "./out/1790011674001/f.pdf",
	} {
		c := &Config{DirSalida: "/datos/out", DirSalidaAnfitrion: anfitrion}
		if got := c.RutaVisible(p); got != quiero {
			t.Errorf("anfitrión %q: %s, se esperaba %s", anfitrion, got, quiero)
		}
	}
}
