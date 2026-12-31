package sqlite

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestByFileFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)

	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	fa := filepath.Join(dir, "a.http")
	fb := filepath.Join(dir, "b.http")
	t1 := time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Minute)

	if err := s.Append(history.Entry{ID: "1", ExecutedAt: t1, FilePath: fa}); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if err := s.Append(history.Entry{ID: "2", ExecutedAt: t2, FilePath: fa}); err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if err := s.Append(history.Entry{ID: "3", ExecutedAt: t1, FilePath: fb}); err != nil {
		t.Fatalf("append 3: %v", err)
	}

	got, err := s.ByFile(filepath.Join(dir, ".", "a.http"))
	if err != nil {
		t.Fatalf("by file: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(got))
	}
	if got[0].ID != "2" || got[1].ID != "1" {
		t.Fatalf("expected 2 then 1, got %q then %q", got[0].ID, got[1].ID)
	}
	empty, err := s.ByFile("")
	if err != nil {
		t.Fatalf("by file blank: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected empty result for blank file path")
	}
}

func TestDelete(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	if err := s.Append(history.Entry{ID: "1", ExecutedAt: time.Now()}); err != nil {
		t.Fatalf("append: %v", err)
	}

	ok, err := s.Delete("1")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !ok {
		t.Fatalf("expected delete to return true")
	}
	got, err := s.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty rows after delete")
	}
}

func TestEnvironmentSelectionRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "history.db"))
	entry := history.Entry{
		ID:                   "grouped",
		ExecutedAt:           time.Unix(10, 0),
		Environment:          "api=dev, auth=ci",
		EnvironmentSelection: history.EnvironmentSelection{"api": "dev", "auth": "ci"},
		Compare: &history.CompareEntry{
			Baseline: "dev",
			Group:    "api",
			Results: []history.CompareResult{{
				Environment:          "api=prod, auth=ci",
				Profile:              "prod",
				EnvironmentSelection: history.EnvironmentSelection{"api": "prod", "auth": "ci"},
			}},
		},
	}
	if err := s.Append(entry); err != nil {
		t.Fatalf("append: %v", err)
	}
	got, err := s.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("entries = %d, want 1", len(got))
	}
	if !reflect.DeepEqual(got[0].EnvironmentSelection, entry.EnvironmentSelection) {
		t.Fatalf(
			"selection = %#v, want %#v",
			got[0].EnvironmentSelection,
			entry.EnvironmentSelection,
		)
	}
	if got[0].Compare == nil || got[0].Compare.Group != "api" ||
		got[0].Compare.Results[0].Profile != "prod" ||
		!reflect.DeepEqual(
			got[0].Compare.Results[0].EnvironmentSelection,
			entry.Compare.Results[0].EnvironmentSelection,
		) {
		t.Fatalf("compare = %#v, want %#v", got[0].Compare, entry.Compare)
	}
}

func TestByRequestSkipsWorkflowRows(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	t1 := time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)
	t3 := t2.Add(1 * time.Minute)

	_ = s.Append(history.Entry{ID: "1", ExecutedAt: t1, Method: "GET", RequestName: "alpha"})
	_ = s.Append(history.Entry{ID: "2", ExecutedAt: t2, Method: "POST", URL: "https://alpha.test"})
	_ = s.Append(history.Entry{
		ID:          "3",
		ExecutedAt:  t3,
		Method:      restfile.HistoryMethodWorkflow,
		RequestName: "alpha",
	})

	got, err := s.ByRequest("alpha")
	if err != nil {
		t.Fatalf("by request alpha: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 row, got %d", len(got))
	}
	if got[0].ID != "1" {
		t.Fatalf("expected ID 1, got %q", got[0].ID)
	}

	got, err = s.ByRequest("https://alpha.test")
	if err != nil {
		t.Fatalf("by request url: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 row, got %d", len(got))
	}
	if got[0].ID != "2" {
		t.Fatalf("expected ID 2, got %q", got[0].ID)
	}
}

func TestByWorkflowCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	t1 := time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)

	_ = s.Append(history.Entry{
		ID:          "1",
		ExecutedAt:  t1,
		Method:      restfile.HistoryMethodWorkflow,
		RequestName: " Deploy ",
	})
	_ = s.Append(history.Entry{
		ID:          "2",
		ExecutedAt:  t2,
		Method:      "GET",
		RequestName: "deploy",
	})

	got, err := s.ByWorkflow("deploy")
	if err != nil {
		t.Fatalf("by workflow: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 row, got %d", len(got))
	}
	if got[0].ID != "1" {
		t.Fatalf("expected workflow ID 1, got %q", got[0].ID)
	}
}

func TestAppendConcurrent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	const workers = 12
	const perWorker = 60

	var n atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := range workers {
		go func(w int) {
			defer wg.Done()
			for j := range perWorker {
				id := n.Add(1)
				e := history.Entry{
					ID:         fmt.Sprintf("%d", id),
					ExecutedAt: time.Now().Add(time.Duration(id) * time.Nanosecond),
					Method:     "GET",
					URL:        fmt.Sprintf("https://svc/%d/%d", w, j),
				}
				if err := s.Append(e); err != nil {
					t.Errorf("append failed: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()

	got, err := s.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	want := workers * perWorker
	if len(got) != want {
		t.Fatalf("expected %d rows, got %d", want, len(got))
	}
}

func TestByRequestBlankReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := s.Append(history.Entry{ID: "1", ExecutedAt: time.Now(), Method: "GET"}); err != nil {
		t.Fatalf("append: %v", err)
	}

	got, err := s.ByRequest("")
	if err != nil {
		t.Fatalf("by request blank: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty rows for blank request id")
	}
}

func TestEntriesReturnsErrorOnQueryFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")
	s := New(p)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := s.db.Exec(`DROP TABLE hist`); err != nil {
		t.Fatalf("drop table: %v", err)
	}

	if _, err := s.Entries(); err == nil {
		t.Fatalf("expected query error")
	}
}

func TestStoreCloseDuringAppend(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "history.db"))
	var writers sync.WaitGroup
	for i := range 4 {
		writers.Go(func() {
			for j := range 50 {
				_ = s.Append(history.Entry{ID: fmt.Sprintf("%d-%d", i, j), ExecutedAt: time.Now()})
			}
		})
	}
	done := make(chan struct{})
	closer := make(chan struct{})
	go func() {
		defer close(closer)
		for {
			select {
			case <-done:
				return
			default:
				_ = s.Close()
			}
		}
	}()
	writers.Wait()
	close(done)
	<-closer
	_ = s.Close()
}

func TestStoreOpensPathWithQuestionMark(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow ? in file names")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "api?v2", "history.db")
	s := New(p)
	defer func() { _ = s.Close() }()
	if err := s.Append(history.Entry{ID: "1", ExecutedAt: time.Now()}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "api")); !os.IsNotExist(err) {
		t.Fatalf("history went to a cut-off path: %v", err)
	}
	if st, err := os.Stat(p); err != nil || st.Size() == 0 {
		t.Fatalf("history.db is missing or empty: %v", err)
	}
}

func TestEntryRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "history.db"))
	defer func() { _ = s.Close() }()
	want := history.Entry{
		ID:                   "42",
		ExecutedAt:           time.Unix(0, 1_700_000_000_123_456_789),
		Environment:          "dev",
		EnvironmentSelection: history.EnvironmentSelection{"api": "dev"},
		RequestName:          "get-user",
		FilePath:             "/tmp/x/../api.http",
		Method:               "GET",
		URL:                  "https://api.test/users/1",
		Status:               "200 OK",
		StatusCode:           200,
		Duration:             1500 * time.Millisecond,
		BodySnippet:          `{"id":1}`,
		RequestText:          "GET https://api.test/users/1",
		SentExact:            true,
		Description:          "fetch one user",
		Tags:                 []string{"smoke", "users"},
		ProfileResults:       &history.ProfileResults{TotalRuns: 3, SuccessfulRuns: 3},
		Trace:                &history.TraceSummary{Duration: time.Second, Error: "slow"},
		Compare: &history.CompareEntry{
			Baseline: "dev",
			Results:  []history.CompareResult{{Environment: "dev", StatusCode: 200, SentExact: true}},
		},
	}
	if err := s.Append(want); err != nil {
		t.Fatalf("append: %v", err)
	}
	got, err := s.Entries()
	if err != nil || len(got) != 1 {
		t.Fatalf("entries = %d, %v, want 1", len(got), err)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Fatalf("entry = %#v\nwant %#v", got[0], want)
	}
}

func TestEntriesReadRowsWithNullFileNorm(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "history.db"))
	defer func() { _ = s.Close() }()
	if err := s.Append(history.Entry{ID: "1", ExecutedAt: time.Now()}); err != nil {
		t.Fatalf("append: %v", err)
	}
	db, err := s.handle()
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	// The schema allows NULL here, and a db edited outside resterm can have it.
	if _, err := db.Exec(`UPDATE hist SET file_norm = NULL`); err != nil {
		t.Fatalf("clear file_norm: %v", err)
	}
	es, err := s.Entries()
	if err != nil || len(es) != 1 {
		t.Fatalf("entries = %d, %v, want 1", len(es), err)
	}
}
