# Сборка kitchen: статический бинарник (CGO выключен, миграции вшиты в
# бинарник через embed — образу не нужны ни Go, ни файлы миграций).

FROM golang:1.27-alpine AS build
WORKDIR /src

# Сначала только go.mod/go.sum — слой с зависимостями кешируется
# и не пересобирается при изменении кода.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -ldflags='-s -w' -o /out/kitchen ./cmd/kitchen

# Рантайм: alpine + CA-сертификаты (вебхуки ходят на https callback_url).
FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /out/kitchen /usr/local/bin/kitchen

# Непривилегированный пользователь (UID 65534 — nobody в alpine).
USER 65534:65534

EXPOSE 8080
ENTRYPOINT ["kitchen"]
