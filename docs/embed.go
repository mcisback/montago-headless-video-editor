// Package docs embeds the guides served as MCP resources.
package docs

import _ "embed"

//go:embed editing.md
var Editing string
