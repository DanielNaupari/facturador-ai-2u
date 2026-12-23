TEST_DB ?= postgres://facturador:facturador@localhost:5434/facturador_test?sslmode=disable

# En Linux los contenedores leen .env y secrets/ con tu usuario, no con otro.
export FACTURADOR_UID := $(shell id -u)
export FACTURADOR_GID := $(shell id -g)
export FACTURADOR_DIR := $(CURDIR)

# En Windows se usa make.cmd (scripts/make.ps1): si cambias un comando aquí, cámbialo también allá.
.PHONY: build db arriba respaldo test dev firma-prueba verificar

.env:
	cp .env.example .env
	chmod 600 .env
	@echo 'Se creó .env a partir de .env.example: completa la clave de tu firma.'

secrets respaldos out:
	mkdir -p $@
	chmod 700 $@

# Binario local: solo para desarrollar.
build:
	go build -o bin/facturador ./cmd/facturador

db: .env
	docker compose up -d --wait postgres

# Todo: base, dashboard, MCP y respaldos diarios. Vuelve a correrlo tras cambiar código o .env
# (el dashboard se recrea siempre para que lea el .env; el agente tiene que reconectar el MCP).
arriba: .env | secrets respaldos out
	docker compose up -d --wait postgres respaldos
	docker compose up -d --build --wait --no-deps --force-recreate dashboard

respaldo:
	docker compose exec respaldos sh /respaldar.sh ahora

test: db
	FACTURADOR_TEST_DATABASE_URL='$(TEST_DB)' go test -p 1 ./...

dev: build db
	./bin/facturador serve

verificar: .env | secrets respaldos out
	docker compose run --rm --build dashboard verificar

firma-prueba: .env | secrets out
	docker compose run --rm --build --no-deps -v "$(CURDIR)/secrets:/salida" dashboard firma-prueba --salida /salida/firma-prueba.p12 --clave prueba123
