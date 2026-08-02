package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func TestClientSendsAuthAndSurfacesErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":"remote state changed"}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Inventory(context.Background(), []Scope{{User: "alice", Paths: []string{".bashrc"}}})
	if err == nil || !strings.Contains(err.Error(), "remote state changed") {
		t.Fatalf("error = %v", err)
	}
}

func TestInstallRejectsWrongPlanID(t *testing.T) {
	operation := testInstallPlan(t, "hello")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ArchiveContentType)
		w.Header().Set(planIDHeader, "wrong")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Install(context.Background(), operation); err == nil {
		t.Fatal("expected mismatched plan ID to fail")
	}
}

func TestNewClientRejectsUnsafeBaseURL(t *testing.T) {
	for _, raw := range []string{
		"ftp://example.com", "http://example.com/base", "http://user@example.com", "not a URL",
		"http://example.com?", "http://example.com?q=1", "http://example.com#", "http://example.com:",
	} {
		if _, err := NewClient(raw, "secret", nil); err == nil {
			t.Fatalf("NewClient(%q) succeeded", raw)
		}
	}
	for _, token := range []string{"", "=", "has space", "line\nbreak", "abc=def", "é"} {
		if _, err := NewClient("http://example.com", token, nil); err == nil {
			t.Fatalf("invalid token %q succeeded", token)
		}
	}
	if _, err := NewClient("https://example.com/", "abc==", nil); err != nil {
		t.Fatalf("valid client failed: %v", err)
	}
}

func TestClientInventoryCanonicalizesRequestAndValidatesResponse(t *testing.T) {
	state := testState("content", 0o600)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/inventory" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept-Encoding"); got != "identity" {
			t.Errorf("Accept-Encoding = %q", got)
		}
		if got := r.Header.Get("Accept"); got != jsonContentType {
			t.Errorf("Accept = %q", got)
		}
		var request InventoryRequest
		if err := decodeJSON(r.Body, &request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		got, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"scopes":[{"user":"alice","paths":[".config/**","docs"]},{"user":"bob","paths":["!z/private","z"]}]}`
		if string(got) != want {
			t.Errorf("request = %s, want %s", got, want)
		}
		writeTestJSON(w, http.StatusOK, InventoryResponse{Items: []plan.Item{
			{User: "alice", Path: ".config/app/file", State: state},
			{User: "bob", Path: "z/file", State: state},
		}})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	items, err := client.Inventory(context.Background(), []Scope{
		{User: "bob", Paths: []string{"z", "!z/private"}},
		{User: "alice", Paths: []string{"docs", ".config/**"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].User != "alice" || items[1].User != "bob" {
		t.Fatalf("items = %#v", items)
	}
}

func TestClientRejectsInvalidInventoryRequestsWithoutNetwork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string][]Scope{
		"empty":          nil,
		"duplicate user": {{User: "alice", Paths: []string{"docs"}}, {User: "alice", Paths: []string{"other"}}},
		"invalid user":   {{User: "../alice", Paths: []string{"docs"}}},
		"invalid path":   {{User: "alice", Paths: []string{"../docs"}}},
		"only exclusion": {{User: "alice", Paths: []string{"!docs"}}},
		"duplicate path": {{User: "alice", Paths: []string{"docs", "docs"}}},
	}
	for name, scopes := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := client.Inventory(context.Background(), scopes); err == nil {
				t.Fatal("invalid request succeeded")
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("invalid requests reached server %d times", requests.Load())
	}
}

func TestClientRejectsMalformedInventoryResponses(t *testing.T) {
	state := testState("content", 0o600)
	stateJSON, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	validItem := fmt.Sprintf(`{"user":"alice","path":"docs/a","state":%s}`, stateJSON)
	tests := map[string]string{
		"null items":         `{"items":null}`,
		"unknown field":      `{"items":[],"other":true}`,
		"duplicate item":     `{"items":[` + validItem + `,` + validItem + `]}`,
		"unsorted items":     `{"items":[` + fmt.Sprintf(`{"user":"alice","path":"docs/z","state":%s}`, stateJSON) + `,` + validItem + `]}`,
		"outside scope":      `{"items":[` + fmt.Sprintf(`{"user":"alice","path":"private/a","state":%s}`, stateJSON) + `]}`,
		"unrequested user":   `{"items":[` + fmt.Sprintf(`{"user":"bob","path":"docs/a","state":%s}`, stateJSON) + `]}`,
		"invalid file state": `{"items":[{"user":"alice","path":"docs/a","state":{"size":1,"sha256":"bad","mode":384}}]}`,
	}
	for name, responseBody := range tests {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", jsonContentType)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, responseBody)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, "secret", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Inventory(context.Background(), []Scope{{User: "alice", Paths: []string{"docs"}}}); err == nil {
				t.Fatal("malformed response succeeded")
			}
		})
	}
}

func TestClientPublishUsesExactAuthenticatedProtocol(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	body := []byte("archive bytes")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != ArchiveContentType {
			t.Errorf("Content-Type = %q", got)
		}
		if r.ContentLength != int64(len(body)) {
			t.Errorf("ContentLength = %d", r.ContentLength)
		}
		got, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if !bytes.Equal(got, body) {
			t.Errorf("body = %q", got)
		}
		writeTestJSON(w, http.StatusOK, Result{PlanID: operation.ID, Created: 1, Bytes: 5})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Publish(context.Background(), bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	if result.PlanID != operation.ID || result.Created != 1 || result.Bytes != 5 {
		t.Fatalf("result = %#v", result)
	}
}

func TestClientRejectsInvalidPublishInputsAndResults(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		writeTestJSON(w, http.StatusOK, Result{PlanID: "bad", Created: -1, Bytes: -1})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Publish(context.Background(), nil, 1); err == nil {
		t.Fatal("nil publish body succeeded")
	}
	if _, err := client.Publish(context.Background(), strings.NewReader("x"), 0); err == nil {
		t.Fatal("zero publish size succeeded")
	}
	if requests.Load() != 0 {
		t.Fatal("invalid publish input reached server")
	}
	if _, err := client.Publish(context.Background(), strings.NewReader("x"), 1); err == nil || !strings.Contains(err.Error(), "invalid publish result") {
		t.Fatalf("invalid result error = %v", err)
	}
}

func TestClientDoesNotFollowAuthenticatedRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL+"/v1/publish")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	client, err := NewClient(source.URL, "secret", source.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Publish(context.Background(), strings.NewReader("x"), 1); err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("redirect error = %v", err)
	}
	if redirected.Load() != 0 {
		t.Fatal("authenticated redirect was followed")
	}
}

func TestClientInstallReturnsOnlyExactPlanArchive(t *testing.T) {
	operation := testInstallPlan(t, "hello")
	archive := writeTestArchive(t, operation, map[string]string{".bashrc": "hello"}, 1<<20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get(planIDHeader); got != operation.ID {
			t.Errorf("request plan ID = %q", got)
		}
		var requested plan.Plan
		if err := decodeJSON(r.Body, &requested); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if requested.ID != operation.ID {
			t.Errorf("requested plan = %q", requested.ID)
		}
		w.Header().Set("Content-Type", ArchiveContentType)
		w.Header().Set(planIDHeader, operation.ID)
		w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	body, err := client.Install(context.Background(), operation)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, archive) {
		t.Fatal("install returned different archive bytes")
	}
}

func TestClientInstallRejectsProtocolMismatches(t *testing.T) {
	operation := testInstallPlan(t, "hello")
	archive := writeTestArchive(t, operation, map[string]string{".bashrc": "hello"}, 1<<20)
	tests := []struct {
		name        string
		status      int
		contentType string
		planIDs     []string
		length      int
		encoding    string
		chunked     bool
	}{
		{name: "status", status: http.StatusCreated, contentType: ArchiveContentType, planIDs: []string{operation.ID}, length: len(archive)},
		{name: "media type", status: http.StatusOK, contentType: "application/octet-stream", planIDs: []string{operation.ID}, length: len(archive)},
		{name: "plan ID", status: http.StatusOK, contentType: ArchiveContentType, planIDs: []string{strings.Repeat("0", 64)}, length: len(archive)},
		{name: "duplicate plan ID", status: http.StatusOK, contentType: ArchiveContentType, planIDs: []string{operation.ID, operation.ID}, length: len(archive)},
		{name: "length", status: http.StatusOK, contentType: ArchiveContentType, planIDs: []string{operation.ID}, length: len(archive) + 1},
		{name: "encoding", status: http.StatusOK, contentType: ArchiveContentType, planIDs: []string{operation.ID}, length: len(archive), encoding: "gzip"},
		{name: "chunked", status: http.StatusOK, contentType: ArchiveContentType, planIDs: []string{operation.ID}, length: len(archive), chunked: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				for _, id := range test.planIDs {
					w.Header().Add(planIDHeader, id)
				}
				if test.encoding != "" {
					w.Header().Set("Content-Encoding", test.encoding)
				}
				if !test.chunked {
					w.Header().Set("Content-Length", strconv.Itoa(test.length))
				}
				w.WriteHeader(test.status)
				if test.chunked {
					w.(http.Flusher).Flush()
				}
				_, _ = w.Write(archive)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, "secret", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			body, err := client.Install(context.Background(), operation)
			if body != nil {
				body.Close()
			}
			if err == nil {
				t.Fatal("protocol mismatch succeeded")
			}
		})
	}
}

func TestClientValidatesInstallPlanBeforeNetwork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Install(context.Background(), testPublishPlan(t, "hello")); err == nil {
		t.Fatal("publish plan was accepted for install")
	}
	if requests.Load() != 0 {
		t.Fatal("invalid install plan reached server")
	}
}

func TestClientRequiresExactStatusMediaTypeAndBoundedJSON(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{name: "status", status: http.StatusCreated, contentType: jsonContentType, body: `{"items":[]}`},
		{name: "media", status: http.StatusOK, contentType: "text/plain", body: `{"items":[]}`},
		{name: "encoding", status: http.StatusOK, contentType: jsonContentType, body: `{"items":[]}`},
		{name: "oversize", status: http.StatusOK, contentType: jsonContentType, body: `{"items":[]}` + strings.Repeat(" ", maxJSONResponse)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				if test.name == "encoding" {
					w.Header().Set("Content-Encoding", "br")
				}
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, "secret", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Inventory(context.Background(), []Scope{{User: "alice", Paths: []string{"docs"}}}); err == nil {
				t.Fatal("invalid response succeeded")
			}
		})
	}
}

func TestClientHealthRequiresStrictHealthyJSON(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		wantError   bool
	}{
		{name: "healthy", contentType: jsonContentType, body: `{"ok":true,"version":"v1","commit":"abc"}`},
		{name: "not ready", contentType: jsonContentType, body: `{"ok":false,"version":"v1","commit":"abc"}`, wantError: true},
		{name: "unknown field", contentType: jsonContentType, body: `{"ok":true,"version":"v1","commit":"abc","extra":true}`, wantError: true},
		{name: "wrong media", contentType: "text/plain", body: `{"ok":true,"version":"v1","commit":"abc"}`, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "" {
					t.Errorf("health request sent credentials: %q", got)
				}
				w.Header().Set("Content-Type", test.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, "secret", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			err = client.Health(context.Background())
			if (err != nil) != test.wantError {
				t.Fatalf("Health error = %v, wantError = %v", err, test.wantError)
			}
		})
	}
}

func TestNewClientCopiesTransportPolicy(t *testing.T) {
	original := &http.Client{}
	client, err := NewClient("https://example.com", "secret", original)
	if err != nil {
		t.Fatal(err)
	}
	if client.http == original {
		t.Fatal("NewClient retained caller-owned client pointer")
	}
	if client.http.Timeout != defaultHTTPTimeout || client.http.CheckRedirect == nil {
		t.Fatalf("client policy = timeout %v, redirect configured %v", client.http.Timeout, client.http.CheckRedirect != nil)
	}
	if original.Timeout != 0 || original.CheckRedirect != nil {
		t.Fatal("NewClient mutated caller-owned client")
	}
}

func testInstallPlan(t *testing.T, content string) plan.Plan {
	t.Helper()
	operation, err := plan.Build(plan.Install, false, nil, []plan.Item{{User: "alice", Path: ".bashrc", State: testState(content, 0o600)}})
	if err != nil {
		t.Fatal(err)
	}
	return operation
}

func writeTestJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", jsonContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
