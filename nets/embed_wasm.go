//go:build js

package nets

// ProdNNUE is empty in WASM builds; the web app fetches the net separately via nnue-manifest.json.
var ProdNNUE []byte
