FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/trust-it ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/analytics-worker ./cmd/analytics-worker

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app
COPY --from=build /out/trust-it /usr/local/bin/trust-it
COPY --from=build /out/analytics-worker /usr/local/bin/analytics-worker
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/trust-it"]
