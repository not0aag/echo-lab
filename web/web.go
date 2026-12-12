// Package web holds the browser front end that echo-lab serve shows at /.
// Its source is TypeScript in src/; the built page in dist/ is committed
// and embedded here, so building echo-lab needs only Go.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

// Files is the built page, with index.html at its root.
func Files() fs.FS {
	f, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is fixed at build time
	}
	return f
}
