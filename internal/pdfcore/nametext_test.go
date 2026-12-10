package pdfcore

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// decodeNameText reads nameText output back: '#' followed by two hex digits
// is the one byte they name, any other '#' is a literal '#', every other
// byte is itself.
func decodeNameText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) && nameTestIsHex(s[i+1]) && nameTestIsHex(s[i+2]) {
			b.WriteByte(nameTestHexValue(s[i+1])<<4 | nameTestHexValue(s[i+2]))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func nameTestIsHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func nameTestHexValue(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// nameTextCases is the rule table: input bytes and the printed form.
var nameTextCases = []struct {
	label, in, want string
}{
	{"empty", "", ""},
	{"ascii", "Rectangle", "Rectangle"},
	{"valid non-ascii", "Caf\xc3\xa9", "Caf\xc3\xa9"},
	{"valid with literal hash and space", "Na#me x", "Na#me x"},
	{"valid hash not followed by two hex digits", "Foo#Gar", "Foo#Gar"},
	{"valid hash followed by the hex digits Ba", "Foo#Bar", "Foo#23Bar"},
	{"valid hash plus lowercase hex", "A#c2", "A#23c2"},
	{"valid hash plus uppercase hex", "A#C2", "A#23C2"},
	{"valid hash plus digits after a space", "Color #12", "Color #2312"},
	{"valid double hash", "A##c2", "A##23c2"},
	{"valid hash with one hex digit at the end", "X#2", "X#2"},
	{"valid hash with a non-hex second char", "X#aG", "X#aG"},
	{"valid lone hash", "#", "#"},
	{"valid trailing hash", "ab#", "ab#"},
	{"valid bytes spelling an escaped hash", "A#23c2", "A#2323c2"},
	{"valid control byte kept", "a\x01b", "a\x01b"},
	{"valid two-byte sequence", "\xc2\xa9", "\xc2\xa9"},
	{"invalid trailing byte", "Rectangle\xc2", "Rectangle#c2"},
	{"invalid single byte", "\xff", "#ff"},
	{"invalid after one letter", "A\xc2", "A#c2"},
	{"invalid inside a word", "Mul\xc2tiply", "Mul#c2tiply"},
	{"lone continuation byte", "A\x80B", "A#80B"},
	{"truncated three-byte sequence", "\xe2\x82", "#e2#82"},
	{"control bytes, space and DEL in an invalid name", "\x00\x01\x1f\x20\x7f\xff", "#00#01#1f#20#7f#ff"},
	{"delimiters and hash in an invalid name", "()<>[]{}/%#\xff", "#28#29#3c#3e#5b#5d#7b#7d#2f#25#23#ff"},
	{"other printable bytes kept in an invalid name", "!\"'*+,-.:;=?@\\^_`|~\xff", "!\"'*+,-.:;=?@\\^_`|~#ff"},
	{"whole name canonical when invalid", "K(# /\xc3\xa9\xff~", "K#28#23#20#2f#c3#a9#ff~"},
	{"dup c2", "Dup\xc2", "Dup#c2"},
	{"dup c3", "Dup\xc3", "Dup#c3"},
}

func TestNameText(t *testing.T) {
	for _, c := range nameTextCases {
		t.Run(c.label, func(t *testing.T) {
			if got := nameText(c.in); got != c.want {
				t.Errorf("nameText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// nameTextInputs returns the table inputs, every one- and two-byte string,
// and every three-byte string over an alphabet built around '#' and hex
// digits.
func nameTextInputs() []string {
	var in []string
	for _, c := range nameTextCases {
		in = append(in, c.in)
	}
	for a := 0; a < 256; a++ {
		in = append(in, string([]byte{byte(a)}))
		for b := 0; b < 256; b++ {
			in = append(in, string([]byte{byte(a), byte(b)}))
		}
	}
	alphabet := []byte{'#', '2', '3', 'c', 'C', 'A', ' ', '(', 0xc2, 0xa9, 0xff}
	for _, a := range alphabet {
		for _, b := range alphabet {
			for _, c := range alphabet {
				in = append(in, string([]byte{a, b, c}))
			}
		}
	}
	return in
}

func TestNameText_OutputDecodesToInput(t *testing.T) {
	for _, in := range nameTextInputs() {
		out := nameText(in)
		if got := decodeNameText(out); got != in {
			t.Fatalf("nameText(%q) = %q, which decodes to %q", in, out, got)
		}
	}
}

func TestNameText_OutputIsValidUTF8(t *testing.T) {
	for _, in := range nameTextInputs() {
		if out := nameText(in); !utf8.ValidString(out) {
			t.Fatalf("nameText(%q) = %q is not valid UTF-8", in, out)
		}
	}
}

func TestNameText_InvalidInputPrintsAsPrintableASCII(t *testing.T) {
	for _, in := range nameTextInputs() {
		if utf8.ValidString(in) {
			continue
		}
		out := nameText(in)
		for i := 0; i < len(out); i++ {
			if out[i] < 0x21 || out[i] > 0x7e {
				t.Fatalf("nameText(%q) = %q has byte 0x%02x outside 0x21-0x7e", in, out, out[i])
			}
		}
	}
}

func TestNameText_NoTwoInputsCollide(t *testing.T) {
	seen := map[string]string{}
	for _, in := range nameTextInputs() {
		out := nameText(in)
		if prev, ok := seen[out]; ok && prev != in {
			t.Fatalf("nameText(%q) and nameText(%q) both give %q", prev, in, out)
		}
		seen[out] = in
	}
	for _, pair := range [][2]string{{"Dup\xc2", "Dup\xc3"}, {"A#c2", "A\xc2"}, {"A#23c2", "A#c2"}} {
		if a, b := nameText(pair[0]), nameText(pair[1]); a == b {
			t.Errorf("nameText(%q) == nameText(%q) == %q", pair[0], pair[1], a)
		}
	}
}

func TestInvalidBytesText(t *testing.T) {
	cases := []struct {
		label, in, want string
	}{
		{"empty", "", ""},
		{"ascii prose", "plain text (x) #c2", "plain text (x) #c2"},
		{"valid non-ascii", "caf\xc3\xa9 # x", "caf\xc3\xa9 # x"},
		{"pdfcpu ExtGState message",
			"ExtGState resource G\xc2: ExtGState transparency parameters: invalid <Mul\xc2tiply>",
			"ExtGState resource G#c2: ExtGState transparency parameters: invalid <Mul#c2tiply>"},
		{"two invalid bytes", "\xff\xfe", "#ff#fe"},
		{"truncated sequence", "a\xe2\x82", "a#e2#82"},
		{"valid sequence kept next to an invalid byte", "\xc3\xa9\xff", "\xc3\xa9#ff"},
		{"space and hash kept in invalid text", "A#c2 \xc2", "A#c2 #c2"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			if got := invalidBytesText(c.in); got != c.want {
				t.Errorf("invalidBytesText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestCanonicalName(t *testing.T) {
	cases := []struct {
		label, in, want string
	}{
		{"empty", "", ""},
		{"ascii kept", "Rectangle", "Rectangle"},
		{"valid non-ascii escaped", "Caf\xc3\xa9", "Caf#c3#a9"},
		{"valid hash and space escaped", "Na#me x", "Na#23me#20x"},
		{"valid hash plus hex escaped", "A#c2", "A#23c2"},
		{"space and solidus escaped", "a /b", "a#20#2fb"},
		{"invalid byte", "\xff", "#ff"},
		{"tilde kept, DEL escaped", "~\x7f", "~#7f"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			if got := canonicalName(c.in); got != c.want {
				t.Errorf("canonicalName(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestCanonicalName_Properties checks, over every input of nameTextInputs,
// that the output decodes back to the input, holds only regular characters
// and '#' escapes, never collides, and matches nameText for invalid input.
func TestCanonicalName_Properties(t *testing.T) {
	seen := map[string]string{}
	for _, in := range nameTextInputs() {
		out := canonicalName(in)
		if got := decodeNameText(out); got != in {
			t.Fatalf("canonicalName(%q) = %q, which decodes to %q", in, out, got)
		}
		for i := 0; i < len(out); i++ {
			c := out[i]
			if c < 0x21 || c > 0x7e || strings.IndexByte("()<>[]{}/%", c) >= 0 {
				t.Fatalf("canonicalName(%q) = %q has white space, a delimiter or a non-ASCII byte at %d", in, out, i)
			}
			if c == '#' && !isHashHexAt(out, i) {
				t.Fatalf("canonicalName(%q) = %q has a '#' that is not an escape at %d", in, out, i)
			}
		}
		if prev, ok := seen[out]; ok && prev != in {
			t.Fatalf("canonicalName(%q) and canonicalName(%q) both give %q", prev, in, out)
		}
		seen[out] = in
		if !utf8.ValidString(in) && out != nameText(in) {
			t.Fatalf("invalid %q: canonicalName %q, nameText %q", in, out, nameText(in))
		}
	}
}

// TestInvalidBytesText_Properties checks, over every input of nameTextInputs,
// that the output is valid UTF-8, that valid input is returned unchanged and
// invalid input is not, and that a second pass changes nothing.
func TestInvalidBytesText_Properties(t *testing.T) {
	for _, in := range nameTextInputs() {
		out := invalidBytesText(in)
		if !utf8.ValidString(out) {
			t.Fatalf("invalidBytesText(%q) = %q is not valid UTF-8", in, out)
		}
		if (out == in) != utf8.ValidString(in) {
			t.Fatalf("invalidBytesText(%q) = %q; want unchanged exactly when the input is valid UTF-8", in, out)
		}
		if again := invalidBytesText(out); again != out {
			t.Fatalf("invalidBytesText(%q) = %q, but a second pass gives %q", in, out, again)
		}
	}
}

type nameTestError struct{ msg string }

func (e *nameTestError) Error() string { return e.msg }

func TestInvalidBytesError(t *testing.T) {
	if invalidBytesError(nil) != nil {
		t.Error("invalidBytesError(nil) != nil")
	}
	valid := errors.New("filter <Fl#c2ate> caf\xc3\xa9")
	if got := invalidBytesError(valid); got != valid {
		t.Errorf("invalidBytesError(valid) = %#v, want the same error value", got)
	}
	inner := &nameTestError{msg: "invalid filter: <Fl\xc2ate>"}
	got := invalidBytesError(fmt.Errorf("decode: %w", inner))
	if want := "decode: invalid filter: <Fl#c2ate>"; got.Error() != want {
		t.Errorf("Error() = %q, want %q", got.Error(), want)
	}
	if !errors.Is(got, inner) {
		t.Error("errors.Is does not reach the wrapped error")
	}
	var target *nameTestError
	if !errors.As(got, &target) || target != inner {
		t.Errorf("errors.As = %v, want the wrapped error", target)
	}
}

func TestLookupNameKey(t *testing.T) {
	d := map[string]int{
		"Key": 1, "A#c2": 2, "A#23c2": 3, "A\xc2": 4, "": 5, "Caf\xc3\xa9": 6,
	}
	cases := []struct {
		label, seg, want string
		found            bool
	}{
		{"valid key is its own printed form", "Key", "Key", true},
		{"valid non-ascii key", "Caf\xc3\xa9", "Caf\xc3\xa9", true},
		{"empty key", "", "", true},
		{"printed form of a valid key with hash plus hex", "A#23c2", "A#c2", true},
		{"printed form of a valid key whose bytes spell an escape", "A#2323c2", "A#23c2", true},
		{"printed form of an invalid key wins over the same raw bytes", "A#c2", "A\xc2", true},
		{"raw bytes of an invalid key", "A\xc2", "A\xc2", true},
		{"uppercase escape decodes to the raw key", "A#C2", "A\xc2", true},
		{"absent key", "Missing", "", false},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			got, ok := LookupNameKey(d, c.seg)
			if got != c.want || ok != c.found {
				t.Errorf("LookupNameKey(%q) = %q, %v; want %q, %v", c.seg, got, ok, c.want, c.found)
			}
		})
	}
	t.Run("raw bytes resolve when no key prints as the segment", func(t *testing.T) {
		got, ok := LookupNameKey(map[string]struct{}{"A#23c2": {}}, "A#23c2")
		if !ok || got != "A#23c2" {
			t.Errorf("LookupNameKey = %q, %v; want A#23c2, true", got, ok)
		}
	})
	t.Run("nil map", func(t *testing.T) {
		if got, ok := LookupNameKey[int](nil, "Key"); ok || got != "" {
			t.Errorf("LookupNameKey(nil) = %q, %v; want not found", got, ok)
		}
	})
}

// TestLookupNameKey_PrintedFormFindsEveryKey puts every input of
// nameTextInputs up to three bytes in one map and looks each key up by its
// printed form.
func TestLookupNameKey_PrintedFormFindsEveryKey(t *testing.T) {
	d := map[string]bool{}
	for _, in := range nameTextInputs() {
		if len(in) == 2 {
			continue
		}
		d[in] = true
	}
	for k := range d {
		if got, ok := LookupNameKey(d, nameText(k)); !ok || got != k {
			t.Fatalf("LookupNameKey(nameText(%q) = %q) = %q, %v", k, nameText(k), got, ok)
		}
	}
}

func FuzzNameText(f *testing.F) {
	for _, c := range nameTextCases {
		f.Add(c.in, "Dup\xc3")
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		out := nameText(a)
		if !utf8.ValidString(out) {
			t.Fatalf("nameText(%q) = %q is not valid UTF-8", a, out)
		}
		if decodeNameText(out) != a || decodeNameText(canonicalName(a)) != a {
			t.Fatalf("nameText(%q) = %q or canonicalName %q does not decode to the input", a, out, canonicalName(a))
		}
		if a != b && out == nameText(b) {
			t.Fatalf("nameText(%q) == nameText(%q) == %q", a, b, out)
		}
		d := map[string]int{a: 1, b: 2}
		if got, ok := LookupNameKey(d, out); !ok || got != a {
			t.Fatalf("LookupNameKey({%q, %q}, %q) = %q, %v; want %q", a, b, out, got, ok, a)
		}
		if s := invalidBytesText(a); !utf8.ValidString(s) {
			t.Fatalf("invalidBytesText(%q) = %q is not valid UTF-8", a, s)
		}
	})
}

func TestLookupNameKey_EscapedSegmentDecodes(t *testing.T) {
	cases := []struct {
		label string
		d     map[string]int
		seg   string
		want  string
		found bool
	}{
		{"hex escape of a plain letter", map[string]int{"ImA": 1}, "Im#41", "ImA", true},
		{"escaped space", map[string]int{"Fm x": 1}, "Fm#20x", "Fm x", true},
		{"uppercase escape of an invalid byte", map[string]int{"A\xc2": 1}, "A#C2", "A\xc2", true},
		{"key whose raw bytes are the segment wins", map[string]int{"ImA": 1, "Im#41": 2}, "Im#41", "Im#41", true},
		{"key printed as the segment wins", map[string]int{"ImA": 1, "Im\x41\xc2": 2}, "ImA#c2", "ImA\xc2", true},
		{"malformed escape", map[string]int{"ImA": 1}, "Im#4", "", false},
		{"decoded key absent", map[string]int{"ImB": 1}, "Im#41", "", false},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			got, ok := LookupNameKey(c.d, c.seg)
			if got != c.want || ok != c.found {
				t.Errorf("LookupNameKey(%q) = %q, %v; want %q, %v", c.seg, got, ok, c.want, c.found)
			}
		})
	}
}

// TestNodeIDKey_ReversesExactly checks that a node-ID key segment holds no
// ':' and maps back to the printed key, for every short input, for inputs
// built around ':' and "#3a", and for invalid names holding ':'.
func TestNodeIDKey_ReversesExactly(t *testing.T) {
	in := nameTextInputs()
	alphabet := []byte{':', '#', '3', 'a', 'A', 0xff}
	for _, a := range alphabet {
		for _, b := range alphabet {
			for _, c := range alphabet {
				for _, d := range alphabet {
					in = append(in, string([]byte{a, b, c, d}))
				}
			}
		}
	}
	in = append(in, "a:b", "a#3ab", "a#3Ab", "k:\xff", "#3a:", ":#3a", "a##3a")
	for _, k := range in {
		seg := nodeIDKey(k)
		if strings.Contains(seg, ":") {
			t.Fatalf("nodeIDKey(%q) = %q holds ':'", k, seg)
		}
		if got := nodeIDKeyText(seg); got != nameText(k) {
			t.Fatalf("nodeIDKeyText(nodeIDKey(%q) = %q) = %q, want %q", k, seg, got, nameText(k))
		}
	}
	for k, want := range map[string]string{"a:b": "a#3ab", "a#3ab": "a#233ab", "k:\xff": "k#3a#ff"} {
		if got := nodeIDKey(k); got != want {
			t.Errorf("nodeIDKey(%q) = %q, want %q", k, got, want)
		}
	}
}
