package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/auth"
	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/plan"
)

const (
	jsonContentType    = "application/json"
	planIDHeader       = "X-Dman-Plan-ID"
	maxErrorBody       = 64 << 10
	maxJSONResponse    = 8 << 20
	defaultHTTPTimeout = 30 * time.Second
)

type Scope struct {
	User  string   `json:"user"`
	Paths []string `json:"paths"`
}

type InventoryRequest struct {
	Scopes []Scope `json:"scopes"`
}

type InventoryResponse struct {
	Items []plan.Item `json:"items"`
}

type Result struct {
	PlanID    string `json:"plan_id"`
	Created   int    `json:"created"`
	Updated   int    `json:"updated"`
	Deleted   int    `json:"deleted"`
	Unchanged int    `json:"unchanged"`
	Preserved int    `json:"preserved"`
	Bytes     int64  `json:"bytes"`
}

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

func NewClient(rawURL, token string, httpClient *http.Client) (*Client, error) {
	base, err := validateBaseURL(rawURL)
	if err != nil {
		return nil, err
	}
	if err := auth.ValidateBearerToken(token); err != nil {
		return nil, err
	}

	var configured http.Client
	if httpClient != nil {
		configured = *httpClient
	}
	if configured.Timeout <= 0 {
		configured.Timeout = defaultHTTPTimeout
	}
	// A redirected authenticated request is no longer the exact endpoint the
	// caller reviewed and may disclose the bearer token. Surface redirects as
	// ordinary non-200 responses instead.
	configured.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{base: base, token: token, http: &configured}, nil
}

// ValidateServerURL applies the one canonical server endpoint rule used by
// both strict configuration loading and HTTP client construction.
func ValidateServerURL(rawURL string) error {
	_, err := validateBaseURL(rawURL)
	return err
}

func (c *Client) Inventory(ctx context.Context, scopes []Scope) ([]plan.Item, error) {
	canonical, err := canonicalScopes(scopes)
	if err != nil {
		return nil, err
	}
	var response InventoryResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/inventory", InventoryRequest{Scopes: canonical}, &response); err != nil {
		return nil, err
	}
	if err := validateInventory(response.Items, canonical); err != nil {
		return nil, fmt.Errorf("invalid inventory response: %w", err)
	}
	return response.Items, nil
}

func (c *Client) Publish(ctx context.Context, body io.Reader, size int64) (Result, error) {
	if body == nil {
		return Result{}, errors.New("publish body is nil")
	}
	if size <= 0 {
		return Result{}, errors.New("publish archive size must be positive")
	}
	request, err := c.newRequest(ctx, http.MethodPost, "/v1/publish", body, true)
	if err != nil {
		return Result{}, fmt.Errorf("create publish request: %w", err)
	}
	request.Header.Set("Content-Type", ArchiveContentType)
	request.Header.Set("Accept", jsonContentType)
	request.ContentLength = size

	response, err := c.http.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("publish request: %w", err)
	}
	defer response.Body.Close()
	if err := responseError(response, "publish", http.StatusOK); err != nil {
		return Result{}, err
	}
	if err := requireResponseMediaType(response, jsonContentType); err != nil {
		return Result{}, fmt.Errorf("publish response: %w", err)
	}
	var result Result
	if err := decodeJSONLimited(response.Body, &result, maxJSONResponse); err != nil {
		return Result{}, fmt.Errorf("decode publish result: %w", err)
	}
	if err := validateResult(result); err != nil {
		return Result{}, fmt.Errorf("invalid publish result: %w", err)
	}
	return result, nil
}

func (c *Client) Install(ctx context.Context, operation plan.Plan) (io.ReadCloser, error) {
	frozen, manifest, err := freezePlan(operation)
	if err != nil {
		return nil, err
	}
	if frozen.Direction != plan.Install {
		return nil, errors.New("install request requires an install plan")
	}
	expectedSize, err := archiveSize(frozen, int64(len(manifest)))
	if err != nil {
		return nil, err
	}
	request, err := c.newRequest(ctx, http.MethodPost, "/v1/install", bytes.NewReader(manifest), true)
	if err != nil {
		return nil, fmt.Errorf("create install request: %w", err)
	}
	request.Header.Set("Content-Type", jsonContentType)
	request.Header.Set("Accept", ArchiveContentType)
	request.Header.Set(planIDHeader, frozen.ID)
	request.ContentLength = int64(len(manifest))

	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("install request: %w", err)
	}
	if err := responseError(response, "install", http.StatusOK); err != nil {
		response.Body.Close()
		return nil, err
	}
	if err := requireResponseMediaType(response, ArchiveContentType); err != nil {
		response.Body.Close()
		return nil, fmt.Errorf("install response: %w", err)
	}
	values := response.Header.Values(planIDHeader)
	if len(values) != 1 || values[0] != frozen.ID {
		response.Body.Close()
		return nil, fmt.Errorf("install response plan ID %q does not match %q", strings.Join(values, ","), frozen.ID)
	}
	if response.ContentLength != expectedSize {
		response.Body.Close()
		return nil, fmt.Errorf("install response length %d does not match planned archive size %d", response.ContentLength, expectedSize)
	}
	if len(response.TransferEncoding) != 0 {
		response.Body.Close()
		return nil, fmt.Errorf("install response unexpectedly uses transfer encoding %q", strings.Join(response.TransferEncoding, ","))
	}
	return response.Body, nil
}

func (c *Client) Health(ctx context.Context) error {
	request, err := c.newRequest(ctx, http.MethodGet, "/health", nil, false)
	if err != nil {
		return fmt.Errorf("create health request: %w", err)
	}
	request.Header.Set("Accept", jsonContentType)
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("health request: %w", err)
	}
	defer response.Body.Close()
	if err := responseError(response, "health", http.StatusOK); err != nil {
		return err
	}
	if err := requireResponseMediaType(response, jsonContentType); err != nil {
		return fmt.Errorf("health response: %w", err)
	}
	var health struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := decodeJSONLimited(response.Body, &health, maxJSONResponse); err != nil {
		return fmt.Errorf("decode health response: %w", err)
	}
	if !health.OK {
		return errors.New("health response reported not ready")
	}
	return nil
}

func (c *Client) doJSON(ctx context.Context, method, endpointPath string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	request, err := c.newRequest(ctx, method, endpointPath, bytes.NewReader(body), true)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	request.Header.Set("Content-Type", jsonContentType)
	request.Header.Set("Accept", jsonContentType)
	request.ContentLength = int64(len(body))
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("request %s: %w", endpointPath, err)
	}
	defer response.Body.Close()
	if err := responseError(response, endpointPath, http.StatusOK); err != nil {
		return err
	}
	if err := requireResponseMediaType(response, jsonContentType); err != nil {
		return fmt.Errorf("response %s: %w", endpointPath, err)
	}
	if err := decodeJSONLimited(response.Body, output, maxJSONResponse); err != nil {
		return fmt.Errorf("decode response %s: %w", endpointPath, err)
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, method, endpointPath string, body io.Reader, authenticated bool) (*http.Request, error) {
	if ctx == nil {
		return nil, errors.New("context is nil")
	}
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint(endpointPath), body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept-Encoding", "identity")
	if authenticated {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	return request, nil
}

func (c *Client) endpoint(endpointPath string) string {
	target := *c.base
	target.Path = endpointPath
	return target.String()
}

func validateBaseURL(rawURL string) (*url.URL, error) {
	if rawURL == "" || strings.TrimSpace(rawURL) != rawURL {
		return nil, errors.New("server URL must be nonempty and have no surrounding whitespace")
	}
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse server URL: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("server URL scheme must be http or https")
	}
	if base.Opaque != "" || base.Host == "" || base.Hostname() == "" {
		return nil, errors.New("server URL requires a host")
	}
	if base.User != nil {
		return nil, errors.New("server URL must not contain credentials")
	}
	if base.Path != "" && base.Path != "/" || base.RawPath != "" {
		return nil, errors.New("server URL must not contain a non-root path")
	}
	if base.RawQuery != "" || base.ForceQuery {
		return nil, errors.New("server URL must not contain a query")
	}
	if base.Fragment != "" || strings.Contains(rawURL, "#") {
		return nil, errors.New("server URL must not contain a fragment")
	}
	if strings.HasSuffix(base.Host, ":") {
		return nil, errors.New("server URL has an empty port")
	}
	if port := base.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, errors.New("server URL port must be between 1 and 65535")
		}
	}
	base.Path = ""
	base.RawPath = ""
	return base, nil
}

func canonicalScopes(scopes []Scope) ([]Scope, error) {
	if len(scopes) == 0 {
		return nil, errors.New("at least one inventory scope is required")
	}
	canonical := make([]Scope, len(scopes))
	seenUsers := make(map[string]struct{}, len(scopes))
	for index, scope := range scopes {
		if err := pathutil.ValidateUser(scope.User); err != nil {
			return nil, fmt.Errorf("scope %d: %w", index, err)
		}
		if _, exists := seenUsers[scope.User]; exists {
			return nil, fmt.Errorf("duplicate inventory scope for user %q", scope.User)
		}
		seenUsers[scope.User] = struct{}{}
		if len(scope.Paths) == 0 {
			return nil, fmt.Errorf("scope for user %q has no tracked paths", scope.User)
		}
		paths := append([]string(nil), scope.Paths...)
		seenPaths := make(map[string]struct{}, len(paths))
		hasInclude := false
		for _, pattern := range paths {
			if err := pathutil.ValidatePattern(pattern); err != nil {
				return nil, fmt.Errorf("scope for user %q: %w", scope.User, err)
			}
			if _, exists := seenPaths[pattern]; exists {
				return nil, fmt.Errorf("scope for user %q duplicates path %q", scope.User, pattern)
			}
			seenPaths[pattern] = struct{}{}
			if !pathutil.IsExclusion(pattern) {
				hasInclude = true
			}
		}
		if !hasInclude {
			return nil, fmt.Errorf("scope for user %q has no include path", scope.User)
		}
		sort.Strings(paths)
		canonical[index] = Scope{User: scope.User, Paths: paths}
	}
	sort.Slice(canonical, func(i, j int) bool { return canonical[i].User < canonical[j].User })
	return canonical, nil
}

func validateInventory(items []plan.Item, scopes []Scope) error {
	if items == nil {
		return errors.New("items must be an array, not null")
	}
	byUser := make(map[string][]string, len(scopes))
	for _, scope := range scopes {
		byUser[scope.User] = scope.Paths
	}
	var previousUser, previousPath string
	for index, item := range items {
		if err := pathutil.ValidateUser(item.User); err != nil {
			return fmt.Errorf("item %d: %w", index, err)
		}
		if err := pathutil.ValidateRelativePath(item.Path); err != nil {
			return fmt.Errorf("item %d: %w", index, err)
		}
		if err := plan.ValidateFileState(item.State); err != nil {
			return fmt.Errorf("item %d state: %w", index, err)
		}
		patterns, exists := byUser[item.User]
		if !exists {
			return fmt.Errorf("item %d has unrequested user %q", index, item.User)
		}
		matched, err := pathutil.MatchTracked(item.Path, patterns)
		if err != nil {
			return fmt.Errorf("item %d: %w", index, err)
		}
		if !matched {
			return fmt.Errorf("item %d path %s:%s is outside the requested scope", index, item.User, item.Path)
		}
		if index > 0 && (item.User < previousUser || item.User == previousUser && item.Path <= previousPath) {
			if item.User == previousUser && item.Path == previousPath {
				return fmt.Errorf("duplicate item for %s:%s", item.User, item.Path)
			}
			return fmt.Errorf("items are not sorted at %s:%s", item.User, item.Path)
		}
		previousUser, previousPath = item.User, item.Path
	}
	return nil
}

func validateResult(result Result) error {
	if len(result.PlanID) != sha256.Size*2 || result.PlanID != strings.ToLower(result.PlanID) {
		return errors.New("plan_id must be a lowercase SHA-256 digest")
	}
	if _, err := hex.DecodeString(result.PlanID); err != nil {
		return errors.New("plan_id must be a lowercase SHA-256 digest")
	}
	if result.Created < 0 || result.Updated < 0 || result.Deleted < 0 || result.Unchanged < 0 || result.Preserved < 0 {
		return errors.New("operation counts must not be negative")
	}
	if result.Bytes < 0 {
		return errors.New("bytes must not be negative")
	}
	return nil
}

func responseError(response *http.Response, operation string, expectedStatus int) error {
	if response.StatusCode == expectedStatus {
		return nil
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxErrorBody+1))
	if readErr != nil {
		return fmt.Errorf("%s returned HTTP %d, expected %d (read error response: %v)", operation, response.StatusCode, expectedStatus, readErr)
	}
	truncated := len(body) > maxErrorBody
	if truncated {
		body = body[:maxErrorBody]
	}
	var payload struct {
		Error string `json:"error"`
	}
	message := strings.TrimSpace(string(body))
	if decodeJSON(bytes.NewReader(body), &payload) == nil && strings.TrimSpace(payload.Error) != "" {
		message = strings.TrimSpace(payload.Error)
	}
	if message == "" {
		message = http.StatusText(response.StatusCode)
	}
	if truncated {
		message += " [response truncated]"
	}
	return fmt.Errorf("%s returned HTTP %d, expected %d: %s", operation, response.StatusCode, expectedStatus, message)
}

func requireResponseMediaType(response *http.Response, expected string) error {
	if response.Header.Get("Content-Encoding") != "" {
		return fmt.Errorf("unexpected Content-Encoding %q", response.Header.Get("Content-Encoding"))
	}
	mediaType, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return fmt.Errorf("invalid Content-Type: %w", err)
	}
	if mediaType != expected {
		return fmt.Errorf("Content-Type %q does not match %q", mediaType, expected)
	}
	if len(parameters) == 0 {
		return nil
	}
	if expected == jsonContentType && len(parameters) == 1 && strings.EqualFold(parameters["charset"], "utf-8") {
		return nil
	}
	return fmt.Errorf("Content-Type %q has unexpected parameters", response.Header.Get("Content-Type"))
}

func decodeJSONLimited(r io.Reader, output any, limit int64) error {
	if limit <= 0 {
		return errors.New("JSON size limit must be positive")
	}
	limited := &io.LimitedReader{R: r, N: limit + 1}
	err := decodeJSON(limited, output)
	if limited.N == 0 {
		return fmt.Errorf("JSON body exceeds %d bytes", limit)
	}
	return err
}

func decodeJSON(r io.Reader, output any) error {
	if r == nil {
		return errors.New("JSON reader is nil")
	}
	if output == nil {
		return errors.New("JSON output is nil")
	}
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}
