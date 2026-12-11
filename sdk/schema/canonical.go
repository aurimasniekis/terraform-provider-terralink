package schema

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// Limits applied to untrusted schema documents.
const (
	// MaxDocumentBytes bounds the size of a schema document.
	MaxDocumentBytes = 4 << 20
	// MaxJSONDepth bounds JSON nesting depth of a schema document.
	MaxJSONDepth = 64
	// maxSafeInteger is 2^53-1, the largest integer every JSON implementation
	// represents exactly. Schema documents may only contain integers in
	// [-maxSafeInteger, maxSafeInteger]; decimals must be encoded as strings.
	maxSafeInteger = 1<<53 - 1
)

// DigestPrefix prefixes every contract digest.
const DigestPrefix = "sha256:"

// ErrDuplicateKey is returned for JSON objects that repeat a key.
var ErrDuplicateKey = errors.New("duplicate object key")

// Digest returns "sha256:<hex>" of the given bytes. The contract digest of a
// document is Digest of its ContractForm.
func Digest(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return DigestPrefix + hex.EncodeToString(sum[:])
}

// decodeStrict decodes JSON into a generic tree of map[string]any, []any,
// string, json.Number, bool and nil. It rejects duplicate keys, trailing
// data, invalid UTF-8, documents larger than MaxDocumentBytes and nesting
// deeper than MaxJSONDepth.
func decodeStrict(data []byte) (any, error) {
	if len(data) > MaxDocumentBytes {
		return nil, fmt.Errorf("document is %d bytes, larger than the %d byte limit", len(data), MaxDocumentBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("document is not valid UTF-8")
	}
	if err := checkSurrogates(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the top-level JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder, depth int) (any, error) {
	if depth > MaxJSONDepth {
		return nil, fmt.Errorf("JSON nesting deeper than %d levels", MaxJSONDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, fmt.Errorf("invalid JSON: %w", err)
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("invalid JSON: object key is not a string")
				}
				if _, dup := obj[key]; dup {
					return nil, fmt.Errorf("%w %q", ErrDuplicateKey, key)
				}
				val, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				obj[key] = val
			}
			if _, err := dec.Token(); err != nil { // '}'
				return nil, fmt.Errorf("invalid JSON: %w", err)
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil { // ']'
				return nil, fmt.Errorf("invalid JSON: %w", err)
			}
			return arr, nil
		}
		return nil, fmt.Errorf("invalid JSON delimiter %q", t)
	case json.Number:
		if _, err := checkSafeInteger(t); err != nil {
			return nil, err
		}
		return t, nil
	default:
		return t, nil // string, bool, nil
	}
}

func checkSafeInteger(n json.Number) (int64, error) {
	i, err := strconv.ParseInt(string(n), 10, 64)
	if err != nil || i > maxSafeInteger || i < -maxSafeInteger {
		return 0, fmt.Errorf("number %s is not an integer in [-(2^53-1), 2^53-1]; encode decimals and large numbers as strings", n)
	}
	return i, nil
}

// writeCanonical writes v in RFC 8785 (JCS) form. Because schema documents
// only contain safe integers, number serialization is plain base-10.
func writeCanonical(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeString(buf, t)
	case json.Number:
		i, err := checkSafeInteger(t)
		if err != nil {
			return err
		}
		buf.WriteString(strconv.FormatInt(i, 10))
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		buf.WriteByte('{')
		for i, k := range sortedKeys(t) {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, k)
			buf.WriteByte(':')
			if err := writeCanonical(buf, t[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("unsupported JSON value of type %T", v)
	}
	return nil
}

// writePretty writes v with sorted keys and two-space indentation. Its
// output is deterministic and is the format used for exported artifacts.
func writePretty(buf *bytes.Buffer, v any, indent string) error {
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			buf.WriteString("[]")
			return nil
		}
		buf.WriteString("[\n")
		for i, e := range t {
			buf.WriteString(indent + "  ")
			if err := writePretty(buf, e, indent+"  "); err != nil {
				return err
			}
			if i < len(t)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	case map[string]any:
		if len(t) == 0 {
			buf.WriteString("{}")
			return nil
		}
		buf.WriteString("{\n")
		keys := sortedKeys(t)
		for i, k := range keys {
			buf.WriteString(indent + "  ")
			writeString(buf, k)
			buf.WriteString(": ")
			if err := writePretty(buf, t[k], indent+"  "); err != nil {
				return err
			}
			if i < len(keys)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	default:
		return writeCanonical(buf, v)
	}
	return nil
}

// sortedKeys orders keys by UTF-16 code units as RFC 8785 requires.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
	return keys
}

func lessUTF16(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

func writeString(buf *bytes.Buffer, s string) {
	const hexdigits = "0123456789abcdef"
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				buf.WriteString(`\u00`)
				buf.WriteByte(hexdigits[r>>4])
				buf.WriteByte(hexdigits[r&0xf])
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// CanonicalJSON returns the RFC 8785 canonical form of arbitrary JSON input
// that satisfies the schema document number rules, plus its contract digest:
// the SHA-256 of its ContractForm, which leaves out documentation members
// (ADR 0013). For input that is not a schema document the two forms are the
// same.
func CanonicalJSON(data []byte) (canonical []byte, digest string, err error) {
	v, err := decodeStrict(data)
	if err != nil {
		return nil, "", err
	}
	if canonical, err = canonicalBytes(v); err != nil {
		return nil, "", err
	}
	stripDocMembers(v)
	contract, err := canonicalBytes(v)
	if err != nil {
		return nil, "", err
	}
	return canonical, Digest(contract), nil
}

func canonicalBytes(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeCanonical(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PrettyJSON returns the deterministic, human-readable form of JSON input:
// keys sorted as in RFC 8785, two-space indentation and a trailing newline.
// Pretty and canonical forms of the same input always have the same digest.
func PrettyJSON(data []byte) ([]byte, error) {
	v, err := decodeStrict(data)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writePretty(&buf, v, ""); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// checkSurrogates rejects \u escapes that encode unpaired UTF-16
// surrogates. RFC 8785 requires I-JSON (RFC 7493), which forbids them;
// decoders disagree on how to repair them (replace, keep, reject), so
// accepting them would make digests implementation-dependent.
func checkSurrogates(data []byte) error {
	inString := false
	pendingHigh := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			continue
		}
		switch c {
		case '"':
			if pendingHigh {
				return errLoneSurrogate
			}
			inString = false
		case '\\':
			if i+1 >= len(data) {
				return nil // malformed; the decoder reports it
			}
			if data[i+1] != 'u' {
				if pendingHigh {
					return errLoneSurrogate
				}
				i++
				continue
			}
			if i+6 > len(data) {
				return nil
			}
			v, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
			if err != nil {
				return nil
			}
			i += 5
			switch {
			case v >= 0xD800 && v <= 0xDBFF:
				if pendingHigh {
					return errLoneSurrogate
				}
				pendingHigh = true
			case v >= 0xDC00 && v <= 0xDFFF:
				if !pendingHigh {
					return errLoneSurrogate
				}
				pendingHigh = false
			default:
				if pendingHigh {
					return errLoneSurrogate
				}
			}
		default:
			if pendingHigh {
				return errLoneSurrogate
			}
		}
	}
	return nil
}

var errLoneSurrogate = errors.New("string contains an unpaired UTF-16 surrogate escape; I-JSON (RFC 7493) forbids it")
