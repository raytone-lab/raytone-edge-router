// Package console contains the web assets served by the router itself.
package console

import "embed"

//go:embed index.html tokens.css app.css i18n.js app.js uplinks.js favicon.svg logos
var Assets embed.FS
