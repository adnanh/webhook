//go:build !webhook && !hub && !agent

package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestShareUploadPolicy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overwrite bool
		body      string
		length    int64
		cancel    bool
		want      int
	}{
		{"existing denied", false, "new", 3, false, 409},
		{"existing allowed", true, "new", 3, false, 204},
		{"known oversize", true, "large", 5, false, 413},
		{"stream oversize", true, "large", -1, false, 413},
		{"exact boundary", true, "four", 4, false, 204},
		{"short body", true, "xx", 3, false, 400},
		{"cancelled", true, "new", 3, true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "original")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			h, err := newShareHandler([]string{"file=" + path}, false, shareUploadOptions{enabled: true, overwrite: tc.overwrite, maxBytes: 4}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPut, "/file", strings.NewReader(tc.body))
			r.ContentLength = tc.length
			if tc.cancel {
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				r = r.WithContext(ctx)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want=%d", w.Code, tc.want)
			}
			want := "old"
			if tc.want == 204 {
				want = tc.body
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != want {
				t.Fatalf("contents=%q err=%v", data, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("temporary files leaked: %v %v", entries, err)
			}
		})
	}
}

func TestShareUploadSeparateAuthentication(t *testing.T) {
	reader, err := loadShareBasicAuth("reader", "read-password", "")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := loadShareBasicAuth("writer", "write-password", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, separate := range []bool{false, true} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut} {
			for _, role := range []string{"anonymous", "reader", "writer"} {
				t.Run(fmt.Sprintf("separate=%v/%s/%s", separate, method, role), func(t *testing.T) {
					dir := t.TempDir()
					path := filepath.Join(dir, "file")
					if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
						t.Fatal(err)
					}
					options := shareUploadOptions{enabled: true, overwrite: true, maxBytes: 8}
					if separate {
						options.auth = writer
					}
					h, err := newShareHandler([]string{"file=" + path}, false, options, reader)
					if err != nil {
						t.Fatal(err)
					}
					r := httptest.NewRequest(method, "/file", strings.NewReader("new"))
					if role == "reader" {
						r.SetBasicAuth("reader", "read-password")
					}
					if role == "writer" {
						r.SetBasicAuth("writer", "write-password")
					}
					allowed := role == "reader"
					if separate && method == http.MethodPut {
						allowed = role == "writer"
					}
					want := 401
					if allowed {
						want = 200
						if method == http.MethodPut {
							want = 204
						}
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					if w.Code != want {
						t.Fatalf("status=%d want=%d", w.Code, want)
					}
					data, err := os.ReadFile(path)
					contents := "old"
					if allowed && method == http.MethodPut {
						contents = "new"
					}
					if err != nil || string(data) != contents {
						t.Fatalf("contents=%q err=%v", data, err)
					}
				})
			}
		}
	}
}

func TestShareUploadCreateWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	// Separate handlers model independent sharing processes: publication must
	// refuse replacing a name even without a shared commit mutex.
	handlers := make([]http.Handler, 2)
	for i := range handlers {
		var err error
		handlers[i], err = newShareHandler([]string{"dir=" + dir}, false, shareUploadOptions{enabled: true, maxBytes: 4}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for i, h := range handlers {
		wg.Add(1)
		go func(i int, h http.Handler) {
			defer wg.Done()
			body := []string{"one", "two"}[i]
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/dir/new", strings.NewReader(body)))
			statuses <- w.Code
		}(i, h)
	}
	wg.Wait()
	a, b := <-statuses, <-statuses
	if !(a == 201 && b == 409 || a == 409 && b == 201) {
		t.Fatalf("statuses=%d,%d", a, b)
	}
	data, err := os.ReadFile(filepath.Join(dir, "new"))
	if err != nil || (string(data) != "one" && string(data) != "two") {
		t.Fatalf("contents=%q err=%v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
}

func TestShareUpload(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared")
	if err := os.MkdirAll(filepath.Join(shared, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "original.txt")
	if err := os.WriteFile(file, []byte("original"), 0640); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(shared, "same-inode.txt")
	linkErr := os.Link(file, alias)
	handler, err := newShareHandler([]string{"file=" + file, "dir=" + shared}, true, shareUploadOptions{enabled: true, overwrite: true, maxBytes: defaultShareUploadLimit}, nil)
	if err != nil {
		t.Fatal(err)
	}
	upload := func(path, contents string, length int64, contentRange string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(contents))
		if length >= 0 {
			r.ContentLength = length
		}
		if contentRange != "" {
			r.Header.Set("Content-Range", contentRange)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/file/other.txt", http.StatusNotFound},
		{"/dir", http.StatusBadRequest},
		{"/dir/nested/other.txt", http.StatusBadRequest},
		{"/dir/%2e%2e%2foriginal.txt", http.StatusBadRequest},
		{"/dir/other%5cfile.txt", http.StatusBadRequest},
		{"/dir/original.txt:stream", http.StatusBadRequest},
		{"/dir/nested", http.StatusConflict},
		{"/dir/" + shareUploadTempPrefix + "test", http.StatusBadRequest},
	} {
		if got := upload(tc.path, "denied", -1, ""); got != tc.want {
			t.Errorf("PUT %s: got %d, want %d", tc.path, got, tc.want)
		}
	}
	if err := os.Symlink(file, filepath.Join(shared, "link.txt")); err == nil {
		if got := upload("/dir/link.txt", "denied", -1, ""); got != http.StatusConflict {
			t.Errorf("PUT to a symlink returned %d", got)
		}
	}
	if got := upload("/file", "truncated", 100, ""); got != http.StatusBadRequest {
		t.Errorf("PUT with an incomplete body returned %d", got)
	}
	if got := upload("/file", "partial", -1, "bytes 0-6/10"); got != http.StatusBadRequest {
		t.Errorf("PUT with Content-Range returned %d", got)
	}
	assertContents := func(name, want string) {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil || string(data) != want {
			t.Fatalf("%s contains %q, want %q, error %v", name, data, want, err)
		}
	}
	assertContents(file, "original")
	if linkErr == nil {
		if got := upload("/dir/same-inode.txt", "inside", -1, ""); got != http.StatusNoContent {
			t.Fatalf("PUT to a hard-linked name returned %d", got)
		}
		assertContents(file, "original")
		assertContents(alias, "inside")
	}
	if got := upload("/file", "", -1, ""); got != http.StatusNoContent {
		t.Fatalf("PUT of an empty file returned %d", got)
	}
	assertContents(file, "")
	if got := upload("/dir/upload.txt", "first", -1, ""); got != http.StatusCreated {
		t.Fatalf("new directory upload returned %d", got)
	}
	if got := upload("/dir/upload.txt", "second", -1, ""); got != http.StatusNoContent {
		t.Fatalf("directory overwrite returned %d", got)
	}
	assertContents(filepath.Join(shared, "upload.txt"), "second")
	for _, path := range []string{dir, shared} {
		if files, err := filepath.Glob(filepath.Join(path, shareUploadTempPrefix+"*")); err != nil || len(files) != 0 {
			t.Errorf("temporary upload files in %s: %v, %v", path, files, err)
		}
	}
}

func TestShareUploadTimeoutCLIValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--share-upload-timeout=1m"},
		{"--share-upload", "--share-upload-timeout=0"},
		{"--share-upload", "--share-upload-timeout=-1s"},
	} {
		if code := runAgentCommand(args, io.Discard, io.Discard); code != 2 {
			t.Fatalf("args=%v exit=%d", args, code)
		}
	}
}

func TestShareUploadUsesIndependentDeadline(t *testing.T) {
	saved := *readBodyTimeout
	*readBodyTimeout = time.Nanosecond
	defer func() { *readBodyTimeout = saved }()
	dir := t.TempDir()
	h, err := newShareHandler([]string{"files=" + dir}, false, shareUploadOptions{enabled: true, maxBytes: 1000, readTimeout: 25 * time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status := slowRequest(t, h, "PUT", "/files/test.bin"); status != 408 {
		t.Fatalf("status=%d", status)
	}
	if _, err := os.Stat(filepath.Join(dir, "test.bin")); !os.IsNotExist(err) {
		t.Fatal("partial upload published")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary upload leaked", err)
	}
}

func TestShareUploadLongerThanOrdinaryDeadline(t *testing.T) {
	saved := *readBodyTimeout
	*readBodyTimeout = time.Nanosecond
	defer func() { *readBodyTimeout = saved }()
	dir := t.TempDir()
	handler, err := newShareHandler([]string{"files=" + dir}, false, shareUploadOptions{enabled: true, maxBytes: 1000, readTimeout: 2 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() { time.Sleep(25 * time.Millisecond); _, _ = writer.Write([]byte("complete")); _ = writer.Close() }()
	req, err := http.NewRequest(http.MethodPut, server.URL+"/files/test.bin", reader)
	if err != nil {
		t.Fatal(err)
	}
	response, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 201 {
		t.Fatalf("status=%d", response.StatusCode)
	}
	data, err := os.ReadFile(filepath.Join(dir, "test.bin"))
	if err != nil || string(data) != "complete" {
		t.Fatal("upload incomplete", err)
	}
}
