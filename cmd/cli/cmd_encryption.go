package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// runEncryptionDump parses flags and dispatches the encryption summary
// command, printing the /Encrypt dictionary, the decoded permissions and the
// role the open authenticated as.
func runEncryptionDump(args []string) int {
	filePath, f, ok := parseDocViewFlags("encryption", args)
	if !ok {
		return 1
	}
	return execEncryptionDump(filePath, f.json, f.pretty)
}

// execEncryptionDump opens the PDF and writes its encryption summary as
// aligned plain-text rows (default) or the EncryptionSummary JSON.
func execEncryptionDump(filePath string, jsonOut, pretty bool) (exitCode int) {
	defer func() {
		if r := recover(); r != nil {
			writeJSONError(os.Stderr, fmt.Sprintf("internal error: %v", r))
			exitCode = 2
		}
	}()

	ins, _, code := openForCLI(filePath)
	if code != 0 {
		return code
	}
	defer func() { _ = ins.Close("cli") }()

	s, err := ins.GetEncryptionSummary("cli")
	if errors.Is(err, pdfcore.ErrUnsupportedEncryption) {
		return handleOpenError(err, filePath)
	}
	if err != nil {
		writeJSONError(os.Stderr, err.Error())
		return 2
	}

	if jsonOut {
		err = emit(os.Stdout, s, pretty)
	} else {
		err = printEncryptionPlain(os.Stdout, s)
	}
	if err != nil {
		writeJSONError(os.Stderr, fmt.Sprintf("failed to write output: %v", err))
		return 2
	}
	return 0
}

// printEncryptionPlain renders an EncryptionSummary as aligned "Key: value"
// rows, leaving out rows for absent entries. An unencrypted file is the
// single line "not encrypted". NON-CONTRACTUAL; use --json to parse.
func printEncryptionPlain(out io.Writer, s *pdfcore.EncryptionSummary) error {
	if !s.Encrypted {
		_, err := io.WriteString(out, "not encrypted\n")
		return err
	}
	var w kvWriter
	w.Add("Encrypted", "yes")
	w.Add("Object", s.Object)
	w.Add("Filter", asciiSafe(s.Filter))
	if s.SubFilter != "" {
		w.Add("SubFilter", asciiSafe(s.SubFilter))
	}
	w.Addf("V", "%d", s.V)
	w.Addf("R", "%d", s.R)
	if s.Length != nil {
		w.Addf("Length", "%d", *s.Length)
	}
	if len(s.CryptFilters) > 0 {
		w.Heading("Crypt filters:")
		for _, cf := range s.CryptFilters {
			w.Add("  "+asciiSafe(cf.Name), cryptFilterText(cf))
		}
	}
	for _, row := range [][2]string{{"StmF", s.StmF}, {"StrF", s.StrF}, {"EFF", s.EFF}} {
		if row[1] != "" {
			w.Add(row[0], asciiSafe(row[1]))
		}
	}
	w.Add("Stream method", asciiSafe(s.StreamMethod))
	w.Add("String method", asciiSafe(s.StringMethod))
	w.Add("File method", asciiSafe(s.FileMethod))
	if s.EncryptMetadata != nil {
		w.Addf("EncryptMetadata", "%t", *s.EncryptMetadata)
	}
	if s.P != nil && s.Permissions != nil {
		w.Addf("P", "%d (0x%08X)", *s.P, uint32(*s.P))
		w.Heading("Permissions:")
		for _, row := range permissionRows(*s.Permissions, s.R) {
			w.Add("  "+row.label, allowedText(row.allowed))
		}
	}
	role := s.AuthenticatedAs + " password"
	if s.EmptyPassword != nil && *s.EmptyPassword {
		role += " (empty)"
	}
	w.Add("Authenticated as", role)
	if s.Warning != "" {
		w.Add("Warning", asciiSafe(s.Warning))
	}
	return w.Render(out)
}

// cryptFilterText renders the entries of one crypt filter that are present.
func cryptFilterText(cf pdfcore.CryptFilter) string {
	var parts []string
	if cf.CFM != "" {
		parts = append(parts, "CFM "+asciiSafe(cf.CFM))
	}
	if cf.AuthEvent != "" {
		parts = append(parts, "AuthEvent "+asciiSafe(cf.AuthEvent))
	}
	if cf.Length != nil {
		parts = append(parts, fmt.Sprintf("Length %d", *cf.Length))
	}
	if len(parts) == 0 {
		return "(empty)"
	}
	return strings.Join(parts, ", ")
}

// permissionRow is one plain-text permission row: its label with the bits it
// reads, and whether it is allowed.
type permissionRow struct {
	label   string
	allowed bool
}

// permissionRows returns the eight permission rows labelled with the bits
// revision r reads them from.
func permissionRows(p pdfcore.Permissions, r int) []permissionRow {
	fill, access, assemble, hq := "bit 9", "bit 10", "bit 11", "bits 3, 12"
	if r == 2 {
		fill, access, assemble, hq = "bit 6", "bit 5", "bit 4", "bit 3"
	}
	return []permissionRow{
		{"print (bit 3)", p.Print},
		{"modify (bit 4)", p.Modify},
		{"copy (bit 5)", p.Copy},
		{"annotate (bit 6)", p.Annotate},
		{"fill forms (" + fill + ")", p.FillForms},
		{"extract for accessibility (" + access + ")", p.ExtractForAccessibility},
		{"assemble (" + assemble + ")", p.Assemble},
		{"high-quality print (" + hq + ")", p.PrintHighQuality},
	}
}

// allowedText renders a permission as "allowed" or "denied".
func allowedText(allowed bool) string {
	if allowed {
		return "allowed"
	}
	return "denied"
}
