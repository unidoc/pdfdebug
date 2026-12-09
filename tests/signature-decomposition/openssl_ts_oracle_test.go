package signature_decomposition_test

// OpenSSL as an oracle for the TSTInfo facts of a document timestamp: the
// token exported with --export-cms is printed by `openssl ts -reply
// -token_in -token_out -text` and compared with the JSON timestamp object.

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	opensslHashRE = regexp.MustCompile(`(?m)^Hash Algorithm:\s*(\S+)`)
	opensslTimeRE = regexp.MustCompile(`(?m)^Time stamp:\s*(.+?)\s*$`)
	opensslTSARE  = regexp.MustCompile(`(?m)^TSA:\s*(.+?)\s*$`)
	cnRE          = regexp.MustCompile(`CN=([^,/]+)`)
)

func TestSignatures_TimestampAgreesWithOpenSSL(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not on PATH; the TSTInfo oracle comparison needs openssl")
	}
	sources := map[string]func(t *testing.T) string{
		"committed fixture": func(t *testing.T) string { return committedFixture(t, "signed-doc-timestamp.pdf") },
		"in-test token": func(t *testing.T) string {
			return writeTempPDF(t, "ts.pdf", docTimestampPDF(t, tstOpt{bigSerial: true}))
		},
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			pdf := src(t)
			tok := filepath.Join(t.TempDir(), "tok.der")
			if _, stderr, ec := runCLI(t, buildCLI(t), "dump", "signatures", "--export-cms", tok, pdf); ec != 0 {
				t.Fatalf("--export-cms exit %d: %s", ec, stderr)
			}
			out, err := exec.Command(openssl, "ts", "-reply", "-token_in", "-in", tok, "-token_out", "-text").CombinedOutput()
			if err != nil {
				t.Fatalf("openssl ts failed: %v\n%s", err, out)
			}
			text := string(out)

			ts := getMap(oneEntry(t, dumpJSON(t, pdf)), "timestamp")
			if ts == nil {
				t.Fatalf("no timestamp object in the JSON; openssl reads:\n%s", text)
			}

			m := opensslHashRE.FindStringSubmatch(text)
			if m == nil {
				t.Fatalf("no Hash Algorithm line from openssl:\n%s", text)
			}
			ours := strings.ToLower(strings.ReplaceAll(getStr(ts, "messageImprintAlgorithm"), "-", ""))
			if ours != strings.ToLower(m[1]) {
				t.Errorf("messageImprintAlgorithm %q, openssl %q", getStr(ts, "messageImprintAlgorithm"), m[1])
			}

			m = opensslTimeRE.FindStringSubmatch(text)
			if m == nil {
				t.Fatalf("no Time stamp line from openssl:\n%s", text)
			}
			theirs, err := time.Parse("Jan _2 15:04:05.999999999 2006 MST", m[1])
			if err != nil {
				t.Fatalf("parse openssl time %q: %v", m[1], err)
			}
			mine, err := time.Parse(time.RFC3339Nano, getStr(ts, "genTime"))
			if err != nil {
				t.Fatalf("parse genTime %q: %v", getStr(ts, "genTime"), err)
			}
			if !mine.Equal(theirs) {
				t.Errorf("genTime %s, openssl %s", mine, theirs)
			}

			m = opensslTSARE.FindStringSubmatch(text)
			if m == nil || !strings.HasPrefix(m[1], "DirName:") {
				t.Fatalf("no TSA DirName line from openssl:\n%s", text)
			}
			theirCN, myCN := cnRE.FindStringSubmatch(m[1]), cnRE.FindStringSubmatch(getStr(ts, "tsa"))
			if theirCN == nil || myCN == nil || theirCN[1] != myCN[1] {
				t.Errorf("tsa %q, openssl %q", getStr(ts, "tsa"), m[1])
			}
		})
	}
}
