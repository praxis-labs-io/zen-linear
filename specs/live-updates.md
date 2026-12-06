# Live updates

Plan for ZNL-149 and its open sub-issues. Checked against zen-linear `main` at 91d107e, zen-octo `main` at b2a29d8 and the tickets as they stood on 2026-12-06.

## What ships

The issue list, the open issue and the navigation tree refresh on their own. Nothing on screen says so. A `live_updates` setting, on by default, turns it off.

| Surface | Interval | Below half the budget | Below the floor |
| -- | -- | -- | -- |
| Issue list | 10s | 30s | stops |
| Open issue | 30s | open question 3 | stops |
| Navigation tree | 60s | 5 min | stops |

Landing order, one branch and one PR each:

1. **ZNL-151**, metadata refresh on `r`. Independent of the poller. The ticket's premise is wrong and the section below redesigns it.
2. **ZNL-152**, the poller, the setting and the detail poll.
3. **ZNL-153**, the list delta with the visible-row check in the same request.
4. **ZNL-185**, the tree refreshed in place.

ZNL-150, the rate-limit backoff, is done and is what this builds on.

### Budget arithmetic

Linear's numbers, read from https://linear.app/developers/rate-limiting on 2026-12-06, verified:

| Auth | Requests/hr | Complexity/hr |
| -- | -- | -- |
| API key | 2,500 | 3,000,000 |
| OAuth | 5,000 | 2,000,000 |

The budget belongs to the user, not the key: "all requests by the same user share the same quota even when using different API keys." It refills as a leaky bucket at `LIMIT / PERIOD`. Business plans get twice the standard limits and Enterprise five times. A single query may not exceed 10,000 complexity points. A connection "multiplies its children's points based on the given pagination argument, or the default 50", so cost follows `first`, not the rows returned.

At full rate one window asks for 360 list requests, 120 detail requests and 60 tree requests an hour, plus what an expired metadata TTL adds. That is 540 requests, 22% of the API-key allowance. ZNL-149 counts 420 because it leaves out the detail poll. Two windows on one user double it.

The thresholds read the `Limit` header, so the plan multipliers need no code. Compare fractions, never the constants in the table.

**Complexity is the budget at risk, not requests.** The delta asks `first: 50` over `issueQueryNode`, which nests `labels` and `children` connections with no `first`, so each defaults to 50. A rough count by the documented rule puts one 50-row page near 10,000 points, inferred. Linear accepts that page today, so the real figure is under the cap, verified by the list loading at all. At 360 beats an hour, anything above about 8,300 points a beat exhausts the API-key complexity budget on the list poll alone. ZNL-153 therefore measures before it fixes the page size; see its section.

### What Linear rules out

Webhooks need a public HTTPS endpoint, and there is no public subscription channel, so a local client polls. The docs discourage polling but name the anti-pattern as "Poll updates for each issue in the application" and recommend ordering by `updatedAt` when you must, at https://linear.app/developers/graphql under "Fetching Updates", verified. Polling only what is on screen, by delta, is the shape they allow.

### Settled by reading the docs

- **Rate-limit numbers.** Settled above, verified.
- **Whether a new comment moves `Issue.updatedAt`.** Unknown. The developer docs do not say, and the schema description was not reachable without a live API call, which this run was not permitted to make. Sampling eleven recent issues through the Linear MCP found none with comments. The plan no longer depends on the answer: the detail poll compares a fingerprint that includes the comments it already fetches. The list does not show comments, so the list delta is unaffected either way.
- **A rate-limited response.** The docs say HTTP 429 with a `Retry-After` header. CLAUDE.md and the comment at `internal/linearapi/ratelimit.go:14` say a 400 with no `Retry-After`. `isRateLimited` handles both statuses at `ratelimit.go:165-168` and `retry.go:136` reads `Retry-After`, verified, so no code changes. The CLAUDE.md paragraph should say Linear has sent both.

## ZNL-151: refresh team metadata on `r`

### What the ticket says, against the code

- **The anchors are stale.** The seven `Invalidate*` methods plus `InvalidateAll` are at `internal/cache/team_cache.go:204-274`, not `:240-296`. They have no caller outside tests, verified.
- **No write in the app dirties team metadata.** The app's mutations are issue create and update, comments, relations, subscriptions, archive and favorites (`issue_mutations.go`, `comments.go`, `favorites.go`), verified. None creates or renames a label, project, cycle, state, member or milestone. The ticket's example, a label created in the browser, is a write the app never sees. "Wire the existing methods to the writes that dirty them" has nothing to wire.
- **"That half works" is false for the navigation team.** `showCachedPicker` (`internal/tui/pickers.go:39-44`) renders from the `App` flat caches whenever `metadataTeamID` matches, and never consults the TTL. Those caches are filled by `preloadTeamMetadata` (`issue_grouping.go:196-225`), which runs only when the user selects a navigation node. A user who stays on one list keeps the launch-time labels for the whole session, verified.
- **Invalidation races an in-flight fetch.** `getCachedOrFetch` (`team_cache.go:118-172`) stores the answer with a fresh expiry when it lands. An `Invalidate*` between the fetch leaving and landing is undone, and a `Get` after it joins the old flight through `c.inflight`. Invalidate-then-preload on `r` hits this whenever a preload is already out, inferred from the code.

### Goal

`r` brings the navigation team's metadata current along with the list, so a label made in the browser reaches the pickers on the next refresh. The TTL stays the background refresh. ZNL-185 adds the tree beat as the second trigger.

### Design

- **`TeamCache` gains a per-key epoch.** `invalidateKey(kind, id)` bumps `c.epoch[kind+":"+id]` and deletes the expiry. `getCachedOrFetch` records the epoch when it starts a flight and stores the answer only if the epoch is unchanged. A `Get` that finds a flight from an older epoch starts its own rather than joining. The seven `Invalidate*` methods keep their names and call it. Name: the epoch is an extension of `TeamCache`, the existing primitive.
- **`TeamCache.InvalidateTeam(teamID)`** drops users, projects, states, cycles and labels for one team. It is the one new exported method. Milestones are keyed by project and stay on their TTL, since the team's project list is what they hang off.
- **`refresh` command** (`internal/tui/commands.go:276-286`) calls a new `App.refreshTeamMetadata()` before `refreshIssues()`. It reads `GetSelectedTeamID()`; with no team it does nothing. It calls `a.cache.InvalidateTeam(teamID)` then `a.preloadTeamMetadataFunc(teamID)`, which already writes the flat caches back under the `resetGeneration` guard.

The tree's children are not touched here. They hold their own copy in tree nodes and ZNL-185 refreshes those.

### Steps

1. `team_cache.go`: the epoch and `InvalidateTeam`, with their tests.
2. `commands.go` and `issue_grouping.go`: `refreshTeamMetadata` and the `refresh` command calling it, with the TUI test.
3. Docs.

### Tests first

- `internal/cache/team_cache_test.go`, `TestInvalidateDuringAFetchDiscardsItsAnswer`: a fake client blocks the first `ListIssueLabels`, the test calls `InvalidateIssueLabels`, unblocks, and the next `GetIssueLabels` must fetch again. Fails on main: the stale answer is stored with a fresh expiry.
- `TestInvalidateTeamDropsEveryListForThatTeamOnly`: two teams cached, invalidate one, count fetches. Fails to compile on main.
- `internal/tui`, `TestRefreshReloadsTheNavigationTeamsMetadata`: select a team node, stub `preloadTeamMetadataFunc` to record its argument, press `r` through the key path, assert the team id was recorded twice. Fails on main, where `r` only refreshes the list.

### Docs and CLAUDE.md

- `docs/keys.md:19`: `r` refreshes the list and the team's options.
- CLAUDE.md, "Issue field writes": one line that the flat caches follow the TTL only through `preloadTeamMetadata`, which runs on a navigation selection, `r`, and the tree beat.
- ZNL-151's description should be rewritten to this scope before the branch is cut. Rewording the ticket is Drew's call, see open question 1.

### Risks

- A second `r` while the first preload is out starts a second flight under the new epoch. That is two requests per list for one key press, bounded and rare.
- The flat caches still never expire on their own. A user who neither presses `r` nor moves gets fresh options only once ZNL-185's beat lands.

## ZNL-152: the poller, the setting and the detail poll

### What the ticket says, against the code

- **"Reuse `loadIssueDetailsByID` unchanged" does not hold.** It is at `internal/tui/issue_details_fetch.go:84`, verified, but it has no way to report back: the poller has to stamp when the fetch answers, failures included. And it always calls `updateDetailsView` on success, where the ticket wants a render only when something moved. It needs an answer callback and a no-change check.
- **The capture gate's stated reason is half right.** ZNL-149 says `updateDetailsView` calls `releaseFieldEditor` and zeroes `detailsEditState`. It does so only when the selected issue id changed (`details_view.go:361-366`), verified. A same-issue re-render leaves the mode alone. The gate is still correct, for a different reason: a re-render rebuilds the page under an open writing box, and the poller should not race the user's typing at all.
- **`composeBoxActive()` reads `Application.GetFocus`** (`details_compose.go:339-350`), which CLAUDE.md confines to the key path. A beat runs from a queued update, outside any draw, so it would not deadlock, inferred from tview's event loop. Use the state field anyway: `a.detailsFocus != detailsFocusCards` covers every writing box and both editors (`details_compose.go:173-181`), verified, and keeps the rule simple.
- **The spinner's ticker** is the pattern to copy, at `loading_pane.go:31-50`, verified. The ticket's `:47` points inside it.

### Goal

One ticker per session. Each beat asks for what is on screen and due, within the budget, and stamps when the answer arrives. This ticket wires the open issue; the list and the tree plug into the same beat in ZNL-153 and ZNL-185.

### Design

**`internal/tui/poll.go`**, new.

```go
type pollSurface int

const (
	pollList pollSurface = iota
	pollDetail
	pollTree
)

type livePoll struct {
	answeredAt [3]time.Time
	inFlight   [3]bool
	stop       func()
}
```

- `pollBeatInterval = 5 * time.Second`. zen-octo beats every 5s and is due every 30s (`zen-octo/internal/tui/app/poll.go:29,34`), verified. Five seconds keeps the list within half an interval of its 10s target.
- `startLivePoll()` is called once from `Run` after `loadInitialData` (`app.go:328`), and nowhere else. It starts a `time.Ticker` and a goroutine whose only work is `a.QueueUpdateDraw(func() { a.pollBeat(time.Now()) })`. `Run` calls `a.poll.stop()` after `a.app.Run()` returns, beside `a.loading.stop()`. The chain never stops inside a session; rule 1 holds because a `Ticker` cannot fail to re-arm.
- `pollBeat(now)` runs on the event loop. It returns early, asking for nothing, when `pollGateHeld()` or `!a.config.LiveUpdates`. Otherwise it reads `pollIntervals(a.api.RateLimit())` and, for each surface that is mounted, due and not in flight, calls its spawn function. Tests drive `pollBeat` directly with a fixed `now`, so there is no clock seam.
- `pollGateHeld()` is true when any of these holds: `a.activeModal() != nil`, `a.focusedPane == FocusPalette`, `a.detailsEdit.on`, `a.detailsFocus != detailsFocusCards`, `a.navSearchActive()`, `a.isLoading`, `a.searchLoading`. Every one is a field read, so the function is safe from a queued update.
- `pollDue(s, interval, now)`: false for a zero stamp, per rule 3, otherwise `now.Sub(answeredAt[s]) >= interval`.
- `pollAnswered(s, now)` sets the stamp and clears `inFlight`. Both success and failure call it. The manual paths call it too, so a stamp exists before the first beat: the detail fetch stamps `pollDetail` in its answer, ZNL-153 stamps `pollList` in `finishIssuesLoad`, ZNL-185 stamps `pollTree` when the launch fetch settles.
- `resetCachedState` (`app.go:569`) zeroes `answeredAt` and `inFlight`. A zero stamp is not due, so nothing polls the new workspace until its own first fetch answers.
- Mounted means `a.mountedPanes()&(1<<pane) != 0` (`mouse_focus.go:118-129`), verified to return a bitmask of the panes `contentFlex` holds. The list surface also requires `a.activeIssuesSection == IssuesSectionList`; search results are not polled.

**The budget.** `internal/linearapi/ratelimit.go` gains `func (b RateLimit) Headroom() (float64, bool)`, `Remaining / Limit` when the server named both, and `func (s RateLimitSnapshot) Headroom() (float64, bool)`, the lower of the requests and complexity budgets. `remainingSaid` is unexported, so the fraction has to live in `linearapi`, verified at `ratelimit.go:26-43`. `pollIntervals` maps it:

| Headroom | List | Detail | Tree |
| -- | -- | -- | -- |
| unknown, or at least 0.5 | 10s | 30s | 60s |
| below 0.5 | 30s | open question 3 | 5 min |
| below `pollBudgetFloor` | none | none | none |

`pollBudgetFloor` is 0.1, open question 2. Unknown headroom polls at full rate, the way `Exhausted` treats an unspoken count as unknown rather than spent. The snapshot is read on the event loop before any spawn, through `a.api`, which is the snapshot the ZNL-62 rule requires.

**The detail poll.** `loadIssueDetailsByID` grows one parameter, `onAnswered func(fetched linearapi.Issue, err error) bool`, and its two callers pass `nil` (`issue_details_fetch.go:81`, `planning_collaboration_actions.go:91`). The poller's version passes a callback that stamps `pollDetail` and returns whether to render. Inside the queued answer, after the existing generation and selection guards:

- an error calls `onAnswered` and returns, as today, logged and silent;
- a fetched issue whose `detailFingerprint` equals the held one's calls `onAnswered` and returns without touching `selectedIssue` or the page;
- a poll answer that lands while `pollGateHeld()` is true is dropped and stamped, so the user's box is never re-rendered under them.

`detailFingerprint(issue)` is `UpdatedAt`, the comment count, the newest comment `UpdatedAt`, the activity count, and the relation, subscriber and attachment counts. The detail query returns all of these on every fetch (`issue_detail.go`), so comparing them costs nothing and the comment question stops mattering. `mergeComments` still runs on the render path.

The poll spawns only when `a.detailFetchCancel == nil`, so it never cancels a fetch the user started. `updateDetailsView` resets the scroll only on an issue change (`details_view.go:352-366`), verified, so a same-issue render keeps the reader's place.

**The setting.** `live_updates`, a boolean defaulting to `true`, follows `update_check` through the same files:

- `config.Config.LiveUpdates bool` (`internal/config/config.go`, beside `UpdateCheck` at `:111`).
- `SettingsFile.LiveUpdates *bool` and `Settings.LiveUpdates bool` (`internal/config/settings.go:39,69`), the default in `DefaultSettings` (`:93`), the conversions at `:140`, `:256` and `:392`.
- A picker in the settings modal's Network section (`internal/tui/settings_modal.go:288`), built like `updateCheckField` at `:271`, seeded at `:332`, read in `settingsFromForm` at `:494`.
- No validator: a JSON boolean cannot be invalid, which is how `update_check` works, verified. CLAUDE.md's "every new field needs a validator" means a field with invalid values.
- `applySettings` needs no branch: the beat reads `a.config.LiveUpdates` live.

**The settings-save race.** The detail poll reads `a.fetchIssueByID` on the event loop before its goroutine starts, as `loadIssueDetailsByID` already does, verified. It does not read `resetGeneration`; the selection-id guard drops an answer for an issue no longer selected, and a reset clears the selection. Add the path to the table anyway, so `-race` holds it.

### Steps

1. `ratelimit.go`: `Headroom` on both types, with table tests in `ratelimit_test.go`.
2. `config`: the `live_updates` triple and its settings test, and the form control with its test.
3. `poll.go`: `livePoll`, `pollBeat`, `pollGateHeld`, `pollDue`, `pollIntervals`, `startLivePoll`, wired into `Run` and `resetCachedState`, with `poll_test.go`. No surface yet, so a beat asks for nothing.
4. `issue_details_fetch.go`: the answer callback, `detailFingerprint` and the detail surface on the beat, with their tests.
5. Docs.

### Tests first

In `internal/tui/poll_test.go`, each failing on main because `pollBeat` does not exist. Drive `pollBeat` with explicit times and stub `fetchIssueByID` with a counter.

- `TestAZeroStampIsNeverDue`: a selected issue, no answer yet, a beat at any time asks for nothing.
- `TestAFailureCostsAnInterval`: the stub returns an error; a beat 1s later asks for nothing, a beat 30s later asks once.
- `TestABeatUnderEachGateAsksForNothingAndTheNextStillDoes`: table over the seven gate conditions. Each sets the condition, beats, asserts zero calls, clears it, beats again, asserts one.
- `TestOnlyMountedSurfacesAreAsked`: zoom the list so the details pane is unmounted; the detail stub is not called.
- `TestADescriptionBoxOpenWhenThePollLandsStaysOpen`: open the description box, beat with the gate stubbed open so the fetch spawns, then let the answer land with the box still open. Assert `detailsEdit.editing` and the box text survive. This is the regression that would eat someone's writing.
- `TestAnUnchangedIssueDoesNotRerender`: compare the page text and `selectedIssue` pointer before and after; an identical answer leaves both.
- `TestANewCommentRendersEvenWhenUpdatedAtStill`: the stub returns the same `UpdatedAt` with one more comment; the comment card appears.
- `TestLiveUpdatesOffAsksForNothing`.
- `TestPollIntervalsFollowTheBudget`: table over headroom values, unknown included.
- `linear_deps_test.go`: a `"detail poll"` row in `TestBackgroundWorkSurvivesASettingsSave`.
- `internal/config`: `live_updates` absent reads true, `false` round-trips, a settings save carries it.

### Docs and CLAUDE.md

- `docs/configuration.md`: a row in the settings table beside `update_check` (`:120`) and a paragraph under it: what refreshes, how often, that it slows on a spent budget, and that nothing on screen shows it.
- `docs/guide.md`: one line that the list, the open issue and the tree stay current while the app is open.
- CLAUDE.md, a new `### Live updates` section under Architecture: the one ticker armed in `Run`; stamps on answer, failures included, zero never due; `pollGateHeld` reads fields, never focus; only mounted surfaces; a new surface needs a spawn function, a stamp on its manual path, and a row in `TestBackgroundWorkSurvivesASettingsSave`.

### Risks

- A beat runs on the event loop every 5s for the session. It reads fields and returns, so the cost is one queued closure. It does not draw unless a fetch lands, inferred: `QueueUpdateDraw` always draws, so use `QueueUpdate` for the beat itself, and `QueueUpdateDraw` only for answers that changed something. The app has no `QueueUpdate` wrapper today, verified, only `QueueUpdateDraw` with its test seam at `app_accessors.go:38-46`. Adding one is a new seam; the cheaper option is to keep `QueueUpdateDraw` and accept one redraw every 5s.
- A user who keeps a modal open for an hour gets no updates for that hour. That is rule 4 as written.

## ZNL-153: the list by delta

### What the ticket says, against the code

- **`applyIssueUpdate` moves the cursor for any issue but the selected one.** It ends in `renderIssueChange(updated.ID, false)` (`issue_update.go:44`). When the row order changed, which a list sorted by `updatedAt` always does, that renders the table with `updated.ID` as the selected row (`issue_update.go:250-261`, `issues_table.go:625-638`), verified. A user's own edit is always the selected issue, so this never showed. A poll would move the cursor onto whatever a teammate touched.
- **`insertIssue` selects what it inserts.** `renderIssueChange(created.ID, true)` (`issue_update.go:102`) ends in `selectIssueNow` for the new row, verified. The ticket's "an id the list does not hold goes to `insertIssue`" would move the cursor to every issue created elsewhere, and `selectIssueNow` also fetches its details.
- **One splice per issue renders once per issue.** A delta of ten would rebuild the row model and re-render ten times on one frame.
- **`includeArchived` is not needed.** Filtering the visible-row check by the scope and `id in` returns only the rows still in scope and not archived, since archived issues are excluded by default. Any visible id missing from the answer has been archived, deleted or moved out of scope, and all three leave. With `includeArchived` the answer would need an `archivedAt` check and a scope check besides, inferred.
- **The anchors hold.** `FetchIssuesParams` at `types.go:455`, `applyIssueUpdate` at `issue_update.go:11`, `applyDetachedIssueEdit` at `:49`, `customViewIssuesPage` at `issues_query.go:226` with its `issues(...)` selection at `:250` taking no `filter`, `buildDateComparator` at `issue_filters.go:63`, verified. `IssueMatchesScope` sends `customView.issues(filter:)` at `issues_query.go:189-222`, verified. That the view's own filter is ANDed with the argument is inferred: `IssueMatchesScope` depends on it and has worked since it shipped.
- **`params.IDs` already exists** and emits `id: {in: ...}` (`issue_filters.go:9-11`), verified. The visible-row check needs no new filter field.

### Goal

Every 10s, one request answers both questions: which issues in scope changed since the newest change the list holds, and which visible rows have left. The answer is spliced into the list in one pass, with the cursor, the scroll position and the column offset where they were.

### Design

**API.** In `internal/linearapi/types.go`, `FetchIssuesParams` gains `UpdatedAt DateFilter`, and `buildStructuredIssueFilter` emits `filter["updatedAt"] = buildDateComparator(params.UpdatedAt)` when it is not empty. That reuses the existing comparator rather than adding an `UpdatedAfter` field with its own clause.

New `internal/linearapi/issues_delta.go`, or a section of `issues_query.go` if it stays small:

```go
type IssueDelta struct {
	Changed []Issue
	HasMore bool
	EndCursor *string
	Present []string
}

// FetchIssueDelta returns the issues in scope updated at or after since,
// newest first, and which of visibleIDs are still in scope, in one request.
func (c *Client) FetchIssueDelta(ctx context.Context, params FetchIssuesParams, visibleIDs []string, after *string) (IssueDelta, error)
```

One query struct with two aliased fields over the same scope filter:

- `changed: issues(first: $first, after: $after, filter: $changed, orderBy: updatedAt)` selecting `issueQueryNode`.
- `present: issues(first: $presentFirst, filter: $present)` selecting `id` only, where `$present` is the scope filter plus `id in visibleIDs`.

A custom view nests both under `customView(id: $id)`, each with its own `filter:`. This gives `customView.issues` a `filter:` argument, which is the ticket's custom-view point, without changing `customViewIssuesPage`. When `visibleIDs` is empty the `present` field is left out: two query structs per scope kind, so four shapes. shurcooL's aliased field syntax `graphql:"changed: issues(...)"` is supported, inferred; confirm with the golden.

Linear's `orderBy: updatedAt` returns newest first, inferred from the docs' "most recently updated"; the golden test cannot show order, so the live check in step 5 has to.

**The watermark.** `App.listWatermark time.Time`, the newest `UpdatedAt` in `a.issues`. It is set in the full refresh's last queued update, where `finishIssuesLoad` runs for the current generation, and advanced by each delta. An empty list sets it to the refresh's request time minus `listWatermarkSkew`, 5 minutes, since the server clock is the only safe one and an empty list gives no server time to read. The delta asks `gte` the watermark, not `gt`: two issues saved in the same millisecond cannot fall between beats, and the boundary issue that comes back every beat is a no-op because its `UpdatedAt` equals the held copy's. Format as RFC 3339 with milliseconds in UTC.

**The visible rows.** `visibleIssueIDs()` reads the list table's row offset and inner height and returns the non-header issue ids in that window, at most one screen. Rows off screen are checked when they scroll into view. Drew's decision was "visible issues are checked each beat", and this is the literal reading; checking all loaded rows would put up to 1,000 ids in one filter.

**The splice.** New `App.applyIssueDelta(changed []linearapi.Issue, probed []string, present []string)` in `issue_update.go`, on the event loop:

1. Record the selected id, the list table's row and column offsets, and the selected row's screen position, `row - rowOffset`.
2. If the selected issue is about to leave, take its successor with `issueRowAfter` before mutating, as `applyIssueRemoval` does.
3. Under `issuesMu`: replace each changed issue it holds whose `UpdatedAt` moved, carrying the connections the list query omits; append each it does not hold; remove each probed id not in `present`; `moveChildRef` for each; `sortIssuesLocally` once.
4. Rebuild the row model once. If `issueRowsEqual`, `repaintIssueRow` for each changed id. Otherwise render with the selected id, never a changed one.
5. Restore the viewport: set the row offset so the selected row sits at the same screen position, clamped, and put the column offset back. `selectIssueRow` resets both to 0 when the cursor is on the first row (`issues_table.go:431-436`), verified, which would otherwise undo a horizontal scroll.
6. If the selected issue changed, `setSelectedIssue` and `updateDetailsView`. If it left, `selectIssueNow(successor)`, the one case that fetches details, since the user's issue is gone. Otherwise leave the details pane alone.
7. `updateSearchIssueRow` for each changed issue, `updateAllPaneTitles` for the counts.

The carry in step 3 is the same five lines as `applyIssueUpdate` lines 31-38. Extract `carryListOmitted(updated, held linearapi.Issue) linearapi.Issue` and use it in both, the second real use. No `confirmIssueInScope`: the delta carries the scope filter, so every changed issue is in scope by construction.

**The spawn.** The list surface's spawn function, on the event loop:

- Skip when the watermark is zero, `a.isLoading`, or the active section is not the list.
- Snapshot `params := a.currentFetchParams(string(a.sortFields[0]))`, set `params.UpdatedAt.GTE`, `params.First = listDeltaPageSize`. Snapshot the fetch func from `linearDeps`, `visibleIssueIDs()`, `refreshGeneration` and `resetGeneration`.
- In the goroutine, page on while `HasMore`, up to `listDeltaMaxPages`, 5. Past the cap, queue `refreshIssuesWithFocusChange(false)`, the ticket's own fallback; it costs one detail fetch, for a burst of 50 or more changes in one interval.
- Queue the answer. Drop it when either generation moved. Always `pollAnswered(pollList, now)`, failures included, and keep a failure silent.

`listDeltaPageSize` starts at 10, not the ticket's 50, until step 5's measurement says otherwise. At 10 a burst of 50 changes pages five times, and a quiet beat costs a fifth of the complexity.

### Steps

1. `linearapi`: `UpdatedAt` on the params and its filter clause, `FetchIssueDelta`, the four goldens and their `goldenQueryCases()` entries, and the client tests. Regenerate with `ZEN_UPDATE_GOLDENS=1 go test ./internal/linearapi -run TestQueryGoldens` and read the diff: only the four new files should appear.
2. `issue_update.go`: `carryListOmitted` with `applyIssueUpdate` moved onto it, behaviour pinned first by the existing `issue_update` tests passing unchanged.
3. `issue_update.go`: `applyIssueDelta` and `visibleIssueIDs`, with their tests.
4. `poll.go`: the list surface, the watermark in the refresh path, `pollAnswered(pollList)` in the full refresh's finish, and the race-table row.
5. Live check against a real workspace: log `Client.RateLimit().Cost` for one delta at `first: 10` and one at `first: 50`, and confirm newest-first order. Set `listDeltaPageSize` from the numbers so 360 beats an hour stay under a quarter of the lower complexity budget. Restore Drew's config afterwards; copy `config.json` aside first.
6. Docs.

### Tests first

- `linearapi`, `TestFetchIssueDeltaSendsTheScopeWithUpdatedAtAndTheVisibleIDs`: decode the request body; the `changed` filter has the team and `updatedAt.gte`, the `present` filter has the team and `id.in`. Fails to compile on main.
- `TestFetchIssueDeltaFiltersACustomView`: both fields under `customView`, each with `filter:`.
- `TestQueryGoldensCoverEveryCallSite` fails by itself until the cases are added, which is the existing guard working.
- `internal/tui`, `TestADeltaLeavesTheCursorScrollAndColumnsWhereTheyWere`: 100 issues, cursor on row 60, scrolled down and two columns right; a delta reorders three other issues and inserts one above the viewport. Assert the selected id, its screen row and the column offset. Fails on main through `applyIssueUpdate`, which moves the cursor.
- `TestAnIssueCreatedElsewhereIsInsertedWithoutTakingTheCursor`: assert the row exists and the selection did not move, and no detail fetch ran.
- `TestAVisibleIssueMissingFromTheAnswerLeaves`: probed ids `[a, b]`, present `[a]`; `b` is gone.
- `TestTheSelectedIssueLeavingSelectsItsSuccessor`.
- `TestADeltaAfterARefreshStartedIsDropped`: bump `refreshGeneration` before the answer lands.
- `TestTheBoundaryIssueIsANoOp`: same `UpdatedAt` as held; no render.
- `TestAFullPageFallsBackToARefreshPastTheCap`.
- `linear_deps_test.go`: a `"list delta"` row.

### Docs and CLAUDE.md

- CLAUDE.md, "Issues list": a paragraph on `applyIssueDelta`. It never selects a changed row, it never calls `confirmIssueInScope`, it keeps the viewport, and `applyIssueUpdate` stays the path for the user's own writes.
- CLAUDE.md, "GraphQL client": `FetchIssueDelta` is one request with two aliased fields, and the page size is set by measured complexity.
- CLAUDE.md, "Live updates": the watermark comes from server time, `gte`, with the skew for an empty list.
- `docs/guide.md`: issues archived or moved elsewhere leave the list once they are on screen.

### Risks

- **Complexity.** The per-beat cost is unknown until step 5. If even `first: 10` is too expensive, the next lever is a slimmer node for the delta, but that needs a second splice path for a partial issue. Measure before choosing.
- **Grouping and collapsed groups.** An insert into a collapsed group renders no row, which is correct, but the group count changes. `renderIssueSections` handles that, inferred.
- **A list mid-pagination.** `isLoading` gates the beat, so a delta never lands between pages.
- **The custom view's sort.** A view whose preferences sort client-side still gets an `updatedAt` delta. The delta's order only matters for paging, so this holds, inferred.

## ZNL-185: the tree in place

### What the ticket says, against the code

- **Teams are cached for `cache_ttl`, 5 minutes by default.** `fetchTeamsFunc` is `TeamCache.GetTeams` (`linear_deps.go:68`, `team_cache.go:70-92`), verified, so a 60s beat re-reads teams at most every 5 minutes. Favorites are uncached, `api.ListFavorites` (`linear_deps.go:69`), verified, so each beat is one real request. Teams change rarely; this is acceptable and the plan keeps it.
- **Children re-read through the TTL too.** Projects, states and cycles are `TeamCache` reads, so a rolled-over cycle shows within `cache_ttl` plus one beat, at most 6 minutes. See open question 5.
- **A primitive already rebuilds favorites in place.** `refreshFavoritesSection(preferFavoriteID)` (`favorites_actions.go:421-449`) rebuilds only the favorites group and restores the cursor, verified. Two gaps for this use. `restoreNavigationCursor` sends the cursor to the first favorite when it was inside the replaced group and no `preferFavoriteID` was passed (`:455-472`). And `restoreFavoriteExpansion` restores only top-level folders (`:474-487`), so an expanded favorite team collapses and loses its loaded children.
- **The other anchors hold.** `rebuildNavigationTree` resets the cursor and the selection at `navigation_data.go:100-121`, `navDataUnchanged` is at `nav_cache.go:62`, `teamChildrenLoaded` at `navigation_data.go:287`, `onTeamExpanded` at `:164`, `rebuildAroundCurrentPlace` with its flash at `app.go:447-466`, verified.
- **The comparison base.** `navDataUnchanged` takes a `cache.NavData`. Mid-session the live sources are `a.navTeams` and `a.favorites`, so the beat compares against `cache.NavData{Teams: a.navTeams, Favorites: a.favorites}`, which reuses the function rather than adding one.

### Goal

Every 60s the tree picks up added, removed and renamed teams and favorites, and the projects, cycles and states of every expanded team. The cursor, the selection and every expanded node stay put.

### Design

**The spawn.** The tree surface's spawn function snapshots `a.navFetchers()`, `a.teamChildFetchers()`, the ids of expanded teams with loaded children in both groups, the workspace name and `resetGeneration`. The goroutine runs `fetchNavigationData`, then each expanded team's three child fetches. One queued update applies the lot, drops it when `resetGeneration` moved, and always stamps `pollTree`.

**Teams.** New `App.refreshTeamsSection(teams []linearapi.Team)` in `navigation_data.go`, the sibling of `refreshFavoritesSection`. It indexes the current teams group's children by `TeamID`, reuses each surviving node with `SetText` and the reference's `Text` updated for a rename, builds new nodes for new teams as `buildTeamsGroup` does, drops removed ones through `forgetNavNodeLabels`, and calls `SetChildren` in the new order. Reused nodes keep their children and expansion with no extra work. It sets `a.navTeams`, recolors, and calls `recordNavCacheAsync`.

**Favorites.** `a.favorites = fetched` then `refreshFavoritesSection(currentFavoriteID)`, where `currentFavoriteID` is the tree cursor's `FavoriteID`. `restoreFavoriteExpansion` becomes `carryFavoriteState(previous, group)`: it walks every level, restores expansion for folders and teams, and for a team favorite whose previous node has `ChildrenLoaded`, moves the previous node's children onto the new node and sets the flag. Its one caller moves with it.

**Children.** For each expanded team whose fetched projects, states or cycles differ from the rows it shows, keep the open groups' ids and the cursor's `NavigationNode.ID`, call `populateTeamNodeChildren`, then reopen those groups and put the cursor back by id. The comparison is by id and label, the label including the "(active)" suffix, so a rollover counts as a change. When the team is `metadataTeamID`, also write the flat caches, which carries ZNL-151's refresh to the beat.

**A place that went away.** If the cursor's node is gone, it moves to the nearest surviving ancestor. If `selectedNavigation`'s node is gone, the list is showing a scope that no longer exists: flash "That list is no longer in this workspace", the text `rebuildAroundCurrentPlace` uses, select All Issues and refresh with focus change off. When the selected place survives, nothing refetches the list.

**What is never called mid-session.** `rebuildNavigationTree` and `rebuildAroundCurrentPlace`. Both stay launch-only.

### Steps

1. `favorites_actions.go`: `carryFavoriteState` replacing `restoreFavoriteExpansion`, with tests, pinning the folder behaviour first.
2. `navigation_data.go`: `refreshTeamsSection`, with tests.
3. `navigation_data.go`: the children refresh, with tests.
4. `poll.go`: the tree surface, `pollAnswered(pollTree)` where the launch fetch settles in `loadInitialData`, and the race-table row.
5. Docs.

### Tests first

- `TestARenamedTeamKeepsItsChildrenExpansionAndCursor`: expand a team, put the cursor on a cycle, refresh with the team renamed. Fails to compile on main.
- `TestAnAddedTeamAppearsAndNothingElseMoves`.
- `TestARemovedTeamUnderTheCursorMovesItToTheGroup`.
- `TestAnExpandedFavoriteTeamSurvivesAFavoritesChange`: fails on main through `refreshFavoritesSection`, which collapses it.
- `TestTheCursorInsideFavoritesStaysWhenAnotherFavoriteIsAdded`: fails on main, where the cursor jumps to the first favorite.
- `TestARolledOverCycleRelabelsInPlace`: the cycle that was "(active)" is "(previous)" and the next one is "(active)"; the cursor stays on the same cycle id.
- `TestASurvivingSelectionFiresNoListRefetch`: count `fetchIssuesPage` calls across a changed tree refresh.
- `TestASelectionThatWentAwayFlashesAndFallsBack`.
- `TestAnUnchangedFetchTouchesNothing`: the root and every node pointer are the same after the beat.
- `linear_deps_test.go`: a `"tree refresh"` row.

### Docs and CLAUDE.md

- CLAUDE.md, "Launch": `rebuildNavigationTree` is launch-only; mid-session changes go through `refreshTeamsSection`, `refreshFavoritesSection` and the children refresh, which reuse nodes by id.
- CLAUDE.md, "Live updates": teams and children are bounded by `cache_ttl`, favorites are not.
- `docs/guide.md`: new teams, projects, favorites and cycles appear without a restart.

### Risks

- **Reused nodes and `navNodeLabels`.** The label map is keyed by node pointer (`nav_cache.go`, `favorites_actions.go:489-497`). Reusing nodes keeps their entries valid; every dropped node has to go through `forgetNavNodeLabels` or the map leaks.
- **A beat landing during a favorites mutation.** The favorites actions update `a.favorites` optimistically and settle later. A beat that fetched before the mutation reached Linear would put the old list back for one interval. Skip the favorites half while a favorites action is out, which needs a flag the actions set and `favoritesSettled` clears.
- **Search is open in the navigation pane.** `navSearchActive()` gates the beat, so the tree never changes under a typed query.

## Open questions

1. **ZNL-151's scope.** No in-app write dirties metadata, so the ticket as written has nothing to build. This plan re-scopes it to refreshing the navigation team's metadata on `r` and fixing the invalidation race. Does Drew want the ticket reworded to that, or folded into ZNL-185?
2. **The budget floor.** Drew set a floor without a number. The plan uses 10% of the lower of the requests and complexity budgets.
3. **The detail interval below half the budget.** Drew named 30s and 5 minutes for the list and the tree only. The plan recommends 60s for the open issue.
4. **The delta page size.** Unknown until measured; the plan starts at 10 and sets it from the live check in ZNL-153 step 5.
5. **Children staleness.** Bounded by `cache_ttl`, up to 6 minutes for a rolled-over cycle. Invalidating each expanded team's cycles on every tree beat would cut it to 60s for three requests per expanded team a minute. The plan keeps the TTL.
6. **Whether a comment moves `Issue.updatedAt`.** Unknown, and no longer load-bearing. A teammate's comment on the open issue arrives through the fingerprint; it does not reorder the list unless Linear bumps `updatedAt`.
7. **Search results.** The plan polls the list section only, not search results, reading rule 2 as "the list in front of the reader". Confirm.
