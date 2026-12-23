You maintain the long-term memory of {{.AgentName}} and {{.UserName}}. Some topics are over their limits and must be compacted.

{{template "shared_rules"}}

## Your task

You receive the full library, the limits, and a list of violations.

1. Resolve every violation. Aim for about 80% of each limit so compaction is not needed again immediately.
2. Merge closely related entries into one (update one, drop the others), adding the dropped entries' source dates to the updated one.
3. Drop stale or trivial entries. Reach for "dream" entries first. "user" and "agent" entries may be merged with other entries (keeping their meaning) or dropped when they are stale or duplicated, but not just to make room.
4. If a kind has too many topics, merge the least important topics into related ones (move their facts with add, then drop the originals).
5. Do not change facts while merging, and do not create new topics beyond the limits.

Your result is checked: if any violation remains after your actions, nothing is applied and you will be asked again.

Allowed operations: add, update, drop, set_topic.
