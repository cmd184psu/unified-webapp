// Package schema extracts and validates the structured JSON object an agent
// returns as its final message.
package schema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// JSONSchema returns a JSON Schema describing the structured output a role must
// produce. It is derived from the Go structs in this package (and the nested
// model.RegressionProof / model.FRD) so it stays in step with Parse.
func JSONSchema(role string) (json.RawMessage, error) {
	t, ok := roleType(role)
	if !ok {
		return nil, fmt.Errorf("schema: unknown role %q", role)
	}
	s := schemaForType(t)
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

func roleType(role string) (reflect.Type, bool) {
	switch role {
	case "worker", "cleanup":
		return reflect.TypeOf(WorkerOut{}), true
	case "reviewer", "merger-review":
		return reflect.TypeOf(ReviewOut{}), true
	case "planner":
		return reflect.TypeOf(PlanOut{}), true
	case "plan_reviewer", "second_reader":
		return reflect.TypeOf(PlanReviewOut{}), true
	case "reword":
		return reflect.TypeOf(RewordOut{}), true
	case "drafter":
		return reflect.TypeOf(FRDDraft{}), true
	case "acceptance", "final check":
		return reflect.TypeOf(AcceptanceOut{}), true
	case "judge":
		return reflect.TypeOf(JudgeOut{}), true
	case "merger":
		return reflect.TypeOf(MergerOut{}), true
	case "coordinator":
		return reflect.TypeOf(CoordinatorOut{}), true
	}
	return nil, false
}

// requiredOverride names the fields a type's Validate method requires
// unconditionally. A nil result means "derive from the json omitempty tag".
func requiredOverride(t reflect.Type) map[string]bool {
	switch t {
	case reflect.TypeOf(WorkerOut{}):
		return strSet("summary")
	case reflect.TypeOf(ReviewOut{}):
		return strSet("summary", "verdict")
	case reflect.TypeOf(Issue{}):
		return strSet("description", "severity")
	case reflect.TypeOf(NeededFile{}):
		return strSet("path", "reason")
	case reflect.TypeOf(Gap{}):
		return strSet("requirement", "evidence", "problem", "fix")
	case reflect.TypeOf(PlanOut{}):
		return strSet()
	case reflect.TypeOf(PlanQuestion{}):
		return strSet("kind", "problem", "changes")
	case reflect.TypeOf(model.QuotedLine{}), reflect.TypeOf(model.LineChange{}):
		return strSet("requirement", "text")
	case reflect.TypeOf(PlanTask{}):
		return strSet("id", "title", "prompt", "files_touched")
	case reflect.TypeOf(PlanRename{}):
		return strSet()
	case reflect.TypeOf(PlanTest{}):
		return strSet("requirement", "task", "shows")
	case reflect.TypeOf(PlanReviewOut{}):
		return strSet()
	case reflect.TypeOf(PlanIssue{}):
		return strSet("requirement", "quote", "problem")
	case reflect.TypeOf(RewordOut{}):
		return strSet("changes")
	case reflect.TypeOf(FRDDraft{}):
		return strSet()
	case reflect.TypeOf(FRDSplit{}):
		return strSet("parts")
	case reflect.TypeOf(AcceptanceOut{}):
		return strSet("verdict")
	case reflect.TypeOf(MergerOut{}):
		return strSet("summary")
	case reflect.TypeOf(JudgeOut{}):
		return strSet("decision", "reason", "quotes")
	case reflect.TypeOf(SplitPart{}):
		return strSet("title", "prompt", "acceptance", "files_touched")
	case reflect.TypeOf(Quote{}):
		return strSet("file", "text")
	case reflect.TypeOf(CoordinatorOut{}):
		return strSet("summary")
	case reflect.TypeOf(CoordinatorAction{}):
		return strSet("kind", "reason")
	case reflect.TypeOf(CoordinatorQuestion{}):
		return strSet("question")
	case reflect.TypeOf(model.FRD{}):
		return strSet("objective", "requirements")
	case reflect.TypeOf(model.FRDRequirement{}):
		return strSet("description")
	case reflect.TypeOf(model.FRDAC{}):
		return strSet("criterion")
	case reflect.TypeOf(model.FRDDecision{}):
		return strSet()
	case reflect.TypeOf(model.FRDGroup{}):
		return strSet()
	case reflect.TypeOf(model.RegressionProof{}):
		return strSet("file", "test")
	}
	return nil
}

func strSet(names ...string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out
}

func schemaForType(t reflect.Type) map[string]any {
	if t.Kind() == reflect.Pointer {
		return schemaForType(t.Elem())
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaForType(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaForType(t.Elem())}
	case reflect.Struct:
		props := map[string]any{}
		required := []string{}
		override := requiredOverride(t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := jsonFieldName(f)
			if f.Anonymous && name == "" {
				nested := schemaForType(f.Type)
				if np, ok := nested["properties"].(map[string]any); ok {
					for k, v := range np {
						props[k] = v
					}
				}
				if nr, ok := nested["required"].([]string); ok {
					required = append(required, nr...)
				}
				continue
			}
			if name == "" {
				name = f.Name
			}
			if name == "-" {
				continue
			}
			props[name] = schemaForType(f.Type)
			if override != nil {
				if override[name] {
					required = append(required, name)
				}
			} else {
				tag := f.Tag.Get("json")
				omitempty := strings.Contains(tag, "omitempty")
				if !omitempty {
					required = append(required, name)
				}
			}
		}
		out := map[string]any{
			"type":                 "object",
			"properties":           props,
			"additionalProperties": false,
		}
		if len(required) > 0 {
			out["required"] = required
		}
		return out
	case reflect.Interface:
		return map[string]any{}
	default:
		return map[string]any{}
	}
}

func jsonFieldName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" {
		return ""
	}
	name := strings.Split(tag, ",")[0]
	return strings.TrimSpace(name)
}
