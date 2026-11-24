# Build from the project root:  docker build -f deploy/Dockerfile -t edo-backend .
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrator ./cmd/migrator

FROM alpine:3.22
RUN adduser -D -u 10001 edo
WORKDIR /app
COPY --from=build /out/server /out/migrator ./
COPY configs ./configs
RUN mkdir -p /app/data/files && chown -R edo /app/data
USER edo
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/server"]
