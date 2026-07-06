package ops

import (
	"embed"
	"io/fs"
	"net/http"
)

// Embedded static assets: vendored pinned JS (htmx + SSE extension, Alpine,
// Lightweight Charts), the built stylesheet, and self-hosted IBM Plex fonts.
// The binary is self-contained — no CDN at runtime (frontend-toolchain spec).
//
//go:embed assets
var embeddedAssets embed.FS

// AssetsHandler serves the embedded assets; mount under /ops/assets/.
func AssetsHandler() http.Handler {
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic("ops: embedded assets subtree missing: " + err.Error())
	}
	return http.StripPrefix("/ops/assets/", http.FileServer(http.FS(sub)))
}
