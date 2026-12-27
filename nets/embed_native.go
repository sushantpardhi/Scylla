//go:build !js

package nets

import _ "embed"

// ProdNNUE holds the embedded production NNUE network bytes for native builds.
//
//go:embed prod.nnue
var ProdNNUE []byte
