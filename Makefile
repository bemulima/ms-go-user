.PHONY: deps lint test run docker-up docker-down docker-logs migrate-up migrate-down

GOFILES := $(shell find . -name '*.go' -not -path './vendor/*')

deps:
	go install github.com/air-verse/air@latest
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	go mod tidy

lint:
	golangci-lint run ./...

test:
	go test ./...

run:
	APP_ENV=local go run ./cmd/user-service

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f

migrate-up:
	migrate -path ./migrations -database "postgres://$$DB_USER:$$DB_PASSWORD@$$DB_HOST:$$DB_PORT/$$DB_NAME?sslmode=$$DB_SSLMODE" up

migrate-down:
	migrate -path ./migrations -database "postgres://$$DB_USER:$$DB_PASSWORD@$$DB_HOST:$$DB_PORT/$$DB_NAME?sslmode=$$DB_SSLMODE" down

.PHONY: erl-owner-unit
erl-owner-unit:
	GOFLAGS= GOENV=off GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOCACHE="$(CURDIR)/.cache/go-build" go test -count=1 -tags erl_test_owner -run '^Test(LocalFixtureTransaction|OwnerChange)$$' ./internal/usecase/fixture ./internal/infrastructure/persistence/postgres ./pkg/erltest

.PHONY: erl-student-absence-unit
erl-student-absence-unit:
	GOFLAGS= GOENV=off GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOCACHE="$(CURDIR)/.cache/go-build" go test -count=1 -tags erl_student_test ./pkg/erlstudent ./internal/usecase/fixture

.PHONY: erl-student-owner-unit erl-student-owner-build
erl-student-owner-unit:
	GOENV=off GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOCACHE="$(CURDIR)/.cache/go-build" go test -count=1 -tags erl_student_test ./pkg/erlstudent ./cmd/erl-student-owner
erl-student-owner-build:
	GOENV=off GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOCACHE="$(CURDIR)/.cache/go-build" go build -mod=readonly -trimpath -tags erl_student_test -o .cache/erl-student-owner ./cmd/erl-student-owner
