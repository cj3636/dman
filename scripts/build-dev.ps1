$VERSION="codex"
$COMMIT=(git rev-parse --short HEAD)
$BUILD_TIME=(Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
go build -ldflags "-X git.tyss.io/cj3636/dman/internal/buildinfo.Version=$VERSION -X git.tyss.io/cj3636/dman/internal/buildinfo.Commit=$COMMIT -X git.tyss.io/cj3636/dman/internal/buildinfo.BuildTime=$BUILD_TIME" -o c_dman.exe ./cmd/dman