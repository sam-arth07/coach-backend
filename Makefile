# CI runs these targets too, so this is the one place tool versions are set
# (except golangci-lint, which .github/workflows/ci.yml repeats).
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC          := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
MIGRATE       := go run -tags postgres github.com/golang-migrate/migrate/v4/cmd/migrate@v4.20.1
GOVULNCHECK   := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
GITLEAKS      := go run github.com/zricethezav/gitleaks/v8@v8.30.1
ACTIONLINT    := go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12

.PHONY: fmt vuln secrets lint-workflows check-files check-generated check-migrations check-migrations-roundtrip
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
	$(GOLANGCI_LINT) run ./...

fmt:
	$(GOLANGCI_LINT) fmt ./...

vuln:
	$(GOVULNCHECK) ./...

secrets:
	$(GITLEAKS) git --redact .

lint-workflows:
	$(ACTIONLINT)

check-files:
	./scripts/check-large-files.sh

check-generated:
	go mod tidy -diff
	$(SQLC) diff

check-migrations:
	./scripts/check-migrations.sh

# Drops every table in DATABASE_URL, so the script refuses a non-empty database.
check-migrations-roundtrip:
	MIGRATE="$(MIGRATE)" ./scripts/check-migrations-roundtrip.sh

tidy:
	go mod tidy

migrate-up:
	$(MIGRATE) -path db/migrations -database "$${DATABASE_URL}" up

migrate-down:
	$(MIGRATE) -path db/migrations -database "$${DATABASE_URL}" down 1

migrate-new:
	$(MIGRATE) create -ext sql -dir db/migrations -seq $(name)

sqlc:
	$(SQLC) generate

docker-up:
	docker compose up -d postgres

docker-down:
	docker compose down
