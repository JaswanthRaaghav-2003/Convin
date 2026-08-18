# Webhook Ingestion Service - Implementation

## 1. Overview

Implemented a production-oriented webhook ingestion service for processing call completion events.

The service provides:

- Webhook ingestion through HTTP APIs
- PostgreSQL persistence
- Redis integration
- Idempotent webhook processing
- Concurrent duplicate protection
- Account-level call statistics
- Background recording processing
- Graceful shutdown handling
- Docker-based local deployment
- Unit and integration tests
- Race-condition testing using Go's race detector

---

## 2. Technologies Used

### Backend

- Go 1.25
- net/http
- context
- sync
- encoding/json

### Database

- PostgreSQL 16
- pgx/v5

### Cache

- Redis 7
- go-redis/v9

### Infrastructure

- Docker
- Docker Compose
- WSL 2
- Ubuntu

### Testing

- Go testing package
- httptest
- PostgreSQL integration tests
- Redis integration
- Go race detector

---

## 3. Dependencies

The project uses Go Modules to manage dependencies.

The main external dependencies are:

### PostgreSQL Driver

```text
github.com/jackc/pgx/v5
