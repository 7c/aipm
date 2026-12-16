// Package apispec embeds the OpenAPI document so the binary can serve it.
package apispec

import _ "embed"

// YAML is the OpenAPI contract of the AIPM API.
//
//go:embed openapi.yaml
var YAML []byte
