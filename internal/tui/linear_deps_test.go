package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/praxis-labs-io/zen-linear/internal/agents"
	"github.com/praxis-labs-io/zen-linear/internal/config"
	"github.com/praxis-labs-io/zen-linear/internal/linearapi"
)

// The test goroutine plays the event loop: it runs what goroutines queue and saves the settings, so -race sees what production does.
type testEventLoop struct {
	queue chan func()
	ran   int
	names []string
}

func (l *testEventLoop) hasRunFrom(spawner string) bool {
	for _, name := range l.names {
		if strings.Contains(name, spawner+".func") {
			return true
		}
	}
	return false
}

func (l *testEventLoop) runUntil(t *testing.T, settled func(ran int) bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !settled(l.ran) {
		select {
		case update := <-l.queue:
			update()
			l.ran++
			l.names = append(l.names, runtime.FuncForPC(reflect.ValueOf(update).Pointer()).Name())
		case <-deadline:
			t.Fatal("background work did not settle")
		}
	}
}

func newDepsRaceTestApp(t *testing.T) (*App, *testEventLoop) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errors":[{"message":"refused by the test server"}]}`))
	}))
	t.Cleanup(server.Close)

	cfg := config.Config{
		LinearAPIKey: "test-key",
		APIEndpoint:  server.URL,
		CacheTTL:     time.Minute,
		PageSize:     10,
	}
	app := NewApp(linearapi.ClientConfig{Token: cfg.LinearAPIKey, Endpoint: server.URL}, cfg, nil)
	stopBackgroundWorkOnCleanup(t, app)
	loop := &testEventLoop{queue: make(chan func(), 256)}
	app.queueUpdateDraw = func(f func()) { loop.queue <- f }
	app.fetchIssuesPage = func(context.Context, linearapi.FetchIssuesParams, *string) (linearapi.IssuePage, error) {
		return linearapi.IssuePage{}, nil
	}
	return app, loop
}

func saveCacheTTLSetting(app *App) {
	cfg := app.config
	cfg.CacheTTL *= 2
	app.applySettings(cfg)
}

func saveThemeSetting(app *App) {
	cfg := app.config
	cfg.Theme = config.ThemeHighContrast
	app.applySettings(cfg)
}

func statusShowsError(app *App) func(int) bool {
	return func(int) bool { return strings.Contains(app.statusBar.GetText(true), "Error:") }
}

func afterFirstUpdate(ran int) bool { return ran > 0 }

func depsRaceTeams() []linearapi.Team {
	return []linearapi.Team{{ID: "team-1", Key: "ENG", Name: "Engineering"}}
}

func depsRaceFavorites() []linearapi.Favorite {
	return []linearapi.Favorite{
		{ID: "fav-a", Type: "project", ProjectID: "p1", ProjectName: "Alpha", SortOrder: 10},
		{ID: "fav-b", Type: "project", ProjectID: "p2", ProjectName: "Beta", SortOrder: 20},
	}
}

func TestBackgroundWorkSurvivesASettingsSave(t *testing.T) {
	tests := []struct {
		name  string
		save  func(app *App)
		start func(t *testing.T, app *App) (settled func(ran int) bool)
	}{
		{
			name: "default navigation",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.config.DefaultTeam = "ENG"
				app.preloadTeamMetadataFunc = func(string) {}
				app.fetchCurrentUserFunc = func(context.Context) (linearapi.User, error) {
					return linearapi.User{ID: "user-1"}, nil
				}
				app.fetchTeamsFunc = func(context.Context) ([]linearapi.Team, error) { return depsRaceTeams(), nil }
				app.fetchFavoritesFunc = func(context.Context) ([]linearapi.Favorite, error) { return nil, nil }
				app.fetchProjectsFunc = func(context.Context, string) ([]linearapi.Project, error) { return nil, nil }
				app.fetchWorkflowStatesFunc = func(context.Context, string) ([]linearapi.WorkflowState, error) { return nil, nil }
				app.fetchCyclesFunc = func(context.Context, string) ([]linearapi.Cycle, error) { return nil, nil }
				var navSettled atomic.Bool
				app.navigationSettled = func() { navSettled.Store(true) }
				app.loadInitialData()
				return func(int) bool { return navSettled.Load() && app.selectedNavigation != nil }
			},
		},
		{
			name: "team expanded",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.rebuildNavigationTree(depsRaceTeams(), nil)
				app.onTeamExpanded("team-1", app.findTeamTreeNode("team-1"))
				return statusShowsError(app)
			},
		},
		{
			name: "team metadata preload",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.onNavigationSelected(&NavigationNode{ID: "team-1", TeamID: "team-1", IsTeam: true})
				return func(int) bool { return app.metadataTeamID == "team-1" }
			},
		},
		{
			name: "label filter",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.selectedNavigation = &NavigationNode{ID: "team-1", TeamID: "team-1", IsTeam: true}
				app.showLabelFilter()
				return statusShowsError(app)
			},
		},
		{
			name: "agent run",
			start: func(t *testing.T, app *App) func(int) bool {
				app.config.AgentProvider = "not-a-provider"
				issue := linearapi.Issue{ID: "issue-1", Title: "Test"}
				app.selectedIssue = &issue
				app.fetchIssueByID = func(_ context.Context, id string) (linearapi.Issue, error) {
					return linearapi.Issue{ID: id, Title: "Test"}, nil
				}
				app.agentRunner = &agents.Runner{LookPath: func(string) (string, error) { return "agent", nil }}
				handleAskAgent(app)
				app.agentPromptModal.promptField.SetText("Summarize", true)
				app.agentPromptModal.workspaceField.SetText(t.TempDir())
				app.agentPromptModal.HandleKey(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModCtrl))
				return statusShowsError(app)
			},
		},
		{
			name: "agent run across a modal rebuild",
			save: saveThemeSetting,
			start: func(t *testing.T, app *App) func(int) bool {
				app.config.AgentProvider = config.DefaultAgentProvider
				issue := linearapi.Issue{ID: "issue-1", Title: "Test"}
				app.selectedIssue = &issue
				app.fetchIssueByID = func(_ context.Context, id string) (linearapi.Issue, error) {
					return linearapi.Issue{ID: id, Title: "Test"}, nil
				}
				app.agentRunner = &agents.Runner{
					LookPath: func(string) (string, error) { return "agent", nil },
					ExecCmd: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
						return exec.CommandContext(ctx, "true")
					},
				}
				handleAskAgent(app)
				app.agentPromptModal.promptField.SetText("Summarize", true)
				app.agentPromptModal.workspaceField.SetText(t.TempDir())
				app.agentPromptModal.HandleKey(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModCtrl))
				return func(int) bool {
					return strings.Contains(app.agentOutputModal.statusView.GetText(true), "Completed")
				}
			},
		},
		{
			name: "archive",
			start: func(t *testing.T, app *App) func(int) bool {
				issue := linearapi.Issue{ID: "issue-1", Identifier: "ENG-1", Title: "Test"}
				app.selectedIssue = &issue
				command := findCommandByID(DefaultCommands(app), "archive")
				if command == nil {
					t.Fatal("archive command not found")
				}
				command.Run(app)
				app.confirmationModal.onConfirm()
				return statusShowsError(app)
			},
		},
		{
			name: "favorite reorder",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.updateFavoriteSortFunc = func(context.Context, string, float64) error { return nil }
				app.rebuildNavigationTree(nil, depsRaceFavorites())
				app.navigationTree.SetCurrentNode(app.favoritesGroup.GetChildren()[1])
				app.moveFavorite(app.currentNavigationNode(), -1)
				return afterFirstUpdate
			},
		},
		{
			name: "favorite added",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.createFavoriteFunc = func(context.Context, linearapi.FavoriteTarget) (linearapi.Favorite, error) {
					return linearapi.Favorite{ID: "fav-c", Type: "project", ProjectID: "p3", ProjectName: "Gamma"}, nil
				}
				app.rebuildNavigationTree(nil, depsRaceFavorites())
				app.addFavorite("Gamma", linearapi.FavoriteTarget{ProjectID: "p3"})
				return afterFirstUpdate
			},
		},
		{
			name: "favorite removed",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.deleteFavoriteFunc = func(context.Context, string) error { return nil }
				app.rebuildNavigationTree(nil, depsRaceFavorites())
				app.removeFavorite(depsRaceFavorites()[0])
				return afterFirstUpdate
			},
		},
		{
			name: "favorite reparented",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.moveFavoriteFunc = func(context.Context, string, string, float64) error { return nil }
				app.rebuildNavigationTree(nil, depsRaceFavorites())
				app.reparentFavorite(favoriteMove{FavoriteID: "fav-a", SortOrder: 5})
				return afterFirstUpdate
			},
		},
		{
			name: "issue form options",
			start: func(_ *testing.T, app *App) func(int) bool {
				app.navTeams = depsRaceTeams()
				app.fetchWorkflowStatesFunc = func(context.Context, string) ([]linearapi.WorkflowState, error) { return nil, nil }
				app.fetchUsersFunc = func(context.Context, string) ([]linearapi.User, error) { return nil, nil }
				app.fetchProjectsFunc = func(context.Context, string) ([]linearapi.Project, error) { return nil, nil }
				app.fetchCyclesFunc = func(context.Context, string) ([]linearapi.Cycle, error) { return nil, nil }
				app.fetchIssueLabelsFunc = func(context.Context, string) ([]linearapi.IssueLabel, error) { return nil, nil }
				app.fetchMilestonesFunc = func(context.Context, string) ([]linearapi.ProjectMilestone, error) { return nil, nil }
				app.issueFormModal.Show(IssueFormOptions{TeamID: "team-1", ProjectID: "proj-1"})
				return func(ran int) bool { return ran >= 6 }
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, loop := newDepsRaceTestApp(t)
			settled := tc.start(t, app)
			save := tc.save
			if save == nil {
				save = saveCacheTTLSetting
			}
			save(app)
			loop.runUntil(t, settled)
		})
	}
}

func TestWorkStartedBeforeAWorkspaceReloadIsDropped(t *testing.T) {
	tests := []struct {
		name    string
		spawner string
		start   func(app *App)
		landed  func(app *App) bool
	}{
		{
			name:    "team metadata preload",
			spawner: "preloadTeamMetadata",
			start:   func(app *App) { app.preloadTeamMetadata("team-1") },
			landed:  func(app *App) bool { return app.metadataTeamID != "" },
		},
		{
			name:    "label filter",
			spawner: "showLabelFilter",
			start: func(app *App) {
				app.fetchIssueLabelsFunc = func(context.Context, string) ([]linearapi.IssueLabel, error) {
					return []linearapi.IssueLabel{{ID: "label-1", Name: "Bug"}}, nil
				}
				app.selectedNavigation = &NavigationNode{ID: "team-1", TeamID: "team-1", IsTeam: true}
				app.showLabelFilter()
			},
			landed: func(app *App) bool { return app.pages.HasPage("multi_select") },
		},
		{
			name:    "team expanded",
			spawner: "onTeamExpanded",
			start: func(app *App) {
				app.rebuildNavigationTree(depsRaceTeams(), nil)
				app.onTeamExpanded("team-1", app.findTeamTreeNode("team-1"))
			},
			landed: func(app *App) bool { return strings.Contains(app.statusBar.GetText(true), "Error:") },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, loop := newDepsRaceTestApp(t)
			tc.start(app)
			app.resetCachedState()
			loop.runUntil(t, func(int) bool { return loop.hasRunFrom(tc.spawner) })
			if tc.landed(app) {
				t.Fatal("a result fetched for the workspace before the reload landed after it")
			}
		})
	}
}
