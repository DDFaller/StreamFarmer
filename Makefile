.PHONY: build build-all build-debug clean run

BINARY_NAME=streampoint.farmer
BUILD_DIR=bin

# Release linker flags:
#   -s strips the symbol table
#   -w strips the DWARF debug-info table
# Combined they shave ~25-30% off the binary size with zero behavior
# change. Stack traces from panics still resolve to function names
# (Go embeds those separately) but won't show file:line numbers.
RELEASE_LDFLAGS=-s -w

# Map the host's GOOS/GOARCH to the same naming convention build-all
# uses, so `make build` overwrites the platform-suffixed binary the
# user actually launches (e.g. bin/streampoint.farmer-macos on Apple Silicon)
# instead of dropping a generic bin/streampoint.farmer that gets ignored.
GOOS   := $(shell go env GOOS)
GOARCH := $(shell go env GOARCH)
PLATFORM_SUFFIX := $(strip \
  $(if $(filter darwin/arm64,$(GOOS)/$(GOARCH)),-macos,\
  $(if $(filter darwin/amd64,$(GOOS)/$(GOARCH)),-macos-intel,\
  $(if $(filter linux/amd64,$(GOOS)/$(GOARCH)),-linux,\
  $(if $(filter linux/arm64,$(GOOS)/$(GOARCH)),-linux-arm64,\
  $(if $(filter windows/amd64,$(GOOS)/$(GOARCH)),-windows.exe,\
  ))))))

# `make build` — current platform, release-flavored (stripped, no debug tag).
build: kick-worker
	go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)$(PLATFORM_SUFFIX) ./cmd/streampoint.farmer

kick-worker:
	cargo build --release --locked --manifest-path native/kick-worker/Cargo.toml
	mkdir -p $(BUILD_DIR)
	cp native/kick-worker/target/release/desk-kick $(BUILD_DIR)/streampoint-kick
	tar --exclude=target -czf $(BUILD_DIR)/streampoint-kick-source.tar.gz -C native kick-worker
	cp LICENSE $(BUILD_DIR)/LICENSE-MIT

# `make build-debug` — current platform, with -tags=debug (UI shows
# every prober/heartbeat tick, file:line in stack traces). For
# diagnosing pick / credit issues; never used for releases.
build-debug:
	go build -tags=debug -o $(BUILD_DIR)/$(BINARY_NAME)-debug ./cmd/streampoint.farmer

# `make build-all` — cross-compile every release target. ALL targets
# are stripped + tag-free. Naming kept stable for existing release URLs:
#   streampoint.farmer-macos       = darwin/arm64 (Apple Silicon — primary)
#   streampoint.farmer-macos-intel = darwin/amd64 (Apple Intel)
#   streampoint.farmer-linux       = linux/amd64  (Intel/AMD x86_64)
#   streampoint.farmer-linux-arm64 = linux/arm64  (Raspberry Pi, ARM servers)
#   streampoint.farmer-windows.exe = windows/amd64
build-all:
	@echo "Go frontends only. Each target also requires a natively built streampoint-kick helper."
	GOOS=darwin  GOARCH=arm64 go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)-macos       ./cmd/streampoint.farmer
	GOOS=darwin  GOARCH=amd64 go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)-macos-intel ./cmd/streampoint.farmer
	GOOS=linux   GOARCH=amd64 go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)-linux       ./cmd/streampoint.farmer
	GOOS=linux   GOARCH=arm64 go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)-linux-arm64 ./cmd/streampoint.farmer
	GOOS=windows GOARCH=amd64 go build -ldflags="$(RELEASE_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)-windows.exe ./cmd/streampoint.farmer

run:
	go run ./cmd/streampoint.farmer

clean:
	rm -rf $(BUILD_DIR)

# Windows installer (needs `makensis`; apt install nsis). Builds the exe first.
installer-windows:
	GOOS=windows GOARCH=amd64 go build -ldflags "-s -w" -o streampoint.farmer-windows.exe ./cmd/streampoint.farmer
	makensis -DVERSION=$$(grep -o 'appVersion = "[^"]*"' cmd/streampoint.farmer/main.go | cut -d'"' -f2) -DEXE=../../streampoint.farmer-windows.exe installer/windows/streampoint.farmer.nsi
.PHONY: installer-windows
