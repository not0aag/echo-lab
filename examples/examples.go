// Package examples embeds the example scenes and experiments, so the local
// server can offer them without reading the disk.
package examples

import "embed"

// FS holds the files in this directory: scenes end in .echo.json and
// experiments in .experiment.json.
//
//go:embed *.echo.json *.experiment.json
var FS embed.FS
