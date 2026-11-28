package handlers

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/keyprovider"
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
		APIBaseURL:      "https://gw/v1",
		KeyRevokeNotice: keyRevokeNotice(&database.User{ProfileExpiresAt: new(time.Now().Add(48 * time.Hour)), RevokeKeyAtExpiry: true}, i18n.DE),
		ExtendUntil:     time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		Models:          []string{"gpt-4o"},
		BudgetUnit:      "$",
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
	}
	data.Usage.Incomplete = true

	var buf bytes.Buffer
	if err := parseDashboardTemplate().Execute(&buf, data); err != nil {
		t.Fatalf("execute: %v", err)
	}
	checkNoEnglishProse(t, buf.String())
}

// The account settings show the profile and its limits, prose as much as the
// dashboard's.
func TestAccountHasNoUntranslatedProse(t *testing.T) {
	for _, data := range accountPages(i18n.DE) {
		var buf bytes.Buffer
		if err := parseAccountTemplate().Execute(&buf, data); err != nil {
			t.Fatalf("execute: %v", err)
		}
		checkNoEnglishProse(t, buf.String())
	}
}

// accountPages are the account settings in each state worth checking: with
// a limited profile and a deadline, with an unlimited one, and with a profile
// that failed to load.
func accountPages(lang i18n.Lang) []accountData {
	base := accountData{
		Lang:      lang,
		User:      &database.User{Name: "T", Email: "t@example.com"},
		CSRFToken: "TOK",
		Langs:     i18n.Supported,
		Themes:    Themes[1:],
		Saved:     true,
	}
	limited, unlimited, failed := base, base, base
	limited.ProfileName = "students"
	limited.ProfileNotice = fmt.Sprintf(i18n.T(lang, "dash.profile.until"), "2026-12-01")
	limited.Quotas = []quotaLine{{Budget: "$0.15", Period: periodLabel("24h", lang), PerKey: true}}
	unlimited.ProfileName = "staff"
	failed.ProfileError = true
	return []accountData{limited, unlimited, failed}
}

// checkNoEnglishProse fails when a German page has English words in its text.
func checkNoEnglishProse(t *testing.T, html string) {
	t.Helper()
	// Strip attributes and script bodies: they carry English identifiers and
	// copy-button JS that are not user-facing prose.
	html = regexp.MustCompile(`(?s)<script.*?</script>`).ReplaceAllString(html, " ")
	html = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(html, " ")

	// Whole-word English markers unlikely to appear in German prose.
	markers := []string{"the", "and", "once", "your", "with", "reset", "requests"}
	text := strings.ToLower(html)
	for _, m := range markers {
		if regexp.MustCompile(`\b` + m + `\b`).MatchString(text) {
			t.Errorf("German page contains the English word %q — a string was not translated", m)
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
		APIBaseURL: "https://gw/v1", KeyRevokeNotice: "The key goes.",
		ProfileError: true, ExtendUntil: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		Models: []string{"gpt-4o"}, NewKey: "sk-new",
		ExpiresInDays: 2, ExpiryUrgent: true, CSRFToken: "TOK",
		BudgetUnit: "$", PrivacyNotice: true,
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
	checkNoRawCatalogueKeys(t, buf.String())
}

func TestAccountRendersNoRawCatalogueKeys(t *testing.T) {
	for _, data := range accountPages(i18n.EN) {
		var buf bytes.Buffer
		if err := parseAccountTemplate().Execute(&buf, data); err != nil {
			t.Fatalf("execute: %v", err)
		}
		checkNoRawCatalogueKeys(t, buf.String())
	}
}

// checkNoRawCatalogueKeys fails when a page shows a catalogue key as text.
func checkNoRawCatalogueKeys(t *testing.T, out string) {
	t.Helper()
	// Script bodies are checked too, not stripped: the quota reset and expiry
	// badge are built in JS from catalogue strings, so a missing key surfaces
	// there rather than in the markup. Stripping scripts hid exactly that,
	// and nine keys shipped missing before this was caught by hand.
	//
	// Tags are dropped so a src="/static/help.js" is not read as a key, but
	// the attributes that put text on the page are kept: a help popover's
	// text lives in data-help, and a missing key there showed nowhere else.
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(out, " ")
	for _, m := range regexp.MustCompile(`\s(?:data-help|aria-label|title|placeholder|alt)="([^"]*)"`).FindAllStringSubmatch(out, -1) {
		text += " " + m[1]
	}

	// Catalogue keys are dotted lowercase identifiers like "dash.quota.used".
	raw := regexp.MustCompile(`\b(dash|help|badge|admin|nav|account)\.[a-z][a-z.]*[a-z]\b`)
	if m := raw.FindAllString(text, -1); len(m) > 0 {
		t.Errorf("template rendered raw catalogue keys (missing from messages.go): %v", m)
	}
}
