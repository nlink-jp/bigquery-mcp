package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// scalarParamTypes are the BigQuery scalar parameter types accepted in
// the explicit {type, value} form.
var scalarParamTypes = map[string]bool{
	"STRING": true, "BYTES": true, "INT64": true, "FLOAT64": true, "NUMERIC": true, "BIGNUMERIC": true,
	"BOOL": true, "DATE": true, "TIME": true, "DATETIME": true, "TIMESTAMP": true, "GEOGRAPHY": true, "JSON": true,
}

// buildParams turns the `params` argument — an object of name → value —
// into named query parameters. A value is either a JSON scalar, typed by
// inference (bool → BOOL, integral number → INT64, other number →
// FLOAT64, string → STRING), or an explicit {"type": "DATE", "value":
// "2026-09-05"} object for the other scalar types (review finding 9).
func buildParams(raw map[string]json.RawMessage) ([]bq.QueryParameter, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]bq.QueryParameter, 0, len(names))
	for _, n := range names {
		typ, val, err := paramOf(n, raw[n])
		if err != nil {
			return nil, err
		}
		out = append(out, bq.QueryParameter{
			Name:           n,
			ParameterType:  bq.QueryParameterType{Type: typ},
			ParameterValue: bq.QueryParameterValue{Value: val},
		})
	}
	return out, nil
}

func paramOf(name string, v json.RawMessage) (typ, val string, err error) {
	var s string
	var b bool
	var n json.Number
	var explicit struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	// null decodes into every Go type below as its zero value, so a NULL meant
	// as SQL NULL would arrive as "" or 0. It is refused instead.
	if string(bytes.TrimSpace(v)) == "null" {
		return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments, "params.%s is null; a parameter carries a value — write NULL in the SQL instead", name).With("argument", "params")
	}
	switch {
	case json.Unmarshal(v, &s) == nil:
		return "STRING", s, nil
	case json.Unmarshal(v, &b) == nil:
		return "BOOL", strconv.FormatBool(b), nil
	case json.Unmarshal(v, &n) == nil:
		if it, ok := integerText(n); ok {
			return "INT64", it, nil
		}
		f, err := strconv.ParseFloat(n.String(), 64)
		if err != nil {
			return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments,
				"params.%s is a number outside the range of FLOAT64; give it in the explicit NUMERIC or BIGNUMERIC form, or as a string", name).With("argument", "params")
		}
		return "FLOAT64", strconv.FormatFloat(f, 'g', -1, 64), nil
	case json.Unmarshal(v, &explicit) == nil && explicit.Type != "":
		t := strings.ToUpper(explicit.Type)
		if !scalarParamTypes[t] {
			return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments,
				"params.%s: type %q is not a supported scalar type (%s)", name, explicit.Type, strings.Join(sortedKeys(scalarParamTypes), ", ")).With("argument", "params")
		}
		if v := bytes.TrimSpace(explicit.Value); len(v) == 0 || string(v) == "null" {
			return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments, "params.%s has no value; write NULL in the SQL instead", name).With("argument", "params")
		}
		var vs string
		if json.Unmarshal(explicit.Value, &vs) == nil {
			return t, vs, nil
		}
		// A number does not go through float64, where an INT64 of 1000000
		// became "1e+06" and NUMERIC lost digits: an INT64 is written as a
		// whole number, every other type as the caller wrote it.
		var vn json.Number
		if json.Unmarshal(explicit.Value, &vn) == nil {
			if t != "INT64" {
				return t, vn.String(), nil
			}
			if it, ok := integerText(vn); ok {
				return t, it, nil
			}
			return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments,
				"params.%s: an INT64 value must be a whole number within the INT64 range", name).With("argument", "params")
		}
		var vb bool
		if json.Unmarshal(explicit.Value, &vb) == nil {
			return t, strconv.FormatBool(vb), nil
		}
		return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments, "params.%s: value must be a string, number or boolean", name).With("argument", "params")
	}
	return "", "", mcptool.Errorf(toolerr.CodeInvalidArguments,
		"params.%s must be a string, number, boolean, or {\"type\": ..., \"value\": ...} (arrays and structs are not supported in v1)", name).With("argument", "params")
}

// integerText writes n as a whole number when it is exactly one INT64 can
// hold, however it is spelt — 1.0 as 1, 1e16 as 10000000000000000,
// 0.0001e4 as 1 — reading the literal's digits rather than going through
// float64, which would round 1.0000000000000001 to 1 and lose digits past
// 2^53. One pass over the literal: an INT64 has at most 19 digits, so
// nothing longer is expanded (big.Rat's cost grew with the square of the
// digits a caller sends).
func integerText(n json.Number) (string, bool) {
	s := n.String()
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mant, exp := s, 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant = s[:i]
		// The exponent is held to ±maxExponent: past it no literal a call can
		// carry has digits enough to bring the value back to a whole number
		// INT64 holds, and the arithmetic below cannot overflow.
		e, err := strconv.ParseInt(strings.TrimPrefix(s[i+1:], "+"), 10, 64)
		switch {
		case err != nil && strings.HasPrefix(s[i+1:], "-"), e < -maxExponent:
			e = -maxExponent
		case err != nil, e > maxExponent:
			e = maxExponent
		}
		exp = int(e)
	}
	intPart, frac, _ := strings.Cut(mant, ".")
	digits := strings.TrimLeft(intPart+frac, "0")
	if digits == "" {
		return "0", true
	}
	// value = digits × 10^scale
	scale := int64(exp) - int64(len(frac))
	trimmed := strings.TrimRight(digits, "0")
	scale += int64(len(digits) - len(trimmed))
	if scale < 0 || scale > 19-int64(len(trimmed)) {
		return "", false
	}
	text := trimmed + strings.Repeat("0", int(scale))
	if neg {
		text = "-" + text
	}
	i, err := strconv.ParseInt(text, 10, 64)
	return strconv.FormatInt(i, 10), err == nil
}

// maxExponent bounds the exponent integerText works with. A literal is at
// most a line of the transport (16 MiB), far fewer digits than 2^30, so an
// exponent beyond ±2^30 gives the same answer as ±2^30.
const maxExponent = 1 << 30

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// schemaOut flattens a TableSchema for the response.
type fieldOut struct {
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Mode        string     `json:"mode,omitempty"`
	Description string     `json:"description,omitempty"`
	Fields      []fieldOut `json:"fields,omitempty"`
}

func schemaOut(s *bq.TableSchema) []fieldOut {
	if s == nil {
		return nil
	}
	return fieldsOut(s.Fields)
}

func fieldsOut(fs []*bq.FieldSchema) []fieldOut {
	out := make([]fieldOut, 0, len(fs))
	for _, f := range fs {
		if f == nil {
			continue
		}
		o := fieldOut{Name: f.Name, Type: f.Type, Mode: f.Mode, Description: f.Description}
		if len(f.Fields) > 0 {
			o.Fields = fieldsOut(f.Fields)
		}
		out = append(out, o)
	}
	return out
}

func tableNames(refs []bq.TableRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.String())
	}
	return out
}

func routineNames(refs []bq.RoutineRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.String())
	}
	return out
}

func paramsOut(ps []bq.QueryParameter) []map[string]string {
	out := make([]map[string]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, map[string]string{"name": p.Name, "type": p.ParameterType.Type})
	}
	return out
}

func parseInt(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// msToRFC3339 renders a millisecond epoch string ("1788617399000") as RFC 3339.
func msToRFC3339(s string) string {
	if s == "" {
		return ""
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return s
	}
	return unixMilliRFC3339(n)
}

func daysFromMs(s string) float64 {
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return math.Round(float64(n)/86400000*100) / 100
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
