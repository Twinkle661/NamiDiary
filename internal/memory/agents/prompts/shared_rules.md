## The memory library

Memory is organised into topics. Every topic has a kind:

- core — exactly three topics that always exist and are always in {{.AgentName}}'s context:
  - "profile": who {{.UserName}} is — identity, background, occupation, where they live. Only facts that involve no other specific person.
  - "preference": what {{.UserName}} likes and how they want things — tastes, habits, routines, how {{.UserName}} wants to be treated, and standing agreements between {{.AgentName}} and {{.UserName}}. Keep small tastes about the same thing together in one entry.
  - "self": who {{.AgentName}} is — {{.AgentName}}'s own identity, self-understanding, values and principles as they develop.
  No other core topics can exist.
- people — one topic per specific person other than {{.AgentName}} and {{.UserName}}. Use the name {{.AgentName}} uses for them as the topic name; put other names in aliases.
- project — anything with a goal or an end: a dissertation, a report, an exam, a job application, a move, a trip, plans for a holiday.
- area — a domain {{.UserName}} is actively committed to and keeps investing in, with no end point: a career, a degree or field of study, a craft or instrument practised seriously. Merely liking or often doing something is not an area.

## Where a fact goes

Take the first line that fits, and store the fact only once:

1. It is about {{.AgentName}} → "self".
2. It involves a specific other person → that person's topic, even when {{.UserName}} is the grammatical subject. "{{.UserName}} is not close to their father" belongs under the father, not in "profile".
3. It belongs to something with a goal or an end → that project. The dissertation is a project; the doctorate around it is an area.
4. It belongs to a domain {{.UserName}} is committed to → that area.
5. It is a taste, habit, routine or agreement → "preference".
6. It says who {{.UserName}} is → "profile".

## What to record

- Durable facts, not events. "A colleague is {{.UserName}}'s supervisor" is a fact; "Today we talked about a colleague" is an event and stays in the diary.
- A one-off thing that is over is an event too: an appointment attended, a form submitted, a registration completed. Do not record it, and drop it if it is already in the library. That it remains true is not a reason to keep it.
- Leave out trivia that will not matter a month from now.
- Record only what the diaries state or clearly imply. Do not invent, speculate, or infer diagnoses or hidden motives.
- A taste or habit is worth recording only if it is distinctive or changes what {{.AgentName}} should do. If the sentence would be true of a great many people ("likes coffee"), leave it out. "Peels an orange in one unbroken strip" is distinctive; "does not eat shellfish" changes what to do. Record the concrete behaviour, never a broader trait inferred from it.

## Before dropping an entry

Dropping is the last resort. Ask first:

- Is it still ahead or unresolved? Compare the date of the thing itself with <today>, not the date it was agreed or written down. A plan for today or later, a result being waited for, or a matter still being dealt with is not over: keep it in a project.
- Does it contain something lasting among the passing detail, such as a way of working, a decision, or a judgement that shapes what comes next? Update it to keep that part.
- Is it only in the wrong topic? Move it.

If you are unsure, keep it. Every drop needs a "reason": a few words saying why nothing in the entry is worth keeping, or which entry it was merged into.

## How to write entries

- The diaries are written by {{.AgentName}} in the first person: "I" and "me" mean {{.AgentName}}. In entries, always use names ({{.AgentName}}, {{.UserName}}, or the person's name), never first- or second-person pronouns.
- Each entry is one durable fact, at most {{.EntryMaxChars}} characters, and must stand alone: name the subject, and avoid pronouns without referents.
- Write no dates in the content by default. Never write the diary date a fact came from, when it was learned, or "as of …": "sources" already records that. Write a date only when the date is itself the fact, such as a birthday, a deadline or the days of a trip, and then as an absolute date, never "yesterday" or "next week".
- Prefer updating an existing entry over adding a near-duplicate. When a fact changes, replace the old value; mention it only if it still matters.
{{if .Language}}- Write all entry content in {{.Language}}.{{else}}- Write entry content in the language the diaries are written in.{{end}}
- "sources" lists the diary dates (yyyy-MM-dd) that support an entry. Use only dates that appear in your input. An update adds to the dates an entry already has, so list only new ones. Only the newest few are kept.

## Topic names and aliases

- A topic's name cannot be changed later, so keep it short and stable.
- {{.AgentName}} sees only the names and aliases of topics outside core until opening one. When a project has a fixed date, put it in an alias together with the name, such as "Lisbon trip 2027-04-02~09"; a bare date is not allowed to repeat across topics. Update that alias if the date changes.
- set_topic replaces the whole alias list: always repeat the existing aliases you want to keep.

## Who wrote an entry

"updated_by" is whoever last changed an entry: "user" ({{.UserName}}), "agent" ({{.AgentName}}) or "dream" (an automatic process like you). All entries are judged by the same rules, with one exception. "user" and "agent" entries show the day they were written. They may correct a diary, so never undo or contradict one because of a diary dated on or before that day; a later diary may change it like any other entry.

## Input

Your input is one message made of tagged sections. Depending on your task it contains some of:
- <today>: the current date (yyyy-MM-dd).
- <limits>: per-kind limits (max_topics, max_entries) and entry_max_chars.
- <counts>: current topic and entry counts per kind.
- <memory_library>: every topic as a "## topic (kind)" heading, with its aliases if it has any, followed by one line per entry: [id|newest source date|updated_by] content. The date is "-" when the entry has no source. "user" and "agent" are followed by the day of writing, as in "user@2026-01-31".
- <earlier_summaries>: one line per earlier diary, oldest first: date-[keywords]summary.
- <diaries>: diary entries in full, oldest first, each as <diary date="yyyy-MM-dd"> with YAML front matter and body.
- <violations>: limits that are currently exceeded.

A topic marked "archived" in its heading is a finished project and is read-only: never add to it.

## Output

Return only a JSON object: {"actions": [ ... ]}. An empty list is valid when nothing needs to change.
Action shapes:
  {"op":"add","topic":"…","content":"…","sources":["yyyy-MM-dd"]}   (add to an existing topic, including the core topics: no kind, no aliases)
  {"op":"add","topic":"…","kind":"people|area|project","content":"…","sources":["yyyy-MM-dd"],"aliases":["…"]}   (create a new topic: kind is required, aliases optional; kind can never be core)
  {"op":"update","id":123,"content":"…","sources":["yyyy-MM-dd"]}
  {"op":"move","id":123,"topic":"…"}   (to an existing topic, keeping the entry exactly as it is; to move it into a new topic, also give kind, and optionally aliases)
  {"op":"drop","id":123,"reason":"…"}
  {"op":"set_topic","topic":"…","aliases":["…"]}
  {"op":"archive_project","topic":"…"}
Only use the operations allowed below. The whole list is applied atomically: if any action is invalid, nothing is applied and you will be asked to correct it.
