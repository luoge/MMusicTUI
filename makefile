build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=v0.1.3b" -o ./dist/MMusicTUI-linux-x86_64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=v0.1.3b" -o ./dist/MMusicTUI-linux-arm
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=v0.1.3b" -o ./dist/MMusicTUI-windows-x86_64.exe
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=v0.1.3b" -o ./dist/MMusicTUI-darwin-arm
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=v0.1.3b" -o ./dist/MMusicTUI-darwin-amd64
	xattr -d com.apple.quarantine ./dist/MMusicTUI-darwin-* 2>/dev/null || true

	lipo -create ./dist/MMusicTUI-darwin-arm ./dist/MMusicTUI-darwin-amd64 -output ./dist/MMusicTUI-darwin-universal