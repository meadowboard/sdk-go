# Examples

Each example is a small program that runs against a Meadowboard server. They read their settings from environment variables:

| Variable | Used by | Meaning |
|---|---|---|
| `MEADOWBOARD_URL` | all | API base URL including `/v1`, e.g. `https://example.meadowboard.com/v1` |
| `MEADOWBOARD_TOKEN` | list-items, follow-events, auto-label, find-duplicates, stuck-work, carry-over, release-notes, timesheet, import-csv | A bearer token |
| `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` | agent-auth | OAuth client credentials of an agent |
| `MEADOWBOARD_CLIENT_ID` | app-login | Client ID of a public app registered with the redirect URI `http://127.0.0.1/callback` |
| `WELCOME_BASE_URL`, plus `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` and `MEADOWBOARD_SIGNING_SECRET` once installed | welcome-app | The `https` address the app is reached at, and the credentials its installation returned |

| Example | Shows |
|---|---|
| [`list-items`](list-items) | Listing every item in a project, following `next_cursor` |
| [`follow-events`](follow-events) | Following the event feed and resuming from a saved cursor |
| [`agent-auth`](agent-auth) | Authenticating an agent with the client credentials grant |
| [`app-login`](app-login) | Signing a person in from a command-line app with the authorization code grant, PKCE and a loopback redirect |
| [`auto-label`](auto-label) | A small agent: labels new items that match a keyword, using typed event payloads and mutations |
| [`welcome-app`](welcome-app) | A complete installable app: manifest, message catalogue, a webhook that verifies signatures, OAuth client credentials, and a comment on every new item |
| [`stuck-work`](stuck-work) | Combining an insight with a query: lists the items in progress or in review for longer than 85% of recently finished work took, using the cycle time summary and a `status_changed_at` filter |
| [`carry-over`](carry-over) | Ending a sprint: lists the open items of a project's last ended cycle and, with `-apply`, moves them to the next cycle with `updateItemFields`, each based on the item's version so concurrent edits come back as conflicts |
| [`release-notes`](release-notes) | Release notes: prints a Markdown line for each finished item of a named release, in the order they were finished, and with `-apply` saves the notes as the release's description with `updateRelease` |
| [`timesheet`](timesheet) | Timesheet export: writes the time logged between two days as CSV, one row per worklog with its day, whose time it is, the item and the minutes, optionally for one project |
| [`import-csv`](import-csv) | Importing from another tool: creates items from a CSV file, mapping statuses by name or category, priorities and existing labels, with a dry run that lists what it can't map |
| [`find-duplicates`](find-duplicates) | A triage agent that keeps a person in the loop: finds semantically similar items and proposes "duplicates" links for review instead of applying them |

```sh
MEADOWBOARD_URL=https://example.meadowboard.com/v1 MEADOWBOARD_TOKEN=... \
  go run ./examples/list-items 0193c9e2-0000-7000-8000-000000000002
```

Every example has a test that runs it against a fake server, so they stay in step with the SDK.
