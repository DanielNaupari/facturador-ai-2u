package main

import (
	"testing"

	"facturador/internal/config"
)

func TestRevisarExposicion(t *testing.T) {
	casos := []struct {
		nombre, addr, publicada, clave string
		falla                          bool
	}{
		{"local", "127.0.0.1:8080", "", "", false},
		{"expuesto sin clave", "0.0.0.0:8080", "", "", true},
		{"expuesto con clave", "0.0.0.0:8080", "", "x", false},
		{"docker en localhost", "0.0.0.0:8080", "127.0.0.1:8081", "", false},
		{"docker expuesto sin clave", "0.0.0.0:8080", "0.0.0.0:8081", "", true},
		{"docker con solo el puerto", "0.0.0.0:8080", "8081", "", true},
	}
	for _, c := range casos {
		err := revisarExposicion(&config.Config{HTTPAddr: c.addr, HTTPAddrPublicada: c.publicada, DashboardClave: c.clave})
		if (err != nil) != c.falla {
			t.Errorf("%s: err=%v, se esperaba falla=%v", c.nombre, err, c.falla)
		}
	}
}
