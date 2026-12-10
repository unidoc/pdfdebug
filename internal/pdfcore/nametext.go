package pdfcore

import (
	"strings"
	"unicode/utf8"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Name text: how a PDF name (bare bytes, no leading '/') is printed on every
// output surface. A name whose bytes are valid UTF-8 prints as it is, except
// that each '#' followed by two hex digits is written "#23". A name that is
// not valid UTF-8 prints whole in the canonical form of ISO 32000-1 7.3.5 as
// qpdf writes it: every byte outside 0x21-0x7E, '#' and each delimiter as '#'
// plus two lowercase hex digits. Either way the output reads back one way
// ('#' plus two hex digits is one byte, any other '#' is literal), so no two
// names print alike. Internal maps and comparisons keep the raw bytes.

const lowerHex = "0123456789abcdef"

// nameText returns the printed form of the bare name bytes name.
func nameText(name string) string {
	if utf8.ValidString(name) {
		if !hasHashHex(name) {
			return name
		}
		var b strings.Builder
		for i := 0; i < len(name); i++ {
			if name[i] == '#' && isHashHexAt(name, i) {
				b.WriteString("#23")
				continue
			}
			b.WriteByte(name[i])
		}
		return b.String()
	}
	return canonicalName(name)
}

// canonicalName returns name in the canonical form of ISO 32000-1 7.3.5: every
// byte outside 0x21-0x7E, '#' and each delimiter as '#' plus two lowercase hex
// digits, every other byte kept. The result is injective and holds no white
// space or delimiter.
func canonicalName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x21 || c > 0x7e || c == '#' || strings.IndexByte("()<>[]{}/%", c) >= 0 {
			b.WriteByte('#')
			b.WriteByte(lowerHex[c>>4])
			b.WriteByte(lowerHex[c&0x0f])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// invalidBytesText returns s with each byte that is not part of a valid UTF-8
// sequence written as '#' plus two lowercase hex digits; valid text is kept.
func invalidBytesText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteByte('#')
			b.WriteByte(lowerHex[s[i]>>4])
			b.WriteByte(lowerHex[s[i]&0x0f])
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// invalidBytesError returns err with its text passed through invalidBytesText,
// or err itself when that text is valid UTF-8. errors.Is and errors.As still
// see err.
func invalidBytesError(err error) error {
	if err == nil || utf8.ValidString(err.Error()) {
		return err
	}
	return foreignTextError{err}
}

// foreignTextError is an error from another library whose text held bytes
// that are not valid UTF-8.
type foreignTextError struct{ err error }

func (e foreignTextError) Error() string { return invalidBytesText(e.err.Error()) }
func (e foreignTextError) Unwrap() error { return e.err }

// hasHashHex reports whether s holds a '#' followed by two hex digits.
func hasHashHex(s string) bool {
	for i := strings.IndexByte(s, '#'); i >= 0; {
		if isHashHexAt(s, i) {
			return true
		}
		j := strings.IndexByte(s[i+1:], '#')
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

// isHashHexAt reports whether the '#' at s[i] is followed by two hex digits.
func isHashHexAt(s string, i int) bool {
	return i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2])
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// LookupNameKey finds the key of d that seg names: seg itself when seg is its
// own printed form, else the key whose printed form is seg, else seg as raw
// bytes, else seg #xx-decoded as a PDF name is (Im#41 for ImA). Node IDs and
// --xobject arguments carry the printed form; the decode step only runs when
// no earlier step found a key, so it never changes which key they find.
func LookupNameKey[V any](d map[string]V, seg string) (string, bool) {
	if nameText(seg) == seg {
		if _, ok := d[seg]; ok {
			return seg, true
		}
	}
	for k := range d {
		if nameText(k) == seg {
			return k, true
		}
	}
	if _, ok := d[seg]; ok {
		return seg, true
	}
	if decoded, err := pdfcpu_types.DecodeName(seg); err == nil {
		if _, ok := d[decoded]; ok {
			return decoded, true
		}
	}
	return "", false
}
