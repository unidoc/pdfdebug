package dump_encryption_test

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// qpdfReport is what `qpdf --show-encryption` prints that the summary can be
// compared with.
type qpdfReport struct {
	r, p    int
	owner   bool
	perms   map[string]bool
	methods map[string]string // stream, string, file; V4+ only
}

// parseQPDF reads the R, P, supplied-password, permission and method lines.
func parseQPDF(t *testing.T, out string) qpdfReport {
	t.Helper()
	rep := qpdfReport{perms: map[string]bool{}, methods: map[string]string{}}
	var haveR, haveP bool
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "R = "):
			n, err := strconv.Atoi(strings.TrimPrefix(line, "R = "))
			if err != nil {
				t.Fatalf("qpdf R line %q: %v", line, err)
			}
			rep.r, haveR = n, true
		case strings.HasPrefix(line, "P = "):
			n, err := strconv.Atoi(strings.TrimPrefix(line, "P = "))
			if err != nil {
				t.Fatalf("qpdf P line %q: %v", line, err)
			}
			rep.p, haveP = n, true
		case line == "Supplied password is owner password":
			rep.owner = true
		case strings.HasSuffix(line, " encryption method: RC4"), strings.HasSuffix(line, " encryption method: AESv2"),
			strings.HasSuffix(line, " encryption method: AESv3"), strings.HasSuffix(line, " encryption method: none"):
			kind, method, _ := strings.Cut(line, " encryption method: ")
			rep.methods[kind] = method
		case strings.HasSuffix(line, ": allowed"):
			rep.perms[strings.TrimSuffix(line, ": allowed")] = true
		case strings.HasSuffix(line, ": not allowed"):
			rep.perms[strings.TrimSuffix(line, ": not allowed")] = false
		}
	}
	if !haveR || !haveP {
		t.Fatalf("qpdf output has no R or P line:\n%s", out)
	}
	return rep
}

// qpdfMethod maps qpdf's method names to the summary's.
var qpdfMethod = map[string]string{"RC4": "RC4", "AESv2": "AESV2", "AESv3": "AESV3", "none": "None"}

// The summary agrees with qpdf on R, P, the eight mapped permission lines,
// the V4+ methods and whether the password was the owner password, for every
// fixture opened with the same password in both tools.
func TestDumpEncryptionAgreesWithQPDF(t *testing.T) {
	qpdf, err := exec.LookPath("qpdf")
	if err != nil {
		t.Skip("qpdf is not on PATH; install qpdf to run the --show-encryption oracle comparison")
	}
	type run struct {
		f  fixture
		pw string
	}
	var runs []run
	for _, f := range fixtures() {
		runs = append(runs, run{f, f.password})
		if f.ownerOpens {
			runs = append(runs, run{f, "ownerpw"})
		}
	}
	for _, rn := range runs {
		label := "no password"
		if rn.pw != "" {
			label = rn.pw
		}
		t.Run(filepath.Base(rn.f.path)+"/"+label, func(t *testing.T) {
			cmd := exec.Command(qpdf, "--show-encryption", "--password="+rn.pw, rn.f.path)
			cmd.Dir = projectRoot(t)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("qpdf --show-encryption: %v\n%s", err, out)
			}
			q := parseQPDF(t, string(out))
			s, _ := dumpJSON(t, rn.f.path, rn.pw)

			if s.R != q.r {
				t.Errorf("r = %d, qpdf R = %d", s.R, q.r)
			}
			if s.P == nil || int(*s.P) != q.p {
				t.Errorf("p = %v, qpdf P = %d", s.P, q.p)
			}
			if s.Permissions == nil {
				t.Fatal("no permissions in the summary")
			}
			ours := map[string]bool{
				"print low resolution":      s.Permissions.Print,
				"print high resolution":     s.Permissions.PrintHighQuality,
				"modify other":              s.Permissions.Modify,
				"extract for any purpose":   s.Permissions.Copy,
				"modify annotations":        s.Permissions.Annotate,
				"modify forms":              s.Permissions.FillForms,
				"extract for accessibility": s.Permissions.ExtractForAccessibility,
				"modify document assembly":  s.Permissions.Assemble,
			}
			for line, v := range ours {
				qv, ok := q.perms[line]
				if !ok {
					t.Errorf("qpdf printed no %q line", line)
					continue
				}
				if v != qv {
					t.Errorf("%q: summary %v, qpdf %v", line, v, qv)
				}
			}
			if s.V >= 4 {
				for kind, got := range map[string]string{"stream": s.StreamMethod, "string": s.StringMethod, "file": s.FileMethod} {
					qm, ok := q.methods[kind]
					if !ok {
						t.Errorf("qpdf printed no %s method on a V%d file", kind, s.V)
						continue
					}
					if qpdfMethod[qm] != got {
						t.Errorf("%s method: summary %q, qpdf %q", kind, got, qm)
					}
				}
			}
			if (s.AuthenticatedAs == "owner") != q.owner {
				t.Errorf("authenticatedAs = %q, qpdf owner password line present = %v", s.AuthenticatedAs, q.owner)
			}
		})
	}
}
