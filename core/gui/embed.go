package gui

import "embed"

// webFS holds the complete desktop frontend (HTML, CSS, JS, fonts, artwork).
// It is compiled into the NetMode binary so the app has no external runtime
// files to ship or install.
//
//go:embed web
var webFS embed.FS
