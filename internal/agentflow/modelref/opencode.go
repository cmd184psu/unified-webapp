// Package modelref formats model identifiers shared by dispatch and error attribution.
package modelref

import "strings"

// OpenCodeBuiltin and Kilo name CLI providers with their own model namespaces.
const OpenCodeBuiltin = "opencode"
const Kilo = "kilo"

// OpenCode returns the exact --model argument for this backend.
func OpenCode(apiType, backend, model string) string {
	switch apiType {
	case OpenCodeBuiltin:
		if strings.Contains(model, "/") {
			return model
		}
		return OpenCodeBuiltin + "/" + model
	case Kilo:
		return model
	default:
		return backend + "/" + model
	}
}
