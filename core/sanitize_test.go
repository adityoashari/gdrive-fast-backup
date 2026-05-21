package core_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"gdrive-fast-backup/core"
)

func TestSanitizeName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		// Normal names — unchanged
		{"plain name", "vacation.jpg", "vacation.jpg"},
		{"spaces in name", "my file.pdf", "my file.pdf"},
		{"unicode", "日本語ファイル.txt", "日本語ファイル.txt"},

		// Forbidden characters — all platforms
		{"forward slash", "reports/2024.pdf", "reports_2024.pdf"},
		{"null byte", "file\x00name", "file_name"},

		// Forbidden on macOS + Windows
		{"colon", "report: final.docx", "report_ final.docx"},

		// Forbidden on Windows
		{"backslash", "path\\file.txt", "path_file.txt"},
		{"asterisk", "file*.txt", "file_.txt"},
		{"question mark", "what?.txt", "what_.txt"},
		{"double quote", `"quoted".txt`, `_quoted_.txt`},
		{"less than", "<output>.txt", "_output_.txt"},
		{"greater than", "result>.txt", "result_.txt"},
		{"pipe", "a|b.txt", "a_b.txt"},
		{"multiple forbidden", `fi/le\:*.txt`, "fi_le___.txt"},

		// Trailing dots and spaces
		{"trailing dot", "file.", "file"},
		{"trailing dots", "file...", "file"},
		{"trailing space", "file ", "file"},
		{"leading space", " file", "file"},
		{"leading and trailing", " file ", "file"},

		// Windows reserved base names
		{"NUL", "NUL", "NUL_"},
		{"NUL with extension", "NUL.txt", "NUL.txt_"},
		{"nul lowercase", "nul", "nul_"},
		{"CON", "CON", "CON_"},
		{"COM1", "COM1", "COM1_"},
		{"LPT9", "LPT9", "LPT9_"},
		{"COM1 with ext", "COM1.log", "COM1.log_"},
		{"non-reserved similar", "NULL.txt", "NULL.txt"}, // NULL is not reserved

		// Empty / degenerate input
		{"empty string", "", "_"},
		{"only forbidden chars", "///", "___"},
		{"only dots", "...", "_"},
		{"only spaces", "   ", "_"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, core.SanitizeName(tc.input))
		})
	}
}
