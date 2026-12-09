package pdfcore

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"time"
)

// TimestampInfo is what a document timestamp's RFC 3161 TSTInfo says about
// itself: the message imprint hash algorithm, the generation time and the TSA
// name. The imprint value is not shown or compared with anything.
type TimestampInfo struct {
	// MessageImprintAlgorithm is the messageImprint hash algorithm name, or
	// the dotted OID when it has no name.
	MessageImprintAlgorithm string `json:"messageImprintAlgorithm"`
	// GenTimeRaw is the genTime GeneralizedTime as written.
	GenTimeRaw string `json:"genTimeRaw"`
	// GenTime is the instant GenTimeRaw names, as RFC 3339 UTC. A fraction of
	// a second is written with '.' and without trailing zeros, so for a DER
	// genTime with at most 9 fraction digits it has the same digits as
	// GenTimeRaw; a longer fraction is cut to nanoseconds and gets a note.
	// Empty when GenTimeRaw does not parse as YYYYMMDDHHMMSS, an optional '.'
	// or ',' fraction, then 'Z'.
	GenTime string `json:"genTime"`
	// TSA is the tsa GeneralName: a DN, "email:", "dns:" or "uri:" plus the
	// value, or "GeneralName [n] (not decoded)"; empty when absent.
	TSA string `json:"tsa,omitempty"`
}

// oidTSTInfo is id-ct-TSTInfo (1.2.840.113549.1.9.16.1.4).
var oidTSTInfo = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}

// cmsEncapContentInfo is RFC 5652 EncapsulatedContentInfo. With a RawValue
// target, encoding/asn1 keeps the [0] wrapper: EContent.Bytes is the full
// OCTET STRING element.
type cmsEncapContentInfo struct {
	EContentType asn1.ObjectIdentifier
	EContent     asn1.RawValue `asn1:"explicit,optional,tag:0"`
}

// tstMessageImprint is RFC 3161 MessageImprint.
type tstMessageImprint struct {
	HashAlgorithm cmsAlgID
	HashedMessage []byte
}

// readTimestamp reads the TSTInfo from a document timestamp's
// EncapsulatedContentInfo into f.Timestamp, or adds a note saying why not.
func readTimestamp(encap asn1.RawValue, f *SignatureField) {
	var eci cmsEncapContentInfo
	if _, err := asn1.Unmarshal(encap.FullBytes, &eci); err != nil {
		f.Notes = append(f.Notes, "TSTInfo not read: EncapsulatedContentInfo: "+err.Error())
		return
	}
	if !eci.EContentType.Equal(oidTSTInfo) {
		f.Notes = append(f.Notes, fmt.Sprintf("encapsulated content is %s, not TSTInfo", eci.EContentType.String()))
		return
	}
	if len(eci.EContent.FullBytes) == 0 {
		f.Notes = append(f.Notes, "TSTInfo not present (detached content)")
		return
	}
	var der []byte
	if r, err := asn1.Unmarshal(eci.EContent.Bytes, &der); err != nil {
		f.Notes = append(f.Notes, "TSTInfo not read: eContent: "+err.Error())
		return
	} else if len(r) > 0 {
		f.Notes = append(f.Notes, fmt.Sprintf("TSTInfo not read: eContent: %d bytes after the OCTET STRING", len(r)))
		return
	}
	info, err := parseTSTInfo(der)
	if err != nil {
		f.Notes = append(f.Notes, "TSTInfo not read: "+err.Error())
		return
	}
	if info.GenTime != "" && !derGeneralizedTime(info.GenTimeRaw) {
		f.Notes = append(f.Notes, "genTime is not in DER form (YYYYMMDDHHMMSS, an optional '.' fraction without trailing zeros, then Z)")
	}
	if n := genTimeFractionDigits(info.GenTimeRaw); info.GenTime != "" && n > 9 {
		f.Notes = append(f.Notes, fmt.Sprintf("genTime fraction has %d digits; genTime is cut to nanoseconds (9 digits)", n))
	}
	f.Timestamp = &info
}

// derGeneralizedTime reports whether s is a GeneralizedTime in the DER form
// RFC 3161 requires for genTime: YYYYMMDDHHMMSS, an optional '.' and fraction
// digits whose last digit is not 0, then 'Z'. Digits are not range-checked.
func derGeneralizedTime(s string) bool {
	if len(s) < 15 || s[len(s)-1] != 'Z' {
		return false
	}
	body := s[:len(s)-1]
	for i := 0; i < 14; i++ {
		if body[i] < '0' || body[i] > '9' {
			return false
		}
	}
	if len(body) == 14 {
		return true
	}
	frac := body[14:]
	if frac[0] != '.' || len(frac) < 2 || frac[len(frac)-1] == '0' {
		return false
	}
	for i := 1; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return false
		}
	}
	return true
}

// genTimeFractionDigits counts the characters between the '.' or ',' after
// YYYYMMDDHHMMSS and the final 'Z'; 0 when there is no fraction.
func genTimeFractionDigits(s string) int {
	if len(s) < 16 || (s[14] != '.' && s[14] != ',') {
		return 0
	}
	return len(s) - 16
}

// parseTSTInfo reads an RFC 3161 TSTInfo (section 2.4.2), which must be DER.
// Only messageImprint, genTime and tsa are decoded; version, policy,
// serialNumber, accuracy, ordering, nonce and extensions are checked for
// their tag and otherwise only delimited.
func parseTSTInfo(der []byte) (TimestampInfo, error) {
	var info TimestampInfo
	var outer asn1.RawValue
	rest, err := asn1.Unmarshal(der, &outer)
	if err != nil {
		return info, err
	}
	if len(rest) > 0 {
		return info, fmt.Errorf("%d bytes after the TSTInfo", len(rest))
	}
	if outer.Class != asn1.ClassUniversal || outer.Tag != asn1.TagSequence || !outer.IsCompound {
		return info, errors.New("TSTInfo is not a SEQUENCE")
	}

	body := outer.Bytes
	next := func(what string) (asn1.RawValue, error) {
		var rv asn1.RawValue
		if len(body) == 0 {
			return rv, fmt.Errorf("%s missing", what)
		}
		r, err := asn1.Unmarshal(body, &rv)
		if err != nil {
			return rv, fmt.Errorf("%s: %w", what, err)
		}
		body = r
		return rv, nil
	}
	universal := func(rv asn1.RawValue, tag int, compound bool, what string) error {
		if rv.Class != asn1.ClassUniversal || rv.Tag != tag || rv.IsCompound != compound {
			return fmt.Errorf("%s has an unexpected tag", what)
		}
		return nil
	}

	for _, field := range []struct {
		name     string
		tag      int
		compound bool
	}{{"version", asn1.TagInteger, false}, {"policy", asn1.TagOID, false}} {
		rv, err := next(field.name)
		if err != nil {
			return info, err
		}
		if err := universal(rv, field.tag, field.compound, field.name); err != nil {
			return info, err
		}
	}

	rv, err := next("messageImprint")
	if err != nil {
		return info, err
	}
	if err := universal(rv, asn1.TagSequence, true, "messageImprint"); err != nil {
		return info, err
	}
	var mi tstMessageImprint
	if r, err := asn1.Unmarshal(rv.FullBytes, &mi); err != nil {
		return info, fmt.Errorf("messageImprint: %w", err)
	} else if len(r) > 0 {
		return info, errors.New("messageImprint: trailing bytes")
	}
	info.MessageImprintAlgorithm = algorithmName(mi.HashAlgorithm.Algorithm)

	rv, err = next("serialNumber")
	if err != nil {
		return info, err
	}
	if err := universal(rv, asn1.TagInteger, false, "serialNumber"); err != nil {
		return info, err
	}

	rv, err = next("genTime")
	if err != nil {
		return info, err
	}
	if err := universal(rv, asn1.TagGeneralizedTime, false, "genTime"); err != nil {
		return info, err
	}
	if len(rv.Bytes) == 0 {
		return info, errors.New("genTime is empty")
	}
	info.GenTimeRaw = string(rv.Bytes)
	if t, err := time.Parse("20060102150405Z", info.GenTimeRaw); err == nil {
		info.GenTime = t.UTC().Format(time.RFC3339Nano)
	}

	// The optional fields, each at most once and in this order.
	stage := 0
	for len(body) > 0 {
		rv, err := next("TSTInfo element")
		if err != nil {
			return info, err
		}
		var at int
		switch {
		case rv.Class == asn1.ClassUniversal && rv.Tag == asn1.TagSequence && rv.IsCompound:
			at = 1 // accuracy
		case rv.Class == asn1.ClassUniversal && rv.Tag == asn1.TagBoolean && !rv.IsCompound:
			at = 2 // ordering
		case rv.Class == asn1.ClassUniversal && rv.Tag == asn1.TagInteger && !rv.IsCompound:
			at = 3 // nonce
		case rv.Class == asn1.ClassContextSpecific && rv.Tag == 0 && rv.IsCompound:
			at = 4 // tsa
		case rv.Class == asn1.ClassContextSpecific && rv.Tag == 1 && rv.IsCompound:
			at = 5 // extensions
		default:
			return info, fmt.Errorf("unexpected TSTInfo element (class %d, tag %d)", rv.Class, rv.Tag)
		}
		if at <= stage {
			return info, fmt.Errorf("TSTInfo element (class %d, tag %d) out of order", rv.Class, rv.Tag)
		}
		stage = at
		if at == 4 {
			tsa, err := tsaName(rv.Bytes)
			if err != nil {
				return info, err
			}
			info.TSA = tsa
		}
	}
	return info, nil
}

// tsaName renders the GeneralName inside the TSTInfo tsa [0] wrapper.
func tsaName(b []byte) (string, error) {
	var gn asn1.RawValue
	rest, err := asn1.Unmarshal(b, &gn)
	if err != nil {
		return "", fmt.Errorf("tsa: %w", err)
	}
	if len(rest) > 0 {
		return "", errors.New("tsa: trailing bytes")
	}
	notDecoded := fmt.Sprintf("GeneralName [%d] (not decoded)", gn.Tag)
	if gn.Class != asn1.ClassContextSpecific {
		return notDecoded, nil
	}
	switch {
	case gn.Tag == 4 && gn.IsCompound:
		var rdn pkix.RDNSequence
		if r, err := asn1.Unmarshal(gn.Bytes, &rdn); err != nil || len(r) > 0 {
			return notDecoded, nil
		}
		var name pkix.Name
		name.FillFromRDNSequence(&rdn)
		return name.String(), nil
	case gn.Tag == 1 && !gn.IsCompound:
		return "email:" + string(gn.Bytes), nil
	case gn.Tag == 2 && !gn.IsCompound:
		return "dns:" + string(gn.Bytes), nil
	case gn.Tag == 6 && !gn.IsCompound:
		return "uri:" + string(gn.Bytes), nil
	}
	return notDecoded, nil
}
