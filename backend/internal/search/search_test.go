package search

import (
	"reflect"
	"testing"
)

func TestNormalize(t *testing.T) {
	if got := Normalize("Tata Tea-500g (Premium)"); !reflect.DeepEqual(got, []string{"tata", "tea", "500", "g", "premium"}) {
		t.Fatal(got)
	}
}

func TestRank(t *testing.T) {
	docs := []Doc{
		{"tata500", []string{"Tata Tea Premium 500g", "TT500"}},
		{"tata1k", []string{"Tata Tea Premium 1kg"}},
		{"parleg", []string{"Parle-G Biscuit 100g", "parle g"}},
		{"oil", []string{"Fortune Sunflower Oil 1L"}},
		{"redlabel", []string{"Red Label Tea 500g"}},
	}
	cases := map[string]string{
		"tata tea 500": "tata500",
		"parle g":      "parleg",
		"parleg":       "parleg",
		"prale g":      "parleg", // typo
		"sunflwr oil":  "oil",    // missing letter
		"fortu":        "oil",    // half typed
		"tt500":        "tata500",
		"red lable":    "redlabel",
		"redlabel 500":  "redlabel",
		"tata tee 500":  "tata500",
	}
	for q, want := range cases {
		got := Rank(q, docs, 3)
		if len(got) == 0 || got[0] != want {
			t.Errorf("Rank(%q) = %v, want %s first", q, got, want)
		}
	}
	if got := Rank("tea 1kg", docs, 3); len(got) == 0 || got[0] != "tata1k" {
		t.Errorf("tea 1kg -> %v", got)
	}
	if got := Rank("xyz", docs, 3); len(got) != 0 {
		t.Errorf("no match expected, got %v", got)
	}
}

func TestFold(t *testing.T) {
	if fold("ashirwad") != fold("aashirvaad") {
		t.Fatalf("%s vs %s", fold("ashirwad"), fold("aashirvaad"))
	}
	if Score("ashirwad atta", "Aashirvaad Atta 5kg") == 0 {
		t.Fatal("spelling variant should match")
	}
}
