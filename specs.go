// Package server embeds the contract in specs/ for the server binary.
// specs/ itself holds no Go code.
package server

import _ "embed"

// OpenAPI is specs/openapi/v1.yaml.
//
//go:embed specs/openapi/v1.yaml
var OpenAPI []byte

// SpecsVersion is specs/VERSION: the version of the contract.
//
//go:embed specs/VERSION
var SpecsVersion string
