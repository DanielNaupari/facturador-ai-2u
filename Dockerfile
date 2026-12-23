# Imagen del dashboard (facturador serve). El MCP sigue corriendo como binario local.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /facturador ./cmd/facturador

FROM alpine:3.22
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 facturador
COPY --from=build /facturador /usr/local/bin/facturador
USER facturador
WORKDIR /datos
ENTRYPOINT ["facturador"]
CMD ["serve", "--env", "/datos/.env"]
