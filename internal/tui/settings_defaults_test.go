package tui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/praxis-labs-io/zen-linear/internal/config"
	"github.com/praxis-labs-io/zen-linear/internal/linearapi"
)

func newStartupDefaultsTestApp(t *testing.T, cfg config.Config) (*App, <-chan func()) {
	t.Helper()
	app := newUXTestApp(t)
	app.config.Workspaces = cfg.Workspaces
	app.config.DefaultWorkspace = cfg.DefaultWorkspace
	app.config.DefaultTeam = cfg.DefaultTeam
	app.config.DefaultProject = cfg.DefaultProject
	app.navTeams = nil
	queued := make(chan func(), 16)
	app.queueUpdateDraw = func(f func()) { queued <- f }
	app.fetchTeamsFunc = func(context.Context) ([]linearapi.Team, error) {
		return defaultNavTeams(), nil
	}
	app.fetchProjectsFunc = func(_ context.Context, teamID string) ([]linearapi.Project, error) {
		names := map[string]string{"team-1": "Website", "team-2": "Mobile App"}
		return []linearapi.Project{{ID: teamID + "-proj", Name: names[teamID], TeamID: teamID}}, nil
	}
	return app, queued
}

func waitForLoads(t *testing.T, queued <-chan func(), count int) {
	t.Helper()
	for range count {
		select {
		case update := <-queued:
			update()
		case <-time.After(2 * time.Second):
			t.Fatal("an options load never answered")
		}
	}
}

func pickerText(picker *FormPicker) string {
	_, text := picker.GetCurrentOption()
	return text
}

func choose(t *testing.T, picker *FormPicker, label string) {
	t.Helper()
	index := slices.Index(picker.options, label)
	if index < 0 {
		t.Fatalf("no %q among %q", label, picker.options)
	}
	picker.SetCurrentOption(index)
}

func savedDefaults(t *testing.T, app *App) startupDefaults {
	t.Helper()
	settings, err := app.settingsModal.settingsFromForm()
	if err != nil {
		t.Fatalf("settingsFromForm: %v", err)
	}
	return startupDefaults{workspace: settings.DefaultWorkspace, team: settings.DefaultTeam, project: settings.DefaultProject}
}

func twoWorkspaces(t *testing.T) []config.Workspace {
	t.Helper()
	t.Setenv("ZEN_TEST_KEY_MAIN", "main-key")
	t.Setenv("ZEN_TEST_KEY_OTHER", "other-key")
	return []config.Workspace{
		{Name: "Main", APIKeyEnv: "ZEN_TEST_KEY_MAIN"},
		{Name: "Other", APIKeyEnv: "ZEN_TEST_KEY_OTHER"},
	}
}

func TestStartupDefaultsSelectTheSavedTeamAndKeepItsSpelling(t *testing.T) {
	app, queued := newStartupDefaultsTestApp(t, config.Config{DefaultTeam: "engineering", DefaultProject: "website"})
	row := app.settingsModal.startupDefaults

	app.settingsModal.Show()
	waitForLoads(t, queued, 2)

	if got := pickerText(row.teamField); got != "Engineering (ENG)" {
		t.Errorf("team shows %q, want Engineering (ENG)", got)
	}
	if got := pickerText(row.projectField); got != "Website" {
		t.Errorf("project shows %q, want Website", got)
	}
	want := startupDefaults{team: "engineering", project: "website"}
	if got := savedDefaults(t, app); got != want {
		t.Errorf("an untouched form saves %+v, want %+v", got, want)
	}
}

func TestChangingATeamResetsTheProjectToTheNewTeamsList(t *testing.T) {
	app, queued := newStartupDefaultsTestApp(t, config.Config{DefaultTeam: "ENG", DefaultProject: "Website"})
	row := app.settingsModal.startupDefaults
	app.settingsModal.Show()
	waitForLoads(t, queued, 2)

	choose(t, row.teamField, "Nexa (NEX)")
	waitForLoads(t, queued, 1)

	if got := pickerText(row.projectField); got != noDefaultProject {
		t.Errorf("project shows %q after a team change, want %q", got, noDefaultProject)
	}
	if !slices.Contains(row.projectField.options, "Mobile App") || slices.Contains(row.projectField.options, "Website") {
		t.Errorf("project options %q are not the new team's", row.projectField.options)
	}

	choose(t, row.projectField, "Mobile App")
	if got, want := savedDefaults(t, app), (startupDefaults{team: "NEX", project: "Mobile App"}); got != want {
		t.Errorf("saved %+v, want %+v", got, want)
	}

	choose(t, row.teamField, noDefaultTeamLabel)
	if !app.settingsModal.fm.isLocked(row.projectField.View()) {
		t.Error("the project stays open with no team to list it from")
	}
	if got := savedDefaults(t, app); got != (startupDefaults{}) {
		t.Errorf("clearing the team saved %+v, want nothing", got)
	}
}

type teamsServer struct {
	mu   sync.Mutex
	auth []string
}

func (s *teamsServer) start(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[{"id":"team-ops","key":"OPS","name":"Operations"}]}}}`))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func (s *teamsServer) authorizations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.auth)
}

func TestAnotherWorkspaceListsItsTeamsWithItsOwnKey(t *testing.T) {
	app, queued := newStartupDefaultsTestApp(t, config.Config{
		Workspaces:       twoWorkspaces(t),
		DefaultWorkspace: "Main",
		DefaultTeam:      "ENG",
	})
	server := &teamsServer{}
	app.config.APIEndpoint = server.start(t)
	app.activeWorkspaceName = "Main"
	row := app.settingsModal.startupDefaults
	app.settingsModal.Show()
	waitForLoads(t, queued, 2)

	if len(server.authorizations()) != 0 {
		t.Fatal("the active workspace went past the live client")
	}

	choose(t, row.workspaceField, "Other")
	waitForLoads(t, queued, 1)

	if got := server.authorizations(); len(got) != 1 || got[0] != "other-key" {
		t.Fatalf("requests authorized as %q, want one with other-key", got)
	}
	if !slices.Contains(row.teamField.options, "Operations (OPS)") || slices.Contains(row.teamField.options, "Engineering (ENG)") {
		t.Errorf("team options %q are not Other's", row.teamField.options)
	}
	if got, want := savedDefaults(t, app), (startupDefaults{workspace: "Other"}); got != want {
		t.Errorf("a workspace change saved %+v, want %+v", got, want)
	}
}

func TestALateAnswerForALeftWorkspaceIsDropped(t *testing.T) {
	app, queued := newStartupDefaultsTestApp(t, config.Config{
		Workspaces:       twoWorkspaces(t),
		DefaultWorkspace: "Main",
	})
	server := &teamsServer{}
	app.config.APIEndpoint = server.start(t)
	app.activeWorkspaceName = "Main"
	answer := make(chan struct{})
	app.fetchTeamsFunc = func(context.Context) ([]linearapi.Team, error) {
		<-answer
		return defaultNavTeams(), nil
	}
	row := app.settingsModal.startupDefaults
	app.settingsModal.Show()

	choose(t, row.workspaceField, "Other")
	waitForLoads(t, queued, 1)
	close(answer)
	waitForLoads(t, queued, 1)

	if slices.Contains(row.teamField.options, "Engineering (ENG)") {
		t.Errorf("Main's late answer replaced Other's teams: %q", row.teamField.options)
	}
}

func TestStartupDefaultsKeepWhatTheyCannotList(t *testing.T) {
	tests := []struct {
		name       string
		workspace  string
		team       string
		otherKey   string
		teamsErr   error
		wantTeam   string
		wantStatus string
	}{
		{name: "a typo is shown as not found", workspace: "Main", team: "TYPO", otherKey: "other-key", wantTeam: "TYPO" + notFoundSuffix},
		{name: "an unset key is named", workspace: "Other", team: "OPS", wantTeam: "OPS", wantStatus: "ZEN_TEST_KEY_OTHER is not set"},
		{name: "a failed fetch is reported", workspace: "Main", team: "NEX", otherKey: "other-key", teamsErr: errors.New("boom"), wantTeam: "NEX", wantStatus: "Could not load teams for Main"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspaces := twoWorkspaces(t)
			t.Setenv("ZEN_TEST_KEY_OTHER", tc.otherKey)
			app, queued := newStartupDefaultsTestApp(t, config.Config{
				Workspaces:       workspaces,
				DefaultWorkspace: tc.workspace,
				DefaultTeam:      tc.team,
			})
			app.activeWorkspaceName = "Main"
			if tc.teamsErr != nil {
				app.fetchTeamsFunc = func(context.Context) ([]linearapi.Team, error) { return nil, tc.teamsErr }
			}
			row := app.settingsModal.startupDefaults
			app.settingsModal.Show()
			if tc.otherKey != "" {
				waitForLoads(t, queued, 1)
			}

			if got := pickerText(row.teamField); got != tc.wantTeam {
				t.Errorf("team shows %q, want %q", got, tc.wantTeam)
			}
			if hint := app.settingsModal.fm.hintView.GetText(true); !strings.Contains(hint, tc.wantStatus) {
				t.Errorf("status reads %q, want it to say %q", hint, tc.wantStatus)
			}
			want := startupDefaults{workspace: tc.workspace, team: tc.team}
			if got := savedDefaults(t, app); got != want {
				t.Errorf("saved %+v, want %+v", got, want)
			}
		})
	}
}

func TestWithoutWorkspacesTheRowListsTheCurrentSession(t *testing.T) {
	app, queued := newStartupDefaultsTestApp(t, config.Config{DefaultTeam: "NEX"})
	app.navTeams = defaultNavTeams()
	app.fetchTeamsFunc = func(context.Context) ([]linearapi.Team, error) {
		t.Error("the tree's teams were fetched again")
		return nil, nil
	}
	row := app.settingsModal.startupDefaults
	app.settingsModal.Show()
	waitForLoads(t, queued, 1)

	if got := pickerText(row.workspaceField); got != currentSessionLabel {
		t.Errorf("workspace shows %q, want %q", got, currentSessionLabel)
	}
	if !app.settingsModal.fm.isLocked(row.workspaceField.View()) {
		t.Error("the workspace is open with nothing to choose between")
	}
	if got := pickerText(row.teamField); got != "Nexa (NEX)" {
		t.Errorf("team shows %q, want Nexa (NEX)", got)
	}
}
