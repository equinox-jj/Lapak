FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/api ./cmd/worker ./cmd/seed ./cmd/paysandbox

FROM golang:1.27-alpine AS goose
RUN CGO_ENABLED=0 go install -tags="no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb" \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2

FROM gcr.io/distroless/static-debian12:nonroot AS migrate
COPY --from=goose /go/bin/goose /goose
COPY db/migrations /migrations
ENTRYPOINT ["/goose", "-dir", "/migrations"]
CMD ["up"]

FROM gcr.io/distroless/static-debian12:nonroot AS worker
# Refuses the settings of .env.example. docker-compose.yml turns it off.
ENV APP_ENV=production
COPY --from=build /out/worker /worker
ENTRYPOINT ["/worker"]

FROM gcr.io/distroless/static-debian12:nonroot AS seed
ENV APP_ENV=production
COPY --from=build /out/seed /seed
ENTRYPOINT ["/seed"]

FROM gcr.io/distroless/static-debian12:nonroot AS paysandbox
COPY --from=build /out/paysandbox /paysandbox
EXPOSE 8080
ENTRYPOINT ["/paysandbox"]

FROM gcr.io/distroless/static-debian12:nonroot AS api
ENV APP_ENV=production
COPY --from=build /out/api /api
EXPOSE 8080
ENTRYPOINT ["/api"]
