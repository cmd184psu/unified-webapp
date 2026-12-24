package schema

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/prompts"
)

// parseFixture runs Parse for the role's type on raw, so the comparison
// exercises Parse's DisallowUnknownFields, trailing-data and Validate checks.
func parseFixture(role string, raw json.RawMessage) error {
	switch role {
	case "worker", "cleanup":
		_, err := Parse[WorkerOut](raw)
		return err
	case "reviewer", "merger-review":
		_, err := Parse[ReviewOut](raw)
		return err
	case "planner":
		_, err := Parse[PlanOut](raw)
		return err
	case "plan_reviewer", "second_reader":
		_, err := Parse[PlanReviewOut](raw)
		return err
	case "reword":
		_, err := Parse[RewordOut](raw)
		return err
	case "drafter":
		_, err := Parse[FRDDraft](raw)
		return err
	case "acceptance":
		_, err := Parse[AcceptanceOut](raw)
		return err
	case "judge":
		_, err := Parse[JudgeOut](raw)
		return err
	case "merger":
		_, err := Parse[MergerOut](raw)
		return err
	case "coordinator":
		_, err := Parse[CoordinatorOut](raw)
		return err
	}
	return fmt.Errorf("schema: unknown role %q", role)
}

// loadFixture extracts the example JSON object from a role's prompt, applying
// the same placeholder substitutions as drift_test.go.
func loadFixture(role string) (json.RawMessage, error) {
	text, err := prompts.Load(role)
	if err != nil {
		return nil, err
	}
	_, out, ok := strings.Cut(text, "## Output")
	if !ok {
		return nil, fmt.Errorf("prompt has no Output section")
	}
	out = enumPlaceholder.ReplaceAllStringFunc(out, func(m string) string {
		first, _, _ := strings.Cut(strings.Trim(m, `"`), "|")
		return `"` + first + `"`
	})
	out = strings.ReplaceAll(out, `"blocked":"reason you could not judge; omit otherwise"`, `"blocked":""`)
	out = strings.ReplaceAll(out, `"blocked":"reason you could not finish; omit when you finished"`, `"blocked":""`)
	return ExtractFinal(out)
}

// TestJSONSchemaCompareWithParseOnFixtures checks that the schema produced by
// JSONSchema agrees with Parse on the prompt fixtures.
func TestJSONSchemaCompareWithParseOnFixtures(t *testing.T) {
	for _, role := range prompts.Roles {
		t.Run(role, func(t *testing.T) {
			rawSchema, err := JSONSchema(role)
			if err != nil {
				t.Fatal(err)
			}
			var sch map[string]any
			if err := json.Unmarshal(rawSchema, &sch); err != nil {
				t.Fatal(err)
			}
			if sch["type"] != "object" {
				t.Fatalf("schema type = %v", sch["type"])
			}
			props, _ := sch["properties"].(map[string]any)
			if props == nil {
				t.Fatal("schema has no properties")
			}
			if sch["additionalProperties"] != false {
				t.Fatalf("additionalProperties = %v", sch["additionalProperties"])
			}

			fixture, err := loadFixture(role)
			if err != nil {
				t.Fatal(err)
			}
			// Parse must accept the fixture.
			if err := parseFixture(role, fixture); err != nil {
				t.Fatalf("fixture does not parse: %v", err)
			}

			var obj map[string]any
			if err := json.Unmarshal(fixture, &obj); err != nil {
				t.Fatal(err)
			}
			requiredSet := map[string]bool{}
			if req, ok := sch["required"].([]any); ok {
				for _, r := range req {
					requiredSet[r.(string)] = true
				}
			}
			// required fields present in the fixture
			for name := range requiredSet {
				if _, ok := obj[name]; !ok {
					t.Errorf("required field %q missing from fixture", name)
				}
			}
			// no unknown fields in the fixture
			for k := range obj {
				if _, ok := props[k]; !ok {
					t.Errorf("fixture has field %q not in schema properties", k)
				}
			}

			// Agreement, over-requirement: every field the schema marks required
			// must be one Parse rejects when omitted.
			for fieldName := range requiredSet {
				m := map[string]any{}
				if err := json.Unmarshal(fixture, &m); err != nil {
					t.Fatal(err)
				}
				delete(m, fieldName)
				b, _ := json.Marshal(m)
				if err := parseFixture(role, json.RawMessage(b)); err == nil {
					t.Errorf("field %q: schema requires it but Parse accepts its omission", fieldName)
				}
			}
			// Agreement, under-requirement: every field Parse rejects when
			// omitted must be one the schema marks required.
			for fieldName := range props {
				m := map[string]any{}
				if err := json.Unmarshal(fixture, &m); err != nil {
					t.Fatal(err)
				}
				if _, ok := m[fieldName]; !ok {
					continue
				}
				delete(m, fieldName)
				b, _ := json.Marshal(m)
				if err := parseFixture(role, json.RawMessage(b)); err != nil {
					if !requiredSet[fieldName] {
						t.Errorf("field %q: Parse rejects its omission but schema does not require it: %v", fieldName, err)
					}
				}
			}
		})
	}
}
