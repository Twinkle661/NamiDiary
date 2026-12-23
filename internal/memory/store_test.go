package memory_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Twinkle661/NamiDiary/internal/apperr"
	"github.com/Twinkle661/NamiDiary/internal/memory"
	"github.com/Twinkle661/NamiDiary/internal/testutil"
)

func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *apperr.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}
func TestAtomicActionsAndCleanup(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	add := memory.Action{Op: "add", Topic: "research", Kind: "area", Content: "A durable fact", Aliases: []string{"study"}, Sources: []string{"2026-01-02", "2026-01-01", "2026-01-02"}}
	result, err := s.Apply(ctx, memory.User, []memory.Action{add, {Op: "add", Topic: "profile", Content: "identity"}, {Op: "update", ID: 999, Content: "invalid"}}, memory.ApplyOptions{})
	code(t, err, "NOT_FOUND")
	if result.Changed {
		t.Fatal("failed batch reports changed")
	}
	l, _ := s.Library(ctx)
	if len(l) != len(memory.CoreTopics) || len(l[0].Entries) != 0 {
		t.Fatal("partial batch committed")
	}
	r, err := s.Apply(ctx, memory.Agent, []memory.Action{add}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := r.AddedIDs[0]
	r, err = s.Apply(ctx, memory.User, []memory.Action{{Op: "update", ID: id, Content: "updated", Sources: []string{"2026-01-03"}}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	l, _ = s.Library(ctx)
	topic := l[l.Resolve("STUDY")]
	if topic.Entries[0].UpdatedBy != memory.User || len(topic.Entries[0].Sources) != 3 {
		t.Fatalf("wrong provenance %+v", topic)
	}
	_, err = s.Apply(ctx, memory.Dream, []memory.Action{{Op: "drop", ID: id}, {Op: "add", Topic: "study", Content: "replacement"}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	l, _ = s.Library(ctx)
	topic = l[l.Resolve("study")]
	if len(topic.Aliases) != 1 || topic.Entries[0].UpdatedBy != memory.Dream {
		t.Fatal("cleanup happened too early")
	}
	_, err = s.Apply(ctx, memory.User, []memory.Action{{Op: "drop", ID: topic.Entries[0].ID}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	l, _ = s.Library(ctx)
	if len(l) != len(memory.CoreTopics) {
		t.Fatal("empty topic retained")
	}
}
func TestValidationRestrictionsAndLimits(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	s.Config.Limits.People.MaxTopics = 1
	s.Config.Limits.People.MaxEntries = 1
	apply := func(a memory.Action) error {
		_, err := s.Apply(ctx, memory.User, []memory.Action{a}, memory.ApplyOptions{})
		return err
	}
	if err := apply(memory.Action{Op: "add", Topic: "colleague", Kind: "people", Content: "fact", Aliases: []string{"COLLEAGUE", "peer", "PEER"}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a    memory.Action
		want string
	}{{memory.Action{Op: "add", Topic: "second", Kind: "people", Content: "fact"}, "TOPIC_LIMIT_REACHED"}, {memory.Action{Op: "add", Topic: "colleague", Kind: "area", Content: "fact"}, "KIND_MISMATCH"}, {memory.Action{Op: "add", Topic: "other", Kind: "core", Content: "fact"}, "CORE_TOPIC_RESTRICTED"}, {memory.Action{Op: "add", Topic: "colleague", Content: strings.Repeat("界", 201)}, "ENTRY_TOO_LONG"}, {memory.Action{Op: "set_topic", Topic: "colleague", Aliases: []string{"profile"}}, "ALIAS_CONFLICT"}, {memory.Action{Op: "archive_project", Topic: "colleague"}, "CORE_TOPIC_RESTRICTED"}, {memory.Action{Op: "add", Topic: "colleague", Content: "fact", Sources: []string{"bad-date"}}, "INVALID_REQUEST"}, {memory.Action{Op: "drop", ID: 987}, "NOT_FOUND"}} {
		code(t, apply(tc.a), tc.want)
	}
	if err := apply(memory.Action{Op: "add", Topic: "PEER", Content: "second fact"}); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Library(ctx)
	if len(memory.Violations(l, s.Config.Limits)) != 1 {
		t.Fatal("soft entry limit not reported")
	}
	_, err := s.Apply(ctx, memory.Dream, []memory.Action{{Op: "drop", ID: 1}}, memory.ApplyOptions{AllowedOps: map[string]bool{"add": true}})
	code(t, err, "INVALID_REQUEST")
	_, err = s.Apply(ctx, memory.Dream, []memory.Action{{Op: "update", ID: 1, Content: "changed"}}, memory.ApplyOptions{AllowedKindsForWrite: map[string]bool{"area": true}})
	code(t, err, "INVALID_REQUEST")
	if err := apply(memory.Action{Op: "add", Topic: "goal", Kind: "project", Content: "goal fact"}); err != nil {
		t.Fatal(err)
	}
	if err := apply(memory.Action{Op: "archive_project", Topic: "goal"}); err != nil {
		t.Fatal(err)
	}
	code(t, apply(memory.Action{Op: "add", Topic: "goal", Content: "late"}), "TOPIC_ARCHIVED")
	l, _ = s.Library(ctx)
	b, _ := json.Marshal(memory.Directory{Library: l})
	if strings.Contains(string(b), "goal") || !strings.HasPrefix(string(b), `{"core":`) {
		t.Fatalf("directory %s", b)
	}
	s.Config.Limits.Project.MaxTopics = 0
	if len(memory.Violations(l, s.Config.Limits)) != 2 {
		t.Fatal("archived projects not counted")
	}
}
func TestPostCheckRollbackAndReadOrdering(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	_, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "zeta", Kind: "area", Content: "fact"}, {Op: "add", Topic: "Alpha", Kind: "people", Content: "fact", Aliases: []string{"alias"}}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.Library(ctx)
	_, err = s.Apply(ctx, memory.Dream, []memory.Action{{Op: "drop", ID: 1}}, memory.ApplyOptions{PostCheck: func(*memory.Library) error { return errors.New("failed postcheck") }})
	if err == nil {
		t.Fatal("postcheck ignored")
	}
	after, _ := s.Library(ctx)
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("postcheck committed")
	}
	if n := len(memory.CoreTopics); after[n].Topic != "Alpha" || after[n+1].Topic != "zeta" {
		t.Fatal("kind order")
	}
	selected, err := after.Select([]string{"ALIAS", "Alpha"})
	if err != nil || len(selected) != 1 {
		t.Fatal("alias lookup or dedup")
	}
	_, err = after.Select([]string{"missing"})
	code(t, err, "NOT_FOUND")
}

func TestRepairPreservesValidSourceDates(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	_, err := s.Apply(ctx, memory.User, []memory.Action{{Op: "add", Topic: "study", Kind: "area", Content: "fact"}}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`UPDATE memory_topic SET aliases='broken' WHERE topic='study';UPDATE memory_entry SET sources='["2026-01-01", 42, "bad", "2026-01-01"]'`); err != nil {
		t.Fatal(err)
	}
	changed, err := s.Repair(ctx)
	if err != nil || !changed {
		t.Fatalf("repair %v %v", changed, err)
	}
	l, _ := s.Library(ctx)
	topic := l[l.Resolve("study")]
	if len(topic.Aliases) != 0 || len(topic.Entries[0].Sources) != 1 || topic.Entries[0].Sources[0] != "2026-01-01" {
		t.Fatalf("bad repair %+v", topic)
	}
	changed, err = s.Repair(ctx)
	if err != nil || changed {
		t.Fatalf("repair not idempotent %v %v", changed, err)
	}
}

func TestSourcesAreBounded(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	add := memory.Action{Op: "add", Topic: "profile", Content: "fact", Sources: []string{"2026-01-05", "2026-01-01", "2026-01-03", "2026-01-02", "2026-01-04"}}
	r, err := s.Apply(ctx, memory.Dream, []memory.Action{add}, memory.ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Apply(ctx, memory.Dream, []memory.Action{{Op: "update", ID: r.AddedIDs[0], Content: "fact", Sources: []string{"2026-01-06"}}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "2026-01-02 2026-01-03 2026-01-04 2026-01-05 2026-01-06"
	sources := func() string {
		l, _ := s.Library(ctx)
		return strings.Join(l[l.Resolve("profile")].Entries[0].Sources, " ")
	}
	if got := sources(); got != want {
		t.Fatalf("update kept %s", got)
	}
	// Entries written before the bound existed are trimmed by maintenance.
	if _, err = s.DB.Exec(`UPDATE memory_entry SET sources='["2026-01-01","2026-01-02","2026-01-03","2026-01-04","2026-01-05","2026-01-06"]'`); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.Repair(ctx); err != nil || !changed || sources() != want {
		t.Fatalf("repair %v %v %s", changed, err, sources())
	}
	if changed, err := s.Repair(ctx); err != nil || changed {
		t.Fatalf("repair not idempotent %v %v", changed, err)
	}
}
func TestPromptRendering(t *testing.T) {
	archived := "2026-01-09T00:00:00Z"
	l := memory.Library{
		{Topic: "Alpha", Kind: "people", Aliases: []string{"a, b", "c"}, Entries: []memory.Entry{{ID: 7, Content: "line one\nline two", Sources: []string{"2026-01-01", "2026-01-02"}, Updated: "2026-01-02T23:30:00Z", UpdatedBy: memory.Agent}, {ID: 9, Content: "auto", Updated: "2026-01-02T23:30:00Z", UpdatedBy: memory.Dream}}},
		{Topic: "goal", Kind: "project", Archived: &archived, Entries: []memory.Entry{{ID: 8, Content: "done", Updated: "2026-01-02T10:00:00Z", UpdatedBy: memory.User}}},
	}
	want := "## Alpha (people) aliases: [\"a, b\",\"c\"]\n[7|2026-01-02|agent@2026-01-03] line one line two\n[9|-|dream] auto\n## goal (project, archived)\n[8|-|user@2026-01-02] done\n"
	if got := l.Prompt(time.FixedZone("", 3600)); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestMoveKeepsEntry(t *testing.T) {
	s, _ := testutil.Store(t)
	ctx := context.Background()
	run := func(as ...memory.Action) error {
		_, err := s.Apply(ctx, memory.Dream, as, memory.ApplyOptions{})
		return err
	}
	if _, err := s.Apply(ctx, memory.User, []memory.Action{
		{Op: "add", Topic: "profile", Content: "first"},
		{Op: "add", Topic: "profile", Content: "about a parent", Sources: []string{"2026-01-01"}},
		{Op: "add", Topic: "thesis", Kind: "area", Content: "due in spring"},
		{Op: "add", Topic: "done", Kind: "project", Content: "over"},
		{Op: "archive_project", Topic: "done"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Library(ctx)
	before := l[l.Resolve("profile")].Entries[1]
	for _, tc := range []struct {
		a    memory.Action
		want string
	}{
		{memory.Action{Op: "move", ID: 99, Topic: "thesis"}, "NOT_FOUND"},
		{memory.Action{Op: "move", ID: 2, Topic: "nobody"}, "INVALID_REQUEST"},
		{memory.Action{Op: "move", ID: 2, Topic: "profile"}, "INVALID_REQUEST"},
		{memory.Action{Op: "move", ID: 2, Topic: "thesis", Content: "edited"}, "INVALID_REQUEST"},
		{memory.Action{Op: "move", ID: 2, Topic: "done"}, "TOPIC_ARCHIVED"},
		{memory.Action{Op: "move", ID: 3, Topic: "thesis", Kind: "project"}, "KIND_MISMATCH"}} {
		code(t, run(tc.a), tc.want)
	}
	if err := run(memory.Action{Op: "move", ID: 2, Topic: "Parent", Kind: "people", Aliases: []string{"mum"}}, memory.Action{Op: "move", ID: 3, Topic: "Dissertation", Kind: "project"}); err != nil {
		t.Fatal(err)
	}
	l, _ = s.Library(ctx)
	got := l[l.Resolve("mum")].Entries
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(got[0])
	if len(got) != 1 || string(a) != string(b) {
		t.Fatalf("moved entry changed: %s -> %s", a, b)
	}
	if es := l[l.Resolve("profile")].Entries; len(es) != 1 || es[0].Content != "first" {
		t.Fatalf("source topic %+v", es)
	}
	if l.Resolve("thesis") >= 0 || l[l.Resolve("Dissertation")].Kind != "project" {
		t.Fatal("emptied topic kept")
	}
}
