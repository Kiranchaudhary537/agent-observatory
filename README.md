# Agent Observatory

A dashboard for Command Code, Claude Code and Codex sessions on your own computer. It only reads,
except for two actions you start yourself: stopping a Claude Code session, and replying to a closed one.
One Go binary, no dependencies. It listens on loopback only.

![Overview: a 3D chart of tokens per hour, and what is running or waiting](docs/overview.jpg)

![Projects: every project, by the folder it is in and by the Claude app project that started work in it](docs/projects.jpg)

![One project: its sessions, their subagents, and who worked in each package](docs/project.jpg)

![Connections: sessions and the subagents they handed work to](docs/connections.jpg)

![Timeline: when each session worked and waited](docs/timeline.jpg)

![Messages: what each of your messages cost, and a search through every conversation](docs/messages.jpg)

![A conversation, with every command and its result](docs/conversation.jpg)

![Risky actions: force pushes, deletions and discarded changes](docs/risks.jpg)

The pictures show invented data, made by [docs/sample-data.py](docs/sample-data.py).

## Install

You need a Mac with macOS 13 or newer, and at least one of the three tools. There is no account and nothing to
set up: it finds the session logs in your home folder.

```sh
curl -L https://github.com/Kiranchaudhary537/agent-observatory/releases/latest/download/observatory-mac.tar.gz | tar xz
./observatory                 # opens http://127.0.0.1:47831
```

One file runs on Apple silicon and Intel. It is not signed by an Apple developer account, so if you download it
in a browser instead, macOS blocks it the first time. To allow it, open System Settings, Privacy & Security, and
choose **Open Anyway**.

With [Go](https://go.dev/dl/) 1.23 or newer you can build it yourself:

```sh
go install github.com/Kiranchaudhary537/agent-observatory/cmd/observatory@latest
~/go/bin/observatory
```

| System | State |
| --- | --- |
| macOS | Works. This is where it is made and tested |
| Linux | Builds with Go, but has not been tested. Alerts need `notify-send` |
| Windows | Does not build |

It looks only in the default folders below, so a moved one (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`) is not found.

Flags: `--addr` (loopback only), `--open=false`, `--notify=false`, and `--plan go|goat|pro|max` for your
Command Code plan. The plan is not stored locally, so the default is `goat`.

## What it reads

| Source | Used for |
| --- | --- |
| `~/.commandcode/projects`, `~/.claude/projects`, `~/.codex/sessions` | Sessions active in the last 14 days, and open Claude Code chats of any age |
| `~/.codex/session_index.jsonl` | Codex session titles |
| `~/.claude/sessions` | Which Claude Code sessions are open, busy or waiting on you |
| `~/.claude/projects/*/*/subagents/*.meta.json` | What each subagent was asked to do, in a few words |
| `~/Library/Application Support/Claude/claude-code-sessions` | Only chat IDs and which chat started which, to open and connect them |
| `~/.claude.json` | Only the cached usage limits and the folders of your projects; account fields are ignored |
| `~/Library/Application Support/Claude/Local Storage` | Only the names of the projects and threads you opened in the Claude app |
| `~/.codex/config.toml`, `~/.codex/state_*.sqlite` | Only the folders and names of Codex projects |
| `~/Library/Application Support/Command Code/snapshot.json` | Only the folders and names of Command Code projects |
| `git log` in the repositories your sessions used | Commit titles, times and changed files, never their contents |
| `git worktree list` in those repositories | Extra folders left behind |
| `git ls-files` in those repositories | Which packages a project has, from files such as `package.json` and `go.mod` |
| `ps`, `lsof` | CPU, memory, ports and commands of programs that sessions started or that run in your projects |
| `~/.commandcode/cache/model-catalog`, `config.json` | Model list, prices, starred models |

It never writes to these, opens `auth.json`, or makes a network request itself. A reply you send runs Claude Code,
which does all of that as usual.

The full text of a conversation is read from its log when you open it or search, and is not kept. The rest of the
page gets titles, your messages cut to 96 characters, commands cut to 400, tool names, times and counts. Anything
that looks like a password, key or token is hidden everywhere, but an unusual one can still show, so take care
when you share your screen.

## What a status means

| Status | Rule |
| --- | --- |
| Running | Mid-task, and its log (or a subagent's) is being written now |
| Working | Mid-task, but the log has been quiet for up to 10 minutes |
| Needs you | The agent asked a question, wants a plan approved, or (Claude Code) shows a permission prompt |
| Your turn | The agent replied, was interrupted, or stopped mid-task. An open Claude Code chat stays here until you close it |
| Finished | Codex logged completion, or no activity for 30 minutes after a reply in a chat that is not open |
| Failed | The harness logged an API or credit error |

"Finished" means the agent stopped, not that the work is correct. Claude Code also records
whether each open session is busy or waiting, and that overrides the log: a long quiet command stays
Working, and closing a session mid-task ends it at once. Command Code and Codex record no such thing, so
one waiting on a permission prompt shows as Working and then Your turn.

## What is counted

- The period, tool, search and status filters apply to the whole page: numbers, charts, board, table and
  daily summary. The one exception is the 3D chart, which always covers 14 days and dims those outside the period.
- Tokens and costs count only what was used in the period, not a session's whole life.
- Running sessions, open Claude Code chats and those that need you always show, whatever the period.
- Claude subagents count toward the session that started them. Copies made by forking a chat are skipped.
- "Plans near or at limit" means a plan has used 80% or more, or is blocked.
- A forked Claude Code chat counts only what happened after the fork. A fork you never used is hidden.
- A Command Code chat that runs through Claude Code is one session, listed under Command Code.
- A session belongs to the first Git repository it works in, or else to the folder it started in. Git worktrees count as
  their main repository. Folders with the same name count as one project.
- Work a session does in a second project is listed there too, but its tokens and cost count only once, in its own.

## Views

- **Overview**: a 3D chart of every hour in the last 14 days (drag or use the arrow keys, click an hour for
  its day, or flatten it), what is running, waiting or open, usage over time, plan limits, projects and models.
- **Projects**: every project, grouped by folder. Open one for its sessions and their subagents, who worked in each
  package or folder, sessions that came from other projects, commits and pull requests, your costliest messages, risky
  actions, and programs or worktrees left behind. From there, see only that project in any other view.
  Projects in the Claude app come first, with their threads and any sessions they started on this computer. Folders
  that Claude Code, Codex or Command Code list as a project show even without recent work.
- **Board**: sessions in columns by status. Agents set the status, so cards move themselves and cannot be dragged.
- **Timeline**: when each session and subagent worked, waited for your answer, or went over 15 minutes mid-task
  without output, and how many worked at once. Pick a day to zoom in.
- **Connections**: which sessions and subagents worked together. Sessions are joined when one was forked from,
  started by, or sent messages to another, and each session shows the subagents it handed work to.
- **Table**: every session, sortable by any column.
- **Messages**: what each of your messages cost, with the work and subagents that followed it, and a search through
  every conversation of the last 14 days.
- **Hidden work**: commands running in the background, messages waiting in line, programs left running in your
  projects, and extra Git worktrees. It only lists them.
- **Risky actions**: force pushes, deletions, discarded changes, dropped data, merges, edits outside the project.

Click a session or a subagent for its details. **All projects** hides projects from every view and total in this
browser; their alerts still arrive.

**Show it in** takes an open session or subagent to another view, where it is marked. It stays marked as you
switch views, until you stop following it. The daily summary can open its day in the timeline.

The view and filters are kept in the address, so a bookmark restores them. The page is dark only.

## Daily summary

Usage is split by local day, so a session that runs overnight counts on both. Statuses are as of
now, not the end of that day. Claude Code logs only a running cost per session, and sometimes none,
so its cost is split across days and messages by the tokens used, weighted by what each kind costs.
Models are weighted alike, so work by a cheaper subagent looks somewhat dearer than it was.

## What a session is doing and what it made

- **Running now**: the command or tool in use, and for how long. For open Claude Code sessions also the CPU and
  memory of the session and everything it started, read with `ps` every 3 seconds while the page is visible.
  Anything that looks like a password or token is hidden, but an unusual one can still show.
- **Results**: its commits, the pull requests it opened, and files it edited that are in none of its commits.
  A commit counts for a session when one of its commands names the commit's title and ran at that time.
  Git is only read. After an amend or rebase only the last version counts.

## Going back to a session

Open a session and choose **Open in Claude app** or **Open in VS Code**, or copy the command that resumes it in
a terminal. A chat that is already running gets no command, because two copies would write to one chat.
The Command Code app cannot open a chat by link, so those sessions have only the command.

## Reading and answering a conversation

Open a session or subagent and choose **Read conversation**. It shows your messages, also those sent while it was
working, the replies, every command with its result, the system prompt, and what was sent automatically. It
follows a running session. Markdown is shown formatted, and steps in a row fold into one line. Pictures in a message
are shown as links, so opening a chat loads nothing from the internet. Most of Claude's thinking is logged empty, so little of it can be shown.

A Claude Code session that is not open anywhere can be answered there. The dashboard runs `claude --print --resume` in
the session's folder, with your message as input.

- It uses the default permission mode. What your settings do not already allow is refused, and nobody is asked.
- It refuses a session that is open elsewhere, because two copies would write to one chat.
- Two replies can run at once, each for up to 30 minutes, and you can stop them. They end when the dashboard quits.
- Only the dashboard's own page can ask for it. Each one is logged to stderr, without its text.

A question or permission prompt in an open session has to be answered in its own app. Codex and Command Code
sessions cannot be answered here.

## Stopping a session

Open a running Claude Code session and choose **Stop session**. After you confirm, the dashboard
sends that one process `SIGTERM`, which ends the whole session. The chat stays saved and can be resumed.

- It refuses unless the session, process ID, start time, owner and program still match what you confirmed.
- It never force-quits. If the process is still running after 10 seconds, it says so.
- Only the dashboard's own page can ask for it. Each attempt is logged to stderr.
- The Claude app shows a stopped session as failed, "exited with code 143".

The button appears only for the terminal and the Claude app, where it has been tried. To add another
app, try it on a throwaway session first, then add its `entrypoint` to `apps` in `internal/stop/stop.go`.
Codex shares one process between chats, and Command Code records no process, so neither can be stopped.

## Notifications

macOS shows a notification when an agent asks a question, wants a plan or a permission approved, ends its
reply with a question, or fails. It also warns when a plan reaches 80% of a limit, or would run out before
the reset at the pace so far. It also warns when
an agent may be stuck, or did something hard to undo: a force push, a folder deleted outside the project, dropped
database tables, a deleted repository, or a script run straight from the internet. Each problem alerts once. Nothing already waiting at startup alerts.

They come from Script Editor, because a plain binary cannot send its own. If none appear, press **Test alert** on the page, then allow
Script Editor in System Settings > Notifications, and check Focus. Clicking one does not open
the dashboard.

## Limits

- Only work on this computer is seen. Sessions in the cloud or on another machine leave no log here.
- Codex and Command Code do not record which chats are open, and a new chat of theirs can take 30 seconds to appear.
- A project in the Claude app is known by what the app remembers of the ones you opened lately, and by sessions it
  started here. What its threads do in the cloud, its files and its status are not saved here. Follow the link to see them.
- Projects in ChatGPT and older chat projects in Claude are not listed, because they hold chats and not coding sessions.
- Files changed by a shell command are not always seen, so a package can have had more work than it shows.
- Results miss commits without a title in the command (merges, cherry-picks, an editor), repositories that no longer
  exist, and all Codex work. They do not say whether a commit was merged or a pull request is still open.
- CPU and memory are known only for Claude Code. Memory shared between programs is counted for each.
- "May be stuck" is a hint. It means a working session logged nothing for 15 minutes with no subagent running, or
  (Claude Code) the same tool error came back three times since your last message. A long build can look the same.
- Timeline times come from the gaps between log lines, so they are close, not exact.
- A forecast extends the average pace from the start of the window to the last reading. It appears once
  5% is used and 5% of the time has passed. The reading can be hours old, and use elsewhere counts too.
- Risky actions are found by reading commands as text. What a script does inside itself is missed, and so are
  Codex edits outside the project.
- A background command counts as running when its session is open and has a program that started at that time.
- Quotas are the last value each harness saved, with its age shown. Claude Code refreshes
  its own only now and then. Command Code saves none, so only credit errors appear.
- "Cost at list price" is not what a subscription charges you.

## Tests

`go test -race ./...` and `node internal/server/markdown_test.mjs`

## Start at login

A LaunchAgent at `~/Library/LaunchAgents/local.agent-observatory.plist` runs the binary in this folder.

```sh
launchctl kickstart -k gui/$(id -u)/local.agent-observatory   # restart after a rebuild
launchctl bootout gui/$(id -u)/local.agent-observatory        # stop until next login
```

Delete the plist to turn it off for good.

## License

[MIT](LICENSE)
