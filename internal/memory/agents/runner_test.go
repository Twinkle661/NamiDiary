package agents_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Twinkle661/NamiDiary/internal/diary"
	"github.com/Twinkle661/NamiDiary/internal/llm"
	"github.com/Twinkle661/NamiDiary/internal/memory"
	"github.com/Twinkle661/NamiDiary/internal/memory/agents"
	"github.com/Twinkle661/NamiDiary/internal/testutil"
)

type fakeLLM struct {
	Replies  []string
	Errors   []error
	Messages [][]llm.Message
}

func (f *fakeLLM) Complete(ctx context.Context, agent string, m []llm.Message) (string, error) {
	i := len(f.Messages)
	f.Messages = append(f.Messages, append([]llm.Message{}, m...))
	if i < len(f.Errors) && f.Errors[i] != nil {
		return "", f.Errors[i]
	}
	return f.Replies[min(i, len(f.Replies)-1)], nil
}

type diaryReader struct{}

func (diaryReader) Latest(context.Context, diary.LatestQuery) ([]diary.Entry, error) {
	return []diary.Entry{{Date: "2026-01-01", Body: "A durable fact"}}, nil
}
func TestParseStrict(t *testing.T) {
	for _, raw := range []string{`{}`, `{"actions":null}`, `{"actions":[],"extra":1}`, `{"actions":[{"op":"add","new_name":"unknown"}]}`, `{"actions":[]} {}`} {
		if _, err := agents.Parse(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"actions":[]}`, "```json\n{\"actions\":[]}\n```"} {
		if _, err := agents.Parse(raw); err != nil {
			t.Fatal(err)
		}
	}
}
func TestRetryAndAtomicity(t *testing.T) {
	s, c := testutil.Store(t)
	client := &fakeLLM{Replies: []string{`{"actions":[{"op":"add","topic":"profile","content":"must roll back","sources":["2026-01-01"]},{"op":"drop","id":999}]}`, `{"actions":[{"op":"add","topic":"profile","content":"corrected","sources":["2026-01-01"]}]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Run(context.Background(), "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	if len(client.Messages) != 2 || len(client.Messages[1]) != 4 || !strings.Contains(client.Messages[1][3].Content, "Action 2") {
		t.Fatalf("missing feedback %+v", client.Messages)
	}
	l, _ := s.Library(context.Background())
	es := l[l.Resolve("profile")].Entries
	if len(es) != 1 || es[0].Content != "corrected" {
		t.Fatal("partial batch leaked")
	}
	client = &fakeLLM{Replies: []string{`{"actions":[]}`}, Errors: []error{errors.New("transport")}}
	r.Client = client
	r.Backoff = time.Millisecond
	if err := r.Run(context.Background(), "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	if len(client.Messages) != 2 || len(client.Messages[1]) != 2 {
		t.Fatal("transport retry added validation feedback")
	}
}
func TestArchiveAndCompactPostchecks(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	_, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "goal", Kind: "project", Content: "Finished"}, {Op: "archive_project", Topic: "goal"}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	client := &fakeLLM{Replies: []string{`{"actions":[{"op":"add","topic":"other goal","kind":"project","content":"forbidden"}]}`, `{"actions":[{"op":"add","topic":"study","kind":"area","content":"Outcome"}]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err = r.Run(ctx, "archive", nil, "goal"); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Library(ctx)
	if l.Resolve("goal") >= 0 || l.Resolve("study") < 0 {
		t.Fatal("archive postcheck")
	}
	s.Config.Limits.Profile.MaxEntries = 1
	r.Config.Limits.Profile.MaxEntries = 1
	_, err = s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "one"}, {Op: "add", Topic: "profile", Content: "two"}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.Library(ctx)
	client = &fakeLLM{Replies: []string{`{"actions":[]}`}}
	r.Client = client
	if err = r.Run(ctx, "compact", nil, ""); err == nil {
		t.Fatal("over-limit compact accepted")
	}
	if len(client.Messages) != c.Memory.LLM.MaxAttempts {
		t.Fatal("wrong retry count")
	}
	after, _ := s.Library(ctx)
	if len(after[after.Resolve("profile")].Entries) != len(before[before.Resolve("profile")].Entries) {
		t.Fatal("failed compact mutated state")
	}
}

type manyDiaries struct{ queries []diary.LatestQuery }

func (d *manyDiaries) Latest(_ context.Context, q diary.LatestQuery) ([]diary.Entry, error) {
	d.queries = append(d.queries, q)
	out := []diary.Entry{}
	for day := 20 - min(q.N, 20) + 1; day <= 20; day++ {
		date := fmt.Sprintf("2026-01-%02d", day)
		out = append(out, diary.Entry{Date: date, Summary: "summary " + date, Body: "body " + date})
	}
	return out, nil
}
func TestDreamContextWindow(t *testing.T) {
	s, c := testutil.Store(t)
	d := &manyDiaries{}
	client := &fakeLLM{Replies: []string{`{"actions":[]}`}}
	r := agents.Runner{Store: s, Diary: d, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Run(context.Background(), "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	input := client.Messages[0][1].Content
	summaries, full, ok := strings.Cut(input, "</earlier_summaries>")
	if !ok || d.queries[0].N != 10 {
		t.Fatalf("window %+v %s", d.queries, input)
	}
	if strings.Count(summaries, "summary 2026-") != 7 || strings.Contains(summaries, "body ") || !strings.Contains(summaries, "2026-01-11-[]summary") {
		t.Fatalf("summaries %s", summaries)
	}
	if strings.Count(full, "<diary date=") != 3 || !strings.Contains(full, "body 2026-01-18") || !strings.Contains(full, "body 2026-01-20") {
		t.Fatalf("full diaries %s", full)
	}
	r.Config.Dream.ContextSummaries = 0
	if err := r.Run(context.Background(), "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(client.Messages[1][1].Content, "earlier_summaries") {
		t.Fatal("summaries not disabled")
	}
}
func TestDreamSourcesMustComeFromInput(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "old fact", Sources: []string{"2025-06-01"}}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	client := &fakeLLM{Replies: []string{
		`{"actions":[{"op":"add","topic":"preference","content":"invented","sources":["1999-01-01"]}]}`,
		`{"actions":[{"op":"add","topic":"preference","content":"unsourced"}]}`,
		`{"actions":[{"op":"add","topic":"preference","content":"merged","sources":["2025-06-01","2026-01-11"]},{"op":"update","id":1,"content":"old fact, reworded"}]}`,
	}}
	r := agents.Runner{Store: s, Diary: &manyDiaries{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Run(ctx, "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	if len(client.Messages) != 3 || !strings.Contains(client.Messages[1][3].Content, "1999-01-01") || !strings.Contains(client.Messages[2][3].Content, "at least one source") {
		t.Fatalf("feedback %+v", client.Messages)
	}
	l, _ := s.Library(ctx)
	if es := l[l.Resolve("preference")].Entries; len(es) != 1 || es[0].Content != "merged" {
		t.Fatalf("entries %+v", es)
	}
}
func TestArchiveSeesAndWritesEverythingButOtherProjects(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	_, err := s.Apply(ctx, memory.User, []memory.Action{
		{Op: "add", Topic: "goal", Kind: "project", Content: "Finished"},
		{Op: "add", Topic: "running", Kind: "project", Content: "unrelated project"},
		{Op: "add", Topic: "Robin", Kind: "people", Content: "A friend"},
		{Op: "archive_project", Topic: "goal"}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	client := &fakeLLM{Replies: []string{`{"actions":[{"op":"add","topic":"Robin","content":"Lives by the sea"},{"op":"add","topic":"profile","content":"Moved"}]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err = r.Run(ctx, "archive", nil, "goal"); err != nil {
		t.Fatal(err)
	}
	input := client.Messages[0][1].Content
	if !strings.Contains(input, "## Robin (people)") || strings.Contains(input, "unrelated project") {
		t.Fatalf("archive input %s", input)
	}
	l, _ := s.Library(ctx)
	if l.Resolve("goal") >= 0 || len(l[l.Resolve("Robin")].Entries) != 2 || len(l[l.Resolve("profile")].Entries) != 1 {
		t.Fatalf("archive result %+v", l)
	}
}
func TestPromptsRender(t *testing.T) {
	s, c := testutil.Store(t)
	c.Memory.Names.Agent, c.Memory.Names.User, c.Memory.Language = "Quill", "Morgan", "Welsh"
	client := &fakeLLM{Replies: []string{`{"actions":[]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	for _, agent := range []string{"dream", "compact"} {
		if err := r.Run(context.Background(), agent, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Review(context.Background(), 14); err != nil {
		t.Fatal(err)
	}
	for _, m := range client.Messages {
		if p := m[0].Content; strings.Contains(p, "{{") || strings.Contains(p, "<no value>") || !strings.Contains(p, "Where a fact goes") || !strings.Contains(p, "who Morgan is") || !strings.Contains(p, "who Quill is") || !strings.Contains(p, "in Welsh") || !strings.Contains(p, "at most 200 characters") {
			t.Fatalf("prompt %s", p)
		}
	}
}

// A template that forgets to pass its data must fail instead of silently
// telling the model about "<no value>".
func TestPromptWithoutDataFails(t *testing.T) {
	s, c := testutil.Store(t)
	c.Memory.PromptsDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(c.Memory.PromptsDir, "dream.md"), []byte(`{{template "shared_rules"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	client := &fakeLLM{Replies: []string{`{"actions":[]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Run(context.Background(), "dream", nil, ""); err == nil || len(client.Messages) != 0 {
		t.Fatalf("incomplete prompt was sent: %v", err)
	}
}
func TestReviewReadsDiariesAndMoves(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "Not close to their father"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	d := &manyDiaries{}
	client := &fakeLLM{Replies: []string{
		`{"actions":[{"op":"add","topic":"preference","content":"habit","sources":["2025-01-01"]}]}`,
		`{"actions":[{"op":"move","id":1,"topic":"Father","kind":"people"},{"op":"add","topic":"preference","content":"habit","sources":["2026-01-07","2026-01-12","2026-01-20"]}]}`}}
	r := agents.Runner{Store: s, Diary: d, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Review(ctx, 14); err != nil {
		t.Fatal(err)
	}
	if input := client.Messages[0][1].Content; d.queries[0].N != 14 || strings.Count(input, "<diary date=") != 14 || !strings.Contains(input, "Not close") {
		t.Fatalf("review input %s", input)
	}
	l, _ := s.Library(ctx)
	if len(client.Messages) != 2 || l.Resolve("Father") < 0 || len(l[l.Resolve("profile")].Entries) != 0 || len(l[l.Resolve("preference")].Entries[0].Sources) != 3 {
		t.Fatalf("review result %+v", l)
	}
}
func TestDropNeedsReason(t *testing.T) {
	s, c := testutil.Store(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "profile", Content: "one"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	client := &fakeLLM{Replies: []string{`{"actions":[{"op":"drop","id":1}]}`, `{"actions":[]}`}}
	r := agents.Runner{Store: s, Diary: diaryReader{}, Client: client, Config: c.Memory, Location: time.UTC}
	if err := r.Run(ctx, "dream", nil, ""); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Library(ctx)
	if len(client.Messages) != 2 || !strings.Contains(client.Messages[1][3].Content, "needs a reason") || len(l[l.Resolve("profile")].Entries) != 1 {
		t.Fatal("unexplained drop accepted")
	}
}
