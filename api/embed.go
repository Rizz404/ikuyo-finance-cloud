// Package openapi menyertakan kontrak API ke dalam binary, supaya validasi
// memakai skema yang sama dengan sumber kode server.
package openapi

import _ "embed"

//go:embed openapi.yaml
var Spec []byte
