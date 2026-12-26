# ---------- build stage ----------
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/simple-service .

# ---------- run stage ----------
FROM alpine:3.20
RUN apk add --no-cache ca-certificates curl && adduser -D app
USER app
COPY --from=build /bin/simple-service /bin/simple-service
EXPOSE 8080 6060
ENTRYPOINT ["/bin/simple-service"]
