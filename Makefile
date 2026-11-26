TEST_DB ?= postgres://facturador:facturador@localhost:5434/facturador_test?sslmode=disable

.PHONY: build db test dev firma-prueba verificar

build:
	go build -o bin/facturador ./cmd/facturador

db:
	docker compose up -d --wait

test: db
	FACTURADOR_TEST_DATABASE_URL='$(TEST_DB)' go test -p 1 ./...

dev: build db
	./bin/facturador serve

verificar: build db
	./bin/facturador verificar

firma-prueba: build
	./bin/facturador firma-prueba --salida secrets/firma-prueba.p12 --clave prueba123
