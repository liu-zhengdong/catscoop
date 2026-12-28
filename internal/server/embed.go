package server

import "embed"

//go:embed all:webdist
var embeddedWeb embed.FS
