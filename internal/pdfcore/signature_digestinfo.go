package pdfcore

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
)

// digestNotRead starts every note for an rsa_sha1 digest algorithm that could
// not be decoded.
const digestNotRead = "digest algorithm not read: "

// maxRSAModulusBits and maxRSAExponent bound the modulus and public exponent
// used to decode an rsa_sha1 /Contents. Together they bound the cost of the
// modular exponentiation on a crafted certificate: crypto/x509 accepts any
// positive exponent up to 2^63-1, so the exponent is held to the crypto/rsa
// limit of 2^31-1.
const (
	maxRSAModulusBits = 16384
	maxRSAExponent    = 1<<31 - 1
)

// maxRSADecodes caps the rsa_sha1 decodes that reach the modular
// exponentiation in one GetSignatures walk. One exponentiation at the
// maxRSAModulusBits and maxRSAExponent limits takes about 5 ms on an Apple
// M-series core, so 256 of them hold the document lock for about 1.3 s.
// Repeated signer certificate and /Contents pairs reuse the first decode, and
// decodes refused before the exponentiation, do not count.
const maxRSADecodes = 256

// pkcs1Decode is one pkcs1DigestAlgorithm result.
type pkcs1Decode struct {
	oid   asn1.ObjectIdentifier
	notes []string
	err   error
}

// pkcs1DigestInfo is RFC 8017 DigestInfo.
type pkcs1DigestInfo struct {
	DigestAlgorithm cmsAlgID
	Digest          []byte
}

// pkcs1DigestAlgorithm decodes an adbe.x509.rsa_sha1 /Contents (a DER OCTET
// STRING holding a PKCS#1 v1.5 signature, then zero padding) with the public
// key of cert and returns the DigestInfo algorithm OID. It reads the
// algorithm only: the recovered digest is not compared with anything. notes
// carries facts found on the way (bytes after the signature that hold non-zero
// data); err says why the algorithm was not read. exps, when non-nil, counts
// the exponentiations run in the walk: at maxRSADecodes the decode stops
// before exponentiating.
func pkcs1DigestAlgorithm(cert *x509.Certificate, contents []byte, exps *int) (oid asn1.ObjectIdentifier, notes []string, err error) {
	var sig []byte
	if len(contents) == 0 || contents[0] != asn1.TagOctetString {
		return nil, nil, errors.New("/Contents is not a DER OCTET STRING")
	}
	rest, err := asn1.Unmarshal(contents, &sig)
	if err != nil {
		return nil, nil, errors.New("/Contents is not a DER OCTET STRING")
	}
	// Count from the first byte after the OCTET STRING through the last
	// non-zero byte; the zero bytes after that are padding.
	for i := len(rest) - 1; i >= 0; i-- {
		if rest[i] != 0 {
			n := i + 1
			if n == 1 {
				notes = append(notes, fmt.Sprintf("1 byte after the PKCS#1 signature at /Contents offset %d contains non-zero data", len(contents)-len(rest)))
			} else {
				notes = append(notes, fmt.Sprintf("%d bytes after the PKCS#1 signature at /Contents offset %d contain non-zero data", n, len(contents)-len(rest)))
			}
			break
		}
	}

	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || pub == nil || pub.N == nil || pub.N.Sign() <= 0 {
		return nil, notes, errors.New("/Cert[0] key is not RSA")
	}
	// Refuse an oversized modulus or exponent before any exponentiation.
	if bits := pub.N.BitLen(); bits > maxRSAModulusBits {
		return nil, notes, fmt.Errorf("/Cert[0] RSA modulus is %d bits, over the %d-bit limit", bits, maxRSAModulusBits)
	}
	if pub.E <= 0 {
		return nil, notes, errors.New("/Cert[0] RSA exponent is not positive")
	}
	if pub.E > maxRSAExponent {
		return nil, notes, fmt.Errorf("/Cert[0] RSA exponent is %d, over the 2^31-1 limit", pub.E)
	}
	k := (pub.N.BitLen() + 7) / 8
	if len(sig) != k {
		return nil, notes, fmt.Errorf("signature is %d bytes, the modulus is %d", len(sig), k)
	}
	s := new(big.Int).SetBytes(sig)
	if s.Cmp(pub.N) >= 0 {
		return nil, notes, errors.New("signature value is not below the modulus")
	}
	if exps != nil {
		if *exps >= maxRSADecodes {
			return nil, notes, fmt.Errorf("the limit of %d rsa_sha1 decodes per document was reached", maxRSADecodes)
		}
		*exps++
	}
	em := make([]byte, k)
	new(big.Int).Exp(s, big.NewInt(int64(pub.E)), pub.N).FillBytes(em)
	oid, err = parsePKCS1DigestInfo(em)
	return oid, notes, err
}

// parsePKCS1DigestInfo checks a PKCS#1 v1.5 type-1 encoded message (00 01, at
// least 8 bytes of FF, 00, then a DER DigestInfo with nothing after it) and
// returns the DigestInfo algorithm OID. The AlgorithmIdentifier parameters
// must be NULL or absent.
func parsePKCS1DigestInfo(em []byte) (asn1.ObjectIdentifier, error) {
	if len(em) < 2 || em[0] != 0x00 || em[1] != 0x01 {
		return nil, errors.New("not a PKCS#1 v1.5 type 1 block")
	}
	i := 2
	for i < len(em) && em[i] == 0xFF {
		i++
	}
	if i-2 < 8 {
		return nil, fmt.Errorf("PKCS#1 padding is %d bytes of FF, fewer than 8", i-2)
	}
	if i >= len(em) || em[i] != 0x00 {
		return nil, errors.New("PKCS#1 padding not followed by a zero byte")
	}
	var di pkcs1DigestInfo
	rest, err := asn1.Unmarshal(em[i+1:], &di)
	if err != nil {
		return nil, fmt.Errorf("DigestInfo: %w", err)
	}
	if len(rest) > 0 {
		return nil, fmt.Errorf("%d bytes after the DigestInfo", len(rest))
	}
	if len(di.DigestAlgorithm.Algorithm) == 0 {
		return nil, errors.New("DigestInfo has no algorithm OID")
	}
	if p := di.DigestAlgorithm.Parameters.FullBytes; len(p) > 0 && (len(p) != 2 || p[0] != asn1.TagNull || p[1] != 0) {
		return nil, errors.New("DigestInfo algorithm parameters are present and not NULL")
	}
	return di.DigestAlgorithm.Algorithm, nil
}
