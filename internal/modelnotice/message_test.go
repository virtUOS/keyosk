package modelnotice

import (
	"reflect"
	"strings"
	"testing"

	"github.com/virtuos/keyosk/internal/database"
)

func TestSummarize(t *testing.T) {
	got := Summarize([]database.ModelChange{
		{ID: 1, Model: "a", Kind: database.ModelChangeAdded},
		{ID: 2, Model: "b", Kind: database.ModelChangeRetiring},
		{ID: 3, Model: "b", Kind: database.ModelChangeRemoved},
		{ID: 4, Model: "c", Kind: database.ModelChangeAdded},
	})
	want := Lists{Removed: []string{"b"}, Added: []string{"a", "c"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Summarize = %+v, want %+v", got, want)
	}
	if got.Empty() || !(Lists{}).Empty() {
		t.Error("Empty is wrong")
	}
}

func TestMessage(t *testing.T) {
	l := Lists{Retiring: []string{"m1"}, Added: []string{"m2", "m3"}}
	m := Message("u@x", "Ute", DefaultTexts, l, "https://k")
	if m.To != "u@x" {
		t.Errorf("To = %q", m.To)
	}
	if m.Subject != "Änderungen bei den KI-Modellen / Changes to the AI models" {
		t.Errorf("Subject = %q", m.Subject)
	}
	if !strings.HasPrefix(m.Body, "Hallo Ute,\n\n"+DefaultTexts.TextDE) {
		t.Errorf("body start: %q", m.Body)
	}
	de, en, ok := strings.Cut(m.Body, "\n---\n")
	if !ok {
		t.Fatal("no separator")
	}
	for _, s := range []string{"Bald nicht mehr verfügbar: m1", "Neu: m2, m3"} {
		if !strings.Contains(de, s) {
			t.Errorf("German half lacks %q", s)
		}
	}
	for _, s := range []string{"Hello Ute,", "Going away soon: m1", "New: m2, m3"} {
		if !strings.Contains(en, s) {
			t.Errorf("English half lacks %q", s)
		}
	}
	if strings.Contains(m.Body, "Nicht mehr verfügbar") || strings.Contains(m.Body, "No longer available") {
		t.Error("empty list has a heading")
	}
	if strings.Count(de, "https://k") != 1 || strings.Count(en, "https://k") != 1 {
		t.Error("URL not once in each half")
	}
	if m := Message("u@x", "", DefaultTexts, l, "https://k"); !strings.Contains(m.Body, "Hallo u@x,") || !strings.Contains(m.Body, "Hello u@x,") {
		t.Errorf("empty name: %q", m.Body)
	}
}
