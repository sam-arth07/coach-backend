.PHONY: run build test vet lint tidy migrate-up migrate-down migrate-new sqlc docker-up docker-down

run:
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:
	go test ./... -v

vet:
	go vet ./...

lint:
	golangci-lint run ./... || true

tidy:
	go mod tidy

# Requires: go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
migrate-up:
	migrate -path db/migrations -database "$${DATABASE_URL}" up

migrate-down:
	migrate -path db/migrations -database "$${DATABASE_URL}" down 1

migrate-new:
	migrate create -ext sql -dir db/migrations -seq $(name)

# Requires: go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
sqlc:
	sqlc generate

docker-up:
	docker compose up -d postgres

docker-down:
	docker compose down
