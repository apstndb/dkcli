package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	dkapi "github.com/apstndb/developerknowledge-go"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
	"golang.org/x/time/rate"
)

// newTestClient creates an apiClient pointing at an httptest server.
func newTestClient(t *testing.T, handler http.Handler) *apiClient {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &apiClient{
		baseURL: srv.URL + "/v1",
		apiKey:  "test-key",
		client:  srv.Client(),
		limiter: rate.NewLimiter(rate.Inf, 1),
		verbose: false,
	}
}

func TestRunBatchGetRejectsInvalidDocumentNameBeforeAuthentication(t *testing.T) {
	t.Setenv("DEVELOPERKNOWLEDGE_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")

	origTokenSource := defaultTokenSource
	called := false
	defaultTokenSource = func(context.Context, ...string) (oauth2.TokenSource, error) {
		called = true
		return nil, errors.New("authentication should not run")
	}
	t.Cleanup(func() { defaultTokenSource = origTokenSource })

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	err := runBatchGet(cmd, []string{"documents/example.com/good", "https://user:secret@example.com/document"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() != "invalid document name at argument 2" {
		t.Fatalf("error = %q, want invalid input without the raw URL", err)
	}
	if called {
		t.Fatal("authentication ran for an invalid document name")
	}
}

func TestFormatExtension(t *testing.T) {
	t.Parallel()
	tests := []struct {
		format string
		want   string
	}{
		{"json", ".json"},
		{"jsonl", ".jsonl"},
		{"yaml", ".yaml"},
		{"txtar", ".txtar"},
		{"text", ".md"},
		{"", ".md"},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			t.Parallel()
			got := formatExtension(tt.format)
			if got != tt.want {
				t.Errorf("formatExtension(%q) = %q, want %q", tt.format, got, tt.want)
			}
		})
	}
}

func TestDocFilePath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		dir, docName, format string
		want                 string
	}{
		{"/out", "documents/example.com/page", "text", filepath.Join("/out", "example.com/page.md")},
		{"/out", "documents/example.com/page", "json", filepath.Join("/out", "example.com/page.json")},
		{"/out", "example.com/page", "yaml", filepath.Join("/out", "example.com/page.yaml")},
	}
	for _, tt := range tests {
		t.Run(tt.docName+"_"+tt.format, func(t *testing.T) {
			t.Parallel()
			got, err := docFilePath(tt.dir, tt.docName, tt.format)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("docFilePath(%q, %q, %q) = %q, want %q", tt.dir, tt.docName, tt.format, got, tt.want)
			}
		})
	}
}

func TestDocFilePathRejectsEscapes(t *testing.T) {
	t.Parallel()
	tests := []string{
		"",
		"documents/",
		"documents/../../outside",
		"../outside",
		"/absolute/path",
	}

	for _, docName := range tests {
		t.Run(docName, func(t *testing.T) {
			t.Parallel()
			if got, err := docFilePath(t.TempDir(), docName, "text"); err == nil {
				t.Fatalf("docFilePath(%q) = %q, nil; want error", docName, got)
			}
		})
	}
}

func TestFormatDocForFile(t *testing.T) {
	t.Parallel()
	doc := &Document{
		Name:    "documents/example.com/page",
		URI:     "https://example.com/page",
		Content: "Hello world",
	}

	t.Run("text", func(t *testing.T) {
		t.Parallel()
		got, err := formatDocForFile(doc, "text", false)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "Hello world\n" {
			t.Errorf("got %q, want %q", got, "Hello world\n")
		}
	})

	t.Run("text_frontmatter", func(t *testing.T) {
		t.Parallel()
		got, err := formatDocForFile(doc, "text", true)
		if err != nil {
			t.Fatal(err)
		}
		s := string(got)
		if s[:4] != "---\n" {
			t.Errorf("expected frontmatter start, got %q", s[:4])
		}
		if len(s) < 10 {
			t.Errorf("frontmatter output too short: %q", s)
		}
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		got, err := formatDocForFile(doc, "json", false)
		if err != nil {
			t.Fatal(err)
		}
		var parsed Document
		if err := json.Unmarshal(got, &parsed); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if parsed.Name != doc.Name {
			t.Errorf("name = %q, want %q", parsed.Name, doc.Name)
		}
	})

	t.Run("txtar", func(t *testing.T) {
		t.Parallel()
		got, err := formatDocForFile(doc, "txtar", false)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("-- %s --\n%s\n", doc.Name, doc.Content)
		if string(got) != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestBatchDistinctTrailingSlashAndDuplicates(t *testing.T) {
	t.Parallel()
	const page = "documents/example.com/page"
	names := []string{page + "/", page, page + "/"}
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["names"]; !slices.Equal(got, names) {
			t.Errorf("names = %q, want %q", got, names)
		}
		json.NewEncoder(w).Encode(batchGetResponse{Documents: []Document{
			{Name: page + "/", Content: "with slash"},
			{Name: page, Content: "without slash"},
			{Name: page + "/", Content: "with slash"},
		}})
	}))
	var args []string
	for _, name := range names {
		args = append(args, normalizeDocName(name))
	}
	docs, errs, err := client.fetchBatchDocuments(args)
	if err != nil || len(errs) != 0 || len(docs) != len(names) {
		t.Fatalf("docs = %v, errors = %v, fatal = %v", docs, errs, err)
	}
	for i, doc := range docs {
		if doc.Name != names[i] {
			t.Errorf("docs[%d].Name = %q, want %q", i, doc.Name, names[i])
		}
	}
	dir := t.TempDir()
	if err := writeBatchOutdir(docs, dir, "text", false); err != nil {
		t.Fatal(err)
	}
	for _, doc := range docs[:2] {
		path, err := docFilePath(dir, doc.Name, "text")
		if err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != doc.Content+"\n" {
			t.Errorf("%s: got %q, error = %v", path, data, err)
		}
	}
}

func TestFetchBatchDocuments(t *testing.T) {
	t.Parallel()

	docs := []Document{
		{Name: "documents/example.com/a", Content: "AAA"},
		{Name: "documents/example.com/b", Content: "BBB"},
	}

	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/documents:batchGet" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if got := r.Header.Get("x-goog-api-key"); got != "test-key" {
			t.Errorf("api key = %q, want %q", got, "test-key")
		}
		names := r.URL.Query()["names"]
		if len(names) != 2 {
			t.Errorf("expected 2 names, got %d", len(names))
		}
		resp := batchGetResponse{Documents: docs}
		json.NewEncoder(w).Encode(resp)
	}))
	got, docErrs, fatal := client.fetchBatchDocuments([]string{"documents/example.com/a", "documents/example.com/b"})
	if fatal != nil {
		t.Fatal(fatal)
	}
	if len(docErrs) != 0 {
		t.Fatalf("docErrs = %v, want none", docErrs)
	}
	if len(got) != 2 {
		t.Fatalf("got %d documents, want 2", len(got))
	}
	if got[0].Content != "AAA" {
		t.Errorf("doc[0].Content = %q, want %q", got[0].Content, "AAA")
	}
	if got[1].Content != "BBB" {
		t.Errorf("doc[1].Content = %q, want %q", got[1].Content, "BBB")
	}
}

func TestFetchBatchDocuments_DocumentErrorIsPerDocument(t *testing.T) {
	t.Parallel()

	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    400,
				"message": "invalid document name",
				"status":  "INVALID_ARGUMENT",
			},
		})
	}))
	// A bisectable 400 is attributed to the document, not returned as fatal.
	docs, docErrs, fatal := client.fetchBatchDocuments([]string{"bad-name"})
	if fatal != nil {
		t.Fatalf("fatal = %v, want nil", fatal)
	}
	if len(docs) != 0 {
		t.Fatalf("docs = %v, want none", docs)
	}
	if len(docErrs) != 1 {
		t.Fatalf("got %d doc errors, want 1", len(docErrs))
	}
	var ae *dkapi.APIError
	if !errors.As(docErrs[0], &ae) {
		t.Fatalf("expected *dkapi.APIError, got %T: %v", docErrs[0], docErrs[0])
	}
	if ae.Code != 400 {
		t.Errorf("error code = %d, want 400", ae.Code)
	}
	if !strings.Contains(docErrs[0].Error(), "bad-name") {
		t.Errorf("doc error = %q, want it to name the document", docErrs[0])
	}
}

func TestRunBatchGetPrintsSummaryOnlyForTextOutput(t *testing.T) {
	tests := []struct {
		format      string
		wantSummary bool
	}{
		{format: "text", wantSummary: true},
		{format: "json", wantSummary: false},
		{format: "jsonl", wantSummary: false},
		{format: "yaml", wantSummary: false},
		{format: "txtar", wantSummary: false},
	}

	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			doc := Document{
				Name:    "documents/example.com/a",
				URI:     "https://example.com/a",
				Content: "hello\n",
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/documents:batchGet" {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				json.NewEncoder(w).Encode(batchGetResponse{Documents: []Document{doc}})
			}))
			t.Cleanup(srv.Close)

			t.Setenv("DEVELOPERKNOWLEDGE_API_KEY", "test-key")
			t.Setenv("GOOGLE_API_KEY", "")

			origBaseURL := searchBaseURL
			origLimiter := apiLimiter
			origOutputFormat := outputFormat
			origOutputFile := outputFile
			origOutDir := outDir
			origFrontmatter := batchFrontmatter
			origSizeOnly := sizeOnly
			t.Cleanup(func() {
				searchBaseURL = origBaseURL
				apiLimiter = origLimiter
				outputFormat = origOutputFormat
				outputFile = origOutputFile
				outDir = origOutDir
				batchFrontmatter = origFrontmatter
				sizeOnly = origSizeOnly
			})

			searchBaseURL = srv.URL + "/v1"
			apiLimiter = rate.NewLimiter(rate.Inf, 1)
			outputFormat = tt.format
			outputFile = filepath.Join(t.TempDir(), "out"+formatExtension(tt.format))
			outDir = ""
			batchFrontmatter = false
			sizeOnly = false

			var stderr strings.Builder
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			cmd.SetErr(&stderr)
			if err := runBatchGet(cmd, []string{"documents/example.com/a"}); err != nil {
				t.Fatal(err)
			}

			hasSummary := strings.Contains(stderr.String(), "documents/example.com/a")
			if hasSummary != tt.wantSummary {
				t.Fatalf("stderr summary present = %t, want %t; stderr: %q", hasSummary, tt.wantSummary, stderr.String())
			}
		})
	}
}

func TestFetchBatchDocuments_BisectsFailures(t *testing.T) {
	t.Parallel()

	// Simulate: batch containing "bad" fails with 404, others succeed.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		names := r.URL.Query()["names"]
		for _, n := range names {
			if n == "documents/bad" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":    404,
						"message": "not found",
						"status":  "NOT_FOUND",
					},
				})
				return
			}
		}
		var docs []Document
		for _, n := range names {
			docs = append(docs, Document{Name: n, Content: "content"})
		}
		json.NewEncoder(w).Encode(batchGetResponse{Documents: docs})
	}))
	docs, docErrs, fatal := client.fetchBatchDocuments([]string{
		"documents/a", "documents/bad", "documents/b",
	})
	if fatal != nil {
		t.Fatalf("unexpected fatal error: %v", fatal)
	}
	if len(docs) != 2 {
		t.Errorf("got %d docs, want 2", len(docs))
	}
	if len(docErrs) != 1 {
		t.Fatalf("got %d doc errors, want 1", len(docErrs))
	}
	if docErrs[0] == nil {
		t.Fatal("expected non-nil doc error")
	}
}

func TestFetchBatchDocuments_NonBisectable(t *testing.T) {
	t.Parallel()

	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
	docs, docErrs, fatal := client.fetchBatchDocuments([]string{"documents/a"})
	if fatal == nil {
		t.Fatal("expected fatal error for 500")
	}
	if docs != nil {
		t.Errorf("expected nil docs, got %v", docs)
	}
	if docErrs != nil {
		t.Errorf("expected nil docErrs, got %v", docErrs)
	}
}

func TestFetchBatchDocuments_AuthErrorsAreFatal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		code   int
		status string
	}{
		{name: "unauthorized", code: http.StatusUnauthorized, status: "UNAUTHENTICATED"},
		{name: "forbidden", code: http.StatusForbidden, status: "PERMISSION_DENIED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.code)
				json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":    tt.code,
						"message": "request failed",
						"status":  tt.status,
					},
				})
			}))

			docs, docErrs, fatal := client.fetchBatchDocuments([]string{"documents/a", "documents/b"})
			if fatal == nil {
				t.Fatal("expected fatal error, got nil")
			}
			var ae *dkapi.APIError
			if !errors.As(fatal, &ae) {
				t.Fatalf("expected *dkapi.APIError, got %T: %v", fatal, fatal)
			}
			if ae.Code != tt.code {
				t.Fatalf("fatal code = %d, want %d", ae.Code, tt.code)
			}
			if docs != nil {
				t.Fatalf("docs = %v, want nil", docs)
			}
			if docErrs != nil {
				t.Fatalf("docErrs = %v, want nil", docErrs)
			}
		})
	}
}

func TestFetchBatchDocuments_PlainHTTP404IsFatal(t *testing.T) {
	t.Parallel()

	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "404 page not found", http.StatusNotFound)
	}))

	docs, docErrs, fatal := client.fetchBatchDocuments([]string{"documents/a", "documents/b"})
	if fatal == nil {
		t.Fatal("expected fatal error, got nil")
	}
	var ae *dkapi.APIError
	if !errors.As(fatal, &ae) {
		t.Fatalf("expected *dkapi.APIError, got %T: %v", fatal, fatal)
	}
	if ae.Code != http.StatusNotFound {
		t.Fatalf("fatal code = %d, want %d", ae.Code, http.StatusNotFound)
	}
	if docs != nil {
		t.Fatalf("docs = %v, want nil", docs)
	}
	if docErrs != nil {
		t.Fatalf("docErrs = %v, want nil", docErrs)
	}
}

func TestBisectableClassificationKeepsServerErrorsFatal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		code   int
		status string
	}{
		{name: "missing_http_code", code: 0, status: "NOT_FOUND"},
		{name: "non_http_client_code", code: 399, status: "INVALID_ARGUMENT"},
		{name: "not_found_status", code: http.StatusInternalServerError, status: "NOT_FOUND"},
		{name: "invalid_argument_status", code: http.StatusBadGateway, status: "INVALID_ARGUMENT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := &dkapi.APIError{Code: tt.code, Status: tt.status}
			if dkapi.IsBisectableDocumentError(err) {
				t.Fatalf("IsBisectableDocumentError(%+v) = true, want false", err)
			}
		})
	}
}

func TestWriteBatchOutdir(t *testing.T) {
	t.Parallel()

	docs := []Document{
		{Name: "documents/example.com/page1", Content: "Page 1 content"},
		{Name: "documents/example.com/sub/page2", Content: "Page 2 content"},
	}

	dir := t.TempDir()
	err := writeBatchOutdir(docs, dir, "text", false)
	if err != nil {
		t.Fatal(err)
	}

	for _, doc := range docs {
		path, err := docFilePath(dir, doc.Name, "text")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		if string(data) != doc.Content+"\n" {
			t.Errorf("file %s: got %q, want %q", path, data, doc.Content+"\n")
		}
	}
}

func TestWriteBatchOutdir_JSONFormat(t *testing.T) {
	t.Parallel()

	docs := []Document{
		{Name: "documents/example.com/page", URI: "https://example.com/page", Content: "Hello"},
	}

	dir := t.TempDir()
	err := writeBatchOutdir(docs, dir, "json", false)
	if err != nil {
		t.Fatal(err)
	}

	path, err := docFilePath(dir, docs[0].Name, "json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read %s: %v", path, err)
	}

	var parsed Document
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("invalid JSON in %s: %v", path, err)
	}
	if parsed.Name != docs[0].Name {
		t.Errorf("name = %q, want %q", parsed.Name, docs[0].Name)
	}
	if parsed.Content != "Hello" {
		t.Errorf("content = %q, want %q", parsed.Content, "Hello")
	}
}

func TestWriteBatchOutdirRejectsSymlinkEscape(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	dir := filepath.Join(parent, "output")
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "example.com")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	docs := []Document{
		{Name: "documents/example.com/escaped", Content: "must stay contained"},
		{Name: "documents/safe.example/page", Content: "safe output"},
	}
	if err := writeBatchOutdir(docs, dir, "text", false); err == nil {
		t.Fatal("writeBatchOutdir() error = nil, want symlink escape rejection")
	}

	escapedPath := filepath.Join(outside, "escaped.md")
	if _, err := os.Stat(escapedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside file %s exists or could not be checked: %v", escapedPath, err)
	}

	safePath := filepath.Join(dir, "safe.example", "page.md")
	data, err := os.ReadFile(safePath)
	if err != nil {
		t.Fatalf("safe document was not written after rejected escape: %v", err)
	}
	if got, want := string(data), "safe output\n"; got != want {
		t.Fatalf("safe document content = %q, want %q", got, want)
	}
}
