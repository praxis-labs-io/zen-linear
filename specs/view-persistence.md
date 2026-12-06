# Per-list view persistence

Each list opens the way it was left: its grouping and sort, then its filters,
its collapsed groups and its selected issue. The state lives in one per-list
record inside `session.json`, per workspace, and survives navigation and
relaunch.

Four tickets, landing in this order, each its own branch and PR:

1. **ZNL-178**, grouping and sort per list. Builds the record, its key and the
   "Reset list view" command. High, Polish & Bugs.
2. **ZNL-182**, filters per list. Medium, Polish & Bugs.
3. **ZNL-183**, collapsed groups per list. Low, Feature Backlog.
4. **ZNL-184**, selected issue per list. Low, Feature Backlog.

ZNL-182, ZNL-183 and ZNL-184 each add one field to the record ZNL-178 defines
and change nothing about its key. ZNL-183 and ZNL-184 ship after ZNL-178 and
need nothing from ZNL-182, so they can land in either order after it.

Drew's decisions, settled:

- A list never set takes the config default, never the last list's choice.
- Filters are per list.
- A favorite and the same project share one record.
- A picker never writes `config.json`.
- ZNL-183 and ZNL-184 are Low and ship after ZNL-178.

Every claim below was checked against `main` at `91d107e`. Labels: **verified**
means read in the code or seen run, **inferred** means reasoned and not
confirmed, **unknown** means not determined.

## What the code does today

- **Grouping, subgrouping and sort are one global value.** Verified. The group
  and subgroup pickers write `a.config.GroupBy` and `a.config.SubgroupBy`
  (`internal/tui/issue_grouping.go:98-133`). `setSortFields` writes
  `a.sortFields` and `a.config.SortBy` (`issue_grouping.go:226-241`).
- **Navigation clears only two flags.** Verified. `onNavigationSelected` sets
  `groupingOverridden` and `sortOverridden` to false (`issue_grouping.go:164-165`).
  It never resets `a.sortFields` or `a.config.GroupBy`, so on a plain list the
  last pick carries into every list. On a custom view, Linear's view
  preferences win again because the flags are clear.
- **The `effective*` readers** are `view_prefs.go:74-93`: view preferences when
  the flag is clear and the view has them, else `a.config.GroupBy`,
  `a.config.SubgroupBy` and `a.sortFields`.
- **The fetch order** is `a.sortFields[0]` (`issues_refresh.go:144`), replaced
  by the view's ordering inside the goroutine when `sortOverridden` was false at
  spawn (`issues_refresh.go:146`, `:169-171`). `a.viewPrefs` is set when the
  first page lands (`issues_refresh.go:211`).
- **The settings save carries the in-memory values to disk.** Verified.
  `settingsFromForm` copies `a.config.GroupBy`, `SubgroupBy` and `SortBy`
  (`settings_modal.go:487-489`), pinned by `TestSettingsFormRoundTripPreservesConfig`
  (`settings_modal_test.go:51-71`). Because the pickers wrote `a.config`, a
  settings save writes the last picked grouping into the dotfiles hardlink.
- **A test pins the leak.** Verified. `TestSortByPickerAppliesWholeOrdering`
  asserts `app.config.SortBy` equals the picked chain (`commands_test.go:52-54`).
- **Filters are one value per workspace.** Verified. `richFilters` survives
  navigation. It is cleared by `clearFilters`
  (`planning_collaboration_actions.go:273`) and `resetCachedState`
  (`app.go:591`). `session.State.Filters` is the saved copy
  (`internal/session/session.go:57-63`).
- **Collapsed groups are one in-memory set.** Verified. `collapsedGroups`
  (`app.go:151`) is reset only by `resetCachedState` (`app.go:592`). Its keys
  are `dimension + "\x1f" + label`, and a subgroup's key appends its own pair
  (`issue_tree.go:140`, `:162`).
- **One selection is saved per workspace.** Verified. `sessionSnapshot` writes
  `IssueID` from the active section's table (`session_state.go:29`). On
  restore, `selectSessionNode` passes it as the list's target
  (`session_restore.go:163`), and `restoreSessionSearch` also uses it as the
  search section's target (`session_restore.go:152`).
- **The session schema is version 2**, and a file at any other version is
  discarded (`session.go:15`, `:103`). Verified. A new field with `omitempty`
  needs no bump. Inferred from `encoding/json` behavior.
- **The workspace switch reads nothing back.** Verified. `switchWorkspace`
  writes the outgoing state with `persistSession` and calls `reloadWorkspace`
  (`workspace_switcher.go:70-79`). `UseSession` is the only reader, at launch.

## Contradictions with the tickets

1. **ZNL-178 says the `settings_modal.go:487-489` carry-through goes. It must
   stay.** Verified. CLAUDE.md's config plumbing rule says a field without a
   form control is stripped from `config.json` on every settings save unless
   `settingsFromForm` carries it. `group_by`, `subgroup_by` and `sort_by` have no
   form control. Once the pickers stop writing `a.config`, `a.config` holds the
   file's values and the carry-through writes them back unchanged, which is the
   fix. `TestSettingsFormRoundTripPreservesConfig` stays as it is.
2. **ZNL-178 misses three readers.** Verified. `showSubgroupByPicker` reads
   `a.config.GroupBy` rather than the effective grouping
   (`issue_grouping.go:114`, `:120`), so on a custom view grouped by Linear's
   preferences with no config grouping it says "Set a grouping first".
   `confirmIssueInScope` reads `a.sortFields[0]` (`issue_update.go:110`). And
   `commands_test.go:52-54` pins the leak. All three change in ZNL-178.
3. **ZNL-183 cites `app.go:605` as collapsed-group state. That line is
   `expandedState`**, the expanded parent issues, not group headers. Verified.
   Lines 151 and 592 are the collapsed groups. This plan keeps expanded parents
   global; see the open questions.
4. **ZNL-184 says to move `IssueID` into the record and drop it. Dropping it
   breaks search restore.** Verified. `IssueID` is also the selected search
   result when the session was saved on search results (`session_restore.go:152`).
   The plan keeps the field.
5. **ZNL-184 says returning to a list puts the cursor at the top. Not always.**
   Verified. With no target, `updateIssuesData` falls back to the issue
   selected before navigation (`issues_refresh.go:334-339`), so an issue that
   is in both lists stays selected.
6. **ZNL-79's description says the switch re-runs `loadInitialData` through
   `applySettings`.** The switch calls `reloadWorkspace` directly. Verified.
   This touches ZNL-79, not these tickets.

## ZNL-178: Keep grouping and sort per list

Branch `feature/znl-178-keep-grouping-and-sort-per-list-across`.

### Goal

Grouping, subgrouping and sort belong to the list they were set on. A list
resolves its own choice, then Linear's view preferences, then `config.json`.
Pickers never write `a.config`. "Reset list view" drops the open list's record.

### The record and its key

These are the contract the next three tickets extend. Both live in
`internal/session/session.go`, beside `NavSelection`.

```go
// ListView is what one list was left showing; a zero field means the list never set it.
type ListView struct {
	Grouping *Grouping `json:"grouping,omitempty"`
	SortBy   []string  `json:"sort_by,omitempty"`
}

type Grouping struct {
	GroupBy    string `json:"group_by,omitempty"`
	SubgroupBy string `json:"subgroup_by,omitempty"`
}

type State struct {
	Nav     NavSelection        `json:"nav"`
	IssueID string              `json:"issue_id,omitempty"`
	Filters Filters             `json:"filters,omitempty"`
	Search  string              `json:"search,omitempty"`
	Lists   map[string]ListView `json:"lists,omitempty"`
}
```

- **`Grouping` is a pointer** because `GroupByNone` is `""`
  (`issue_tree.go:56`). "Set to no grouping" and "never set" have to differ, or
  a custom view's preferences come back over an explicit None. Group and
  subgroup are one pair, the same shape as `viewDisplayPrefs.hasGrouping`.
- **`SortBy` holds the config vocabulary** (`status`, `priority`, `updated`,
  `created`), written by `sortConfigNames` and read by `parseSortFields`
  (`issue_sort.go`). Empty means never set. `parseSortFields` returns
  `[updatedAt]` for an empty slice, so a reader checks the length first.
- **No version bump.** The map is `omitempty`, and a version 2 file without it
  loads as before. Inferred.

The key is a method on `NavSelection`, so the live tree and the saved `Nav`
resolve through one function. That is what ZNL-182 needs for its migration.

```go
// ListKey names the list of issues a selection shows; tree rows and favorites showing one list share a key.
func (n NavSelection) ListKey() string
```

| Selection | Key |
| --- | --- |
| `NavCustomView` | `view:<custom_view_id>` |
| `NavStateType` | `team:<team_id>:state_type:<state_type>` |
| `NavStatus` | `state:<state_id>` |
| `NavCycle` | `cycle:<cycle_id>` |
| `NavProject` | `project:<project_id>` |
| `NavTeam`, or `NavAll` with a team | `team:<team_id>` |
| `NavAll` with no team | `all` |

The live key is `navSelectionFor(a.selectedNavigation).ListKey()`, and
`navSelectionFor(nil)` is already `NavAll`. What each row shares, verified
against the node constructors:

- **A project favorite and the tree's project share `project:<id>`.** The
  favorite has no `TeamID` (`favorites_navigation.go:26-30`) and the tree row
  has one (`navigation_data.go:274-279`). `ListKey` drops the team for a
  project. The two still fetch different issues, the whole project against
  the project inside one team, and share one view. That follows decision 3.
- **The team row, the team's "All Issues" row, the team's group headings and a
  team favorite share `team:<id>`.** All four fetch on `TeamID` alone
  (`issues_refresh.go:112-118`). `navSelectionFor` gives the team row
  `NavTeam` and the other three `NavAll` with a team.
- **An issue favorite selects its team** (`issue_grouping.go:173-179`), so it
  lands on `team:<id>`.
- **`FavoriteID` is never part of the key.**
- **A state ID or cycle ID is unique across teams** in Linear, so neither key
  carries the team. Inferred from Linear's ID model.

The key strings are persisted, so they are a format. A test pins them as
literals, and changing one orphans every saved record.

### App state

New file `internal/tui/list_views.go`, holding the record's live copy and
everything that reads or writes it:

```go
listViews map[string]session.ListView // on App: the active workspace's records

func (a *App) currentListKey() string
func (a *App) currentListView() session.ListView
func (a *App) updateCurrentListView(change func(*session.ListView)) // deletes the key when the result is zero
func (a *App) resetCurrentListView()
func (a *App) listSortFields() []SortField // the list's own chain, nil when unset
```

`updateCurrentListView` is the one writer. It allocates the map on first use
and deletes a record left with nothing in it, so the file never carries empty
records.

Fields removed from `App`: `sortFields`, `groupingOverridden`, `sortOverridden`
(`app.go:149`, `:163-164`). `configuredSortFields` stays and is the config
default chain; nothing mutates `a.config.SortBy` in session any more, so it
stays equal to `parseSortFields(a.config.SortBy)`.

### Resolution

`view_prefs.go:74-93` becomes:

- `effectiveGroupBy`: `currentListView().Grouping.GroupBy` when the record has
  a grouping, else `viewPrefs.groupBy` when the view has one, else
  `a.config.GroupBy`.
- `effectiveSubgroupBy`: the same order on the subgroup.
- `effectiveSortFields`: `listSortFields()` when set, else the view's single
  field, else `configuredSortFields`.

`viewPrefs` is unchanged: fetched per refresh, nil off a custom view.

### Writers

- **`showGroupByPicker`** calls `updateCurrentListView` with
  `Grouping{GroupBy: picked, SubgroupBy: effectiveSubgroupBy()}`, setting the
  subgroup to None when it equals the pick. It reads the effective subgroup
  first, so a list on a view's subgroup keeps it.
- **`showSubgroupByPicker`** gates on `effectiveGroupBy()` and excludes it from
  the items, then writes `Grouping{GroupBy: effectiveGroupBy(), SubgroupBy: picked}`.
  This fixes contradiction 2.
- **`setSortFields`** writes `SortBy: sortConfigNames(fields)` to the record.
  The comment over it ("Also writes the in-memory config…") goes, and so do
  the `a.config` writes.
- **`showSortByPicker`** keeps `sortOrderingPickerItems(a.configuredSortFields)`,
  so the configured chain stays offered as an option.
- **Nothing writes `a.config.GroupBy`, `SubgroupBy` or `SortBy`** outside
  config loading and `applySettings`.

### Fetch order

In `refreshIssuesWithFocusChange` (`issues_refresh.go:144-146`), capture on the
event loop before the `go`:

```go
ownSort := a.listSortFields()
sortFields := ownSort
if len(sortFields) == 0 {
	sortFields = a.configuredSortFields
}
orderBy := string(sortFields[0])
hasOwnSort := len(ownSort) > 0
```

The goroutine's check at `:169` reads `!hasOwnSort` in place of
`!sortOverridden`. This keeps CLAUDE.md's rule that a goroutine never reads
`App` fields. `confirmIssueInScope` (`issue_update.go:110`) passes
`string(a.effectiveSortFields()[0])`; the order does not affect a scope match.

### Navigation

`onNavigationSelected` drops the two flag resets (`issue_grouping.go:164-165`).
The new list's record is read through `currentListKey()` once
`selectedNavigation` is set, so nothing else changes there.
`resetCachedState` drops its two flag resets (`app.go:594-595`) and leaves
`listViews` alone: a connection change reloads the same workspace, and its
records still apply.

### Persistence

- `sessionSnapshot` (`session_state.go:26-33`) adds `Lists: a.listViews`.
  `persistSession` already writes on quit and on switch.
- `UseSession` sets `a.listViews = maps.Clone(state.Lists)` inside the
  existing `SessionRestore` gate, beside `pendingSession`.
- `switchWorkspace`, after `persistSession` and after `activeWorkspaceName`
  moves, loads the incoming workspace's records:
  `session.Load(a.sessionPath)` then `StateFor(workspace.Name)`. The load
  goes in a helper in `session_state.go`, `savedListViews(name string)`,
  returning nil when the path is empty, `SessionRestore` is off, or the load
  fails. ZNL-79 needs the same read for `pendingSession` and can extend that
  helper. Records are per workspace and two workspaces can share a team ID in
  a test fixture, so the switch must replace the map, never merge.

### Reset list view

A command in `commands.go`, under `GroupList` beside `group_by`:

```go
{
	ID:       "reset_list_view",
	Group:    GroupList,
	Title:    "Reset list view",
	Keywords: []string{"reset", "view", "grouping", "sort", "default"},
	Run:      func(a *App) { a.resetCurrentListView() },
}
```

`resetCurrentListView` deletes the key, re-sorts and regroups through
`regroupIssues("List view reset")`, then calls `refreshIssues`, because the
fetch order may have moved. No shortcut rune: the palette is enough for a rare
action, and a rune costs a binding check in `TestEveryHandlerKeyIsListed`.

### Steps in commit order

1. **Session record and key.** `ListView`, `Grouping`, `State.Lists` and
   `NavSelection.ListKey` in `internal/session`, with their tests.
2. **Per-list grouping and sort.** `list_views.go`, the resolution, the
   writers, the fetch order, the field removals, the subgroup fix, and the
   updated existing tests. One commit, because removing the flags without the
   record leaves a broken state.
3. **Persistence.** Snapshot, `UseSession`, and the switch read.
4. **Reset list view** command and its test.
5. **Docs and CLAUDE.md.**

### Tests to write first

Each fails on `main`. Put the TUI tests in `internal/tui/list_views_test.go`,
built on `newUXTestApp`, `installRefreshCompletionHook` and
`selectPickerItem`, with a `fetchIssuesPage` stub returning issues that carry
milestones and created dates.

- **`TestEachListKeepsItsOwnGrouping`.** The repro. Select project A, pick
  "Milestone". Select project B: assert `effectiveGroupBy()` is the config
  default. On main it is milestone. Pick None and sort "Created". Return to A:
  assert milestone and `effectiveSortFields()` equal to `configuredSortFields`.
- **`TestAFavoriteAndItsProjectShareAListView`.** Pick a grouping on a project
  favorite node with no `TeamID`. Select project Q: assert the default. On
  main Q inherits it. Select the tree's project node for the favorite's
  project, with a `TeamID`: assert the favorite's grouping.
- **`TestListKeysAreStable`** in `internal/session/session_test.go`. A table of
  `NavSelection` values to the literal keys in the table above, including the
  team row against `NavAll` with a team. Fails on main by not compiling.
- **`TestAPickerNeverWritesTheConfig`.** Run the group, subgroup and sort
  pickers, then assert `a.config.GroupBy`, `SubgroupBy` and `SortBy` are
  unchanged and `settingsFromForm` returns the original values.
- **`TestAViewsOwnSortOutlivesLeavingIt`.** On a custom view whose preferences
  order by priority, pick "Created". Navigate to a team and back. Assert the
  fetch's `OrderBy` is `createdAt`. On main the flag clears on navigation and
  the view's priority wins.
- **`TestSubgroupPickerReadsTheViewsGrouping`.** On a custom view grouped by
  status through its preferences, with no config grouping, open the subgroup
  picker. Assert it opens. On main it flashes "Set a grouping first".
- **`TestListViewsSurviveARelaunch`.** Pick a grouping on project A, call
  `persistSession` against a temp path, build a new app, `UseSession` with the
  loaded file, select A: assert the grouping.
- **`TestSwitchingWorkspacesKeepsTheirListViewsApart`.** Workspace one groups
  `team:t1` by priority. Switch to workspace two, select `t1`: assert the
  default. Switch back, select `t1`: assert priority. Model the switch on
  `TestSwitchWorkspaceRecordsOutgoingSession` (`session_state_test.go:243`).
- **`TestResetListViewReturnsToTheDefault`.** Pick a grouping, run
  `reset_list_view` through `findCommandByID`, assert the config default and
  that the record is gone.

Existing tests that change:

- `commands_test.go:46-54`: assert the list's sort and an untouched
  `config.SortBy`, in place of `sortFields`, `sortOverridden` and the leak.
- `view_prefs_test.go:148-152`: set a record on the view's key in place of
  `groupingOverridden`.
- `settings_apply_test.go:282`, `:321`: `seedPlace` seeds a record, and the
  assertion checks the record survives a theme save.
- `app_test.go:804`, `:871`, `issue_update_test.go:544`: set
  `configuredSortFields` or a record in place of `sortFields`.

### Docs and CLAUDE.md

- `docs/guide.md` Grouping and Sorting (lines 71-81): each list keeps its own
  grouping and sort, set from the palette, and a list never set uses the
  config. Name "Reset list view".
- `docs/guide.md` "What is kept between runs" (lines 163-166): `session.json`
  also holds each list's grouping and sort.
- `docs/configuration.md` after the table at line 102: `group_by`,
  `subgroup_by` and `sort_by` are the defaults for a list with no choice of
  its own. The palette changes the open list and never this file.
- `docs/configuration.md:138`: `session_restore` also brings back each list's
  view.
- CLAUDE.md, App wiring: add `list_views.go` (the per-list record, its key and
  its one writer).
- CLAUDE.md, the `internal/session` paragraph: per workspace, the record per
  list, keyed by `NavSelection.ListKey`. A project favorite and the tree's
  project share a key. The key strings are a persisted format.
- CLAUDE.md, config plumbing: one line that a picker never writes `a.config`,
  which is why the `settingsFromForm` carry-through of `group_by`,
  `subgroup_by` and `sort_by` writes the file's own values back.

### Risks

- **A changed key orphans saved records.** `TestListKeysAreStable` guards it.
- **A shared project record covers two different issue sets.** The favorite
  shows the whole project and the tree row one team's slice. Decision 3
  accepts this.
- **With `session_restore` off, records last one workspace stint.** Nothing is
  written, so the switch reads nothing back. Inferred; see open question 1.
- **Records accumulate** for lists that are deleted in Linear. One small entry
  per list ever set. Inferred to be harmless.
- **`viewPrefs` from the previous list applies until the new list's first
  page lands.** This is true today and the change does not widen it. Verified.

## ZNL-182: Keep filters per list

Branch `feature/znl-182-keep-filters-per-list`.

### Goal

A filter belongs to the list it was set on. A list with no filters of its own
opens unfiltered. The one saved `Filters` per workspace moves to the list it
was saved on.

### Design

- **Record.** `ListView` gains `Filters *Filters \`json:"filters,omitempty"\``.
  A pointer, because `omitempty` does not omit a struct. Inferred from
  `encoding/json`. `session.Filters` is reused as is.
- **State.** `State.Filters` is deleted.
- **Migration.** Bump `currentVersion` to 3. `Load` accepts version 2 by
  decoding into a private `fileV2` whose state has the old `Filters`, and
  moves each non-empty `Filters` onto `Lists[state.Nav.ListKey()]` unless that
  record already has filters. Every other version is still discarded. A
  version 3 file read by an older binary is discarded, costing one session.
- **App.** `richFilters` (`app.go:148`) is deleted. Readers call
  `a.listFilters()`, which converts the record's filters with
  `filtersFromSession`. Writers call
  `a.setListFilters(IssueFilters)`, which stores `sessionFiltersFor` through
  `updateCurrentListView` and sets nil when the filters are empty. One copy,
  so navigation needs no save-and-swap step.
- **Call sites.** `planning_collaboration_actions.go:273-395`, eight writers,
  each becomes read, change, `setListFilters`. `applyRichFiltersToParams`
  (`issues_refresh.go:284`) and `issuesContextText` (`issues_context.go:42-43`)
  read `listFilters()`. `beginSessionRestore` (`session_restore.go:143`) and
  `resetCachedState` (`app.go:591`) lose their filter lines.
- **Clear filters** clears the open list's filters only.
- **Reset list view** already deletes the whole record, filters included.
- **Search** keeps ignoring filters. Unchanged.

### Steps in commit order

1. Session: `ListView.Filters`, delete `State.Filters`, version 3 and the v2
   migration, with tests.
2. TUI: `listFilters`, `setListFilters`, the call sites, `richFilters` deleted,
   existing tests updated.
3. Docs and CLAUDE.md.

### Tests to write first

- **`TestEachListKeepsItsOwnFilters`** in `list_views_test.go`. Filter A by
  assignee. Select B: assert the fetch carries no `AssigneeID` and the context
  line names no filters. On main both carry over. Return to A: assert both.
- **`TestAVersion2SessionMovesItsFiltersToItsList`** in `session_test.go`.
  Write a version 2 file with workspace filters and a project nav. `Load`
  returns them on `Lists["project:<id>"].Filters`, and `Save` writes version 3
  with no top-level `filters`.
- **`TestResetListViewClearsTheFilters`.**
- **`TestClearFiltersLeavesOtherLists`.** Filter A and B, clear on B, return
  to A: A keeps its filter.

Existing tests that change: `seedPlace` and its assertion
(`settings_apply_test.go:278`, `:312`), the session restore and planning
filter tests, `TestSessionFiltersRoundTrip`.

### Docs and CLAUDE.md

- `docs/guide.md` Filters (lines 83-87): filters belong to the list.
- `docs/guide.md` Workspaces (line 156): the filters line moves to per list.
- `docs/guide.md:163-166` and `docs/configuration.md:138`: filters are per
  list.
- CLAUDE.md, the `internal/session` paragraph: filters live in the list
  record, and schema version 3 migrates version 2.

### Risks

- **A filter value names another team's state or cycle.** A list's filters are
  picked from `navOptionScope`, the list's own team, so they stay valid for
  that list. Migration moves a workspace filter onto the list it was saved
  on, the same scope it was picked in. Inferred.
- **The version bump drops a session on downgrade.** Accepted.

## ZNL-183: Remember collapsed groups per list

Branch `feature/znl-183-remember-collapsed-groups-per-list`.

### Goal

A collapsed header stays collapsed on that list, across navigation and
relaunch, and nowhere else.

### Design

- **Record.** `ListView` gains
  `Collapsed []string \`json:"collapsed,omitempty"\``, the sorted header keys
  that are collapsed. The key is `HeaderKey` from `BuildGroupedIssueRows`,
  dimension and label (`issue_tree.go:140`, `:162`). It is not a row index.
- **App.** `collapsedGroups` (`app.go:151`) is deleted.
  `a.listCollapsedGroups()` builds the `map[string]bool` that
  `BuildGroupedIssueRows` takes from the record. `toggleGroupCollapse`
  (`issue_grouping.go:26-33`) flips the key and writes the sorted slice back
  through `updateCurrentListView`. `resetCachedState` loses `app.go:592`.
- **No pruning.** A key stays until the header is expanded or the list reset.
  A group that empties and refills comes back collapsed; a renamed group
  loses its collapse because its label changed. Pruning against the rendered
  rows would drop subgroup keys under a collapsed parent, since those rows are
  never emitted. See open question 2.
- **Per dimension.** Regrouping by priority and back by status restores the
  status collapses, since the dimension is in the key. Verified from the key
  format.
- **Expanded parent issues** (`expandedState`, `app.go:145`, `:605`) stay
  global and in memory.

### Steps in commit order

1. Record field and session round-trip test.
2. TUI: `listCollapsedGroups`, the toggle, `collapsedGroups` deleted, tests.
3. Docs.

### Tests to write first

- **`TestCollapsedGroupsBelongToTheirList`.** Group A and B by status,
  collapse "Todo" on A. Select B: the "Todo" header is not collapsed. On main
  it is. Return to A: collapsed.
- **`TestCollapsedGroupsSurviveARelaunch`**, on the relaunch shape from
  ZNL-178.
- **`TestResetListViewExpandsEveryGroup`.**

Existing tests that change: `seedPlace` (`settings_apply_test.go:279`, `:315`).

### Docs and CLAUDE.md

- `docs/guide.md` Grouping: a collapsed group stays collapsed on that list.
- CLAUDE.md, the `internal/session` paragraph: the record carries collapsed
  header keys.

### Risks

- `HeaderKey` holds `\x1f`, which JSON writes as `\u001f`. Inferred to round
  trip; the relaunch test proves it.

## ZNL-184: Return to the issue you left on each list

Branch `feature/znl-184-return-to-the-issue-you-left-on-each-list`.

### Goal

Coming back to a list selects the issue last selected there. An issue no
longer in the list falls back to the default selection, the first issue row.

### Design

- **Record.** `ListView` gains
  `SelectedIssueID string \`json:"selected_issue_id,omitempty"\``.
- **`State.IssueID` stays.** It is the search selection on restore
  (`session_restore.go:152`). See contradiction 4.
- **Write.** `a.rememberListSelection()` reads
  `a.selectedIssueID(IssuesSectionList)`, the list table's own selection
  whatever section is active, and writes it to the current record. It never
  writes an empty ID, so a list torn down before it loaded keeps its record.
  It runs at the top of `onNavigationSelected`, before `selectedNavigation`
  moves, and in `sessionSnapshot`. Writing on every cursor move was rejected:
  that path also runs for the search section and on background rebuilds.
- **Read.** `onNavigationSelected(node, issueID...)` keeps an explicit
  `issueID` first: an issue favorite and the launch restore pass one. With
  none, it passes the record's `SelectedIssueID` to
  `refreshIssuesWithFocusChange`. With neither, the current fallback to
  the previous selection stays (`issues_refresh.go:334-339`).
- **Launch.** `selectSessionNode` (`session_restore.go:163`) passes
  `state.IssueID` only when `state.Search` is empty. On search results the
  list's own record supplies its selection and `IssueID` goes to the search
  section alone.
- **Header rows.** `rebuildIssuesTables` looks the target up in
  `listIDToIssue` and otherwise takes `nextIssueRow`
  (`issues_refresh.go:355-377`), so a restored ID cannot land on a header.
  Verified.

### Steps in commit order

1. Record field and session round-trip test.
2. TUI: `rememberListSelection`, the read in `onNavigationSelected`, the launch
   change, tests.
3. Docs.

### Tests to write first

- **`TestReturningToAListSelectsTheIssueLeftThere`.** On A select its second
  issue, go to B, come back: the second issue is selected. On main the first
  is.
- **`TestARemovedIssueFallsBackToTheFirstRow`.** Same, with the fetch for the
  return dropping that issue.
- **`TestSearchRestoreKeepsTheListsOwnSelection`.** A session saved on search
  results restores the search selection in the search section and the
  record's selection in the list.

### Docs and CLAUDE.md

- `docs/guide.md:163-166` and `docs/configuration.md:138`: each list's
  selected issue is kept.
- CLAUDE.md, the `internal/session` paragraph: `IssueID` is the selection the
  app restores on launch, and the search selection when `Search` is set; the
  record holds each list's.

### Risks

- **A remembered issue past the first page is not found.** The target is
  applied to the first page only (`issues_refresh.go:212`); later pages keep
  the selection the first page made. Verified for the target, inferred for
  the outcome. The launch restore has the same limit today.
- **Selection during a load.** `rememberListSelection` reads the table, and a
  table mid-load may hold the previous list's rows. Navigation calls it before
  `selectedNavigation` moves, when the table still shows the list being left.
  Inferred.

## Open questions

1. **Should list views persist with `session_restore` off?** The plan says no.
   The toggle means "nothing from the last run comes back", and
   `persistSession` already returns early when it is off. The cost is that
   records last one workspace stint. Recommend no.
2. **ZNL-183 says a group that is emptied loses its collapse.** With no
   pruning, an emptied group that refills comes back collapsed. Recommend
   accepting that and editing the ticket.
3. **Should expanded parent issues be per list too?** Recommend no: the
   expand-all and collapse-all commands (`commands.go:968`, `:978`) act on the
   whole set, and no report asks for it.
4. **ZNL-184 asks to drop `IssueID`.** The plan keeps it for the search
   selection. Recommend editing the ticket.
5. **Reset list view has no key.** Recommend palette only.
6. **Should ZNL-182 bump the session version?** The alternative is a second
   decode pass reading the legacy `filters` beside `State`. Recommend the
   bump: it names the migration and ends it at one place.
