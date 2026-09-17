// Package hubui serves the embedded management console (Vue3 build output).
// The static assets live in ./static and are compiled into the agentctl
// binary; the hub mounts them read-only under /ui/ with no authentication
// (pages carry no data — every API call needs a Bearer token).
package hubui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:static
var staticFS embed.FS

// Handler returns the /ui subtree handler. Mount it at "/ui/" on the hub
// mux: net/http's ServeMux then redirects "/ui" to "/ui/" automatically.
func Handler() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic("hubui: embedded assets missing: " + err.Error())
	}
	return http.StripPrefix("/ui/", http.FileServer(http.FS(sub)))
}
