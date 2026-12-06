# Code Quality (zen-linear)

Go and tview specifics for this repo. The principles live in the global
rules, which load automatically; this file only adds what the stack demands.
Don't restate the global rules here.

## Naming

- **Packages**: short, lowercase, no underscores (`tui`, `linearapi`, `config`). One package per directory.
- **Files**: snake_case, matching the repo (`issues_table.go`, `form_modal.go`). Tests are `foo_test.go` beside `foo.go`.
- **Identifiers**: exported PascalCase, unexported camelCase. No stutter (`config.Load`, not `config.LoadConfig`).
- **Constants**: Go style (`MixedCaps`), not SCREAMING_SNAKE.

## Go specifics

- No `any` or `interface{}` where a concrete type or a small interface works. Accept interfaces, return structs.
- Wrap errors with `%w` and context: `fmt.Errorf("loading settings: %w", err)`. Never discard an error silently.
- No naked returns in anything longer than a few lines.
- Table-driven tests for anything with more than two cases.
- Never add an inline `//nolint`. Fix the code. The scoped exclusions in `.golangci.yml` are config, not a precedent for inline suppression.
- Keep goroutine use explicit and justified. UI mutation happens on the tview event loop (`QueueUpdateDraw` from anywhere else).

## Reuse before build (this codebase's primitives)

Search these before hand-building anything:

- **Styling**: everything styles from the active theme (`internal/tui/theme.go` accessors), never tview defaults. `RosePineMoonTheme` uses a transparent background that breaks default styling; the workarounds (`selectionStyle`, `newThemedInputField`, `ModalBackground`) already exist, use them.
- **Modals**: `FormModal` (`internal/tui/form_modal.go`) for forms; any hand-built overlay panel needs `panel.Box = tview.NewBox()` first or the layer beneath bleeds through. A new modal implements `HandleKey` and `Focus` and registers in `modalBindings` (`internal/tui/modal_dispatch.go`); never add a branch to `handleGlobalKey`.
- **Form fields**: `AddInput`, `AddTextArea`, `AddPicker`, `AddPackedInput`, `AddSplitRow`, `AddCheckbox`, `AddStatic`. Pickers are `FormPicker` (`form_picker.go`), not `tview.DropDown`, which sizes its open menu to the option count with no cap. Tab and Backtab move between fields: arrows belong to the focused widget, so never bind them to navigation.
- **Issue list**: columns live in the `issueColumnSpecs` registry (`internal/tui/issues_table.go`); rows come from `BuildGroupedIssueRows` and header rows must be skipped or special-cased when walking or selecting.
- **Keybindings**: resolve through `actionKey(action, fallback)` or the command shortcut map. Never compare against a hardcoded rune in a key handler.
- **GraphQL**: extend the struct-tagged selections in the matching `internal/linearapi` domain file (`issues_query.go`, `issue_detail.go`, `issue_mutations.go`, `metadata.go`, `favorites.go`, `comments.go`, `teams.go`); verify field placement against the Linear schema, one bad field silently kills the whole query. A new input type also needs its `GetGraphQLType` and `MarshalJSON` in `types.go`, where all the others live, or shurcooL/graphql sends the Go type name and Linear rejects the call.

## Tests

- Tests ship in the same PR as the logic, never a follow-up.
- Test through the real interface: drive key events and read rendered state, not internal fields. A test that only reads internal state stays green while the thing it renders is broken.
- Respect the existing patterns in `internal/tui/*_test.go` before inventing a new harness.

## File size

- Keep files focused. `client_test.go` and `app_test.go` are already too big; don't make that worse, and don't grow a new file past what one sitting can review.
