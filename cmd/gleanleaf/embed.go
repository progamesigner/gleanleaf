//go:build web

package main

import (
	"github.com/progamesigner/gleanleaf"
	"io/fs"
)

var assets, _ = fs.Sub(gleanleaf.Web, "web/build")
