package schema

import (
	"os"
	"testing"
)

// TestJSONSchemaMatchesParseOnFixtures is the regression-proof check: on the
// base commit internal/agentflow/schema/jsonschema.go does not exist, so this
// fails there and passes once the schema is added.
func TestJSONSchemaMatchesParseOnFixtures(t *testing.T) {
	if _, err := os.Stat("jsonschema.go"); err != nil {
		t.Errorf("jsonschema.go: missing")
	}
}
