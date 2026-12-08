package modelnotice

import (
	"context"
	"fmt"
	"strings"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
)

// The settings an admin can change to reword the mail.
const (
	SettingSubjectDE = "model_notice.subject.de"
	SettingSubjectEN = "model_notice.subject.en"
	SettingTextDE    = "model_notice.text.de"
	SettingTextEN    = "model_notice.text.en"
)

// Texts is the wording of the notice, in both languages.
type Texts struct{ SubjectDE, SubjectEN, TextDE, TextEN string }

// DefaultTexts is used for whatever an admin has not set.
var DefaultTexts = Texts{
	SubjectDE: "Änderungen bei den KI-Modellen",
	SubjectEN: "Changes to the AI models",
	TextDE:    "Bei den KI-Modellen, die Sie mit Ihrem API-Schlüssel nutzen können, gibt es Änderungen. Diese Nachricht dient nur zu Ihrer Information.",
	TextEN:    "The AI models you can use with your API key are changing. This message is for your information only.",
}

// LoadTexts returns the saved settings over the defaults. A setting that is
// empty after trimming leaves its default in place.
func LoadTexts(ctx context.Context, store *database.Store) (Texts, error) {
	saved, err := store.Settings(ctx, SettingSubjectDE, SettingSubjectEN, SettingTextDE, SettingTextEN)
	if err != nil {
		return Texts{}, fmt.Errorf("load notice texts: %w", err)
	}
	t := DefaultTexts
	for key, dst := range map[string]*string{
		SettingSubjectDE: &t.SubjectDE, SettingSubjectEN: &t.SubjectEN,
		SettingTextDE: &t.TextDE, SettingTextEN: &t.TextEN,
	} {
		if v := strings.TrimSpace(saved[key]); v != "" {
			*dst = v
		}
	}
	return t, nil
}

// Text returns the explanation in lang: German for DE, English otherwise.
func (t Texts) Text(lang i18n.Lang) string {
	if lang == i18n.DE {
		return t.TextDE
	}
	return t.TextEN
}
