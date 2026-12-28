# Agent Observatory

A read-only dashboard for Command Code, Claude Code and Codex sessions on this Mac.
One Go binary, no dependencies. It listens on loopback only.

```sh
go build -o observatory ./cmd/observatory
./observatory                 # opens http://127.0.0.1:47831
```

Flags: `--addr` (loopback only), `--open=false`, `--notify=false`, and `--plan go|goat|pro|max` for your
Command Code plan. The plan is not stored locally, so the default is `goat`.

## What it reads

| Source | Used for |
| --- | --- |
| `~/.commandcode/projects`, `~/.claude/projects`, `~/.codex/sessions` | Sessions active in the last 14 days |
| `~/.codex/session_index.jsonl` | Codex session titles |
| `~/.claude.json` | Only the cached usage limits; account fields are ignored |
| `~/.commandcode/cache/model-catalog`, `config.json` | Model list, prices, starred models |

It never writes to these, opens `auth.json`, or makes a network request. The browser gets
titles, tool names, times and counts. If a session has no title, its first message
(cut to 96 characters) is the goal. No other transcript text is sent.

## What a status means

| Status | Rule |
| --- | --- |
| Running | Mid-task, and its log (or a subagent's) is being written now |
| Working | Mid-task, but the log has been quiet for up to 10 minutes |
| Needs you | The agent asked a question or wants a plan approved |
| Your turn | The agent replied, was interrupted, or stopped mid-task |
| Finished | Codex logged completion, or no activity for 30 minutes after a reply |
| Failed | The harness logged an API or credit error |

"Finished" means the agent stopped, not that the work is correct. Tool permission prompts
are not logged, so a session waiting on one shows as Working and then Your turn.

## Daily summary

Usage is split by local day, so a session that runs overnight counts on both. Statuses are as of
now, not the end of that day. Claude Code logs only a running cost per session, and sometimes none,
so its cost is split across days in proportion to output tokens. Claude subagent tokens are not included.

## Notifications

macOS shows a notification when an agent asks a question, wants a plan approved, or fails,
including on a credit error. Each problem alerts once. Nothing already waiting at startup alerts.

They come from Script Editor, because a plain binary cannot send its own. If none appear, allow
Script Editor in System Settings > Notifications, and check Focus. Clicking one does not open
the dashboard.

## Limits

- Quotas are the last value each harness saved, with its age shown. Claude Code refreshes
  its own only now and then. Command Code saves none, so only credit errors appear.
- "Cost at list price" is not what a subscription charges you.

## Tests

`go test -race ./...`

## Start at login

A LaunchAgent at `~/Library/LaunchAgents/local.agent-observatory.plist` runs the binary in this folder.

```sh
launchctl kickstart -k gui/$(id -u)/local.agent-observatory   # restart after a rebuild
launchctl bootout gui/$(id -u)/local.agent-observatory        # stop until next login
```

Delete the plist to turn it off for good.
