# Build from the project root:  docker build -f deploy/Dockerfile -t edo-backend .
# Images and GOPROXY are build args so CI can point them at an internal registry or proxy
# (GO_IMAGE / RUNTIME_IMAGE / GOPROXY in .gitlab-ci.yml).
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=alpine:3.22

FROM ${GO_IMAGE} AS build
ARG GOPROXY=https://proxy.golang.org,direct
ENV CGO_ENABLED=0 GOFLAGS=-trimpath GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go vet ./... \
 && go build -ldflags="-s -w" -o /out/server ./cmd/server \
 && go build -ldflags="-s -w" -o /out/migrator ./cmd/migrator

FROM ${RUNTIME_IMAGE}
# ca-certificates: https to SSO and the Telegram Bot API; tzdata: TZ=Asia/Tashkent in the logs.
RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 edo
WORKDIR /app
COPY --from=build /out/server /out/migrator ./
COPY configs ./configs
RUN mkdir -p /app/data/files && chown -R edo /app/data
USER edo
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=15s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/server"]
