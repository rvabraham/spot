GO ?= go
GOFLAGS ?=

ifeq ($(shell $(GO) env GOOS),linux)
export CGO_ENABLED = 1
BUILD_TAGS = -tags=ghostty
endif

.PHONY: all
all:
	mkdir -p bin
	cd server && $(GO) build $(GOFLAGS) $(BUILD_TAGS) -o ../bin/spot ./cmd/spot
