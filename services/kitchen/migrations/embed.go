// Package migrations встраивает SQL-миграции (формат golang-migrate)
// в бинарник сервиса: приложение само накатывает схему при старте.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
