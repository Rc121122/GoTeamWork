package model

import (
	"strings"
	"testing"
)

func TestSanitizePlainTextTrimsAndStrips(t *testing.T) {
	input := "  hello\r\nworld\u202e  "
	expected := "hello\nworld"
	if got := sanitizePlainText(input, 0); got != expected {
		t.Fatalf("expected sanitized %q, got %q", expected, got)
	}
}

func TestSanitizePlainTextMaxLen(t *testing.T) {
	input := strings.Repeat("a", maxUserNameLen+10)
	if got := sanitizePlainText(input, maxUserNameLen); len([]rune(got)) != maxUserNameLen {
		t.Fatalf("expected sanitized length %d, got %d", maxUserNameLen, len([]rune(got)))
	}
}

func TestSanitizeClipboardTextKeepsIndentation(t *testing.T) {
	input := "\tclipboard\rtext\u202e"
	expected := "\tclipboard\ntext"
	if got := sanitizeClipboardText(input); got != expected {
		t.Fatalf("expected sanitized clipboard %q, got %q", expected, got)
	}
}

func TestSanitizeClipboardTextRejectsBlank(t *testing.T) {
	if got := sanitizeClipboardText(" \n\t "); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestCleanFileName(t *testing.T) {
	cases := map[string]string{
		"report.pdf":          "report.pdf",
		"../../etc/passwd":    "passwd",
		"C:\\Users\\x\\a.txt": "a.txt",
		"..":                  "file",
		"":                    "file",
		"a\u202eb.txt":        "ab.txt",
		"what?.txt":           "what_.txt",
	}
	for in, want := range cases {
		if got := CleanFileName(in); got != want {
			t.Errorf("CleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
