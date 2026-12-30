//go:build web

package gleanleaf

import "embed"

//go:embed all:web/build
var Web embed.FS
