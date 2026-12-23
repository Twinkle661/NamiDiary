package backup_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Twinkle661/NamiDiary/internal/apperr"
	"github.com/Twinkle661/NamiDiary/internal/memory"
	"github.com/Twinkle661/NamiDiary/internal/memory/backup"
	"github.com/Twinkle661/NamiDiary/internal/testutil"
)

func seeded(t *testing.T) (*memory.Store, *backup.Manager) {
	t.Helper()
	s, c := testutil.Store(t)
	if _, err := s.Apply(context.Background(), memory.Dream, []memory.Action{
		{Op: "add", Topic: "profile", Content: "逗号, 引号 \" 和\n换行", Sources: []string{"2026-01-01", "2026-01-02"}},
		{Op: "add", Topic: "研究", Kind: "area", Content: "first", Aliases: []string{"study", "a, b"}},
		{Op: "add", Topic: "研究", Content: "second"},
		{Op: "add", Topic: "goal", Kind: "project", Content: "over"},
		{Op: "add", Topic: "profile", Content: "deleted later"},
		{Op: "set_topic", Topic: "self", Aliases: []string{"me"}},
		{Op: "archive_project", Topic: "goal"}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(context.Background(), memory.Dream, []memory.Action{{Op: "drop", ID: 5}}, memory.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	return s, backup.New(s, c.App.DataDir, c.Memory.Backup.Retention)
}
func dump(t *testing.T, s *memory.Store) string {
	t.Helper()
	l, err := s.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(l)
	return string(b)
}
func export(t *testing.T, s *memory.Store) string {
	t.Helper()
	l, _ := s.Library(context.Background())
	b, err := backup.EncodeCSV(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func TestTransferRoundTrip(t *testing.T) {
	s, b := seeded(t)
	ctx := context.Background()
	before, raw := dump(t, s), export(t, s)
	if !strings.HasPrefix(raw, "\ufefftopic,kind,") {
		t.Fatalf("header %q", raw[:40])
	}
	// As exported, without the mark, and with a spreadsheet's CRLF and blank rows.
	for _, file := range []string{raw, strings.TrimPrefix(raw, "\ufeff"), strings.ReplaceAll(raw, "\n", "\r\n") + ",,,,,,,,\r\n"} {
		r, err := b.Import(ctx, []byte(file))
		if err != nil {
			t.Fatal(err)
		}
		if r.Entries != 4 || r.Added+r.Changed+r.Removed != 0 || dump(t, s) != before {
			t.Fatalf("round trip %+v\n%s\n%s", r, before, dump(t, s))
		}
	}
}
func TestTransferEdits(t *testing.T) {
	s, b := seeded(t)
	ctx := context.Background()
	before := dump(t, s)
	raw := strings.Replace(export(t, s), ",first,", ",first edited,", 1)
	lines := []string{}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, ",second,") {
			lines = append(lines, line)
		}
	}
	raw = strings.Join(lines, "\n") + "研究,,,,,new here\nRobin,people,,,,new person\n"
	r, err := b.Import(ctx, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r.Entries != 5 || r.Added != 2 || r.Changed != 1 || r.Removed != 1 {
		t.Fatalf("counts %+v", r)
	}
	l, _ := s.Library(ctx)
	study := l[l.Resolve("study")]
	if len(study.Entries) != 2 || study.Entries[0].ID != 2 || study.Entries[0].Content != "first edited" || study.Entries[0].UpdatedBy != memory.User {
		t.Fatalf("edited %+v", study)
	}
	// Id 5 was used and dropped before; it is not issued again.
	robin := l[l.Resolve("Robin")].Entries[0]
	if study.Entries[1].ID != 6 || robin.ID != 7 || robin.UpdatedBy != memory.User || robin.Updated == "" {
		t.Fatalf("new entries %+v %+v", study.Entries[1], robin)
	}
	if e := l[l.Resolve("profile")].Entries[0]; e.UpdatedBy != memory.Dream {
		t.Fatal("untouched entry changed author")
	}
	if err = b.Restore(ctx, r.Snapshot, true); err != nil || dump(t, s) != before {
		t.Fatalf("safety snapshot %v", err)
	}
}
func TestTransferRejectsWholeFile(t *testing.T) {
	s, b := seeded(t)
	before := dump(t, s)
	head := "topic,kind,aliases,archived,id,content,sources,updated,updated_by\n"
	for _, tc := range []struct{ file, want string }{
		{"", "empty"},
		{head, "no entries"},
		{"topic;content\nprofile;x\n", "comma-separated"},
		{"topic,kind\nprofile,core\n", "Missing column: content"},
		{"topic,content\nprofile,\xff\n", "not UTF-8"},
		{head + "profile,core,,,1,ok\n,area,,,,x\n", "Row 3: topic is blank"},
		{head + "Robin,,,,,x\n", "Row 2: topic \"Robin\" needs a kind"},
		{head + "Robin,people,,,,x\nRobin,area,,,,y\n", "Row 3: kind"},
		{head + "Robin,people,\"[\"\"a\"\"]\",,,x\nRobin,,\"[\"\"b\"\"]\",,,y\n", "Row 3: aliases differ"},
		{head + "Robin,people,mum,,,x\n", "Row 2: aliases must look like"},
		{head + "Robin,people,,,,x\nSam,people,\"[\"\"robin\"\"]\",,,y\n", "Row 3: the name or alias \"robin\" is already used in row 2"},
		{head + "Robin,core,,,,x\n", "core is only for"},
		{head + "Robin,people,,2026-01-01T00:00:00Z,,x\n", "only projects can be archived"},
		{head + "profile,core,,,3,x\nprofile,core,,,3,y\n", "Row 3: id 3 is already used in row 2"},
		{head + "profile,core,,,abc,x\n", "Row 2: id must be"},
		{head + "Robin,people,,,,\n", "Row 2: content is blank"},
		{head + "profile,core,,,,x,2026-01-01\n", "Row 2: sources must look like"},
		{head + "profile,core,,,,x,,23/12/2026 20:48\n", "Row 2: updated must be"},
		{head + "profile,core,,,,x,,,someone\n", "Row 2: updated_by must be"},
		{head + "profile,core,,,," + strings.Repeat("界", 201) + "\n", "Row 2: content has 201 characters"},
	} {
		_, err := b.Import(context.Background(), []byte(tc.file))
		var e *apperr.Error
		if !errors.As(err, &e) || e.Status != 400 || !strings.Contains(e.Message, tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
		if dump(t, s) != before {
			t.Fatalf("rejected file changed the library: %q", tc.file)
		}
	}
	file := head
	for i := 0; i < 30; i++ {
		file += fmt.Sprintf("topic %d,,,,,x\n", i)
	}
	_, err := b.Import(context.Background(), []byte(file))
	var e *apperr.Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "29 more") || len(e.Details.(map[string]any)["rows"].([]string)) != 21 {
		t.Fatalf("all problems should be reported: %+v", err)
	}
}
