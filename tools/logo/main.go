// Command logo writes the Holos mark, a round badge with a canopy of dots
// across its top and a square H in its center, as SVG files, and as PNG
// files for favicons and for places that cannot show SVG. The numbers in
// Default are the source of the design; the files are build output.
//
//	go run ./tools/logo -out site/static
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// Files maps each output path, relative to -out, to its contents.
func Files(p Params) map[string][]byte {
	return map[string][]byte{
		"images/logo.svg":                       []byte(Full(p, Solarized)),
		"images/logo-mono.svg":                  []byte(Mono(p)),
		"images/logo-512.png":                   PNG(p, Solarized, 512),
		"favicons/favicon.svg":                  []byte(Full(p, Solarized)),
		"favicons/favicon-32x32.png":            PNG(p, Solarized, 32),
		"favicons/apple-touch-icon-180x180.png": PNG(p, Solarized, 180),
	}
}

func main() {
	out := flag.String("out", "site/static", "directory to write the files under")
	sketch := flag.Bool("sketch", false, "also write images/logo-sketch.svg, the geometry drawn for review")
	flag.Parse()
	files := Files(Default)
	if *sketch {
		files["images/logo-sketch.svg"] = []byte(Sketch(Default))
	}
	for name, body := range files {
		path := filepath.Join(*out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
