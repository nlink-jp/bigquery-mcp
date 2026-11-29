package toolerr_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// retryable is written only when true (mcptool's error; ADR-0006): absent
// means false. It was always written before.
func TestRetryableIsWrittenOnlyWhenTrue(t *testing.T) {
	base := mcptool.NewError(toolerr.CodeRateLimited, "slow down")
	b, _ := json.Marshal(base)
	if strings.Contains(string(b), "retryable") {
		t.Errorf("a non-retryable error writes retryable: %s", b)
	}
	r := base.AsRetryable()
	if base.Retryable || !r.Retryable {
		t.Error("AsRetryable must set the flag on a copy only")
	}
	b, _ = json.Marshal(r)
	if !strings.Contains(string(b), `"retryable":true`) {
		t.Errorf("retryable flag missing from JSON: %s", b)
	}
}

// Every code has a row in the documented list, and the list names no code
// twice: get_usage prints it, and an agent branches on these strings.
func TestEveryCodeIsDocumentedOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range toolerr.Codes {
		if c.Code == "" || seen[c.Code] {
			t.Errorf("code %q is empty or listed twice", c.Code)
		}
		seen[c.Code] = true
		if c.Cause == "" || c.Recovery == "" || c.Retryable == "" {
			t.Errorf("%s: a column is empty: %+v", c.Code, c)
		}
	}
	if !seen[toolerr.CodeInvalidArguments] {
		t.Error("invalid_arguments is not documented")
	}
}
