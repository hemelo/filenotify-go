# Stage 1: Builder
FROM golang:alpine AS builder

# Install git for fetching dependencies (if needed)
RUN apk add --no-cache git

WORKDIR /app

# Copy go mod and sum files
COPY go.mod go.sum ./

# Download all dependencies. Dependencies will be cached if the go.mod and go.sum files are not changed
RUN go mod download

# Copy the source code
COPY . .

# Build the application
# We disable CGO for a static binary and to avoid issues with alpine/distroless compatibility if needed
RUN CGO_ENABLED=0 GOOS=linux go build -o filemonitor cmd/filemonitor/main.go

# Stage 2: Runner
FROM alpine:latest

WORKDIR /app

# Copy the binary from the builder stage
COPY --from=builder /app/filemonitor .

# Ensure the target directory for monitoring exists
RUN mkdir -p /app/target

# Set executable permission (should already be set, but good practice)
RUN chmod +x /app/filemonitor

# Command to run (can be overridden by docker-compose)
CMD ["./filemonitor"]
