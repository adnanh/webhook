package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLogFileWriterReopen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow renaming an open log file")
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "webhook.log")
	rotatedPath := filepath.Join(dir, "webhook.log.1")

	w, err := newLogFileWriter(logPath)
	if err != nil {
		t.Fatalf("newLogFileWriter failed: %v", err)
	}
	defer w.Close()

	if _, err := w.Write([]byte("before rotation\n")); err != nil {
		t.Fatalf("Write before rotation failed: %v", err)
	}

	if err := os.Rename(logPath, rotatedPath); err != nil {
		t.Fatalf("Rename failed: %v", err)
	}

	if err := w.Reopen(); err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}

	if _, err := w.Write([]byte("after rotation\n")); err != nil {
		t.Fatalf("Write after rotation failed: %v", err)
	}

	rotatedData, err := os.ReadFile(rotatedPath)
	if err != nil {
		t.Fatalf("ReadFile rotated failed: %v", err)
	}
	if strings.TrimSpace(string(rotatedData)) != "before rotation" {
		t.Fatalf("unexpected rotated log content: %q", string(rotatedData))
	}

	newData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile reopened failed: %v", err)
	}
	if strings.TrimSpace(string(newData)) != "after rotation" {
		t.Fatalf("unexpected reopened log content: %q", string(newData))
	}
}

func TestLogFileWriterReopenErrorKeepsExistingFile(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "logs")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("Mkdir failed: %v", err)
	}
	logPath := filepath.Join(subDir, "webhook.log")

	w, err := newLogFileWriter(logPath)
	if err != nil {
		t.Fatalf("newLogFileWriter failed: %v", err)
	}
	defer w.Close()

	// Point path to a missing directory so Reopen fails.
	w.path = filepath.Join(dir, "missing", "webhook.log")
	if err := w.Reopen(); err == nil {
		t.Fatal("expected Reopen to fail for missing directory")
	}

	// Existing file descriptor must remain usable.
	if _, err := w.Write([]byte("still writing\n")); err != nil {
		t.Fatalf("Write after failed Reopen failed: %v", err)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if strings.TrimSpace(string(data)) != "still writing" {
		t.Fatalf("unexpected log content: %q", string(data))
	}
}
