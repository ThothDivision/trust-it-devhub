# One container for DevHub: the Go API plus the built React app (site/) on the same origin.
# Build context is the repository root. The API serves /api, /healthz and the pages.
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/trust-it ./cmd/api

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app
COPY --from=build /out/trust-it /usr/local/bin/trust-it
COPY site/ /srv/site/
ENV STATIC_DIR=/srv/site PORT=8080
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/trust-it"]
