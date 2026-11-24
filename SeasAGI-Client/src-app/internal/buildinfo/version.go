package buildinfo

// Version is the client version number; the default value stays in sync with scripts/version.txt.
// The build script overrides it at compile time via
// -ldflags "-X github.com/SeasAGI/SeasAGI-Client/internal/buildinfo.Version=$VERSION",
// so no file needs to be read at runtime.
var Version = "0.2.6"
