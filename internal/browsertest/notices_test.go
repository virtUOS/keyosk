//go:build browser

package browsertest

import (
	"testing"

	"github.com/mxschmitt/playwright-go"
)

// The popup shows on the first page after a change, once; then a note stays
// in the corner until it is dismissed.
func TestModelNoticeShowsOnce(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "notice", pageOptions{})
	dialog := page.Locator("#model-notice")
	note := page.Locator(".model-notice-note")

	goTo(t, page, "/")
	check(t, expect.Locator(dialog).ToBeVisible())
	check(t, expect.Locator(dialog).ToContainText("mock-retired"))
	check(t, expect.Locator(dialog).ToContainText("mock-large"))
	check(t, expect.Locator(dialog.Locator("h4", playwright.LocatorLocatorOptions{
		HasText: "No longer available",
	})).ToBeVisible())

	click(t, dialog.Locator("#model-notice-seen").GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "OK"}))
	check(t, expect.Locator(dialog).ToBeHidden())
	check(t, expect.Locator(note).ToBeVisible())

	// Seen: the next page opens no popup, and the note stays.
	goTo(t, page, "/")
	check(t, expect.Locator(note).ToBeVisible())
	check(t, expect.Locator(dialog).ToBeHidden())

	click(t, note.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Hide this note"}))
	check(t, expect.Locator(note).ToHaveCount(0))
	goTo(t, page, "/")
	check(t, expect.Locator(note).ToHaveCount(0))
	check(t, expect.Locator(dialog).ToHaveCount(0))
}

// Escape closes the popup as OK does, and the note's Details button opens it
// again.
func TestModelNoticeEscapeAndDetails(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "notice2", pageOptions{})
	dialog := page.Locator("#model-notice")
	note := page.Locator(".model-notice-note")

	goTo(t, page, "/account")
	check(t, expect.Locator(dialog).ToBeVisible())
	check(t, page.Keyboard().Press("Escape"))
	check(t, expect.Locator(dialog).ToBeHidden())
	check(t, expect.Locator(note).ToBeVisible())

	// Escape recorded the popup as seen: the next page does not open it.
	goTo(t, page, "/account")
	check(t, expect.Locator(dialog).ToBeHidden())
	check(t, expect.Locator(note).ToBeVisible())

	click(t, note.Locator("[data-open-notice]"))
	check(t, expect.Locator(dialog).ToBeVisible())
}

// An admin marks a model as retiring and removes the mark again. The mark is
// removed in a cleanup too, so a failed run leaves nothing for other tests.
func TestAdminMarksModelRetiring(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "admin", adminView)
	goTo(t, page, "/admin#models")
	row := page.Locator("#models-table tbody tr").Filter(playwright.LocatorFilterOptions{
		Has: page.Locator("code:text-is('mock-embed')"),
	})
	badge := row.Locator(".badge-warn", playwright.LocatorLocatorOptions{HasText: "Retiring"})

	t.Cleanup(func() {
		// A page of its own: the test's may be gone or stuck.
		p := loggedIn(t, "admin", adminView)
		goTo(t, p, "/admin#models")
		r := p.Locator("#models-table tbody tr").Filter(playwright.LocatorFilterOptions{
			Has: p.Locator("code:text-is('mock-embed')"),
		})
		if n, err := r.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Remove mark"}).Count(); err == nil && n > 0 {
			_ = r.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Remove mark"}).Click()
		}
	})

	click(t, row.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Mark as retiring"}))
	check(t, expect.Locator(badge).ToBeVisible())

	click(t, row.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Remove mark"}))
	check(t, expect.Locator(badge).ToHaveCount(0))
}
