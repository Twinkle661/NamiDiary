package backup

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Twinkle661/NamiDiary/internal/apperr"
	"github.com/Twinkle661/NamiDiary/internal/memory"
)

// The transfer format is one flat table for people to read and edit in a
// spreadsheet: a row per entry, repeating its topic's columns. Snapshots keep
// their own two-file format.
var transferHeader = []string{"topic", "kind", "aliases", "archived", "id", "content", "sources", "updated", "updated_by"}

// Spreadsheets need the mark to recognise UTF-8.
const bom = "\ufeff"

// maxRowErrors keeps the reply readable when a whole column is wrong.
const maxRowErrors = 20

// EncodeCSV writes the whole library. Topics without entries (only core topics
// can be empty) get a row with blank entry columns.
func EncodeCSV(l memory.Library) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(bom)
	w := csv.NewWriter(&b)
	rows := [][]string{transferHeader}
	for _, t := range l {
		aliases, _ := json.Marshal(t.Aliases)
		archived := ""
		if t.Archived != nil {
			archived = *t.Archived
		}
		topic := []string{t.Topic, t.Kind, string(aliases), archived}
		if len(t.Entries) == 0 {
			rows = append(rows, append(slices.Clone(topic), "", "", "", "", ""))
		}
		for _, e := range t.Entries {
			sources, _ := json.Marshal(e.Sources)
			rows = append(rows, append(slices.Clone(topic), strconv.FormatInt(e.ID, 10), e.Content, string(sources), e.Updated, string(e.UpdatedBy)))
		}
	}
	err := w.WriteAll(rows)
	return b.Bytes(), err
}

type decodeOptions struct {
	Current  memory.Library
	LastID   int64
	MaxChars int
	Now      time.Time
}

// decodeCSV parses an edited table into a complete library. Every problem is
// reported with its spreadsheet row; the header is row 1.
func decodeCSV(raw []byte, o decodeOptions) (memory.Library, error) {
	if !utf8.Valid(raw) {
		return nil, apperr.Invalid("The file is not UTF-8. Save it as \"CSV UTF-8\".")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(raw), bom)))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, apperr.Invalid("Invalid CSV: " + err.Error())
	}
	if len(records) == 0 {
		return nil, apperr.Invalid("The file is empty.")
	}
	column := map[string]int{}
	for i, h := range records[0] {
		h = strings.ToLower(strings.TrimSpace(h))
		if _, dup := column[h]; dup || !slices.Contains(transferHeader, h) {
			return nil, apperr.Invalid(fmt.Sprintf("Unexpected column %q. Columns must be comma-separated: %s.", h, strings.Join(transferHeader, ",")))
		}
		column[h] = i
	}
	for _, h := range []string{"topic", "content"} {
		if _, ok := column[h]; !ok {
			return nil, apperr.Invalid("Missing column: " + h + ".")
		}
	}

	problems := []string{}
	fail := func(row int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("Row %d: ", row)+fmt.Sprintf(format, args...))
	}
	lib := memory.Library{}
	index := map[string]int{} // topic name -> position in lib
	firstRow := []int{}       // first spreadsheet row of each topic
	aliasSet := map[int]bool{}
	ids := map[int64]int{}
	type slot struct{ topic, entry int }
	unnumbered := []slot{}
	last := o.LastID
	stamp := o.Now.UTC().Format(time.RFC3339Nano)
	for i, rec := range records[1:] {
		row := i + 2
		cell := func(name string) string {
			if c, ok := column[name]; ok && c < len(rec) {
				return strings.TrimSpace(rec[c])
			}
			return ""
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		if len(rec) > len(records[0]) {
			fail(row, "more cells than the header has columns.")
			continue
		}
		topic := cell("topic")
		if topic == "" {
			fail(row, "topic is blank.")
			continue
		}
		ti, seen := index[topic]
		if !seen {
			ti = len(lib)
			index[topic] = ti
			firstRow = append(firstRow, row)
			lib = append(lib, memory.Topic{Topic: topic, Aliases: []string{}, Entries: []memory.Entry{}})
		}
		// Topic columns may be left blank on all rows but one; where they are
		// filled in they have to agree.
		t := &lib[ti]
		if kind := strings.ToLower(cell("kind")); kind != "" {
			if t.Kind != "" && t.Kind != kind {
				fail(row, "kind %q differs from %q in an earlier row of topic %q.", kind, t.Kind, topic)
			}
			t.Kind = kind
		}
		if raw := cell("aliases"); raw != "" {
			var aliases []string
			if json.Unmarshal([]byte(raw), &aliases) != nil || aliases == nil {
				fail(row, "aliases must look like [\"one\",\"two\"].")
			} else {
				if aliasSet[ti] && !slices.Equal(t.Aliases, aliases) {
					fail(row, "aliases differ from an earlier row of topic %q.", topic)
				}
				t.Aliases = aliases
				aliasSet[ti] = true
			}
		}
		if archived := cell("archived"); archived != "" {
			if _, err := time.Parse(time.RFC3339Nano, archived); err != nil {
				fail(row, "archived must be a time such as 2026-01-31T12:00:00Z.")
			} else if t.Archived != nil && *t.Archived != archived {
				fail(row, "archived differs from an earlier row of topic %q.", topic)
			}
			t.Archived = &archived
		}

		e := memory.Entry{Content: cell("content"), Sources: []string{}, Updated: stamp, UpdatedBy: memory.User}
		if e.Content == "" {
			// A core topic exists even without entries; elsewhere this is a mistake.
			if !memory.IsCoreTopic(topic) || cell("id") != "" {
				fail(row, "content is blank. Delete the row to remove an entry.")
			}
			continue
		}
		if raw := cell("id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 1 {
				fail(row, "id must be a positive number, or blank for a new entry.")
			} else if other, dup := ids[id]; dup {
				fail(row, "id %d is already used in row %d. Leave it blank for a new entry.", id, other)
			} else {
				ids[id] = row
				e.ID = id
				last = max(last, id)
			}
		}
		if raw := cell("sources"); raw != "" {
			var dates []string
			err := json.Unmarshal([]byte(raw), &dates)
			if err == nil {
				dates, err = memory.NormalizeSources(dates)
			}
			if err != nil {
				fail(row, "sources must look like [\"2026-01-31\"].")
			} else {
				e.Sources = dates
			}
		}
		if raw := cell("updated"); raw != "" {
			if _, err := time.Parse(time.RFC3339Nano, raw); err != nil {
				fail(row, "updated must be a time such as 2026-01-31T12:00:00Z, or blank for now.")
			} else {
				e.Updated = raw
			}
		}
		if raw := memory.Source(strings.ToLower(cell("updated_by"))); raw != "" {
			if raw != memory.User && raw != memory.Agent && raw != memory.Dream {
				fail(row, "updated_by must be user, agent or dream, or blank for user.")
			} else {
				e.UpdatedBy = raw
			}
		}
		unchanged := false
		if ci, cj := o.Current.Find(e.ID); ci >= 0 {
			old := o.Current[ci].Entries[cj]
			unchanged = old.Content == e.Content
			// New wording under the old timestamp is a manual edit, so it counts
			// as the user's from now on.
			if !unchanged && old.Updated == e.Updated {
				e.Updated, e.UpdatedBy = stamp, memory.User
			}
		}
		if n := utf8.RuneCountInString(e.Content); n > o.MaxChars && !unchanged {
			fail(row, "content has %d characters; the limit is %d.", n, o.MaxChars)
		}
		t.Entries = append(t.Entries, e)
		if e.ID == 0 {
			unnumbered = append(unnumbered, slot{ti, len(t.Entries) - 1})
		}
	}
	// New entries are numbered last, above every id in use or used before.
	for _, s := range unnumbered {
		last++
		lib[s.topic].Entries[s.entry].ID = last
	}

	names := map[string]int{}
	entries := 0
	for ti := range lib {
		t := &lib[ti]
		row := firstRow[ti]
		entries += len(t.Entries)
		if t.Kind == "" {
			if i := o.Current.Resolve(t.Topic); i >= 0 && o.Current[i].Topic == t.Topic {
				t.Kind = o.Current[i].Kind
			}
		}
		switch {
		case memory.IsCoreTopic(t.Topic) != (t.Kind == "core"):
			fail(row, "topic %q cannot have kind %q; core is only for %s.", t.Topic, t.Kind, strings.Join(memory.CoreTopics, ", "))
		case t.Kind != "core" && t.Kind != "people" && t.Kind != "area" && t.Kind != "project":
			fail(row, "topic %q needs a kind: people, area or project.", t.Topic)
		case t.Archived != nil && t.Kind != "project":
			fail(row, "only projects can be archived.")
		}
		if len(t.Aliases) > 10 {
			fail(row, "topic %q has more than 10 aliases.", t.Topic)
		}
		for _, name := range append([]string{t.Topic}, t.Aliases...) {
			low := strings.ToLower(name)
			if other, dup := names[low]; dup {
				fail(row, "the name or alias %q is already used in row %d.", name, other)
			}
			names[low] = row
		}
	}
	if len(problems) > 0 {
		message := problems[0]
		if n := len(problems) - 1; n > 0 {
			message += fmt.Sprintf(" (%d more in details)", n)
		}
		if len(problems) > maxRowErrors {
			problems = append(problems[:maxRowErrors], "…")
		}
		e := apperr.Invalid(message)
		e.Details = map[string]any{"rows": problems}
		return nil, e
	}
	if entries == 0 {
		return nil, apperr.Invalid("The file has no entries; nothing was imported.")
	}
	for _, c := range memory.Empty() {
		if lib.Resolve(c.Topic) < 0 {
			lib = append(lib, c)
		}
	}
	if err := memory.ValidateLibrary(lib); err != nil {
		return nil, err
	}
	lib.Sort()
	return lib, nil
}

// ImportResult counts entries; Snapshot holds the library as it was before.
type ImportResult struct {
	Entries  int    `json:"entries"`
	Added    int    `json:"added"`
	Changed  int    `json:"changed"`
	Removed  int    `json:"removed"`
	Snapshot string `json:"snapshot"`
}

// Import replaces the whole library with an edited table. Nothing is written
// unless the whole file is valid.
func (m *Manager) Import(ctx context.Context, raw []byte) (ImportResult, error) {
	var out ImportResult
	current, err := m.Store.Library(ctx)
	if err != nil {
		return out, err
	}
	last, err := m.Store.LastID(ctx)
	if err != nil {
		return out, err
	}
	lib, err := decodeCSV(raw, decodeOptions{Current: current, LastID: last, MaxChars: m.Store.Config.EntryMaxChars, Now: time.Now()})
	if err != nil {
		return out, err
	}
	for _, t := range lib {
		for _, e := range t.Entries {
			out.Entries++
			if ci, cj := current.Find(e.ID); ci < 0 {
				out.Added++
			} else if current[ci].Topic != t.Topic || current[ci].Entries[cj].Content != e.Content {
				out.Changed++
			}
		}
	}
	for _, t := range current {
		for _, e := range t.Entries {
			if i, _ := lib.Find(e.ID); i < 0 {
				out.Removed++
			}
		}
	}
	if out.Snapshot, err = m.Snapshot(ctx); err != nil {
		return out, err
	}
	if err = m.Store.Replace(ctx, lib); err != nil {
		return out, err
	}
	_, err = m.Snapshot(ctx)
	return out, err
}
