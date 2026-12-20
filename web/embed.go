// Package web embeds the dashboard templates and static files in the server.
package web

import "embed"

//go:embed templates/*.html static
var Assets embed.FS
