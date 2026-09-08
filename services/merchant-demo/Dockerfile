# Сборка merchant-demo: отдельный go-модуль на stdlib — статический
# бинарник без единой внешней зависимости.

FROM golang:1.27-alpine AS build
WORKDIR /src

# Модуль без зависимостей: go.sum отсутствует, скачивать нечего.
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -ldflags='-s -w' -o /out/merchant-demo ./cmd/merchant-demo

# Рантайм: alpine + CA-сертификаты (платформа может быть за https).
FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /out/merchant-demo /usr/local/bin/merchant-demo

USER 65534:65534

EXPOSE 8081
ENTRYPOINT ["merchant-demo"]
