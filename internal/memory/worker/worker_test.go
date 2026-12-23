package worker_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Twinkle661/NamiDiary/internal/diary"
	"github.com/Twinkle661/NamiDiary/internal/llm"
	"github.com/Twinkle661/NamiDiary/internal/memory"
	"github.com/Twinkle661/NamiDiary/internal/memory/agents"
	"github.com/Twinkle661/NamiDiary/internal/memory/backup"
	"github.com/Twinkle661/NamiDiary/internal/memory/worker"
	"github.com/Twinkle661/NamiDiary/internal/testutil"
)

type provider struct {
	mu       sync.Mutex
	calls    int
	agents   []string
	fail     string
	reply    map[string]string
	messages [][]llm.Message
	entered  chan struct{}
	release  chan struct{}
}

func (p *provider) Complete(ctx context.Context, agent string, m []llm.Message) (string, error) {
	p.mu.Lock()
	p.calls++
	p.agents = append(p.agents, agent)
	first := p.calls == 1
	p.messages = append(p.messages, append([]llm.Message{}, m...))
	p.mu.Unlock()
	if first && p.entered != nil {
		close(p.entered)
		select {
		case <-p.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if raw, ok := p.reply[agent]; ok {
		return raw, nil
	}
	if agent == p.fail {
		return "not json", nil
	}
	return `{"actions":[]}`, nil
}

type reader struct {
	mu      sync.Mutex
	queries []diary.LatestQuery
}

func (r *reader) Latest(ctx context.Context, q diary.LatestQuery) ([]diary.Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, q)
	out := []diary.Entry{}
	for _, date := range []string{"2026-01-01", "2026-01-03", "2026-01-10"} {
		if q.Until == nil || date <= *q.Until {
			out = append(out, diary.Entry{Date: date, Body: "diary"})
		}
	}
	if len(out) > q.N {
		out = out[len(out)-q.N:]
	}
	return out, nil
}
func wait(t *testing.T, w *worker.Worker, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := w.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !s.Busy && !s.PendingDream && len(s.LastJobs) >= n {
			return
		}
		time.Sleep(time.Millisecond * 5)
	}
	s, _ := w.Status(context.Background())
	t.Fatalf("worker did not finish: %+v", s)
}
func TestBusyReadsAndCoalescing(t *testing.T) {
	s, c := testutil.Store(t)
	p := &provider{entered: make(chan struct{}), release: make(chan struct{})}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: &reader{}, Client: p, Location: time.UTC}
	w := worker.New(context.Background(), s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	w.EnqueueDream("first")
	select {
	case <-p.entered:
	case <-time.After(time.Second):
		t.Fatal("no job")
	}
	for i := 0; i < 20; i++ {
		w.EnqueueDream("next")
	}
	if _, err := w.Apply(context.Background(), memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "fact"}}); err == nil || !strings.Contains(err.Error(), "MEMORY_BUSY") {
		t.Fatalf("write busy %v", err)
	}
	if _, err := w.Import(context.Background(), []byte("topic,content\nprofile,x\n")); err == nil || !strings.Contains(err.Error(), "MEMORY_BUSY") {
		t.Fatalf("import busy %v", err)
	}
	if err := w.Request("init", 0, ""); err == nil {
		t.Fatal("job accepted while busy")
	}
	if _, err := s.Library(context.Background()); err != nil {
		t.Fatal("read blocked")
	}
	close(p.release)
	wait(t, w, 2)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.calls != 2 {
		t.Fatalf("got %d calls", p.calls)
	}
}
func TestInitReplayUntilDates(t *testing.T) {
	s, c := testutil.Store(t)
	p := &provider{}
	d := &reader{}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: d, Client: p, Location: time.UTC}
	w := worker.New(context.Background(), s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	if err := w.Request("init", 3, ""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 3 {
		t.Fatalf("passes %d", len(p.messages))
	}
	for i, date := range []string{"2026-01-01", "2026-01-03", "2026-01-10"} {
		if !strings.Contains(p.messages[i][1].Content, "<today>"+date+"</today>") {
			t.Fatal("wrong historical date")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.queries) != 4 {
		t.Fatalf("queries %d", len(d.queries))
	}
	for i := 1; i < 4; i++ {
		if d.queries[i].Until == nil {
			t.Fatal("historical context lacks until")
		}
	}
}
func TestExternalViolationQueuesMaintenance(t *testing.T) {
	s, c := testutil.Store(t)
	s.Config.Limits.Profile.MaxEntries = 1
	c.Memory.Limits.Profile.MaxEntries = 1
	p := &provider{}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: &reader{}, Client: p, Location: time.UTC}
	w := worker.New(context.Background(), s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	_, err := w.Apply(context.Background(), memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "one"}, {Op: "add", Topic: "profile", Content: "two"}})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, w, 1)
	status, _ := w.Status(context.Background())
	if status.LastJobs[0].Type != "maintenance" || status.LastJobs[0].OK || status.LastSnapshot == "" {
		t.Fatalf("maintenance status %+v", status)
	}
}
func TestRequestDream(t *testing.T) {
	s, c := testutil.Store(t)
	p := &provider{}
	d := &reader{}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: d, Client: p, Location: time.UTC}
	w := worker.New(context.Background(), s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	if err := w.RequestDream(""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 1)
	if err := w.RequestDream("2026-01-03"); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 2)
	st, _ := w.Status(context.Background())
	if st.LastJobs[0].Type != "dream" || st.LastJobs[0].Date != "2026-01-03" || !st.LastJobs[0].OK || st.LastJobs[1].Date != "" {
		t.Fatalf("jobs %+v", st.LastJobs)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.queries) != 2 || d.queries[0].Until != nil || d.queries[1].Until == nil || *d.queries[1].Until != "2026-01-03" {
		t.Fatalf("queries %+v", d.queries)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(p.messages[1][1].Content, "<today>2026-01-03</today>") || !strings.Contains(p.messages[1][1].Content, `date="2026-01-03"`) || strings.Contains(p.messages[1][1].Content, `date="2026-01-10"`) {
		t.Fatal("dated dream used wrong context")
	}
}
func TestReviewScheduleAndOrder(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	// An archived project makes the maintenance that follows visible.
	if _, err := s.Apply(ctx, memory.User, []memory.Action{
		{Op: "add", Topic: "goal", Kind: "project", Content: "over"}, {Op: "archive_project", Topic: "goal"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &provider{}
	d := &reader{}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: d, Client: p, Location: time.UTC}
	w := worker.New(ctx, s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	steps := func() string {
		p.mu.Lock()
		defer p.mu.Unlock()
		out := strings.Join(p.agents, " ")
		p.agents = nil
		return out
	}
	w.EnqueueDream("2026-01-11") // a Sunday
	wait(t, w, 1)
	if got := steps(); got != "dream review archive" {
		t.Fatalf("Sunday ran %q", got)
	}
	w.EnqueueDream("2026-01-12")
	wait(t, w, 2)
	if got := steps(); got != "dream" {
		t.Fatalf("Monday ran %q", got)
	}
	if err := w.Request("review", 5, ""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 3)
	st, _ := w.Status(ctx)
	if got := steps(); got != "review" || st.LastJobs[0].Type != "review" || !st.LastJobs[0].OK {
		t.Fatalf("manual review ran %q %+v", got, st.LastJobs[0])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.queries[1].N != 14 || d.queries[len(d.queries)-1].N != 5 {
		t.Fatalf("queries %+v", d.queries)
	}
}
func TestFailedReviewDoesNotCompact(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	s.Config.Limits.Profile.MaxEntries = 1
	c.Memory.Limits.Profile.MaxEntries = 1
	if _, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "one"}, {Op: "add", Topic: "profile", Content: "two"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &provider{fail: "review"}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: &reader{}, Client: p, Location: time.UTC}
	w := worker.New(ctx, s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	if err := w.Request("review", 14, ""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 1)
	st, _ := w.Status(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if st.LastJobs[0].OK || strings.Contains(strings.Join(p.agents, " "), "compact") {
		t.Fatalf("job %+v agents %v", st.LastJobs[0], p.agents)
	}
}
func TestStatusListsDroppedEntries(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "one"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &provider{reply: map[string]string{"review": `{"actions":[{"op":"drop","id":1,"reason":"over"}]}`}}
	r := &agents.Runner{Store: s, Config: c.Memory, Diary: &reader{}, Client: p, Location: time.UTC}
	w := worker.New(ctx, s, r, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention))
	t.Cleanup(w.Stop)
	if err := w.Request("review", 14, ""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 1)
	if err := w.RequestDream(""); err != nil {
		t.Fatal(err)
	}
	wait(t, w, 2)
	st, _ := w.Status(ctx)
	want := memory.Dropped{ID: 1, Topic: "profile", Content: "one", Reason: "over"}
	if d := st.LastJobs[1].Dropped; len(d) != 1 || d[0] != want || len(st.LastJobs[0].Dropped) != 0 {
		t.Fatalf("jobs %+v", st.LastJobs)
	}
}
