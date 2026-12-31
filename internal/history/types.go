package history

import (
	"strings"
	"time"
)

// Markers writers store in place of a body.
const (
	BodySuppressed = "<body suppressed>"
	BodySkipped    = "<skipped>"
)

type Entry struct {
	ID                   string               `json:"id"`
	ExecutedAt           time.Time            `json:"executedAt"`
	Environment          string               `json:"environment"`
	EnvironmentSelection EnvironmentSelection `json:"environmentSelection,omitempty"`
	RequestName          string               `json:"requestName"`
	FilePath             string               `json:"filePath"`
	Method               string               `json:"method"`
	URL                  string               `json:"url"`
	Status               string               `json:"status"`
	StatusCode           int                  `json:"statusCode"`
	Duration             time.Duration        `json:"duration"`
	BodySnippet          string               `json:"bodySnippet"`
	RequestText          string               `json:"requestText"`
	SentExact            bool                 `json:"sentExact,omitempty"`
	Description          string               `json:"description,omitempty"`
	Tags                 []string             `json:"tags,omitempty"`
	ProfileResults       *ProfileResults      `json:"profileResults,omitempty"`
	Trace                *TraceSummary        `json:"trace,omitempty"`
	Compare              *CompareEntry        `json:"compare,omitempty"`

	// Secrets are masked in this entry only. They are never saved.
	Secrets []string `json:"-"`
}

type EnvironmentSelection map[string]string

type CompareEntry struct {
	Baseline string          `json:"baseline"`
	Group    string          `json:"group,omitempty"`
	Results  []CompareResult `json:"results"`
}

// BaselineResult resolves Baseline to its result row. Grouped compares record
// the baseline as a profile name while rows carry the full selection label, so
// match either. A blank or unknown baseline falls back to the first row.
func (c *CompareEntry) BaselineResult() *CompareResult {
	if c == nil || len(c.Results) == 0 {
		return nil
	}
	if base := c.Baseline; base != "" {
		for i := range c.Results {
			res := &c.Results[i]
			if strings.EqualFold(res.Profile, base) || strings.EqualFold(res.Environment, base) {
				return res
			}
		}
	}
	return &c.Results[0]
}

type CompareResult struct {
	Environment          string               `json:"environment"`
	Profile              string               `json:"profile,omitempty"`
	EnvironmentSelection EnvironmentSelection `json:"environmentSelection,omitempty"`
	Status               string               `json:"status"`
	StatusCode           int                  `json:"statusCode"`
	Duration             time.Duration        `json:"duration"`
	BodySnippet          string               `json:"bodySnippet"`
	RequestText          string               `json:"requestText"`
	SentExact            bool                 `json:"sentExact,omitempty"`
	Error                string               `json:"error,omitempty"`
}

// ProfileResults stores a profile summary. FailedRuns excludes warmup failures.
// Records written before Status was added leave the newer fields empty.
type ProfileResults struct {
	TotalRuns        int                   `json:"totalRuns"`
	WarmupRuns       int                   `json:"warmupRuns"`
	SuccessfulRuns   int                   `json:"successfulRuns"`
	FailedRuns       int                   `json:"failedRuns"`
	Latency          *ProfileLatency       `json:"latency,omitempty"`
	Percentiles      []ProfilePercentile   `json:"percentiles,omitempty"`
	Histogram        []ProfileHistogramBin `json:"histogram,omitempty"`
	Status           string                `json:"status,omitempty"`
	Count            int                   `json:"count,omitempty"`
	Delay            time.Duration         `json:"delay,omitempty"`
	Window           time.Duration         `json:"window,omitempty"`
	Active           time.Duration         `json:"active,omitempty"`
	WarmupFailedRuns int                   `json:"warmupFailedRuns,omitempty"`
	Error            string                `json:"error,omitempty"`
	Failures         []ProfileFailure      `json:"failures,omitempty"`
	StatusCodes      []ProfileStatusCode   `json:"statusCodes,omitempty"`
}

// ProfileStatusCode counts measured runs by HTTP status. Code 0 means no response.
type ProfileStatusCode struct {
	Code  int `json:"code"`
	Count int `json:"count"`
}

// ProfileFailure stores a failure with a redacted reason.
type ProfileFailure struct {
	Iteration  int           `json:"iteration"`
	Warmup     bool          `json:"warmup,omitempty"`
	Reason     string        `json:"reason"`
	StatusCode int           `json:"statusCode,omitempty"`
	Duration   time.Duration `json:"duration,omitempty"`
}

type ProfileLatency struct {
	Count  int           `json:"count"`
	Min    time.Duration `json:"min"`
	Max    time.Duration `json:"max"`
	Mean   time.Duration `json:"mean"`
	Median time.Duration `json:"median"`
	StdDev time.Duration `json:"stdDev"`
}

type ProfilePercentile struct {
	Percentile int           `json:"percentile"`
	Value      time.Duration `json:"value"`
}

type ProfileHistogramBin struct {
	From  time.Duration `json:"from"`
	To    time.Duration `json:"to"`
	Count int           `json:"count"`
}
