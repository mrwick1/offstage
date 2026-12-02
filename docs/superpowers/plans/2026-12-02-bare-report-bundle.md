# Bare report bundle

Status: built. Date: 2026-12-02.

- Part A: mrwick1/bare#1227 (merged).
- Part B: #101 (merged).
- Part C: #102 (merged).
- Part D: this change. The T3 task prompt of the autofix run still needs the same steps. Arjun edits that prompt.

## Problem

A report with area `bare` does not carry enough data to reproduce the bug. OFS-74 is the example. The autofix run could not reproduce it, and the bundle could not show why.

Facts from the OFS-74 bundle and the code (verified on `origin/main` 4984d8d and Bare `origin/main` 62ec19a):

1. `report_issue` takes a cage `screen`, not a Bare session. A headless Bare session has no screen. The agent passed a made-up screen name, so `snapshot.txt` and `screenshot.png` failed with `screen_not_found` (`internal/mcpserver/server_report.go`).
2. `trace.jsonl` was empty. `traceOf` filters audit entries by screen name. Bare calls have no screen (`internal/report/report.go`).
3. The audit keeps only metadata for a `browser_*` call: tool, time, error code, duration. It keeps no session name, no operation, no locator and no URL (`internal/mcpserver/server_bare.go`: "Log metadata only"). So no replay is possible.
4. `blocks.jsonl` has the error text of failed calls. That was the only useful Bare data in the bundle.
5. Bare already has the data we missed. `diagnose` gives load state, exceptions, failed and pending requests, an empty-render check and a verdict. `network` and `console` give the request and console logs. None of them went into the bundle.
6. Bare does not report some page facts that OFS-74 needed. Examples: how many documents the session loaded (reloads), and whether layout waits for a stylesheet (`Page::render_failed` waits silently).

## Goal

A Bare report carries enough data for the autofix run to do one of two things without the tester:

- reproduce the bug with a local page, or
- name the cause from the bundle alone.

## Non-goals

- No request or response bodies, cookies, storage or typed text in a bundle.
- No change to the relay deployment, Plane setup or the release workflow.
- No follow-up loop to the tester. That is a separate plan (see "Later").

## Design

### Part A. Bare: page facts in `diagnose` (repo mrwick1/bare)

Add a `facts` section to `diagnose`. Each line is a fact the engine knows. No new tool.

- `documents`: the number of documents the session loaded. Also the cause of each load after the first: address bar, `location`, `reload()`, form, history, or meta refresh. A reload loop shows here.
- `url`: origin and path of the document. Query and fragment are removed.
- `render`: `ok`, `waiting for stylesheet` with the waiting time, or the last render error.
- `stylesheets`: each `<link rel=stylesheet>` and `@import`: origin and path, `media` text, and state (`supplied`, `loading`, `failed`, `not fetched`).
- `frame`: the age of the last frame in ms. A screenshot of an old frame is then visible as stale.
- `sockets`: open WebSockets and event streams: origin and path, state, age, close code.
- `pending`: requests and tasks that keep the page busy, with their age.
- `engine`: Bare version and build target.

Size: at most 8 KiB of text. Cut each list at 20 entries and say how many were cut.

Tests: unit tests for each fact in `crates/bare` and `crates/drive`. A page that reloads itself gives `documents 3` with cause `reload()`. A page with a `<link media>` that never loads gives `render waiting for stylesheet`.

### Part B. offstage: Bare data in the bundle

1. `report_issue` gets a new argument `session`: the Bare session name. When `area` is `bare` and `session` is empty, offstage uses the last session of this MCP server (`bareSessionHints`).
2. When a Bare session of this MCP server is live (any area, decision 2), the report calls these Bare tools on it and adds each result to the bundle:

   | File                  | Bare call                                            |
   | --------------------- | ---------------------------------------------------- |
   | `bare/diagnose.txt`   | `diagnose` (with the Part A facts)                   |
   | `bare/network.txt`    | `network failed_only=false since_last=false max=200` |
   | `bare/console.txt`    | `console level=all since_last=false max=200`         |
   | `bare/snapshot.txt`   | `snapshot`                                           |
   | `bare/screenshot.png` | `screenshot`, only when `report.screenshots` is true |
   | `bare/sessions.txt`   | `sessions`                                           |

3. Each call has a time limit of 10 s. A stuck page must not block the report. A call that fails or times out adds one line to `notes.txt` with the reason.
4. The calls must not consume the agent's "since last" position in `network` and `console`. Verified: `since_last=false` moved it, so Part A added `peek`.
5. A report never reads the session of another agent. Only sessions of this MCP server are used.
6. `notes.txt` says when the named `screen` is not a cage screen and a Bare session was used instead. That replaces the misleading `screen_not_found` line.
7. The size order in `zipFiles` drops `bare/screenshot.png` first, then `bare/network.txt`, then the existing order.
8. `autoReport` (the 3-failures report) uses the same path, so `[auto]` Bare tickets get the same files.
9. Add `manifest.json`: bundle format version, offstage and Bare versions, each file with its source, and each item that could not be collected. The autofix run reads it first.

### Part C. offstage: a Bare journal for replay

The audit stays metadata only. A new file `bare-journal.jsonl` in the session directory keeps one line for each `browser_*` call:

- time, session, tool, `op`, duration, result code;
- the locator kind and value (`role`, `name`, `label`, `text`, `css`), cut to 120 characters;
- for `open` and `goto`: origin and path only;
- for `type` and `fill`: the length of the text, never the text;
- for `eval`: the length of the code and a hash, never the code;
- the `page_status` and failure code of the result.

The report adds the journal lines of the reported session as `bare/journal.jsonl`. `offstage replay` turns a journal into a `bare-drive` step file. Typed text becomes a `${TEXT_n}` variable. Eval becomes a comment line.

Locator names and URL paths stay in the journal (decision 1). The scrubber still removes emails, tokens and URL queries from them.

### Part D. Autofix brief

- Step 1 reads `manifest.json`, `bare/diagnose.txt` and `bare/journal.jsonl` first.
- Step 2 builds the local repro from the journal (`offstage replay`), with the facts as the target condition.
- When the bundle has no `manifest.json` (an older client), the run says so in its Plane comment.

## Privacy

- Every text file goes through `scrubber()` on the client and `redactZip` on the relay. That removes tokens, URL queries and fragments, home paths, emails, the user name and the host name.
- Bare output already passes its own redactor (`live.red`). The bundle still runs the offstage scrubber on it.
- Never in a bundle: request or response bodies, cookies, `localStorage`, `sessionStorage`, typed text, eval code.
- The screenshot follows `report.screenshots`, as now. The preview (`report.confirm`) lists the new files, so the human sees them before sending.

## Size

The relay limit is 5 MiB; the client limit is 4 MiB. New text files add at most 400 KiB: network 200 lines, console 200 lines, snapshot cut at 128 KiB, journal at most 500 lines. The drop order in Part B keeps a bundle under the limit.

## Linux and Windows

- The same Go code runs on both. `bare-mcp` and `bare-drive` run on both.
- Windows tests run on the VM with a temp `APPDATA` and `LOCALAPPDATA`, so no report reaches the live relay.
- Linux tests run on arjun-e16 or archMachine with a temp `XDG_CONFIG_HOME`.

## Delivery

One PR per part. Each PR is small enough to review alone.

1. Bare PR: Part A facts, with tests. Release Bare.
2. offstage PR: Part B steps 1 to 9, with tests. It works with an older Bare too: the facts section is then missing and `manifest.json` says so.
3. offstage PR: Part C journal and replay, with tests.
4. offstage PR: Part D brief changes in the autofix plan and the T3 task prompt. Arjun edits the T3 task; the run never does.

## Tests

- Unit: `report.Build` with `bare/` files and the drop order; `fileReport` with a fake Bare client for each call, a timeout and a failure; the journal writer for each tool, with the privacy rules.
- Unit (Bare): each fact in Part A.
- End to end, on Linux and on the Windows VM, with a local relay or the queue directory and temp config:
  1. A page that reloads itself every 5 s. The bundle shows `documents` over 1 with cause `reload()`.
  2. A page with a script-inserted stylesheet that never loads. The bundle shows `render waiting for stylesheet` and the link.
  3. A headless session with a failing `act`. The bundle has the journal, and `offstage replay` gives a step file that fails at the same step.
  4. A stuck page (endless loop in a script). The report still finishes within 60 s.
- Privacy check: grep each test bundle for the test email, the test password, a query string and the home path. Each must be absent.

## Decisions

Arjun decided on 2026-12-02:

1. Journal content: keep locator names and URL paths (origin and path). Typed text and eval code stay out.
2. Capture scope: every report with a live Bare session of this MCP server gets the Bare data, not only `area=bare`.
3. Order: Part A, then B, then C, then D. Each part is one PR.

## Later

- A "Needs info" state in Plane and a way to show the question to the tester's agent, for example on the next `report_issue` reply.
- A score of past Bare tickets (OFS-39 to OFS-74): which file would have closed each one.
