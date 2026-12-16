package litellm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/virtuos/keyosk/internal/keyprovider"
)

type Client struct {
	baseURL   string
	masterKey string
	http      *http.Client
}

func NewClient(baseURL, masterKey string) *Client {
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		masterKey: masterKey,
		http:      &http.Client{Timeout: 15 * time.Second},
	}
}

// BudgetWindow is one allowance window as LiteLLM's API expects it.
type BudgetWindow struct {
	BudgetDuration string  `json:"budget_duration"`
	MaxBudget      float64 `json:"max_budget"`
}

type KeyParams struct {
	KeyAlias       string         `json:"key_alias,omitempty"`
	Models         []string       `json:"models,omitempty"`
	TPMLimit       *int64         `json:"tpm_limit,omitempty"`
	RPMLimit       *int64         `json:"rpm_limit,omitempty"`
	MaxBudget      *float64       `json:"max_budget,omitempty"`
	BudgetDuration *string        `json:"budget_duration,omitempty"`
	BudgetLimits   []BudgetWindow `json:"budget_limits,omitempty"`
	UserID         string         `json:"user_id,omitempty"`
	Duration       string         `json:"duration,omitempty"`
	// AllowedRoutes is set by CreateKey, never by its caller.
	AllowedRoutes []string `json:"allowed_routes,omitempty"`
}

// modelRoutes is all a key from the portal may call: LiteLLM's name for the
// routes that serve models, such as chat, embeddings and the model list. It is
// what the "AI APIs" key type in LiteLLM's UI sets.
//
// LiteLLM's default is no restriction. A key may then call whatever its owner
// may, and an internal user may create keys for themselves. Such a key has
// none of the profile's limits, and the portal does not know it, so it would
// never revoke or expire it either (#257).
//
// It goes upstream as allowed_routes on creation and on every push of a key's
// limits. key_type would name the same set, but /key/update in LiteLLM 1.108
// answers 200 to it and changes nothing.
var modelRoutes = []string{"llm_api_routes"}

type createKeyResponse struct {
	Key string `json:"key"`
	// Token is the gateway's hash of the key, which it accepts in place of
	// the key on every management route.
	Token string `json:"token"`
}

// keyDuration is how LiteLLM is told when a key expires: the seconds until
// then, so the gateway's expiry lands on the stored moment. In whole days
// from now, it could drift from the stored moment by up to a day.
func keyDuration(expiresAt time.Time) string {
	return fmt.Sprintf("%ds", int(math.Ceil(time.Until(expiresAt).Seconds())))
}

// CreateKey issues a key and returns the secret, to hand to the user once, and
// the hash LiteLLM identifies it by, to keep as the ref. Only the hash may be
// stored: unlike the secret, it cannot be used to make requests.
func (c *Client) CreateKey(ctx context.Context, alias string, params KeyParams, expiresAt time.Time) (secret, ref string, err error) {
	params.KeyAlias = alias
	params.Duration = keyDuration(expiresAt)
	params.AllowedRoutes = modelRoutes

	body, err := json.Marshal(params)
	if err != nil {
		return "", "", err
	}

	resp, err := c.do(ctx, http.MethodPost, "/key/generate", body)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", "", fmt.Errorf("LiteLLM /key/generate returned %d: %s", resp.StatusCode, b)
	}

	var result createKeyResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", "", fmt.Errorf("decode response: %w", err)
	}
	if result.Key == "" {
		return "", "", fmt.Errorf("LiteLLM returned empty key")
	}
	// The token is the same SHA-256 the portal can derive itself; derive it if
	// a gateway version leaves it out rather than fall back to the secret.
	if result.Token == "" {
		return result.Key, keyHash(result.Key), nil
	}
	return result.Key, result.Token, nil
}

func (c *Client) DeleteKey(ctx context.Context, ref string) error {
	body, err := json.Marshal(map[string]any{"keys": []string{ref}})
	if err != nil {
		return err
	}

	resp, err := c.do(ctx, http.MethodPost, "/key/delete", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		return nil
	}
	// A key that is not there is what a delete asks for: it was removed
	// outside the portal, and the caller can drop its own record of it.
	err = keyCallError("/key/delete", resp)
	if errors.Is(err, keyprovider.ErrKeyNotFound) {
		slog.Info("key to delete was already gone from LiteLLM")
		return nil
	}
	return err
}

// keyCallError describes a failed call about one key. LiteLLM's answer that
// the key no longer exists, which no retry can change, wraps
// keyprovider.ErrKeyNotFound for callers to act on.
func keyCallError(route string, resp *http.Response) error {
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusNotFound && isLiteLLMNotFound(b) {
		return fmt.Errorf("LiteLLM %s returned 404: %s: %w", route, b, keyprovider.ErrKeyNotFound)
	}
	return fmt.Errorf("LiteLLM %s returned %d: %s", route, resp.StatusCode, b)
}

// isLiteLLMNotFound reports whether a 404 body is LiteLLM's own error answer,
// {"error": {..., "code": "404"}}, rather than one from something in front of
// it: a proxy whose route changed, a maintenance page, or an unknown route,
// which LiteLLM answers as {"detail": "Not Found"}. Such a 404 says nothing
// about the key, and reading it as a missing key would drop the record of a key
// that still works (issue #108).
//
// Only the envelope and its code are checked. The message and type differ from
// route to route, /key/delete even reports an internal_server_error, and
// LiteLLM may reword them in any release.
func isLiteLLMNotFound(body []byte) bool {
	var envelope struct {
		Error *struct {
			Code json.RawMessage `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Error == nil {
		return false
	}
	// The code is sent as a string, but accept a number too.
	code := strings.Trim(string(envelope.Error.Code), `"`)
	return code == "404"
}

func (c *Client) UpdateKeyExpiry(ctx context.Context, ref string, expiresAt time.Time) error {
	body, err := json.Marshal(map[string]any{
		"key":      ref,
		"duration": keyDuration(expiresAt),
	})
	if err != nil {
		return err
	}

	resp, err := c.do(ctx, http.MethodPost, "/key/update", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return keyCallError("/key/update", resp)
	}
	return nil
}

// UpdateKeyAlias relabels a key. Only the alias is sent, so the key's limits
// and metadata stay as they are.
func (c *Client) UpdateKeyAlias(ctx context.Context, ref, alias string) error {
	body, err := json.Marshal(map[string]any{"key": ref, "key_alias": alias})
	if err != nil {
		return err
	}

	resp, err := c.do(ctx, http.MethodPost, "/key/update", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return keyCallError("/key/update", resp)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.masterKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	// A transport error carries the full URL, and callers log it. Drop the
	// query so nothing passed there ends up in our own logs.
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil {
			u.RawQuery = ""
			ue.URL = u.String()
		}
	}
	return resp, err
}

type modelInfoResponse struct {
	Data []struct {
		ModelName string `json:"model_name"`
		ModelInfo struct {
			// Mode is how the gateway classifies the model. It is absent or
			// null for several models, which is why nothing may treat a
			// missing mode as meaningful.
			Mode string `json:"mode"`
		} `json:"model_info"`
	} `json:"data"`
}

// EmbeddingModels is the set of models the gateway serves as embedding models.
//
// An embedding model takes a different endpoint and body than a chat model, so
// the dashboard's example request has to know which it is showing. The gateway
// is asked rather than the name inspected: "bge-m3" reads as an embedding model
// to a human, but nothing guarantees the next one will.
//
// A model whose mode is missing or null is deliberately NOT reported here.
// Several models report no mode at all, and a chat example is the safe default
// — it is what nearly every model on this gateway is.
func (c *Client) EmbeddingModels(ctx context.Context) (map[string]bool, error) {
	resp, err := c.do(ctx, http.MethodGet, "/model/info", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("LiteLLM /model/info returned %d: %s", resp.StatusCode, b)
	}

	var result modelInfoResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode model list: %w", err)
	}

	out := make(map[string]bool)
	for _, m := range result.Data {
		if m.ModelName != "" && m.ModelInfo.Mode == "embedding" {
			out[m.ModelName] = true
		}
	}
	return out, nil
}

// ListModels returns the model names the gateway serves.
//
// /model/info is used rather than /v1/models: the portal's credential is
// scoped to management routes, and /v1/models reflects that key's own model
// access rather than everything configured on the proxy.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/model/info", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("LiteLLM /model/info returned %d: %s", resp.StatusCode, b)
	}

	var result modelInfoResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode model list: %w", err)
	}

	seen := make(map[string]bool, len(result.Data))
	models := make([]string, 0, len(result.Data))
	for _, m := range result.Data {
		if m.ModelName != "" && !seen[m.ModelName] {
			seen[m.ModelName] = true
			models = append(models, m.ModelName)
		}
	}
	sort.Strings(models)
	return models, nil
}
