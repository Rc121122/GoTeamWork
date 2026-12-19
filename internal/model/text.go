package model

import (
	"strings"
	"unicode"
)

const (
	maxUserNameLen      = 32
	maxRoomNameLen      = 64
	maxChatMessageLen   = 2000
	maxClipboardTextLen = 200_000
	maxInviteMessageLen = 280
)

// sanitizePlainText trims whitespace, normalizes CRLF -> LF, strips control/format/private/non-character runes,
// and enforces a maximum rune length so hostile payloads cannot overflow downstream buffers.
func sanitizePlainText(input string, maxLen int) string {
	// Normalize CRLF and stray CR to LF
	s := strings.ReplaceAll(input, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	// Trim surrounding whitespace
	s = strings.TrimSpace(s)
	return stripUnsafeRunes(s, maxLen)
}

// stripUnsafeRunes normalizes line endings, removes control, format,
// private-use and non-character runes, and caps the rune count.
func stripUnsafeRunes(s string, maxLen int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	cleaned := strings.Map(func(r rune) rune {
		// Remove Cc (control) except LF and TAB
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		// Remove format characters (zero-width, bidi overrides, etc.)
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		// Remove surrogate, private-use
		if unicode.Is(unicode.Cs, r) || unicode.Is(unicode.Co, r) {
			return -1
		}
		// Remove Unicode non-characters U+FDD0..U+FDEF and code points ending with FFFE/FFFF
		if r >= 0xFDD0 && r <= 0xFDEF {
			return -1
		}
		if r&0xFFFE == 0xFFFE {
			return -1
		}
		return r
	}, s)

	// Enforce maxLen on rune count (consider grapheme-cluster-based truncation if needed)
	if maxLen > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxLen {
			cleaned = string(runes[:maxLen])
		}
	}

	return cleaned
}

// CleanUserName returns a display name safe to store and show.
func CleanUserName(name string) string { return sanitizePlainText(name, maxUserNameLen) }

// CleanRoomName returns a room name safe to store and show.
func CleanRoomName(name string) string { return sanitizePlainText(name, maxRoomNameLen) }

// CleanShortText cleans short free text such as invite messages and errors.
func CleanShortText(msg string) string { return sanitizePlainText(msg, maxInviteMessageLen) }

func sanitizeChatMessage(msg string) string {
	return sanitizePlainText(msg, maxChatMessageLen)
}

// sanitizeClipboardText keeps leading and trailing whitespace, because shared
// text is often code where indentation matters, and allows much longer text
// than chat.
func sanitizeClipboardText(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return stripUnsafeRunes(text, maxClipboardTextLen)
}

// CleanFileName reduces a name to a safe base name: no directories, no
// control characters, never "." or "..". Names come from other machines and
// end up on disk, so this is a security boundary.
func CleanFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = sanitizePlainText(name, 255)
	name = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" {
		return "file"
	}
	return name
}
