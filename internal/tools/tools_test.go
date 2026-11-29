package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
	"github.com/nlink-jp/bigquery-mcp/internal/config"
	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// fakeBQ scripts BigQuery responses per "METHOD path" and records calls.
type fakeBQ struct {
	handlers map[string]func(w http.ResponseWriter, r *http.Request)
	calls    []string
}

func (f *fakeBQ) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/jobs") {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if cfg, ok := body["configuration"].(map[string]any); ok && cfg["dryRun"] == true {
			key = "DRYRUN " + r.URL.Path
		} else {
			key = "INSERT " + r.URL.Path
		}
	}
	f.calls = append(f.calls, key)
	if h, ok := f.handlers[key]; ok {
		h(w, r)
		return
	}
	http.Error(w, `{"error":{"code":404,"message":"no handler for `+key+`","errors":[{"reason":"notFound"}]}}`, 404)
}

func (f *fakeBQ) reply(method, path string, status int, body string) {
	f.handlers[method+" "+path] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func (f *fakeBQ) count(key string) int {
	n := 0
	for _, c := range f.calls {
		if c == key {
			n++
		}
	}
	return n
}

// harness runs tools through an mcptool server populated by Register, so the
// JSON contract is what a client sees.
type harness struct {
	t    *testing.T
	fake *fakeBQ
	cfg  *config.Config
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	cfg := config.Default()
	cfg.ProjectID = "billing"
	return &harness{t: t, fake: &fakeBQ{handlers: map[string]func(http.ResponseWriter, *http.Request){}}, cfg: cfg}
}

// call sends one tools/call and returns the text of the first content
// block and the isError flag.
func (h *harness) call(tool string, args string) (string, bool) {
	h.t.Helper()
	srv := httptest.NewServer(h.fake)
	defer srv.Close()
	client := bq.NewForTest(srv.URL, srv.Client(), h.cfg.ProjectID, h.cfg.Location)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cl := openServer(h.t, func(t testing.TB) *mcptool.Server {
		s, err := mcptool.New(mcptool.Info{Name: "bigquery-mcp", Version: "test"}, mcptool.Options{Logger: logger})
		if err != nil {
			t.Fatal(err)
		}
		if err := Register(s, client, h.cfg, logger); err != nil {
			t.Fatal(err)
		}
		return s
	})
	return callText(h.t, cl, tool, args)
}

func (h *harness) callJSON(tool, args string) (map[string]any, bool) {
	h.t.Helper()
	text, isErr := h.call(tool, args)
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		h.t.Fatalf("result is not JSON: %q", text)
	}
	return m, isErr
}

func (h *harness) expectError(tool, args, code string) map[string]any {
	h.t.Helper()
	m, isErr := h.callJSON(tool, args)
	if !isErr {
		h.t.Fatalf("expected isError for %s %s, got %v", tool, args, m)
	}
	if m["code"] != code {
		h.t.Fatalf("expected code %s, got %v (%v)", code, m["code"], m["message"])
	}
	// retryable is written only when true (ADR-0006): absent means false.
	if r, ok := m["retryable"]; ok && r != true {
		h.t.Fatalf("retryable is written but not true: %v", m)
	}
	return m
}

const dryRunOK = `{"jobReference":{"projectId":"billing","jobId":"dry","location":"US"},"status":{"state":"DONE"},
	"statistics":{"query":{"statementType":"SELECT","totalBytesProcessed":"1000","referencedTables":[{"projectId":"p","datasetId":"d","tableId":"t"}],
	"schema":{"fields":[{"name":"email","type":"STRING"},{"name":"cnt","type":"INTEGER"}]}}}}`

func rowsJSON(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"f":[{"v":"u%d@x"},{"v":"%d"}]}`, i, i)
	}
	return b.String()
}

// runOK scripts the three calls of a successful run: the named job insert,
// one results page, and the statistics read.
func (h *harness) runOK(n int, total int) {
	h.fake.reply("INSERT", "/projects/billing/jobs", 200, `{"jobReference":{"projectId":"billing","jobId":"bqmcp-test-1","location":"US"},"status":{"state":"RUNNING"}}`)
	h.fake.reply("GET", "/projects/billing/queries/bqmcp-test-1", 200, fmt.Sprintf(`{"jobReference":{"jobId":"bqmcp-test-1","location":"US"},"jobComplete":true,
		"schema":{"fields":[{"name":"email","type":"STRING"},{"name":"cnt","type":"INTEGER"}]},"rows":[%s],"totalRows":"%d","totalBytesProcessed":"1000"}`, rowsJSON(n), total))
	h.fake.reply("GET", "/projects/billing/jobs/bqmcp-test-1", 200, `{"statistics":{"query":{"statementType":"SELECT","totalBytesBilled":"10485760","cacheHit":false,"totalSlotMs":"3"}}}`)
}

func TestQueryHappyPathWithWarning(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	// The table is 1000 bytes and the estimate is 1000 bytes: nothing was pruned.
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{"tableReference":{"projectId":"p","datasetId":"d","tableId":"t"},"numBytes":"1000","timePartitioning":{"type":"DAY","field":"event_date"}}`)
	h.runOK(2, 2)
	m, isErr := h.callJSON("query", `{"query":"SELECT email, COUNT(*) cnt FROM p.d.t GROUP BY 1"}`)
	if isErr {
		t.Fatalf("unexpected error: %v", m)
	}
	rows := m["rows"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["email"] != "u0@x" || rows[1].(map[string]any)["cnt"] != float64(1) {
		t.Errorf("rows = %v", rows)
	}
	if m["truncated"] != false || m["total_rows"] != float64(2) || m["job_id"] != "bqmcp-test-1" || m["bytes_billed"] != float64(10485760) {
		t.Errorf("meta = %v", m)
	}
	w := m["warnings"].([]any)
	if len(w) != 1 || !strings.Contains(w[0].(string), "event_date") {
		t.Errorf("expected a partition warning, got %v", w)
	}
	if h.fake.calls[0] != "DRYRUN /projects/billing/jobs" || h.fake.count("INSERT /projects/billing/jobs") != 1 {
		t.Errorf("dry run must precede the run: %v", h.fake.calls)
	}
}

func TestQueryNoWarningWhenPartitionsWerePruned(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	// The table is 50 KB and the estimate is 1000 bytes: the filter pruned.
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{"tableReference":{"projectId":"p","datasetId":"d","tableId":"t"},"numBytes":"50000","timePartitioning":{"type":"DAY","field":"event_date"}}`)
	h.runOK(1, 1)
	m, _ := h.callJSON("query", `{"query":"SELECT 1 FROM p.d.t WHERE event_date = '2026-09-05'"}`)
	if _, has := m["warnings"]; has {
		t.Errorf("no warning expected when the estimate is below the table size: %v", m["warnings"])
	}
}

func TestImpreciseEstimateWarns(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, strings.Replace(dryRunOK, `"totalBytesProcessed":"1000"`, `"totalBytesProcessed":"1000","totalBytesProcessedAccuracy":"LOWER_BOUND"`, 1))
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{"numBytes":"50000"}`)
	m, _ := h.callJSON("dry_run", `{"query":"SELECT 1 FROM p.d.t"}`)
	w, _ := m["warnings"].([]any)
	if len(w) != 1 || !strings.Contains(w[0].(string), "LOWER_BOUND") || m["accuracy"] != "LOWER_BOUND" {
		t.Errorf("%v", m)
	}
}

func TestGateRefusesNonSelectBeforeRunning(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, strings.Replace(dryRunOK, `"SELECT"`, `"SCRIPT"`, 1))
	m := h.expectError("query", `{"query":"BEGIN SELECT 1; END"}`, toolerr.CodeStatementNotAllowed)
	if m["details"].(map[string]any)["statement_type"] != "SCRIPT" {
		t.Errorf("details = %v", m["details"])
	}
	if h.fake.count("INSERT /projects/billing/jobs") != 0 {
		t.Errorf("a refused statement must never reach jobs.query: %v", h.fake.calls)
	}
}

func TestGateRefusesOverBudget(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytesBilled = config.MinBytesBilled                                                                                                            // 10 MiB
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, strings.Replace(dryRunOK, `"totalBytesProcessed":"1000"`, `"totalBytesProcessed":"10485761"`, 1)) // one byte over: rounds up to 11 MiB
	m := h.expectError("query", `{"query":"SELECT * FROM p.d.t"}`, toolerr.CodeBudgetExceeded)
	d := m["details"].(map[string]any)
	if d["bytes_processed"] != float64(10485761) || d["bytes_billed_estimate"] != float64(11<<20) || d["budget_bytes"] != float64(config.MinBytesBilled) || m["retryable"] != nil {
		t.Errorf("%v", m)
	}
	if h.fake.count("INSERT /projects/billing/jobs") != 0 {
		t.Errorf("over-budget query must not run")
	}
}

func TestGateEnforcesAllowlist(t *testing.T) {
	h := newHarness(t)
	h.cfg.Datasets = []string{"p.other", "q.*"}
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK) // references p.d.t
	m := h.expectError("query", `{"query":"SELECT 1 FROM p.d.t"}`, toolerr.CodeDatasetNotAllowed)
	if m["details"].(map[string]any)["table"] != "p.d.t" {
		t.Errorf("%v", m)
	}
	// Wildcard project passes.
	h.cfg.Datasets = []string{"p.*"}
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(1, 1)
	if _, isErr := h.callJSON("query", `{"query":"SELECT 1 FROM p.d.t"}`); isErr {
		t.Errorf("p.* should allow p.d.t")
	}
	// A routine outside the list is refused even when its tables are inside.
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, strings.Replace(dryRunOK, `"referencedTables"`, `"referencedRoutines":[{"projectId":"q","datasetId":"fn","routineId":"tvf"}],"referencedTables"`, 1))
	m = h.expectError("query", `{"query":"SELECT * FROM q.fn.tvf()"}`, toolerr.CodeDatasetNotAllowed)
	if m["details"].(map[string]any)["routine"] != "q.fn.tvf" {
		t.Errorf("%v", m)
	}
}

func TestTruncationByMaxRows(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(10, 10)
	m, isErr := h.callJSON("query", `{"query":"SELECT * FROM p.d.t","max_rows":3}`)
	if isErr {
		t.Fatalf("%v", m)
	}
	if m["truncated"] != true || m["truncated_by"] != "max_rows" || m["returned_rows"] != float64(3) || m["total_rows"] != float64(10) {
		t.Errorf("%v", m)
	}
	if !strings.Contains(m["note"].(string), "3 of 10 rows") {
		t.Errorf("note = %v", m["note"])
	}
}

func TestExactCapIsNotTruncation(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(3, 3)
	m, _ := h.callJSON("query", `{"query":"SELECT * FROM p.d.t","max_rows":3}`)
	if m["truncated"] != false || m["returned_rows"] != float64(3) {
		t.Errorf("three rows with max_rows 3 and total 3 is complete: %v", m)
	}
}

func TestTruncationByMaxBytes(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytes = envelopeReserve + 80 // room for roughly two rows of ~25 bytes
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(10, 10)
	m, isErr := h.callJSON("query", `{"query":"SELECT * FROM p.d.t"}`)
	if isErr {
		t.Fatalf("%v", m)
	}
	if m["truncated"] != true || m["truncated_by"] != "max_bytes" {
		t.Errorf("%v", m)
	}
	n := int(m["returned_rows"].(float64))
	if n < 1 || n >= 10 {
		t.Errorf("returned %d rows", n)
	}
}

func TestMaxRowsCeilingAndUnknownArgument(t *testing.T) {
	h := newHarness(t)
	m := h.expectError("query", `{"query":"SELECT 1","max_rows":999999}`, toolerr.CodeInvalidArguments)
	if m["details"].(map[string]any)["hard_max_rows"] != float64(config.DefaultHardMaxRows) {
		t.Errorf("%v", m)
	}
	h.expectError("query", `{"query":"SELECT 1","max_row":5}`, toolerr.CodeInvalidArguments)
	if m := h.expectError("query", `{}`, toolerr.CodeMissingArgument); m["details"].(map[string]any)["argument"] != "query" {
		t.Errorf("missing query: %v", m)
	}
	if m := h.expectError("dry_run", `{"query":"SELECT 1","max_rows":5}`, toolerr.CodeInvalidArguments); m["message"] != `unknown argument "max_rows"` {
		t.Errorf("dry_run max_rows: %v", m)
	}
	if len(h.fake.calls) != 0 {
		t.Errorf("argument errors must not reach BigQuery: %v", h.fake.calls)
	}
}

func TestDryRunVerdictIsDataNotError(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytesBilled = config.MinBytesBilled
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, strings.Replace(dryRunOK, `"totalBytesProcessed":"1000"`, `"totalBytesProcessed":"20971520"`, 1))
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{"tableReference":{"projectId":"p","datasetId":"d","tableId":"t"},"numBytes":"20971520","timePartitioning":{"type":"DAY","field":"event_date"}}`)
	m, isErr := h.callJSON("dry_run", `{"query":"SELECT * FROM p.d.t"}`)
	if isErr {
		t.Fatalf("dry_run reports the verdict as data: %v", m)
	}
	if m["allowed"] != false || m["denied_by"] != toolerr.CodeBudgetExceeded || m["within_budget"] != false || m["statement_type"] != "SELECT" {
		t.Errorf("%v", m)
	}
	if rt := m["referenced_tables"].([]any); len(rt) != 1 || rt[0] != "p.d.t" {
		t.Errorf("%v", m["referenced_tables"])
	}
	if len(m["warnings"].([]any)) != 1 {
		t.Errorf("expected warning")
	}
	if h.fake.count("INSERT /projects/billing/jobs") != 0 {
		t.Errorf("dry_run must not run the query")
	}
}

func TestBigQueryErrorsPassThroughContract(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 403, `{"error":{"code":403,"message":"Access Denied: Table p:d.t","errors":[{"reason":"accessDenied"}]}}`)
	m := h.expectError("query", `{"query":"SELECT 1 FROM p.d.t"}`, toolerr.CodeAccessDenied)
	if m["retryable"] != nil || m["details"].(map[string]any)["reason"] != "accessDenied" {
		t.Errorf("%v", m)
	}
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 400, `{"error":{"code":400,"message":"Syntax error: Unexpected end of script at [1:7]","errors":[{"reason":"invalidQuery","location":"query"}]}}`)
	m = h.expectError("dry_run", `{"query":"SELECT"}`, toolerr.CodeInvalidQuery)
	if !strings.Contains(m["message"].(string), "[1:7]") {
		t.Errorf("message should carry BigQuery's text: %v", m["message"])
	}
}

func TestParamsAreForwardedNamed(t *testing.T) {
	h := newHarness(t)
	var body map[string]any
	h.fake.handlers["DRYRUN /projects/billing/jobs"] = func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(dryRunOK))
	}
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(1, 1)
	if _, isErr := h.callJSON("query", `{"query":"SELECT @n, @s, @b, @f","params":{"n":3,"s":"x","b":true,"f":1.5}}`); isErr {
		t.Fatal("unexpected error")
	}
	types := map[string]string{}
	extract := func() {
		q := body["configuration"].(map[string]any)["query"].(map[string]any)
		if q["parameterMode"] != "NAMED" {
			t.Errorf("parameterMode = %v", q["parameterMode"])
		}
		types = map[string]string{}
		for _, p := range q["queryParameters"].([]any) {
			pm := p.(map[string]any)
			types[pm["name"].(string)] = pm["parameterType"].(map[string]any)["type"].(string)
		}
	}
	extract()
	want := map[string]string{"n": "INT64", "s": "STRING", "b": "BOOL", "f": "FLOAT64"}
	for k, v := range want {
		if types[k] != v {
			t.Errorf("param %s type = %q, want %q", k, types[k], v)
		}
	}
	h.expectError("query", `{"query":"SELECT @a","params":{"a":[1,2]}}`, toolerr.CodeInvalidArguments)
	h.expectError("query", `{"query":"SELECT @a","params":{"a":{"type":"ARRAY","value":"x"}}}`, toolerr.CodeInvalidArguments)
	if _, isErr := h.callJSON("query", `{"query":"SELECT @d","params":{"d":{"type":"date","value":"2026-09-05"}}}`); isErr {
		t.Fatal("explicit typed parameter should be accepted")
	}
	extract()
	if types["d"] != "DATE" {
		t.Errorf("explicit type not forwarded: %v", types)
	}
}

func TestDescribeTable(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("GET", "/projects/billing/datasets/d/tables/t", 200, `{"tableReference":{"projectId":"billing","datasetId":"d","tableId":"t"},"type":"TABLE","numRows":"42","numBytes":"2048",
		"schema":{"fields":[{"name":"a","type":"STRING","mode":"NULLABLE"},{"name":"r","type":"RECORD","fields":[{"name":"x","type":"INTEGER"}]}]},
		"timePartitioning":{"type":"DAY","field":"a","expirationMs":"34560000000","requirePartitionFilter":true},"clustering":{"fields":["a"]},
		"creationTime":"1788617399000","lastModifiedTime":"1788617399000","location":"US"}`)
	m, isErr := h.callJSON("describe_table", `{"dataset":"d","table":"t"}`)
	if isErr {
		t.Fatalf("%v", m)
	}
	p := m["partition"].(map[string]any)
	if p["column"] != "a" || p["kind"] != "time" || p["granularity"] != "DAY" || p["expiration_days"] != float64(400) || p["require_filter"] != true {
		t.Errorf("partition = %v", p)
	}
	if m["num_rows"] != float64(42) || m["size"] != "2.0 KiB" || m["created"] != "2026-09-05T14:09:59Z" {
		t.Errorf("%v", m)
	}
	sch := m["schema"].([]any)
	if len(sch) != 2 || len(sch[1].(map[string]any)["fields"].([]any)) != 1 {
		t.Errorf("schema = %v", sch)
	}
	if m := h.expectError("describe_table", `{"dataset":"d"}`, toolerr.CodeMissingArgument); m["message"] != `missing required argument "table"` {
		t.Errorf("missing table: %v", m)
	}
	if m := h.expectError("describe_table", `{"dataset":"d","table":"  "}`, toolerr.CodeInvalidArguments); m["message"] != "table is required" || m["details"].(map[string]any)["argument"] != "table" {
		t.Errorf("blank table: %v", m)
	}
}

func TestListDatasetsAndTables(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("GET", "/projects/billing/datasets", 200, `{"datasets":[{"datasetReference":{"projectId":"billing","datasetId":"a"},"location":"US"},{"datasetReference":{"projectId":"billing","datasetId":"b"}}]}`)
	m, _ := h.callJSON("list_datasets", `{}`)
	if m["count"] != float64(2) || m["project"] != "billing" {
		t.Errorf("%v", m)
	}
	h.fake.reply("GET", "/projects/other/datasets/a/tables", 200, `{"tables":[{"tableReference":{"projectId":"other","datasetId":"a","tableId":"t"},"type":"TABLE","timePartitioning":{"type":"DAY"}}]}`)
	m, _ = h.callJSON("list_tables", `{"dataset":"a","project":"other"}`)
	ts := m["tables"].([]any)
	if m["count"] != float64(1) || ts[0].(map[string]any)["partition_column"] != "_PARTITIONTIME" {
		t.Errorf("%v", m)
	}
	h.fake.reply("GET", "/projects/billing/datasets/none/tables", 404, `{"error":{"code":404,"message":"Not found: Dataset billing:none","errors":[{"reason":"notFound"}]}}`)
	h.expectError("list_tables", `{"dataset":"none"}`, toolerr.CodeNotFound)
}

func TestGetUsageDocument(t *testing.T) {
	h := newHarness(t)
	h.cfg.Datasets = []string{"p.d"}
	text, isErr := h.call("get_usage", `{}`)
	if isErr {
		t.Fatal("get_usage errored")
	}
	for _, want := range []string{"billing", "p.d", "retryable", "max_rows", "10.0 GiB"} {
		if !strings.Contains(text, want) {
			t.Errorf("usage document lacks %q", want)
		}
	}
	for _, c := range toolerr.Codes {
		if !strings.Contains(text, c.Code) {
			t.Errorf("usage document lacks documented code %q", c.Code)
		}
	}
}

func TestBilledEstimate(t *testing.T) {
	one := &bq.DryRunResult{TotalBytesProcessed: 1000, ReferencedTables: []bq.TableRef{{}}}
	if got := billedEstimate(one); got != config.MinBytesBilled {
		t.Errorf("small scans bill the 10 MiB minimum, got %d", got)
	}
	two := &bq.DryRunResult{TotalBytesProcessed: 1000, ReferencedTables: []bq.TableRef{{}, {}}}
	if got := billedEstimate(two); got != 2*config.MinBytesBilled {
		t.Errorf("two tables bill 20 MiB minimum, got %d", got)
	}
	big := &bq.DryRunResult{TotalBytesProcessed: 3<<30 + 1, ReferencedTables: []bq.TableRef{{}}}
	if got := billedEstimate(big); got != 3<<30+1<<20 {
		t.Errorf("bytes round up to the next MiB, got %d", got)
	}
}

func TestShaperAccounting(t *testing.T) {
	s := newShaper(2, 1<<20)
	if !s.sink(bq.Row{"a": 1}) {
		t.Fatal("first row must be accepted with room to spare")
	}
	if s.sink(bq.Row{"a": 2}) {
		t.Fatal("reaching max_rows returns false")
	}
	if s.truncatedBy != "" || len(s.rows) != 2 {
		t.Errorf("at the cap nothing is truncated yet: %+v", s)
	}
	if s.sink(bq.Row{"a": 3}) || s.truncatedBy != "max_rows" || len(s.rows) != 2 {
		t.Errorf("a row past the cap marks max_rows: %+v", s)
	}
	b := newShaper(100, envelopeReserve+30)
	if !b.sink(bq.Row{"k": "0123456789"}) { // ~20 bytes
		t.Fatal("first row always fits")
	}
	if b.sink(bq.Row{"k": "0123456789"}) || b.truncatedBy != "max_bytes" || len(b.rows) != 1 {
		t.Errorf("second row over the byte budget marks max_bytes: %+v", b)
	}
}

// A query cancelled while its partition lookup runs stops there — no job is
// inserted — and dry_run answers the cancellation rather than a verdict
// without warnings (server-migration §5: a later stage, not only the first).
func TestACallCancelledAtThePartitionLookupStops(t *testing.T) {
	for _, tool := range []string{"query", "dry_run"} {
		t.Run(tool, func(t *testing.T) {
			h := newHarness(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
			h.fake.handlers["GET /projects/p/datasets/d/tables/t"] = func(w http.ResponseWriter, r *http.Request) {
				cancel() // the caller gives up while the table is read
				time.Sleep(50 * time.Millisecond)
				_, _ = w.Write([]byte(`{"numBytes":"1000"}`))
			}
			h.runOK(1, 1)
			srv := httptest.NewServer(h.fake)
			defer srv.Close()
			d := &deps{client: bq.NewForTest(srv.URL, srv.Client(), h.cfg.ProjectID, h.cfg.Location), cfg: h.cfg,
				logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			var out any
			var err error
			if tool == "dry_run" {
				out, err = d.dryRun(ctx, dryRunArgs{Query: "SELECT email FROM p.d.t"})
			} else {
				out, err = d.query(ctx, sqlArgs{Query: "SELECT email FROM p.d.t"})
			}
			var te *mcptool.Error
			if !errors.As(err, &te) || te.Code != toolerr.CodeTimeout {
				t.Fatalf("%s = %v, %v; want the cancellation", tool, out, err)
			}
			if n := h.fake.count("INSERT /projects/billing/jobs"); n != 0 {
				t.Errorf("a cancelled %s inserted %d jobs", tool, n)
			}
		})
	}
}

// Every refusal made before BigQuery is asked, answered whole: code, message
// and details. None of them reaches the fake.
func TestRefusalsAreAnsweredWhole(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ tool, args, want string }{
		{"list_tables", `{}`, `{"code":"missing_argument","message":"missing required argument \"dataset\"","details":{"argument":"dataset"}}`},
		{"describe_table", `{"table":"t"}`, `{"code":"missing_argument","message":"missing required argument \"dataset\"","details":{"argument":"dataset"}}`},
		{"dry_run", `{}`, `{"code":"missing_argument","message":"missing required argument \"query\"","details":{"argument":"query"}}`},
		{"list_datasets", `{"project":"  "}`, `{"code":"invalid_arguments","message":"project is blank; omit it to use the configured default","details":{"argument":"project"}}`},
		{"list_tables", `{"dataset":"d","project":"\t"}`, `{"code":"invalid_arguments","message":"project is blank; omit it to use the configured default","details":{"argument":"project"}}`},
		{"describe_table", `{"dataset":"d","table":"t","project":" "}`, `{"code":"invalid_arguments","message":"project is blank; omit it to use the configured default","details":{"argument":"project"}}`},
		{"query", `{"query":"SELECT @a","params":{"a":null}}`, `{"code":"invalid_arguments","message":"params.a is null; a parameter carries a value — write NULL in the SQL instead","details":{"argument":"params"}}`},
		{"query", `{"query":"SELECT @a","params":{"a":{"type":"DATE","value":null}}}`, `{"code":"invalid_arguments","message":"params.a has no value; write NULL in the SQL instead","details":{"argument":"params"}}`},
		{"list_tables", `{"dataset":" "}`, `{"code":"invalid_arguments","message":"dataset is required","details":{"argument":"dataset"}}`},
		{"describe_table", `{"dataset":"d","table":""}`, `{"code":"invalid_arguments","message":"table is required","details":{"argument":"table"}}`},
		{"query", `{"query":"\t"}`, `{"code":"invalid_arguments","message":"query is required","details":{"argument":"query"}}`},
		{"dry_run", `{"query":""}`, `{"code":"invalid_arguments","message":"query is required","details":{"argument":"query"}}`},
		{"query", `{"query":"SELECT 1","max_rows":0}`, `{"code":"invalid_arguments","message":"max_rows must be at least 1","details":{"argument":"max_rows"}}`},
		{"query", `{"query":"SELECT 1","max_rows":999999}`, `{"code":"invalid_arguments","message":"max_rows 999999 is above this server's ceiling of 50000; aggregate or filter in SQL instead","details":{"argument":"max_rows","hard_max_rows":50000}}`},
		{"dry_run", `{"query":"SELECT 1","max_rows":5}`, `{"code":"invalid_arguments","message":"unknown argument \"max_rows\"","details":{"argument":"max_rows"}}`},
		{"query", `{"query":"SELECT @a","params":{"a":[1]}}`, `{"code":"invalid_arguments","message":"params.a must be a string, number, boolean, or {\"type\": ..., \"value\": ...} (arrays and structs are not supported in v1)","details":{"argument":"params"}}`},
		{"query", `{"query":"SELECT @a","params":{"a":{"type":"STRUCT","value":"x"}}}`, `{"code":"invalid_arguments","message":"params.a: type \"STRUCT\" is not a supported scalar type (BIGNUMERIC, BOOL, BYTES, DATE, DATETIME, FLOAT64, GEOGRAPHY, INT64, JSON, NUMERIC, STRING, TIME, TIMESTAMP)","details":{"argument":"params"}}`},
		{"query", `{"query":"SELECT @a","params":{"a":{"type":"DATE","value":[1]}}}`, `{"code":"invalid_arguments","message":"params.a: value must be a string, number or boolean","details":{"argument":"params"}}`},
	} {
		if text, isErr := h.call(tc.tool, tc.args); !isErr || text != tc.want {
			t.Errorf("%s %s:\n got %s\nwant %s", tc.tool, tc.args, text, tc.want)
		}
	}
	if len(h.fake.calls) != 0 {
		t.Errorf("a refusal reached BigQuery: %v", h.fake.calls)
	}
}

// A row's value arrives as mcptool writes it — < > & as written — and the
// byte budget counts those bytes.
func TestRowsAreWrittenUnescaped(t *testing.T) {
	s := newShaper(10, 1<<20)
	s.sink(bq.Row{"email": "a<b&c>"})
	if len(s.rows) != 1 || string(s.rows[0]) != `{"email":"a<b&c>"}` || s.size != int64(len(`{"email":"a<b&c>"}`))+1 {
		t.Errorf("rows %q, size %d", s.rows, s.size)
	}
}

// A retryable failure says so at the tool: BigQuery's backendError, after
// the server's own retry, arrives with retryable true.
func TestARetryableFailureSaysSo(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 500, `{"error":{"code":500,"message":"Backend error","errors":[{"reason":"backendError"}]}}`)
	m := h.expectError("query", `{"query":"SELECT 1"}`, toolerr.CodeBackendError)
	if m["retryable"] != true {
		t.Errorf("retryable = %v, want true: %v", m["retryable"], m)
	}
}

// tools/list shows the tools in Register's order, which get_usage's table
// follows.
func TestToolsAreListedInRegistrationOrder(t *testing.T) {
	var got []string
	for _, tl := range registeredTools(t) {
		got = append(got, tl.Name)
	}
	if strings.Join(got, ",") != "list_datasets,list_tables,describe_table,dry_run,query,get_usage" {
		t.Errorf("tools/list order %v", got)
	}
}

// A number does not go through float64's formatting: an integer past 2^53
// keeps its digits, an explicit INT64 is a whole number (1000000 used to go
// as "1e+06", which is no INT64, and 1.0 stays "1"), and NUMERIC goes as
// written.
func TestParamNumbersKeepTheirValue(t *testing.T) {
	ps, err := buildParams(map[string]json.RawMessage{
		"big":   json.RawMessage(`9007199254740993`),
		"i":     json.RawMessage(`{"type":"INT64","value":1000000}`),
		"ione":  json.RawMessage(`{"type":"INT64","value":1.0}`),
		"iexp":  json.RawMessage(`{"type":"INT64","value":1e3}`),
		"n":     json.RawMessage(`{"type":"NUMERIC","value":123456789012345678901234567.891}`),
		"one":   json.RawMessage(`1.0`),
		"thou":  json.RawMessage(`1e3`),
		"zero":  json.RawMessage(`-0`),
		"half":  json.RawMessage(`1.5`),
		"huge":  json.RawMessage(`100000000000000000000`),
		"e16":   json.RawMessage(`1e16`),
		"i16":   json.RawMessage(`{"type":"INT64","value":1e16}`),
		"ifrac": json.RawMessage(`{"type":"INT64","value":9007199254740993.0}`),
		"izero": json.RawMessage(`{"type":"INT64","value":0e1000000000}`),
		"lead":  json.RawMessage(`{"type":"INT64","value":0.` + strings.Repeat("0", 500) + `1e501}`),
		"trail": json.RawMessage(`{"type":"INT64","value":1` + strings.Repeat("0", 500) + `e-500}`),
		"min":   json.RawMessage(`{"type":"INT64","value":-9223372036854775808.0}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range ps {
		got[p.Name] = p.ParameterType.Type + " " + p.ParameterValue.Value
	}
	want := map[string]string{
		"big": "INT64 9007199254740993", "i": "INT64 1000000", "ione": "INT64 1", "iexp": "INT64 1000",
		"n":   "NUMERIC 123456789012345678901234567.891",
		"one": "INT64 1", "thou": "INT64 1000", "zero": "INT64 0", "half": "FLOAT64 1.5",
		"huge": "FLOAT64 1e+20", "e16": "INT64 10000000000000000", "i16": "INT64 10000000000000000",
		"ifrac": "INT64 9007199254740993", "izero": "INT64 0",
		"lead": "INT64 1", "trail": "INT64 1", "min": "INT64 -9223372036854775808",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
	for raw, want := range map[string]string{
		`{"type":"INT64","value":1.5}`:                         "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1e19}`:                        "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1.0000000000000001}`:          "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1e-400}`:                      "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1e1000000000}`:                "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1e9223372036854775807}`:       "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":0.5e-9223372036854775808}`:    "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":1e99999999999999999999999}`:   "params.x: an INT64 value must be a whole number within the INT64 range",
		`{"type":"INT64","value":10e-99999999999999999999999}`: "params.x: an INT64 value must be a whole number within the INT64 range",
		`1e400`: "params.x is a number outside the range of FLOAT64; give it in the explicit NUMERIC or BIGNUMERIC form, or as a string",
	} {
		_, err := buildParams(map[string]json.RawMessage{"x": json.RawMessage(raw)})
		var te *mcptool.Error
		if !errors.As(err, &te) || te.Code != toolerr.CodeInvalidArguments || te.Message != want {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
}

// wideReply answers the query with a schema of n described columns and the
// given rows, so what is not a row can outweigh envelopeReserve.
func (h *harness) wideReply(n int, rows int) {
	var fields, cells []string
	for i := 0; i < n; i++ {
		fields = append(fields, fmt.Sprintf(`{"name":"c%d","type":"STRING","description":"%s"}`, i, strings.Repeat("d", 60)))
		cells = append(cells, `{"v":"x"}`)
	}
	var rs []string
	for i := 0; i < rows; i++ {
		rs = append(rs, `{"f":[`+strings.Join(cells, ",")+`]}`)
	}
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.fake.reply("INSERT", "/projects/billing/jobs", 200, `{"jobReference":{"projectId":"billing","jobId":"bqmcp-test-1","location":"US"},"status":{"state":"RUNNING"}}`)
	h.fake.reply("GET", "/projects/billing/queries/bqmcp-test-1", 200, fmt.Sprintf(`{"jobReference":{"jobId":"bqmcp-test-1","location":"US"},"jobComplete":true,
		"schema":{"fields":[%s]},"rows":[%s],"totalRows":"%d","totalBytesProcessed":"1000"}`, strings.Join(fields, ","), strings.Join(rs, ","), rows))
	h.fake.reply("GET", "/projects/billing/jobs/bqmcp-test-1", 200, `{"statistics":{"query":{"statementType":"SELECT","totalBytesBilled":"10485760","cacheHit":false,"totalSlotMs":"3"}}}`)
}

// max_bytes holds the whole response (ADR-0003), not only its rows: with a
// schema wider than envelopeReserve, rows come off the end until the
// response fits, and the counts and the note say how many are left.
func TestTheWholeResponseStaysUnderMaxBytes(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytes = 12 << 10
	h.wideReply(80, 20) // a ~7 KiB schema, rows of ~0.6 KiB
	text, isErr := h.call("query", `{"query":"SELECT * FROM p.d.t"}`)
	if isErr {
		t.Fatal(text)
	}
	if int64(len(text)) > h.cfg.MaxBytes {
		t.Errorf("the response is %d bytes, over max_bytes %d", len(text), h.cfg.MaxBytes)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err)
	}
	n := len(m["rows"].([]any))
	if n < 1 || n >= 20 || m["returned_rows"] != float64(n) || m["truncated_by"] != "max_bytes" ||
		m["note"] != fmt.Sprintf("%d of 20 rows returned (stopped by max_bytes). Select fewer or narrower columns, narrow the query with WHERE, or aggregate in SQL; the byte budget is the operator's [results] max_bytes.", n) {
		t.Errorf("%d rows, %v %v %v", n, m["returned_rows"], m["truncated_by"], m["note"])
	}
}

// When what is not a row is over the budget by itself, the response carries
// no rows and says it was stopped by max_bytes.
func TestASchemaOverTheBudgetLeavesNoRows(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytes = envelopeReserve + 1024
	h.wideReply(80, 3)
	m, isErr := h.callJSON("query", `{"query":"SELECT * FROM p.d.t"}`)
	if isErr {
		t.Fatal(m)
	}
	if len(m["rows"].([]any)) != 0 || m["truncated"] != true || m["truncated_by"] != "max_bytes" {
		t.Errorf("%v %v %v", m["rows"], m["truncated"], m["truncated_by"])
	}
}

// A row value with < > & reaches the client as written, end to end.
func TestQueryRowsArriveUnescaped(t *testing.T) {
	h := newHarness(t)
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.fake.reply("INSERT", "/projects/billing/jobs", 200, `{"jobReference":{"projectId":"billing","jobId":"bqmcp-test-1","location":"US"},"status":{"state":"RUNNING"}}`)
	h.fake.reply("GET", "/projects/billing/queries/bqmcp-test-1", 200, `{"jobReference":{"jobId":"bqmcp-test-1","location":"US"},"jobComplete":true,
		"schema":{"fields":[{"name":"email","type":"STRING"}]},"rows":[{"f":[{"v":"a<b&c>"}]}],"totalRows":"1","totalBytesProcessed":"1000"}`)
	h.fake.reply("GET", "/projects/billing/jobs/bqmcp-test-1", 200, `{"statistics":{"query":{"statementType":"SELECT","totalBytesBilled":"10485760","cacheHit":false,"totalSlotMs":"3"}}}`)
	text, isErr := h.call("query", `{"query":"SELECT email FROM p.d.t"}`)
	if isErr || !strings.Contains(text, `"email":"a<b&c>"`) || strings.Contains(text, "u003c") {
		t.Errorf("isError %v, %s", isErr, text)
	}
}

// A single row wider than the budget is not returned: the response says it
// stopped at max_bytes with none of the rows.
func TestARowWiderThanTheBudgetIsNotReturned(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytes = envelopeReserve + 512
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.fake.reply("INSERT", "/projects/billing/jobs", 200, `{"jobReference":{"projectId":"billing","jobId":"bqmcp-test-1","location":"US"},"status":{"state":"RUNNING"}}`)
	h.fake.reply("GET", "/projects/billing/queries/bqmcp-test-1", 200, `{"jobReference":{"jobId":"bqmcp-test-1","location":"US"},"jobComplete":true,
		"schema":{"fields":[{"name":"blob","type":"STRING"}]},"rows":[{"f":[{"v":"`+strings.Repeat("x", 8<<10)+`"}]}],"totalRows":"1","totalBytesProcessed":"1000"}`)
	h.fake.reply("GET", "/projects/billing/jobs/bqmcp-test-1", 200, `{"statistics":{"query":{"statementType":"SELECT","totalBytesBilled":"10485760","cacheHit":false,"totalSlotMs":"3"}}}`)
	text, isErr := h.call("query", `{"query":"SELECT blob FROM p.d.t"}`)
	if isErr || int64(len(text)) > h.cfg.MaxBytes {
		t.Fatalf("isError %v, %d bytes", isErr, len(text))
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(text), &m)
	if len(m["rows"].([]any)) != 0 || m["truncated_by"] != "max_bytes" || m["total_rows"] != float64(1) {
		t.Errorf("%v", m)
	}
}

// At the max_rows ceiling the note does not suggest raising it.
func TestTheNoteAtTheCeilingDoesNotSuggestRaisingMaxRows(t *testing.T) {
	h := newHarness(t)
	h.cfg.DefaultMaxRows, h.cfg.HardMaxRows = 2, 2
	h.fake.reply("DRYRUN", "/projects/billing/jobs", 200, dryRunOK)
	h.fake.reply("GET", "/projects/p/datasets/d/tables/t", 200, `{}`)
	h.runOK(2, 10)
	m, isErr := h.callJSON("query", `{"query":"SELECT * FROM p.d.t"}`)
	if isErr || m["note"] != "2 of 10 rows returned (stopped by max_rows). Narrow the query with WHERE or aggregate in SQL; max_rows is already at this server's ceiling of 2." {
		t.Errorf("%v", m["note"])
	}
}

// A literal of four million digits is read in one pass, not expanded: an INT64
// has at most 19 digits.
func TestALongNumberIsReadInOnePass(t *testing.T) {
	long := "1." + strings.Repeat("7", 1<<22)
	start := time.Now()
	_, err := buildParams(map[string]json.RawMessage{"x": json.RawMessage(`{"type":"INT64","value":` + long + `}`)})
	if err == nil {
		t.Error("a fraction was taken as an INT64")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("a %d-digit number took %v", len(long), d)
	}
}
