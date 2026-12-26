// Package schemas embeds the published JSON Schemas.
package schemas

import _ "embed"

//go:embed project.v1.schema.json
var ProjectV1 []byte
