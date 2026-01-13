# Makefile for FileNotify
#
# Usage:
#   make            # Shows available commands
#   make build      # Compiles the binary
#   make run        # Runs the application in TUI mode
#   make run-headless # Runs in headless mode (simulated S3)
#   make test       # Runs unit tests
#   make clean      # Removes binary and logs
#
# Windows Users:
#   Ensure you have 'make' installed (e.g., via Chocolatey: choco install make)
#   or use WSL.

# Variables
BINARY_NAME=filemonitor
BUILD_DIR=bin
LDFLAGS="-s -w"
GOLANGCI_LINT_VERSION=latest

# Detect Windows
EXTENSION=
ifeq ($(OS),Windows_NT)
    EXTENSION=.exe
endif

BINARY=$(BUILD_DIR)/$(BINARY_NAME)$(EXTENSION)

.PHONY: all help build run run-headless test clean coverage

all: help

help: ## Show this help message
	@echo "Usage: make [target]"
	@echo ""
	@echo "Targets:"
	@echo "  build         Compile the binary to $(BUILD_DIR)/"
	@echo "  run           Run the application (TUI mode)"
	@echo "  run-headless  Run the application (Headless mode with debug flags)"
	@echo "  test          Run tests (no cache)"
	@echo "  clean         Remove binaries and logs"

build: ## Compile the binary
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	@go build -ldflags=$(LDFLAGS) -o $(BINARY) ./cmd/filemonitor

run: build ## Run in TUI mode
	@echo "Running $(BINARY_NAME) (TUI)..."
	@./$(BINARY)

run-headless: build ## Run in Headless mode
	@echo "Running $(BINARY_NAME) (Headless - Simulated S3)..."
	@./$(BINARY) -headless -debug -dir ./tst -s3-bucket test-bucket -s3-region us-east-1 -s3-endpoint http://localhost:9000

test: ## Run tests
	@echo "Running tests..."
	@go test -count=1 ./...


# Detect OS for opening browser and cleanup tools
ifeq ($(OS),Windows_NT)
	OPEN_CMD=cmd /c start
	RM=cmd /c del /q /f
	RMDIR=cmd /c rmdir /s /q
else
	UNAME_S = $(shell uname -s)
	RM=rm -f
	RMDIR=rm -rf
	ifeq ($(UNAME_S),Linux)
		OPEN_CMD=xdg-open
	endif
	ifeq ($(UNAME_S),Darwin)
		OPEN_CMD=open
	endif
endif

lint: ## Run linters (uses go run to avoid shell dependency)
	@echo "Running linters with $(GOLANGCI_LINT_VERSION)..."
	@go run github.com/golangci/golangci-lint/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

coverage: ## Run tests and generate coverage report
	@echo "Running tests with coverage..."
	@go test -coverprofile=coverage.out ./...
	@echo "Generating HTML report..."
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Opening coverage report..."
	@$(OPEN_CMD) coverage.html

clean: ## Clean build artifacts
	@echo "Cleaning..."
	@-$(RMDIR) $(BUILD_DIR)
	@-$(RM) app.log
	@-$(RM) coverage.out coverage.html
