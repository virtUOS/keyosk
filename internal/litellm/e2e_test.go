//go:build e2e

package litellm

// End-to-end tests against a real gateway: by default the one in
// dev/docker-compose.yml, whose models are defined in dev/litellm-config.yaml
// and answer with a canned response, so usage costs nothing. Built only with
// the e2e tag, so the normal suite still needs nothing external:
//
//	docker compose -f dev/docker-compose.yml up -d --wait litellm
//	go test -tags e2e ./internal/litellm/
//
// LITELLM_BASE_URL and LITELLM_MASTER_KEY point them at another gateway, which
// needs the same models. Every test works under an owner of its own, so
// reruns against a long-lived stack never see each other's keys or spend, and
// the tests run in parallel: most of their time is spent waiting for LiteLLM
// to record spend.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/e2etest"
	"github.com/virtuos/keyosk/internal/keyprovider"
)

// What a request costs is read back from the gateway rather than fixed here:
// LiteLLM's token count for the same mock request differs between releases.
const (
	flushPatience   = 60 * time.Second
	flushPollPeriod = time.Second
)

type e2eGateway struct {
	*Provider
	baseURL string
}

func newE2EGateway(t *testing.T) e2eGateway {
	t.Helper()
	base := e2etest.BaseURL()
	return e2eGateway{Provider: NewProvider(NewClient(base, e2etest.MasterKey())), baseURL: base}
}

// createKey creates a key for owner and deletes it when the test ends.
func (g e2eGateway) createKey(t *testing.T, owner string, limits keyprovider.Limits) keyprovider.KeyResult {
	t.Helper()
	// Aliases are unique across the gateway, so a rotation needs a new one.
	alias := owner + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	k, err := g.CreateKey(context.Background(), keyprovider.KeyRequest{
		Alias: alias, User: keyprovider.User{ID: owner}, Limits: limits,
		ExpiresAt: time.Now().AddDate(0, 0, 1),
	})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	// A test that deletes the key itself makes this fail, which is fine.
	t.Cleanup(func() { _ = g.DeleteKey(context.Background(), k.Ref) })
	return k
}

// complete sends one chat request with a user's key, as a client of the
// gateway would, and returns the status. The portal itself never does this.
func (g e2eGateway) complete(t *testing.T, secret, model string) int {
	status, _ := g.completeBody(t, secret, model)
	return status
}

// completeBody is complete that also returns the response body, for errors.
func (g e2eGateway) completeBody(t *testing.T, secret, model string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": "hello"}},
		// LiteLLM reserves a request's worst-case cost against the budget
		// until the response is settled, and without max_tokens that is the
		// model's whole output limit — more than the small test budgets
		// hold, which would turn the next request into a 422 for a moment.
		"max_tokens": 20,
	})
	req, err := http.NewRequest(http.MethodPost, g.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chat request: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// mustComplete is complete for requests that have to succeed.
func (g e2eGateway) mustComplete(t *testing.T, secret, model string) {
	t.Helper()
	if status, body := g.completeBody(t, secret, model); status != http.StatusOK {
		t.Fatalf("chat request on %s returned %d: %s", model, status, body)
	}
}

// eventually retries check until it passes. LiteLLM records spend in batches,
// so usage shows up a few seconds after the request that caused it.
func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(flushPatience)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(flushPollPeriod)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// keySpend is the key's own spend counter, which /key/info reports.
func (g e2eGateway) keySpend(ctx context.Context, ref string) (float64, error) {
	info, err := g.client.keyInfo(ctx, ref)
	return info.Info.Spend, err
}

// ownerAllowance is the allowance held against a person, and what they have
// spent against it across every key, as /user/info reports them. Both are
// zero for a person without one.
func (g e2eGateway) ownerAllowance(ctx context.Context, owner string) (used, limit float64, err error) {
	w, err := g.client.userWindow(ctx, owner)
	if err != nil || w == nil {
		return 0, 0, err
	}
	return w.Spend, w.MaxBudget, nil
}

// waitOutWindowBoundary sleeps past any quota window of the key that is about
// to roll over. The windows are clock-aligned, so one that resets between the
// requests and the check reads zero against a key that has spent, which failed
// a run at the top of the hour. The margin covers how long the check may wait
// for the spend to land.
func (g e2eGateway) waitOutWindowBoundary(t *testing.T, ref, owner string) {
	t.Helper()
	windows, err := g.Windows(context.Background(), ref, owner)
	if err != nil {
		t.Fatal(err)
	}
	if wait := windowBoundaryWait(windows, time.Now(), flushPatience+30*time.Second); wait > 0 {
		t.Logf("waiting %v for a quota window to roll over first", wait.Round(time.Second))
		time.Sleep(wait)
	}
}

func TestE2EModels(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()

	models, err := g.ListModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mock-embed", "mock-large", "mock-small"} {
		if !slices.Contains(models, want) {
			t.Errorf("models = %v, missing %s", models, want)
		}
	}

	embedding, err := g.EmbeddingModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !embedding["mock-embed"] || embedding["mock-small"] || embedding["mock-large"] {
		t.Errorf("embedding models = %v, want mock-embed only", embedding)
	}
}

func TestE2EKeyLifecycle(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)

	k := g.createKey(t, owner, keyprovider.Limits{
		Models: []string{"mock-small"},
		Quotas: []keyprovider.QuotaWindow{{Budget: 1, Period: "1h"}, {Budget: 5, Period: "30d"}},
	})
	if k.Secret == "" || k.Ref == "" || k.Ref == k.Secret {
		t.Fatalf("key result = %+v, want a secret and a distinct ref", k)
	}

	// The model list on the key is enforced.
	g.mustComplete(t, k.Secret, "mock-small")
	if status := g.complete(t, k.Secret, "mock-large"); status == http.StatusOK {
		t.Error("key restricted to mock-small could use mock-large")
	}

	// New limits reach both halves: the key's window and the owner's.
	err := g.UpdateLimits(ctx, k.Ref, keyprovider.User{ID: owner}, keyprovider.Limits{
		Quotas: []keyprovider.QuotaWindow{{Budget: 2, Period: "1h"}, {Budget: 7, Period: "30d"}},
	})
	if err != nil {
		t.Fatalf("update limits: %v", err)
	}
	windows, err := g.Windows(ctx, k.Ref, owner)
	if err != nil {
		t.Fatal(err)
	}
	limits := map[string]float64{}
	for _, w := range windows {
		limits[w.Period] = w.Limit
	}
	if limits["1h"] != 2 || limits["30d"] != 7 {
		t.Errorf("limits after update = %v, want 1h:2 30d:7", limits)
	}
	// Dropping the model list opens the key to every model.
	g.mustComplete(t, k.Secret, "mock-large")

	// Extending moves the expiry the gateway enforces.
	want := time.Now().AddDate(0, 0, 10)
	if err := g.UpdateExpiry(ctx, k.Ref, want); err != nil {
		t.Fatalf("update expiry: %v", err)
	}
	var info struct {
		Info struct {
			Expires string `json:"expires"`
		} `json:"info"`
	}
	resp, err := g.client.do(ctx, http.MethodGet, keyInfoPath(k.Ref), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339, info.Info.Expires)
	if err != nil {
		t.Fatalf("parse expiry %q: %v", info.Info.Expires, err)
	}
	// To the minute: the gateway is told the seconds until the expiry.
	if d := expires.Sub(want); d < -time.Minute || d > time.Minute {
		t.Errorf("expires = %s, want %s to the minute", expires, want)
	}

	// A deleted key is gone, both for the portal and for the user. (Its
	// /key/info still answers, with status "deleted".)
	if err := g.DeleteKey(ctx, k.Ref); err != nil {
		t.Fatalf("delete key: %v", err)
	}
	if err := g.UpdateExpiry(ctx, k.Ref, want); err == nil {
		t.Error("a deleted key could still be extended")
	}
	if status := g.complete(t, k.Secret, "mock-small"); status == http.StatusOK {
		t.Error("deleted key still works")
	}
}

// The sync asks the gateway whether it still has a key it marked as missing
// (issue #108): present while the key lives, gone once it is deleted, and gone
// for a ref the gateway never had.
func TestE2ECheckKey(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)
	k := g.createKey(t, owner, keyprovider.Limits{Models: []string{"mock-small"}})

	if err := g.CheckKey(ctx, k.Ref); err != nil {
		t.Fatalf("check of a live key: %v", err)
	}
	if err := g.DeleteKey(ctx, k.Ref); err != nil {
		t.Fatalf("delete key: %v", err)
	}
	if err := g.CheckKey(ctx, k.Ref); !errors.Is(err, keyprovider.ErrKeyNotFound) {
		t.Errorf("check of a deleted key: err = %v, want ErrKeyNotFound", err)
	}
	unknown := strings.Repeat("0", 64)
	if err := g.CheckKey(ctx, unknown); !errors.Is(err, keyprovider.ErrKeyNotFound) {
		t.Errorf("check of an unknown key: err = %v, want ErrKeyNotFound", err)
	}
}

// Issue #26: the widest window lives on the owner, so regenerating a key must
// neither reset its spend nor change its allowance.
func TestE2EOwnerQuotaSurvivesRotation(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)
	limits := keyprovider.Limits{Quotas: []keyprovider.QuotaWindow{
		{Budget: 1, Period: "1h"},
		{Budget: 10, Period: "30d"},
	}}

	k1 := g.createKey(t, owner, limits)
	g.mustComplete(t, k1.Secret, "mock-small")

	var used1, limit1 float64
	eventually(t, "spend via first key", func() error {
		var err error
		if used1, limit1, err = g.ownerAllowance(ctx, owner); err != nil {
			return err
		}
		if used1 <= 0 {
			return fmt.Errorf("used = %v", used1)
		}
		return nil
	})
	if limit1 != 10 {
		t.Errorf("limit = %v, want the 30d allowance on the owner", limit1)
	}

	k2 := g.createKey(t, owner, limits)
	used2, limit2, err := g.ownerAllowance(ctx, owner)
	if err != nil {
		t.Fatalf("allowance after rotation: %v", err)
	}
	if limit2 != limit1 {
		t.Errorf("allowance changed across rotation: %v then %v", limit1, limit2)
	}
	if !near(used2, used1) {
		t.Errorf("spend reset across rotation: %v then %v", used1, used2)
	}

	// The dashboard reads the same figure through the replacement key.
	windows, err := g.Windows(ctx, k2.Ref, owner)
	if err != nil {
		t.Fatalf("windows via replacement key: %v", err)
	}
	if n := len(windows); n == 0 || windows[n-1].Period != "30d" || !near(windows[n-1].Used, used1) {
		t.Errorf("windows via replacement key = %+v, want the 30d window at %v", windows, used1)
	}

	// Spend through the replacement adds to the same allowance.
	g.mustComplete(t, k2.Secret, "mock-small")
	eventually(t, "spend accumulates across keys", func() error {
		spent2, err := g.keySpend(ctx, k2.Ref)
		if err != nil {
			return err
		}
		used3, _, err := g.ownerAllowance(ctx, owner)
		if err != nil {
			return err
		}
		if spent2 <= 0 || !near(used3, used1+spent2) {
			return fmt.Errorf("used = %v, want %v + %v", used3, used1, spent2)
		}
		return nil
	})
}

// Every shape a profile's windows can take upstream reports the gateway's own
// figures: the widest window on the owner, and nothing, one flat window or
// several in budget_limits on the key.
func TestE2EWindowsByShape(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		quotas  []keyprovider.QuotaWindow
		periods []string
	}{
		{"no limit", nil, nil},
		{"owner only", []keyprovider.QuotaWindow{{Budget: 20, Period: "7d"}}, []string{"7d"}},
		{"owner and one key window", []keyprovider.QuotaWindow{
			{Budget: 1, Period: "1h"}, {Budget: 20, Period: "7d"},
		}, []string{"1h", "7d"}},
		{"owner and two key windows", []keyprovider.QuotaWindow{
			{Budget: 1, Period: "1h"}, {Budget: 5, Period: "24h"}, {Budget: 20, Period: "7d"},
		}, []string{"1h", "24h", "7d"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := newE2EGateway(t)
			ctx := context.Background()
			owner := e2etest.Owner(t)

			k := g.createKey(t, owner, keyprovider.Limits{Quotas: tc.quotas})
			g.waitOutWindowBoundary(t, k.Ref, owner)
			g.mustComplete(t, k.Secret, "mock-small")
			g.mustComplete(t, k.Secret, "mock-small")

			eventually(t, "windows report both requests", func() error {
				windows, err := g.Windows(ctx, k.Ref, owner)
				if err != nil {
					return err
				}
				periods := make([]string, 0, len(windows))
				for _, w := range windows {
					periods = append(periods, w.Period)
				}
				if !slices.Equal(periods, tc.periods) {
					return fmt.Errorf("windows = %v, want %v", periods, tc.periods)
				}
				if len(windows) == 0 {
					return nil
				}

				// A key this fresh has spent the same inside every window it
				// holds, and so has its owner.
				keySpend, err := g.keySpend(ctx, k.Ref)
				if err != nil {
					return err
				}
				ownerSpend, _, err := g.ownerAllowance(ctx, owner)
				if err != nil {
					return err
				}
				widest := tc.periods[len(tc.periods)-1]
				for _, w := range windows {
					want := keySpend
					if w.Period == widest {
						want = ownerSpend
					}
					if want <= 0 || !near(w.Used, want) {
						return fmt.Errorf("%s window: used=%v, want %v", w.Period, w.Used, want)
					}
					if w.ResetsAt.IsZero() {
						return fmt.Errorf("%s window has no reset time", w.Period)
					}
				}
				return nil
			})
		})
	}
}

// The per-model table labels requests by the public model name and counts
// their tokens.
func TestE2EHistoryByModel(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)
	k := g.createKey(t, owner, keyprovider.Limits{})

	g.mustComplete(t, k.Secret, "mock-small")
	g.mustComplete(t, k.Secret, "mock-small")
	g.mustComplete(t, k.Secret, "mock-large")

	eventually(t, "history shows both models", func() error {
		h, err := g.History(ctx, owner, 30)
		if err != nil {
			return err
		}
		got := map[string]keyprovider.ModelUsage{}
		for _, m := range h.Models {
			got[m.Model] = m
		}
		if got["mock-small"].Requests != 2 || got["mock-large"].Requests != 1 {
			return fmt.Errorf("models = %+v, want mock-small×2 and mock-large×1", h.Models)
		}
		var total int64
		for _, m := range h.Models {
			if m.TotalTokens <= 0 || m.TotalTokens != m.PromptTokens+m.CompletionTokens {
				return fmt.Errorf("%s tokens don't add up: %+v", m.Model, m)
			}
			total += m.TotalTokens
		}
		// Usually one day, but a run across UTC midnight spans two.
		// The dev models are priced, so every day with traffic cost something.
		var daily int64
		for _, d := range h.Days {
			daily += d.Tokens
			if d.Spend <= 0 {
				return fmt.Errorf("day %+v has no spend", d)
			}
		}
		if len(h.Days) == 0 || daily != total {
			return fmt.Errorf("days = %+v, want %d tokens in all", h.Days, total)
		}
		return nil
	})
}

// The history belongs to the person, so regenerating a key does not start it
// over: what the old key used stays, and the new key's usage adds to it.
func TestE2EHistorySurvivesRotation(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)

	k1 := g.createKey(t, owner, keyprovider.Limits{})
	g.mustComplete(t, k1.Secret, "mock-small")
	g.mustComplete(t, k1.Secret, "mock-small")
	eventually(t, "history shows the first key", func() error {
		h, err := g.History(ctx, owner, 30)
		if err != nil {
			return err
		}
		if len(h.Models) != 1 || h.Models[0].Requests != 2 {
			return fmt.Errorf("models = %+v, want mock-small×2", h.Models)
		}
		return nil
	})

	// A rotation: the old key goes, a new one takes its place.
	if err := g.DeleteKey(ctx, k1.Ref); err != nil {
		t.Fatalf("delete first key: %v", err)
	}
	k2 := g.createKey(t, owner, keyprovider.Limits{})
	g.mustComplete(t, k2.Secret, "mock-large")

	eventually(t, "history holds both keys", func() error {
		h, err := g.History(ctx, owner, 30)
		if err != nil {
			return err
		}
		got := map[string]int64{}
		for _, m := range h.Models {
			got[m.Model] = m.Requests
		}
		if got["mock-small"] != 2 || got["mock-large"] != 1 {
			return fmt.Errorf("models = %+v, want mock-small×2 from the old key and mock-large×1 from the new", h.Models)
		}
		return nil
	})
}

// A quota the portal pushes is one the gateway enforces: on the owner for the
// widest window, which is the one users actually run into.
func TestE2EOwnerQuotaIsEnforced(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	owner := e2etest.Owner(t)
	// Room for about two mock-small requests.
	k := g.createKey(t, owner, keyprovider.Limits{Quotas: []keyprovider.QuotaWindow{
		{Budget: 0.1, Period: "30d"},
	}})

	// The last request that starts within the budget may take it over, so
	// allow a request or two past the line before calling it unenforced.
	for i := 1; i <= 6; i++ {
		status, body := g.completeBody(t, k.Secret, "mock-small")
		if status == http.StatusOK {
			time.Sleep(time.Second)
			continue
		}
		if i == 1 {
			t.Fatalf("first request returned %d: %s", status, body)
		}
		return
	}
	t.Fatal("six requests went through on a budget for about two")
}

// A push binds the key to the owner it names, so when a portal starts naming
// its users with LITELLM_USER_ID_PREFIX, the next sync moves each key to the
// prefixed user. Spend from then on counts against the new owner only, and the
// ':' the prefix adds is accepted in a user ID.
func TestE2EUpdateLimitsMovesKeyToNewOwner(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	oldOwner := e2etest.Owner(t)
	newOwner := "zz-e2e-prefix:" + oldOwner
	e2etest.DeleteUserAtCleanup(t, newOwner)
	limits := keyprovider.Limits{Quotas: []keyprovider.QuotaWindow{{Budget: 10, Period: "30d"}}}

	k := g.createKey(t, oldOwner, limits)
	g.mustComplete(t, k.Secret, "mock-small")
	var before float64
	eventually(t, "spend on the old owner", func() error {
		var err error
		if before, _, err = g.ownerAllowance(ctx, oldOwner); err != nil {
			return err
		}
		if before <= 0 {
			return fmt.Errorf("used = %v", before)
		}
		return nil
	})

	if err := g.UpdateLimits(ctx, k.Ref, keyprovider.User{ID: newOwner}, limits); err != nil {
		t.Fatalf("update limits with the new owner: %v", err)
	}
	g.mustComplete(t, k.Secret, "mock-small")

	eventually(t, "spend on the new owner", func() error {
		used, limit, err := g.ownerAllowance(ctx, newOwner)
		if err != nil {
			return err
		}
		if limit != 10 || used <= 0 {
			return fmt.Errorf("new owner: used %v of %v, want spend against 10", used, limit)
		}
		return nil
	})
	after, _, err := g.ownerAllowance(ctx, oldOwner)
	if err != nil {
		t.Fatal(err)
	}
	if !near(after, before) {
		t.Errorf("old owner's spend moved from %v to %v after the key left it", before, after)
	}
}

// e2eUser reads a user back from the gateway, with the keys it owns.
func e2eUser(t *testing.T, id string) (alias, email string, keys int) {
	t.Helper()
	var info struct {
		UserInfo struct {
			Alias *string `json:"user_alias"`
			Email *string `json:"user_email"`
		} `json:"user_info"`
		Keys []json.RawMessage `json:"keys"`
	}
	e2etest.Call(t, http.MethodGet, "/user/info?user_id="+url.QueryEscape(id), nil, &info)
	if info.UserInfo.Alias != nil {
		alias = *info.UserInfo.Alias
	}
	if info.UserInfo.Email != nil {
		email = *info.UserInfo.Email
	}
	return alias, email, len(info.Keys)
}

// A user is created labelled, owning no key of LiteLLM's making, and an
// existing user picks up a new name and address.
func TestE2EUpsertUserLabelsTheUser(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	id := e2etest.Owner(t)
	email := id + "@e2e.invalid"

	if err := g.client.UpsertUser(ctx, keyprovider.User{ID: id, Name: "alice", Email: email}, nil); err != nil {
		t.Fatal(err)
	}
	alias, gotEmail, keys := e2eUser(t, id)
	if alias != "alice" || gotEmail != email || keys != 0 {
		t.Errorf("created user: alias %q, email %q, %d keys; want alice, %s, no keys", alias, gotEmail, keys, email)
	}

	renamed := "renamed-" + email
	if err := g.client.UpsertUser(ctx, keyprovider.User{ID: id, Name: "Alice", Email: renamed}, nil); err != nil {
		t.Fatal(err)
	}
	if alias, gotEmail, _ := e2eUser(t, id); alias != "Alice" || gotEmail != renamed {
		t.Errorf("updated user: alias %q, email %q; want Alice and %s", alias, gotEmail, renamed)
	}
}

// /user/new refuses a user whose address another one holds, but /user/update
// creates a user it does not find, so the upsert still succeeds and the second
// user carries the same address. A duplicate is therefore not an error here;
// LITELLM_USER_EMAIL is opt-in because LiteLLM's own SSO login matches users
// by address, and then picks one of them.
func TestE2EUpsertUserToleratesADuplicateEmail(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	first := e2etest.Owner(t)
	email := first + "@e2e.invalid"
	if err := g.client.UpsertUser(ctx, keyprovider.User{ID: first, Email: email}, nil); err != nil {
		t.Fatal(err)
	}

	second := first + "-other"
	e2etest.DeleteUserAtCleanup(t, second)
	if err := g.client.UpsertUser(ctx, keyprovider.User{ID: second, Name: "bob", Email: email}, nil); err != nil {
		t.Fatalf("second user with the same email: %v", err)
	}
	if alias, gotEmail, keys := e2eUser(t, second); alias != "bob" || gotEmail != email || keys != 0 {
		t.Errorf("second user: alias %q, email %q, %d keys; want bob, %s, no keys", alias, gotEmail, keys, email)
	}
}

// e2eKeyInfo reads a key's alias and metadata back from the gateway.
func e2eKeyInfo(t *testing.T, ref string) (alias string, metadata map[string]any) {
	t.Helper()
	var info struct {
		Info struct {
			Alias    string         `json:"key_alias"`
			Metadata map[string]any `json:"metadata"`
		} `json:"info"`
	}
	e2etest.Call(t, http.MethodGet, "/key/info?key="+url.QueryEscape(ref), nil, &info)
	return info.Info.Alias, info.Info.Metadata
}

// A relabel changes the alias and nothing else; in particular it leaves the
// key's metadata alone, where LiteLLM keeps settings an admin made.
func TestE2EUpdateAliasRelabelsTheKey(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)
	k := g.createKey(t, owner, keyprovider.Limits{})

	if _, metadata := e2eKeyInfo(t, k.Ref); len(metadata) != 0 {
		t.Errorf("new key carries metadata %v, want none", metadata)
	}

	// What an admin might set on the key in LiteLLM's UI.
	e2etest.Call(t, http.MethodPost, "/key/update",
		map[string]any{"key": k.Ref, "metadata": map[string]any{"admin_note": "keep"}}, nil)

	alias := owner + "-relabelled"
	if err := g.UpdateAlias(ctx, k.Ref, alias); err != nil {
		t.Fatal(err)
	}
	got, metadata := e2eKeyInfo(t, k.Ref)
	if got != alias {
		t.Errorf("alias = %q, want %q", got, alias)
	}
	if metadata["admin_note"] != "keep" {
		t.Errorf("metadata = %v after the relabel, want the admin's note kept", metadata)
	}
}

// A key deleted in LiteLLM is soft-deleted since 1.105: /key/info still
// answers, with status "deleted", while every other route answers 404. The
// portal must read all of these as a missing key, and a second delete as done.
func TestE2EDeletedKeyIsReportedMissing(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)
	k := g.createKey(t, owner, keyprovider.Limits{})

	if err := g.DeleteKey(ctx, k.Ref); err != nil {
		t.Fatal(err)
	}
	if err := g.DeleteKey(ctx, k.Ref); err != nil {
		t.Errorf("deleting the deleted key again: %v, want success", err)
	}

	for name, call := range map[string]func() error{
		"update limits": func() error { return g.UpdateLimits(ctx, k.Ref, keyprovider.User{ID: owner}, keyprovider.Limits{}) },
		"update alias":  func() error { return g.UpdateAlias(ctx, k.Ref, owner+"-gone") },
		"update expiry": func() error { return g.UpdateExpiry(ctx, k.Ref, time.Now().AddDate(0, 0, 30)) },
		"windows":       func() error { _, err := g.Windows(ctx, k.Ref, ""); return err },
	} {
		if err := call(); !errors.Is(err, keyprovider.ErrKeyNotFound) {
			t.Errorf("%s: err = %v, want ErrKeyNotFound", name, err)
		}
	}
}

// asKeyHolder sends a request with a user's key, as whoever holds the key
// could, and returns the status. The portal itself never does this.
func (g e2eGateway) asKeyHolder(t *testing.T, secret, method, path string, body any) int {
	t.Helper()
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, g.baseURL+path, payload)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// A key from the portal calls models and nothing else. Left to LiteLLM's
// default it could also call the management routes open to its owner, and
// with /key/generate make itself keys that have none of the profile's limits
// and that the portal knows nothing about (#257).
func TestE2EKeyCallsOnlyTheModelRoutes(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	owner := e2etest.Owner(t)
	k := g.createKey(t, owner, keyprovider.Limits{Models: []string{"mock-small"}})

	g.mustComplete(t, k.Secret, "mock-small")
	if status := g.asKeyHolder(t, k.Secret, http.MethodGet, "/models", nil); status != http.StatusOK {
		t.Errorf("list models: status = %d, want 200", status)
	}

	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"create a key", http.MethodPost, "/key/generate", map[string]any{}},
		{"read its own record", http.MethodGet, "/key/info", nil},
		{"read its owner's record", http.MethodGet, "/user/info?user_id=" + url.QueryEscape(owner), nil},
		{"list its owner's keys", http.MethodGet, "/key/list", nil},
		// Last: a key that may do this is gone afterwards.
		{"delete itself", http.MethodPost, "/key/delete", map[string]any{"keys": []string{k.Ref}}},
	} {
		if status := g.asKeyHolder(t, k.Secret, c.method, c.path, c.body); status != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", c.name, status)
		}
	}
}

// Every push of a key's limits restricts its routes as well. A key issued
// before the portal set the restriction gets it that way, so closing the gap
// does not take a new key.
func TestE2EUpdateLimitsRestrictsAnOlderKey(t *testing.T) {
	t.Parallel()
	g := newE2EGateway(t)
	ctx := context.Background()
	owner := e2etest.Owner(t)

	// A key as the portal used to make them: bound to its owner, with no word
	// on routes.
	if err := g.client.UpsertUser(ctx, keyprovider.User{ID: owner}, nil); err != nil {
		t.Fatal(err)
	}
	var older struct {
		Key   string `json:"key"`
		Token string `json:"token"`
	}
	e2etest.Call(t, http.MethodPost, "/key/generate", map[string]any{
		"user_id": owner, "key_alias": owner + "-older", "duration": "1d",
	}, &older)

	if err := g.UpdateLimits(ctx, older.Token, keyprovider.User{ID: owner}, keyprovider.Limits{}); err != nil {
		t.Fatalf("update limits: %v", err)
	}

	if status := g.asKeyHolder(t, older.Key, http.MethodPost, "/key/generate", map[string]any{}); status != http.StatusForbidden {
		t.Errorf("create a key after the push: status = %d, want 403", status)
	}
	g.mustComplete(t, older.Key, "mock-small")
}
