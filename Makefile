PLUGIN_NAME := chatgpt-bridge
ENTRYPOINT  := ./cmd/chatgpt-bridge-plugin
DIST_DIR    := dist/plugins

.PHONY: all build-windows build-linux build-darwin test vet clean

all: build-windows

build-windows:
	@mkdir -p $(DIST_DIR)/windows/amd64
	CGO_ENABLED=1 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o $(DIST_DIR)/windows/amd64/$(PLUGIN_NAME).dll $(ENTRYPOINT)

build-linux:
	@mkdir -p $(DIST_DIR)/linux/amd64
	CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o $(DIST_DIR)/linux/amd64/$(PLUGIN_NAME).so $(ENTRYPOINT)

build-darwin:
	@mkdir -p $(DIST_DIR)/darwin/arm64
	CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o $(DIST_DIR)/darwin/arm64/$(PLUGIN_NAME).dylib $(ENTRYPOINT)

vet:
	go vet ./...

test:
	go test -v ./...

clean:
	rm -rf $(DIST_DIR)
