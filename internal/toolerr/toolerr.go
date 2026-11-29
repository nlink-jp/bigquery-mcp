// Package toolerr holds the stable codes of bigquery-mcp's tool errors and
// their list (Codes). The error type itself is nlink-jp/mcptool's
// (mcptool.NewError, Errorf, With, WithDetails, AsRetryable; organization
// ADR-031, ADR-0006): retryable is written only when true.
package toolerr

import "github.com/nlink-jp/mcptool"

// Stable error codes. Adding a code is a no-op for older clients (they fall
// back to Message); renaming one is a breaking change. Codes is the single
// documented list: get_usage renders it and the tests check that every code
// the server can produce appears in it (ADR-0004).
const (
	CodeInvalidArguments    = mcptool.CodeInvalidArguments
	CodeMissingArgument     = mcptool.CodeMissingArgument
	CodeInternalError       = mcptool.CodeInternal
	CodeInvalidQuery        = "invalid_query"
	CodeStatementNotAllowed = "statement_not_allowed"
	CodeDatasetNotAllowed   = "dataset_not_allowed"
	CodeBudgetExceeded      = "budget_exceeded"
	CodeAccessDenied        = "access_denied"
	CodeNotFound            = "not_found"
	CodeRateLimited         = "rate_limited"
	CodeBackendError        = "backend_error"
	CodeTimeout             = "timeout"
	CodeCancelled           = "cancelled"
	CodeAuthError           = "auth_error"
	CodeDuplicate           = "duplicate"
	CodeUpstreamError       = "upstream_error"
)

// CodeDoc documents one code for operators and agents.
type CodeDoc struct {
	Code      string
	Cause     string
	Recovery  string
	Retryable string // "yes", "no", or a qualified answer
}

// Codes is the documented list, in the order get_usage prints it.
var Codes = []CodeDoc{
	{CodeInvalidQuery, "BigQuery rejected the SQL (details.location points at it), the query is too large, or it needs more resources than a single query may use", "fix the SQL", "no"},
	{CodeStatementNotAllowed, "the dry run classified the statement as something other than SELECT (scripts, DML, DDL, EXPORT, CALL, ASSERT)", "rewrite as one SELECT", "no"},
	{CodeDatasetNotAllowed, "a referenced table or routine is outside [access] datasets", "query the allowed datasets, or ask the operator", "no"},
	{CodeBudgetExceeded, "the dry-run estimate is above [budget] max_bytes_billed (nothing ran), or BigQuery stopped the job at maximumBytesBilled (details.reason says which)", "filter on the partition column, select fewer columns, aggregate; LIMIT does not reduce scanned bytes", "no"},
	{CodeAccessDenied, "missing IAM (roles/bigquery.jobUser on the billing project, roles/bigquery.dataViewer on the data), billing disabled, or the BigQuery API not enabled", "tell the operator which table and role", "no"},
	{CodeNotFound, "project, dataset, table or job does not exist, or is not in the configured location", "check the id with list_*", "no"},
	{CodeRateLimited, "a quota or rate limit", "wait and retry; a per-day quota resets at midnight Pacific and is not reported retryable", "yes unless the message says per day"},
	{CodeBackendError, "a BigQuery internal error; the server already retried once", "retry later, or report", "yes"},
	{CodeTimeout, "the job exceeded job_timeout, or the call was cancelled by the client", "narrow the query; long jobs are a Phase 2 feature", "no"},
	{CodeCancelled, "the job was stopped from outside (console, bq cancel)", "run it again if that was not intended", "no"},
	{CodeAuthError, "no usable Application Default Credentials", "the operator runs gcloud auth application-default login", "no"},
	{CodeInvalidArguments, "an unknown argument (names match exactly, case included), a wrong type, an empty or whitespace-only dataset/table/query, a whitespace-only project, a bad or null params value, max_rows below 1 or above the ceiling; details.argument names the argument", "fix the call", "no"},
	{CodeMissingArgument, "a required argument (dataset, table, query) was left out or null; details.argument names it", "give it", "no"},
	{CodeInternalError, "the server could not encode a result (\"the result could not be encoded\"), or failed in a way nothing classified", "report it; the call itself was not at fault", "no"},
	{CodeDuplicate, "a job with this id already exists (the server's own retry handles this internally)", "report it if it reaches you", "no"},
	{CodeUpstreamError, "an HTTP or transport failure that maps to nothing above", "report it", "sometimes"},
}
