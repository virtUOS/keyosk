//go:build browser

package browsertest

import (
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// Every page every persona can reach renders without a script error.
func TestPagesHaveNoScriptErrors(t *testing.T) {
	t.Parallel()
	admins := map[string]bool{"admin": true, "admin2": true}
	for _, u := range seeded.Users {
		t.Run(u.Sub, func(t *testing.T) {
			t.Parallel()
			page := loggedIn(t, u.Sub, pageOptions{})
			goTo(t, page, "/account")
			goTo(t, page, "/privacy")
			if !admins[u.Sub] {
				return
			}
			for _, tab := range []string{"profiles", "users", "admins", "audit"} {
				goTo(t, page, "/admin#"+tab)
				check(t, expect.Locator(page.Locator("#tab-"+tab)).ToBeVisible())
			}
		})
	}
}

// Each persona's dashboard shows the state it was seeded into.
func TestDashboardStates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		sub   string
		check func(t *testing.T, page playwright.Page)
	}{
		{"student", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".quota-bar")).ToHaveCount(1))
			check(t, expect.Locator(page.Locator(".usage-chart")).ToBeVisible())
			rows := page.Locator("table.usage-models tbody tr")
			check(t, expect.Locator(rows).ToHaveCount(2))
			check(t, expect.Locator(rows).ToContainText([]string{"mock-small", "mock-large"}))
			// The client-side badge: a fresh key is far from expiring.
			check(t, expect.Locator(page.Locator(".expiry.badge-ok")).ToHaveText(regexp.MustCompile(`^\d+d left$`)))
		}},
		{"heavy", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".quota-fill.quota-full")).ToHaveCount(1))
			// The daily window resets at midnight UTC. Within half an hour
			// after midnight the reset is 23.5h+ away, which rounds to a day.
			check(t, expect.Locator(page.Locator(".reset-at")).ToHaveText(regexp.MustCompile(`^(in \d+ (minute|minutes|hour|hours)|in 1 day|now)$`)))
		}},
		{"stacked", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".quota-bar")).ToHaveCount(3))
			goTo(t, page, "/account")
			limits := page.Locator("#profile dd").Nth(1)
			check(t, expect.Locator(limits).ToContainText("per hour"))
			check(t, expect.Locator(limits).ToContainText("per day"))
			check(t, expect.Locator(limits).ToContainText("per week"))
		}},
		{"restricted", func(t *testing.T, page playwright.Page) {
			models := page.Locator(".model-copy")
			check(t, expect.Locator(models).ToHaveCount(1))
			check(t, expect.Locator(models).ToHaveAttribute("data-model", "mock-small"))
		}},
		{"expiring", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".alert-warning")).ToContainText(regexp.MustCompile(`\d+ d left`)))
			check(t, expect.Locator(page.Locator(".expiry.badge-warn")).ToBeVisible())
		}},
		{"expired", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".alert-danger")).ToContainText("Your key has expired."))
			check(t, expect.Locator(page.Locator(".expiry.badge-expired")).ToHaveText("expired"))
		}},
		{"missing", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".alert-warning")).ToContainText("no longer recognises your API key"))
			// Nothing to report on a key the gateway does not have.
			check(t, expect.Locator(page.Locator(".quota-bar")).ToHaveCount(0))
			check(t, expect.Locator(page.Locator("form[action='/key/extend']")).ToHaveCount(0))
		}},
		{"nokey", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.GetByText("You don't have an API key yet.")).ToBeVisible())
			check(t, expect.Locator(page.Locator("form[action='/key/generate'] button")).ToBeEnabled())
		}},
		// The profile, its deadline and its limits are on the account
		// settings. The dashboard repeats only a deadline that takes the key.
		{"guest", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".alert-warning")).ToContainText("your key is deleted then"))
			goTo(t, page, "/account")
			check(t, expect.Locator(page.Locator("#profile")).ToContainText("Your key is deleted afterwards"))
		}},
		{"intern", func(t *testing.T, page playwright.Page) {
			check(t, expect.Locator(page.Locator(".alert-warning")).ToHaveCount(0))
			goTo(t, page, "/account")
			check(t, expect.Locator(page.Locator("#profile")).ToContainText(`You then move to the "Tight" profile.`))
		}},
		{"lapsed", func(t *testing.T, page playwright.Page) {
			goTo(t, page, "/account")
			check(t, expect.Locator(page.Locator("#profile dl.info-grid")).ToContainText("default"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.sub, func(t *testing.T) {
			t.Parallel()
			tc.check(t, loggedIn(t, tc.sub, pageOptions{}))
		})
	}
}

// contrastJS measures, in the page, the WCAG contrast ratios of the nearly
// full usage bar against its track and of a secondary button's border against
// its card. A colour that is partly transparent is first laid over the one
// behind it, so a transparent border counts as no border.
const contrastJS = `() => {
  const parse = s => s.match(/[\d.]+/g).map(Number);
  const over = (fg, bg) => {
    const [r, g, b, a = 1] = parse(fg), back = parse(bg);
    return [r, g, b].map((v, i) => v * a + back[i] * (1 - a));
  };
  const lum = rgb => {
    const c = rgb.map(v => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; });
    return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
  };
  const ratio = (fg, bg) => {
    const [hi, lo] = [lum(over(fg, bg)), lum(parse(bg))].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };
  const style = el => getComputedStyle(el);
  const bar = document.querySelector('.quota-bar');
  const btn = document.querySelector('.card .btn-secondary');
  return {
    bar: ratio(style(bar.querySelector('.quota-full')).backgroundColor, style(bar).backgroundColor),
    button: ratio(style(btn).borderTopColor, style(btn.closest('.card')).backgroundColor),
  };
}`

// A nearly full usage bar and the secondary buttons stand out from what is
// behind them by at least 3:1, as WCAG 2.1 asks of graphics and controls
// (1.4.11), in both themes (#235, #236).
func TestUsageBarAndSecondaryButtonsStandOut(t *testing.T) {
	t.Parallel()
	for _, scheme := range []*playwright.ColorScheme{playwright.ColorSchemeLight, playwright.ColorSchemeDark} {
		t.Run(string(*scheme), func(t *testing.T) {
			t.Parallel()
			page := loggedIn(t, "heavy", pageOptions{colorScheme: scheme})
			check(t, expect.Locator(page.Locator(".quota-fill.quota-full")).ToHaveCount(1))
			got, err := page.Evaluate(contrastJS)
			check(t, err)
			for name, v := range got.(map[string]any) {
				// A whole number, such as a ratio of exactly 1, comes back
				// as an int.
				var r float64
				switch n := v.(type) {
				case float64:
					r = n
				case int:
					r = float64(n)
				default:
					t.Fatalf("%s contrast is %T %v", name, v, v)
				}
				if r < 3 {
					t.Errorf("%s contrast %.2f:1, want at least 3:1", name, r)
				}
			}
		})
	}
}

// The page writes the moment a key expires in UTC, and the browser shows it
// in the reader's own time zone, naming the zone (#187).
func TestDashboardShowsTheExpiryInTheReadersZone(t *testing.T) {
	t.Parallel()
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	page := loggedIn(t, "expiring", pageOptions{timezone: "Asia/Tokyo"})
	shown := page.Locator("dd time.local-time")
	attr, err := shown.GetAttribute("datetime")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, attr)
	if err != nil {
		t.Fatalf("datetime %q: %v", attr, err)
	}
	check(t, expect.Locator(shown).ToHaveText(at.In(tokyo).Format("2006-01-02 15:04")+" GMT+9"))
}

// The Extend button reads "Extend (until <date>)" with a space before the date.
// The button lays its contents out as flex items, and a space between two of
// them is not drawn, so it is checked in the text as rendered (#237).
func TestExtendButtonKeepsTheSpaceBeforeTheDate(t *testing.T) {
	t.Parallel()
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	page := loggedIn(t, "expiring", pageOptions{timezone: "Asia/Tokyo"})
	button := page.Locator("form[action='/key/extend'] button")
	attr, err := button.Locator("time").GetAttribute("datetime")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, attr)
	if err != nil {
		t.Fatalf("datetime %q: %v", attr, err)
	}
	want := "Extend (until " + at.In(tokyo).Format("2006-01-02 15:04") + " GMT+9)"
	check(t, expect.Locator(button).ToHaveText(want, playwright.LocatorAssertionsToHaveTextOptions{UseInnerText: playwright.Bool(true)}))
}

// With less than a day left the badge counts the hours rounded down, as the
// alert above it counts the days: 23.6 hours left are "in 23 hours", not
// "in 1 day" under an alert that says less than a day.
func TestExpiryBadgeRoundsTheHoursDown(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "expiring", pageOptions{})
	badge := page.Locator(".expiry")
	attr, err := badge.GetAttribute("data-expires")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, attr)
	if err != nil {
		t.Fatalf("data-expires %q: %v", attr, err)
	}
	if err := page.Clock().SetFixedTime(at.Add(-23*time.Hour - 36*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Reload(); err != nil {
		t.Fatal(err)
	}
	check(t, expect.Locator(badge).ToHaveText("in 23 hours"))
}

// The whole life of a key in the browser: generated and shown once, copied,
// a regeneration declined and then confirmed, and deleted.
//
// Not parallel, like the other tests that read the clipboard: the browser's
// contexts share one, and a test copying in between would change what this
// one reads back.
func TestKeyFlow(t *testing.T) {
	page := loggedIn(t, "keyflow", pageOptions{clipboard: true})
	var confirm atomic.Bool
	var asked atomic.Value
	page.OnDialog(func(d playwright.Dialog) {
		asked.Store(d.Message())
		if confirm.Load() {
			_ = d.Accept()
		} else {
			_ = d.Dismiss()
		}
	})

	click(t, page.Locator("form[action='/key/generate'] button"))
	secret := page.Locator("#new-key-val")
	check(t, expect.Locator(secret).ToHaveText(regexp.MustCompile(`^sk-`)))
	first, err := secret.TextContent()
	check(t, err)
	// The one-time token that brought the key is gone from the address bar.
	check(t, expect.Page(page).ToHaveURL(seeded.URL+"/"))

	copyBtn := page.Locator("#new-key-val + .copy-btn")
	click(t, copyBtn)
	check(t, expect.Locator(copyBtn).ToHaveText("Copied!"))
	clip, err := page.Evaluate("navigator.clipboard.readText()")
	check(t, err)
	if clip != first {
		t.Errorf("clipboard = %q, want the new key", clip)
	}

	// Declining the confirmation sends nothing and leaves the button usable.
	regenerate := page.Locator("form[action='/key/generate'] button")
	click(t, regenerate)
	check(t, expect.Locator(regenerate).ToBeEnabled())
	check(t, expect.Locator(secret).ToHaveText(first))

	confirm.Store(true)
	click(t, regenerate)
	check(t, expect.Locator(secret).Not().ToHaveText(first))
	check(t, expect.Locator(secret).ToHaveText(regexp.MustCompile(`^sk-`)))
	check(t, expect.Locator(page.Locator(".key-box").First()).ToBeVisible())

	asked.Store("")
	click(t, page.Locator("form[action='/key/delete'] button"))
	check(t, expect.Locator(page.GetByText("You don't have an API key yet.")).ToBeVisible())
	if msg := asked.Load(); msg != "Delete your API key? You will lose access immediately." {
		t.Errorf("asked %q before deleting", msg)
	}
}

// The example switches between curl and Python and keeps the choice.
func TestExampleSwitcherPersists(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "student", pageOptions{})
	code := page.Locator("#curl-code")
	check(t, expect.Locator(code).ToContainText("curl "))

	python := page.Locator(".example-tabs button[data-lang='python']")
	click(t, python)
	check(t, expect.Locator(code).ToContainText("from openai import OpenAI"))

	if _, err := page.Reload(); err != nil {
		t.Fatal(err)
	}
	check(t, expect.Locator(code).ToContainText("from openai import OpenAI"))
	check(t, expect.Locator(python).ToHaveAttribute("aria-pressed", "true"))
}

// A model chip copies the bare name and switches the example to it.
//
// Not parallel, for the clipboard's sake: see TestKeyFlow.
func TestModelChipCopiesName(t *testing.T) {
	page := loggedIn(t, "student", pageOptions{clipboard: true})
	chip := page.Locator(".model-copy[data-model='mock-large']")
	click(t, chip)
	check(t, expect.Locator(chip).ToHaveText("Copied!"))
	check(t, expect.Locator(page.Locator("#curl-model")).ToHaveText("mock-large"))
	// A chat example caps the answer, so that LiteLLM does not hold the
	// model's whole output limit against a small budget.
	check(t, expect.Locator(page.Locator("#curl-code")).ToContainText(`"max_tokens": `))
	clip, err := page.Evaluate("navigator.clipboard.readText()")
	check(t, err)
	if clip != "mock-large" {
		t.Errorf("clipboard = %q, want mock-large", clip)
	}
	// The label comes back.
	check(t, expect.Locator(chip).ToHaveText("mock-large"))
}

// The base URL and the example each have a copy button of their own.
//
// Not parallel: the browser's contexts share one clipboard, and the other
// tests that copy would write to it in between.
func TestExampleCopies(t *testing.T) {
	page := loggedIn(t, "student", pageOptions{clipboard: true})
	readClip := func() any {
		clip, err := page.Evaluate("navigator.clipboard.readText()")
		check(t, err)
		return clip
	}

	click(t, page.Locator("#base-url-val + .copy-btn"))
	check(t, expect.Locator(page.Locator("#base-url-val + .copy-btn")).ToHaveText("Copied!"))
	base, err := page.Locator("#base-url-val").TextContent()
	check(t, err)
	if clip := readClip(); clip != strings.TrimSpace(base) {
		t.Errorf("clipboard = %q, want the base URL %q", clip, base)
	}

	click(t, page.Locator("#curl-copy"))
	check(t, expect.Locator(page.Locator("#curl-copy")).ToHaveText("Copied!"))
	code, err := page.Locator("#curl-code").TextContent()
	check(t, err)
	if clip := readClip(); clip != code || !strings.HasPrefix(code, "curl ") {
		t.Errorf("clipboard = %q, want the example %q", clip, code)
	}
}

// A dashboard whose session ends goes to the login on its own.
func TestSessionExpiryRedirectsToLogin(t *testing.T) {
	t.Parallel()
	// The status poll's 401 is logged as a failed request.
	page := loggedIn(t, "nokey", pageOptions{consoleErrors: true})
	if err := page.Context().ClearCookies(); err != nil {
		t.Fatal(err)
	}
	err := page.WaitForURL(regexp.MustCompile(`/oauth2/authorize`), playwright.PageWaitForURLOptions{
		Timeout: playwright.Float(15000),
	})
	if err != nil {
		t.Fatalf("still at %s after the session ended: %v", page.URL(), err)
	}
}

// Help buttons show their text on hover and on focus, and Escape hides it.
// The popover stays open while the pointer is over it, so someone using a
// screen magnifier can move onto it to read it.
func TestHelpTooltip(t *testing.T) {
	t.Parallel()
	page := loggedIn(t, "student", pageOptions{})
	help := page.Locator("button.help").First()
	text, err := help.GetAttribute("data-help")
	check(t, err)
	popover := page.Locator(".help-popover")

	check(t, help.Hover())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, expect.Locator(popover).ToHaveText(strings.TrimSpace(text)))
	check(t, popover.Hover())
	page.WaitForTimeout(600) // past the grace period
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, page.Mouse().Move(0, 0))
	check(t, expect.Locator(popover).ToBeHidden())

	check(t, help.Focus())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, page.Keyboard().Press("Enter"))
	check(t, expect.Locator(popover).ToBeHidden())
	check(t, page.Keyboard().Press("Enter"))
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, page.Keyboard().Press("Escape"))
	check(t, expect.Locator(popover).ToBeHidden())
}

// The bars of the usage chart show their day's count in the same popover. On
// a touch screen, tapping one bar after another moves it rather than closing
// it, and tapping the same bar again or anywhere else closes it. The viewport
// is tall enough to show the chart without scrolling, since scrolling closes
// the popover.
func TestUsageChartPopover(t *testing.T) {
	t.Parallel()
	tall := &playwright.Size{Width: 1280, Height: 2000}
	page := loggedIn(t, "student", pageOptions{viewport: tall})
	bar := page.Locator(".usage-day").Last()
	popover := page.Locator(".help-popover")

	check(t, bar.Hover())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, expect.Locator(popover).ToHaveText(regexp.MustCompile(`^\d{4}-\d{2}-\d{2}: [\d,]+ tokens · <?\$[\d.]+$`)))

	page = loggedIn(t, "student", pageOptions{viewport: tall, touch: true})
	bars := page.Locator(".usage-day")
	popover = page.Locator(".help-popover")
	first, err := bars.First().GetAttribute("data-help")
	check(t, err)
	last, err := bars.Last().GetAttribute("data-help")
	check(t, err)

	check(t, bars.First().Tap())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, expect.Locator(popover).ToHaveText(first))
	check(t, bars.Last().Tap())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, expect.Locator(popover).ToHaveText(last))
	check(t, bars.Last().Tap())
	check(t, expect.Locator(popover).ToBeHidden())

	// A tap elsewhere closes it too.
	check(t, bars.Last().Tap())
	check(t, expect.Locator(popover).ToBeVisible())
	heading := page.Locator(".card:has(.usage-chart) h2")
	check(t, heading.Tap())
	check(t, expect.Locator(popover).ToBeHidden())

	// A help button takes focus on a tap, which must not close what the tap
	// opens.
	help := page.Locator("button.help").First()
	check(t, help.Tap())
	check(t, expect.Locator(popover).ToBeVisible())
	check(t, help.Tap())
	check(t, expect.Locator(popover).ToBeHidden())
}
