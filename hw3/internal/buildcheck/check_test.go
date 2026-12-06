package buildcheck

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

const validMain = "package main\nfunc main() {}\n"

func TestCheckGoSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, filename, source, failedCheck string
	}{
		{"valid", "main.go", validMain, ""},
		{"uppercase extension", "MAIN.GO", validMain, ""},
		{"empty", "main.go", "", "artifact"},
		{"unsupported", "README.md", "# Homework", "format"},
		{"syntax error", "main.go", "package main\nfunc main(", "go_source"},
		{"library", "main.go", "package library\nfunc main() {}", "entrypoint"},
		{"method", "main.go", "package main\ntype M int; func (M) main() {}", "entrypoint"},
		{"parameters", "main.go", "package main\nfunc main(n int) {}", "entrypoint"},
		{"results", "main.go", "package main\nfunc main() bool { return true }", "entrypoint"},
		{"generic", "main.go", "package main\nfunc main[T any]() {}", "entrypoint"},
		{"large", "main.go", strings.Repeat(" ", maxSourceBytes+1), "go_source"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assertCheck(t, test.filename, []byte(test.source), test.failedCheck)
		})
	}
}

func TestCheckZipProject(t *testing.T) {
	t.Parallel()
	const goMod = "module example.com/homework\n\ngo 1.26\n"
	tests := []struct {
		name, failedCheck string
		entries           []zipEntry
	}{
		{"nested module and cmd", "", []zipEntry{{"project/go.mod", goMod, 0}, {"project/cmd/app/main.go", validMain, 0}}},
		{"readme only", "go_module", []zipEntry{{"README.md", "# Homework", 0}}},
		{"empty module declaration", "go_module", []zipEntry{{"go.mod", "module // missing", 0}}},
		{"no source in module", "go_source", []zipEntry{{"proj/go.mod", goMod, 0}, {"main.go", validMain, 0}}},
		{"ignored source", "go_source", []zipEntry{{"go.mod", goMod, 0}, {"vendor/main.go", validMain, 0}, {"main_test.go", validMain, 0}}},
		{"bad source in module", "go_source", []zipEntry{{"go.mod", goMod, 0}, {"main.go", validMain, 0}, {"other.go", "package main\nfunc bad(", 0}}},
		{"no main", "entrypoint", []zipEntry{{"go.mod", goMod, 0}, {"lib.go", "package lib", 0}}},
		{"duplicate", "zip", []zipEntry{{"main.go", validMain, 0}, {"main.go", validMain, 0}}},
		{"traversal", "zip", []zipEntry{{"../main.go", validMain, 0}}},
		{"windows path separator", "zip", []zipEntry{{"folder\\main.go", validMain, 0}}},
		{"symlink", "zip", []zipEntry{{"source", "main.go", fs.ModeSymlink | 0o777}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assertCheck(t, "project.zip", makeZip(t, test.entries), test.failedCheck)
		})
	}
	t.Run("invalid archive", func(t *testing.T) {
		t.Parallel()
		assertCheck(t, "project.zip", []byte("not a ZIP archive"), "zip")
	})
}

func TestCheckZipLimits(t *testing.T) {
	t.Parallel()
	t.Run("entry count", func(t *testing.T) {
		t.Parallel()
		entries := make([]zipEntry, maxEntries+1)
		for i := range entries {
			entries[i].name = fmt.Sprintf("file-%d.txt", i)
		}
		assertCheck(t, "many.zip", makeZip(t, entries), "zip")
	})
	t.Run("expanded size", func(t *testing.T) {
		t.Parallel()
		var output bytes.Buffer
		writer := zip.NewWriter(&output)
		_, err := writer.CreateRaw(&zip.FileHeader{Name: "large.bin", UncompressedSize64: maxExpanded + 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		assertCheck(t, "large.zip", output.Bytes(), "zip")
	})
}

type zipEntry struct {
	name, content string
	mode          fs.FileMode
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		header.SetMode(entry.mode | 0o644)
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(file, entry.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func assertCheck(t *testing.T, filename string, payload []byte, failedCheck string) {
	t.Helper()
	checks := Check(filename, payload)
	if len(checks) == 0 {
		t.Fatal("no checks were recorded")
	}
	var failed string
	for _, check := range checks {
		if check.Detail == "" {
			t.Fatalf("missing check detail: %+v", check)
		}
		if !check.Passed {
			if failed != "" {
				t.Fatalf("more than one failed step: %+v", checks)
			}
			failed = check.Name
		}
	}
	if failed != failedCheck {
		t.Fatalf("expected failed check %q, got %+v", failedCheck, checks)
	}
}
