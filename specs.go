// Package server embeds the contract in specs/ for the server binary.
// specs/ itself holds no Go code.
package server

import _ "embed"

// OpenAPI is specs/openapi/v1.yaml.
//
//go:embed specs/openapi/v1.yaml
var OpenAPI []byte

// SpecsVersion is the specs release the server implements, such as 0.3.0:
// the nearest specs-vX.Y.Z tag of the commit it was built from. Builds set
// it with scripts/release/specs-version.sh:
//
//	-ldflags "-X github.com/meadowboard/server.SpecsVersion=0.3.0"
//
// It is "dev" in a build that doesn't set it.
var SpecsVersion = "dev"
