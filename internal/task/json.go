package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type jsonField struct {
	name string
	dest any
}

func decodeObject(data []byte, path string, fields []jsonField) error {
	var object map[string]json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &object) != nil || object == nil {
		if path == "" {
			path = "json"
		}
		return fmt.Errorf("%s: expected a UTF-8 JSON object", path)
	}
	if path != "" {
		path += "."
	}
	for _, field := range fields {
		raw, ok := object[field.name]
		if !ok {
			return fmt.Errorf("%s%s: required field", path, field.name)
		}
		if bytes.Equal(raw, []byte("null")) {
			return fmt.Errorf("%s%s: must not be null", path, field.name)
		}
		if err := json.Unmarshal(raw, field.dest); err != nil {
			return fmt.Errorf("%s%s: %w", path, field.name, err)
		}
		delete(object, field.name)
	}
	var unknown string
	var found bool
	for name := range object {
		if !found || name < unknown {
			unknown, found = name, true
		}
	}
	if found {
		return fmt.Errorf("%s%s: unknown field", path, unknown)
	}
	return nil
}

func marshalDocument(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// jsonInteger recognizes integer values even if written as a decimal or exponent,
// as required by JSON Schema. Keep the arithmetic exact up to the int64 limit.
type jsonInteger int64

func (n *jsonInteger) UnmarshalJSON(data []byte) error {
	value, err := parseInteger(string(data))
	if err != nil {
		return fmt.Errorf("must be a signed 64-bit integer")
	}
	*n = jsonInteger(value)
	return nil
}

func parseInteger(text string) (int64, error) {
	if value, err := strconv.ParseInt(text, 10, 64); err == nil {
		return value, nil
	}

	// encoding/json has already checked the token syntax. At this point
	// only a number token can start with a digit or a minus sign.
	digits, negative := strings.CutPrefix(text, "-")
	if digits[0] < '0' || digits[0] > '9' {
		return 0, strconv.ErrSyntax
	}
	mantissa, exponent, hasExponent := strings.Cut(strings.ToLower(digits), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return 0, nil
	}
	significant := strings.TrimRight(digits, "0")
	// The exponent only moves the decimal point. Limit appended zeros
	// to the number that can actually fit in an int64.
	power := len(digits) - len(significant) - len(fraction)
	if hasExponent {
		shift, err := strconv.Atoi(exponent)
		if err != nil || shift < -len(text) || shift-len(text) > 19 {
			return 0, strconv.ErrRange
		}
		power += shift
	}
	if power < 0 || power > 19-len(significant) {
		return 0, strconv.ErrRange
	}
	digits = significant + strings.Repeat("0", power)
	if negative {
		digits = "-" + digits
	}
	return strconv.ParseInt(digits, 10, 64)
}
