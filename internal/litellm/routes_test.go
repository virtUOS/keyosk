package litellm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/keyprovider"
)

// routesSent runs call against a gateway that accepts everything and returns
// the allowed_routes of the one request it made.
func routesSent(t *testing.T, call func(c *Client) error) []string {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Write([]byte(`{"key":"sk-new","token":"0123abcd"}`))
	}))
	defer srv.Close()

	if err := call(NewClient(srv.URL, "mk")); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 {
		t.Fatalf("saw %d requests, want 1", len(bodies))
	}
	raw, _ := bodies[0]["allowed_routes"].([]any)
	routes := make([]string, 0, len(raw))
	for _, r := range raw {
		s, _ := r.(string)
		routes = append(routes, s)
	}
	return routes
}

// A key is for calling models. One created with no word on routes may call
// every route LiteLLM allows its owner, and for an internal user that includes
// creating keys, which then carry none of the profile's limits (#257).
func TestCreateKeyAllowsOnlyTheModelRoutes(t *testing.T) {
	got := routesSent(t, func(c *Client) error {
		_, _, err := c.CreateKey(context.Background(), "alias", KeyParams{UserID: "u"}, time.Now().Add(time.Hour))
		return err
	})
	if want := []string{"llm_api_routes"}; !slices.Equal(got, want) {
		t.Errorf("allowed_routes = %v, want %v", got, want)
	}
}

// Every push sets the routes again. That is how a key issued before the
// restriction existed gets it, and how one widened in the gateway loses the
// extra routes on the next resync.
func TestUpdateKeyLimitsAllowsOnlyTheModelRoutes(t *testing.T) {
	got := routesSent(t, func(c *Client) error {
		return c.UpdateKeyLimits(context.Background(), "0123abcd", "u", keyprovider.Limits{})
	})
	if want := []string{"llm_api_routes"}; !slices.Equal(got, want) {
		t.Errorf("allowed_routes = %v, want %v", got, want)
	}
}
