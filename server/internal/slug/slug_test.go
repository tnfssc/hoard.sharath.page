package slug

import (
	"encoding/json"
	"os"
	"testing"
)

type cases struct {
	Valid   []string `json:"valid"`
	Invalid []string `json:"invalid"`
	// LabelOnly are reserved org slugs that are fine as app labels.
	LabelOnly []string `json:"labelOnly"`
	FromName  []struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"fromName"`
}

func TestSharedCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var c cases
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	for _, s := range c.Valid {
		if err := Validate(s); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", s, err)
		}
	}
	labelOnly := map[string]bool{}
	for _, s := range c.LabelOnly {
		labelOnly[s] = true
		if err := ValidateLabel(s); err != nil {
			t.Errorf("ValidateLabel(%q) = %v, want nil", s, err)
		}
		if Validate(s) == nil {
			t.Errorf("Validate(%q) = nil, want reserved", s)
		}
	}
	for _, s := range c.Valid {
		if err := ValidateLabel(s); err != nil {
			t.Errorf("ValidateLabel(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range c.Invalid {
		if Validate(s) == nil {
			t.Errorf("Validate(%q) = nil, want error", s)
		}
		if !labelOnly[s] && ValidateLabel(s) == nil {
			t.Errorf("ValidateLabel(%q) = nil, want error", s)
		}
	}
	for _, f := range c.FromName {
		if got := FromName(f.Name); got != f.Slug {
			t.Errorf("FromName(%q) = %q, want %q", f.Name, got, f.Slug)
		}
	}
}
