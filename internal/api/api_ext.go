package api

import (
	"time"
)

// LintFinding can be used as the value of a status observation (e.g. by plugins)
// to indicate that an entity has issues. Observations whose key starts with
// "swcat-lint/finding-" are reported by the built-in CheckStatusLintFindings rule.
type LintFinding struct {
	CreateTime time.Time `json:"createTime"`
	Message    string    `json:"message"`
	Severity   string    `json:"severity"`
}
