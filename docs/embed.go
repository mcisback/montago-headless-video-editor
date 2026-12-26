// Package docs embeds the guides that the program itself shows.
package docs

import _ "embed"

//go:embed editing.md
var Editing string

//go:embed agent.md
var Agent string
