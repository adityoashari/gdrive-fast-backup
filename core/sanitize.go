package core

import (
	"strings"
)

// windowsReservedNames lists base names that are reserved on Windows regardless
// of extension (e.g. "NUL", "NUL.txt", "COM1.log" are all reserved).
var windowsReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM0": {}, "COM1": {}, "COM2": {}, "COM3": {}, "COM4": {},
	"COM5": {}, "COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT0": {}, "LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {},
	"LPT5": {}, "LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// forbiddenChars is the union of characters forbidden across macOS, Linux, and Windows.
// Applying Windows rules universally ensures names are valid on all three platforms.
const forbiddenChars = "/\\:*?\"<>|\x00"

// SanitizeName makes a Google Drive name safe to use as a local filesystem component
// on macOS, Linux, and Windows.
//
// Rules applied (Windows superset, safe on all platforms):
//  1. Replace any character in /\:*?"<>| and NUL with _
//  2. Trim leading and trailing spaces
//  3. Trim trailing dots (Windows silently strips them, causing path mismatches)
//  4. If the base name (without extension) matches a Windows reserved name,
//     append _ to the full name to avoid collisions
//  5. If the result is empty after all transformations, return _
func SanitizeName(s string) string {
	// 1. Replace forbidden characters.
	b := strings.Map(func(r rune) rune {
		if strings.ContainsRune(forbiddenChars, r) {
			return '_'
		}
		return r
	}, s)

	// 2. Trim leading/trailing spaces.
	b = strings.TrimSpace(b)

	// 3. Trim trailing dots.
	b = strings.TrimRight(b, ".")

	// 4. Empty guard — must come before reserved-name check.
	if b == "" {
		return "_"
	}

	// 5. Check Windows reserved base name (case-insensitive, strip extension first).
	dot := strings.LastIndex(b, ".")
	var baseName string
	if dot >= 0 {
		baseName = b[:dot]
	} else {
		baseName = b
	}
	if _, reserved := windowsReservedNames[strings.ToUpper(baseName)]; reserved {
		b += "_"
	}

	return b
}
