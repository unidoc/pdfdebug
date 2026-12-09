package signature_decomposition_test

// Runs the internal/pdfcore unit tests and fuzz seed corpora for the
// /Contents length, PKCS#1 DigestInfo and TSTInfo readers, so their result
// shows up in this suite.

import (
	"os/exec"
	"strings"
	"testing"
)

var readerUnitTests = []string{
	"TestDeclaredElementLength",
	"TestDeclaredElementLength_FourOctetMaxDoesNotOverflow",
	"TestDeclaredElementLength_MatchesDERFixtures",
	"TestParsePKCS1DigestInfo",
	"TestParseTSTInfo",
	"TestParseTSTInfo_RejectsMalformed",
	"FuzzDeclaredElementLength",
	"FuzzParsePKCS1DigestInfo",
	"FuzzParseTSTInfo",
}

func TestPdfcoreSignatureByteReaders(t *testing.T) {
	run := "^(" + strings.Join(readerUnitTests, "|") + ")$"
	cmd := exec.Command("go", "test", "-count=1", "-v", "-run", run, "./internal/pdfcore/")
	cmd.Dir = projectRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test ./internal/pdfcore/ failed: %v\n%s", err, out)
	}
	for _, name := range readerUnitTests {
		if !strings.Contains(string(out), "--- PASS: "+name+" ") {
			t.Errorf("%s did not pass:\n%s", name, out)
		}
	}
}
