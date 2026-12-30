// Package web embeds the lightweight Forum dashboard assets so the binary is
// a single self-contained executable.
package web

import "embed"

// Files contains index.html, dashboard.js and styles.css.
//
//go:embed index.html dashboard.js styles.css
var Files embed.FS
