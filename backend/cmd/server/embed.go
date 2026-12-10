package main

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distEmbedFS embed.FS

//go:embed data/tjma2020a.-00000
var seismicTableBytes []byte

func distFS() fs.FS {
	sub, err := fs.Sub(distEmbedFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
