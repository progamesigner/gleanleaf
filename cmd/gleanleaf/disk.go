//go:build !web

package main

import "os"

var assets = os.DirFS("web/build")
