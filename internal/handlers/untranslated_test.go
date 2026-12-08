package handlers

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/modelnotice"
)

// English prose that slipped past the i18n pass renders identically in both
// languages. Two spots did exactly that — the quota note and the word
// "tokens" beside the allowance — so check the rendered German page for
// sentences that stayed English rather than trusting review to catch it.
//
// This looks for known English function words as whole words. It cannot catch
// every miss, but it catches hardcoded prose, which is the realistic failure.
func TestDashboardHasNoUntranslatedProse(t *testing.T) {
	data := dashboardData{
		Lang:   i18n.DE,
		User:   &database.User{Name: "T", Email: "t@example.com"},
		APIKey: &database.APIKey{KeyPrefix: "sk-abc", ExpiresAt: time.Now().Add(24 * time.Hour)},
		// Populate every conditional block, or an untranslated string inside
		// one that stays hidden is not examined at all.
		APIBaseURL:  "https://gw/v1",
		Quotas:      []quotaLine{{Budget: "$0.15", Period: "per day"}},
		ProfileName: "students",
		ExtendUntil: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		Models:      []string{"gpt-4o"},
		BudgetUnit:  "$",
		Usage: usageReport{
			Days:  []keyprovider.DailyUsage{{Day: "2026-08-01", Tokens: 10}},
			Total: 10, Peak: 10,
			Windows: []quotaWindowView{{Period: "1h", Label: "pro Stunde",
				Used: 0.05, Limit: 0.15, Pct: 33, ResetsAt: time.Now().Add(time.Hour)}},
			Models: []keyprovider.ModelUsage{{Model: "gpt-4o", Requests: 3,
				PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10}},
		},
		ExpiresInDays: 2,
		ExpiryUrgent:  true,
		NewKey:        "sk-new",
		CSRFToken:     "TOK",
		PrivacyNotice: true,
		ProfileError:  true,
		// Open and Note are never both set; both here render every part.
		ModelNotice: &modelNoticeView{Open: true, Note: true, Text: "Ein Hinweis.",
			Lists: modelnotice.Lists{Retiring: []string{"a"}, Removed: []string{"b"}, Added: []string{"gpt-4o"}}},
		RetiringModels: map[string]bool{"gpt-4o": true},
	}
	data.Usage.Incomplete = true

	var buf bytes.Buffer
	if err := parseDashboardTemplate().Execute(&buf, data); err != nil {
		t.Fatalf("execute: %v", err)
	}

	// Strip attributes and script bodies: they carry English identifiers and
	// copy-button JS that are not user-facing prose.
	html := buf.String()
	html = regexp.MustCompile(`(?s)<script.*?</script>`).ReplaceAllString(html, " ")
	html = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(html, " ")

	// Whole-word English markers unlikely to appear in German prose.
	markers := []string{"the", "and", "once", "your", "with", "reset", "requests"}
	text := strings.ToLower(html)
	for _, m := range markers {
		if regexp.MustCompile(`\b` + m + `\b`).MatchString(text) {
			t.Errorf("German dashboard contains the English word %q — a string was not translated", m)
		}
	}
}

// A template can reference a catalogue key that does not exist; T then renders
// the key itself, so the page shows "dash.quota.remaining" as literal text.
// This happened while adding the quota display, so check for the pattern
// rather than relying on someone noticing it in a screenshot.
func TestDashboardRendersNoRawCatalogueKeys(t *testing.T) {
	data := dashboardData{
		Lang:   i18n.EN,
		User:   &database.User{Name: "T", Email: "t@example.com"},
		APIKey: &database.APIKey{KeyPrefix: "sk-abc", ExpiresAt: time.Now().Add(24 * time.Hour)},
		// Every conditional block on, so no branch escapes the check.
		APIBaseURL: "https://gw/v1", Quotas: []quotaLine{{Budget: "$0.15", Period: "per day"}},
		ProfileName: "students", ExtendUntil: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		Models: []string{"gpt-4o"}, NewKey: "sk-new",
		ExpiresInDays: 2, ExpiryUrgent: true, CSRFToken: "TOK",
		BudgetUnit: "$", PrivacyNotice: true,
		ModelNotice: &modelNoticeView{Open: true, Note: true, Text: "A note.",
			Lists: modelnotice.Lists{Retiring: []string{"a"}, Removed: []string{"b"}, Added: []string{"gpt-4o"}}},
		RetiringModels: map[string]bool{"gpt-4o": true},
		Usage: usageReport{
			Days:  []keyprovider.DailyUsage{{Day: "2026-08-25", Tokens: 204}},
			Total: 204, Peak: 204,
			Windows: []quotaWindowView{{Period: "1h", Label: "pro Stunde",
				Used: 0.05, Limit: 0.15, Pct: 33, ResetsAt: time.Now().Add(time.Hour)}},
			Models: []keyprovider.ModelUsage{{Model: "gpt-4o", Requests: 3,
				PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10}},
		},
	}

	var buf bytes.Buffer
	if err := parseDashboardTemplate().Execute(&buf, data); err != nil {
		t.Fatalf("execute: %v", err)
	}
	// Script bodies are checked too, not stripped: the quota reset and expiry
	// badge are built in JS from catalogue strings, so a missing key surfaces
	// there rather than in the markup. Stripping scripts hid exactly that,
	// and nine keys shipped missing before this was caught by hand.
	//
	// Tags are dropped so a src="/static/help.js" is not read as a key, but
	// the attributes that put text on the page are kept: a help popover's
	// text lives in data-help, and a missing key there showed nowhere else.
	out := buf.String()
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(out, " ")
	for _, m := range regexp.MustCompile(`\s(?:data-help|aria-label|title|placeholder|alt)="([^"]*)"`).FindAllStringSubmatch(out, -1) {
		text += " " + m[1]
	}

	// Catalogue keys are dotted lowercase identifiers like "dash.quota.used".
	raw := regexp.MustCompile(`\b(dash|help|badge|admin|nav|notice)\.[a-z][a-z.]*[a-z]\b`)
	if m := raw.FindAllString(text, -1); len(m) > 0 {
		t.Errorf("template rendered raw catalogue keys (missing from messages.go): %v", m)
	}
}
