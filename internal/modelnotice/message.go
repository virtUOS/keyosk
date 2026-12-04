package modelnotice

import (
	"sort"
	"strings"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/notify"
)

// Lists are the models of a notice, by what is happening to them.
type Lists struct{ Retiring, Removed, Added []string }

// Empty reports whether no list has a model.
func (l Lists) Empty() bool {
	return len(l.Retiring) == 0 && len(l.Removed) == 0 && len(l.Added) == 0
}

// Summarize keeps each model's latest change (highest ID) and sorts each list.
func Summarize(changes []database.ModelChange) Lists {
	latest := map[string]database.ModelChange{}
	for _, c := range changes {
		if p, ok := latest[c.Model]; !ok || c.ID > p.ID {
			latest[c.Model] = c
		}
	}
	var l Lists
	for model, c := range latest {
		switch c.Kind {
		case database.ModelChangeRetiring:
			l.Retiring = append(l.Retiring, model)
		case database.ModelChangeRemoved:
			l.Removed = append(l.Removed, model)
		case database.ModelChangeAdded:
			l.Added = append(l.Added, model)
		}
	}
	sort.Strings(l.Retiring)
	sort.Strings(l.Removed)
	sort.Strings(l.Added)
	return l
}

// Message writes the bilingual notice, German first. An empty name greets
// with the address.
func Message(to, name string, t Texts, l Lists, frontendURL string) notify.Message {
	if name == "" {
		name = to
	}
	var b strings.Builder
	half := func(lang i18n.Lang, hello, text, see string) {
		b.WriteString(hello + " " + name + ",\n\n" + text + "\n\n")
		for _, s := range []struct {
			key    string
			models []string
		}{{"notice.retiring", l.Retiring}, {"notice.removed", l.Removed}, {"notice.added", l.Added}} {
			if len(s.models) > 0 {
				b.WriteString(i18n.T(lang, s.key) + ": " + strings.Join(s.models, ", ") + "\n")
			}
		}
		b.WriteString("\n" + see + "\n\n  " + frontendURL + "\n")
	}
	half(i18n.DE, "Hallo", t.TextDE, "Ihre aktuellen Modelle sehen Sie unter:")
	b.WriteString("\n---\n\n")
	half(i18n.EN, "Hello", t.TextEN, "You can see your current models at:")
	return notify.Message{To: to, Subject: t.SubjectDE + " / " + t.SubjectEN, Body: b.String()}
}
