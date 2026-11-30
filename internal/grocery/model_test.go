package grocery

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCreateKeysJSONRoundTrip(t *testing.T) {
	tests := []struct {
		name     string
		data     string
		newValue func() any
		key      func(any) string
	}{
		{"item", `{"id":"1","create_key":"item-key"}`, func() any { return new(Item) }, func(v any) string { return v.(*Item).CreateKey }},
		{"ingredient", `{"id":"2","recipe_id":"3","create_key":"ingredient-key"}`, func() any { return new(Item) }, func(v any) string { return v.(*Item).CreateKey }},
		{"recipe", `{"id":"3","create_key":"recipe-key"}`, func() any { return new(Recipe) }, func(v any) string { return v.(*Recipe).CreateKey }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := tt.newValue()
			if err := json.Unmarshal([]byte(tt.data), original); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			restored := tt.newValue()
			if err := json.Unmarshal(encoded, restored); err != nil {
				t.Fatal(err)
			}
			if tt.key(original) == "" || tt.key(restored) != tt.key(original) {
				t.Fatalf("create key did not survive JSON round trip: %q -> %q", tt.key(original), tt.key(restored))
			}
		})
	}
}

func TestCreateKeysOptional(t *testing.T) {
	for name, value := range map[string]any{"item": Item{ID: "1"}, "ingredient": Item{ID: "2", RecipeID: "3"}, "recipe": Recipe{ID: "3"}} {
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"create_key"`) {
				t.Fatalf("empty create key should be omitted: %s", encoded)
			}
		})
	}
}
