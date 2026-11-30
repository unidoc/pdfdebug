package main

import (
	"os"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// afterCLIOpen, when set, runs right after openForCLI succeeds in the dump
// bytes and dump signatures commands. Nil in production; tests use it to
// change the file between the parse and the view read.
var afterCLIOpen func(path string)

// openForCLI creates an Inspector, opens the file under the "cli" tab with
// the run's --password, and emits the non-fatal structural warning. On failure
// it classifies the error via handleOpenError, or reports the password prompt
// failure, and returns a non-zero exit code; the inspector is nil in that
// case. On success it returns the live inspector (the caller owns Close)
// alongside the document info and a zero exit code.
func openForCLI(filePath string) (ins *pdfcore.Inspector, info *pdfcore.DocumentInfo, exitCode int) {
	ins = pdfcore.NewInspector()

	info, code, err := openWithRunPassword(ins, "cli", filePath, false)
	if code != 0 {
		return nil, nil, code
	}
	if err != nil {
		return nil, nil, handleOpenError(err, "")
	}

	// Non-fatal warning for structurally damaged but parseable PDFs.
	if info.Error != "" {
		writeJSONWarning(os.Stderr, info.Error)
	}

	return ins, info, 0
}
