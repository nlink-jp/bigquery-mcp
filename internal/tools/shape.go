package tools

import (
	"bytes"
	"encoding/json"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
)

// envelopeReserve is the response bytes kept for everything that is not a
// row (schema, counters, warnings) when applying max_bytes.
const envelopeReserve = 4 << 10

// fitToBudget holds the whole response to maxBytes (ADR-0003: a budget for
// the serialised response). The shaper stops paging with envelopeReserve kept
// for what is not a row; a wide schema, the note or the warnings can need
// more, so the response is measured as it will be written and rows are taken
// off the end, marked truncated by max_bytes, until it fits — a single row
// wider than the budget included. When the rest alone (a wide schema) is over
// the budget, the response is the one that goes over it: it carries no rows,
// and if there were rows it is marked truncated by max_bytes.
func fitToBudget(rows []json.RawMessage, truncated bool, by string, maxBytes int64,
	build func([]json.RawMessage, bool, string) map[string]any) map[string]any {
	out := build(rows, truncated, by)
	for {
		size := encodedSize(out)
		if size <= maxBytes || len(rows) == 0 {
			return out
		}
		excess := size - maxBytes
		for len(rows) > 0 && excess > 0 {
			excess -= int64(len(rows[len(rows)-1])) + 1
			rows = rows[:len(rows)-1]
		}
		out = build(rows, true, "max_bytes")
	}
}

// encodedSize is the length of v on one line, < > & as written — the form
// mcptool sends.
func encodedSize(v any) int64 {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return 0
	}
	return int64(buf.Len()) - 1
}

// shaper is the sink of ADR-0003: it keeps rows while both caps hold and
// records which cap ended the result.
type shaper struct {
	maxRows  int
	maxBytes int64
	rows     []json.RawMessage
	size     int64
	// truncatedBy is "" while no cap was hit, else "max_rows" or "max_bytes".
	truncatedBy string
}

func newShaper(maxRows int, maxBytes int64) *shaper {
	if maxBytes > envelopeReserve {
		maxBytes -= envelopeReserve
	}
	return &shaper{maxRows: maxRows, maxBytes: maxBytes}
}

// sink is handed to bq.Query. It returns false when the next row would
// break a cap, which stops paging.
func (s *shaper) sink(r bq.Row) bool {
	if len(s.rows) >= s.maxRows {
		s.truncatedBy = "max_rows"
		return false
	}
	// One line, < > & as written: the form mcptool sends, so max_bytes counts
	// the bytes that go out.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(r)
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if err != nil {
		// A row that will not serialise is reported as such rather than
		// dropped silently.
		b = []byte(`{"_error":"row could not be serialised"}`)
	}
	next := s.size + int64(len(b)) + 1
	if len(s.rows) > 0 && next > s.maxBytes {
		s.truncatedBy = "max_bytes"
		return false
	}
	s.rows = append(s.rows, b)
	s.size = next
	if len(s.rows) >= s.maxRows {
		// The cap is reached exactly; whether that truncates depends on
		// total_rows, decided by the caller.
		return false
	}
	return true
}
