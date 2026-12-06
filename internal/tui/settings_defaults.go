// The settings form's Startup row: the default workspace, and the team and project offered from that workspace's own lists.
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/praxis-labs-io/zen-linear/internal/config"
	"github.com/praxis-labs-io/zen-linear/internal/linearapi"
	"github.com/praxis-labs-io/zen-linear/internal/logger"
)

const (
	firstWorkspaceLabel = "First with a key"
	currentSessionLabel = "Current session"
	noDefaultTeamLabel  = "All Issues"
	noDefaultProject    = "None"
	notFoundSuffix      = " (not found)"
)

type startupDefaults struct {
	workspace string
	team      string
	project   string
}

type startupDefaultsRow struct {
	app            *App
	fm             *FormModal
	workspaceField *FormPicker
	teamField      *FormPicker
	projectField   *FormPicker

	workspaceValues []string
	teamValues      []string
	projectValues   []string

	chosen startupDefaults

	source         linearDeps
	teams          []linearapi.Team
	hasTeams       bool
	projects       []linearapi.Project
	hasProjects    bool
	teamsLoad      int
	projectsLoad   int
	scopedDeps     map[string]linearDeps
	isSyncingField bool
}

func newStartupDefaultsRow(app *App, fm *FormModal) *startupDefaultsRow {
	row := &startupDefaultsRow{app: app, fm: fm, scopedDeps: make(map[string]linearDeps)}
	row.workspaceField = fm.AddPicker("Workspace", nil, -1, nil)
	row.teamField = fm.AddPicker("Team", nil, -1, nil)
	row.projectField = fm.AddPicker("Project", nil, -1, nil)
	fm.EndRow()
	return row
}

func (row *startupDefaultsRow) seed(chosen startupDefaults) {
	row.release()
	row.chosen = chosen
	row.renderWorkspaces()
	row.loadTeams()
}

// Dropping the scoped clients on close keeps no other workspace's key alive past the form.
func (row *startupDefaultsRow) release() {
	row.teamsLoad++
	row.projectsLoad++
	row.source = linearDeps{}
	row.scopedDeps = make(map[string]linearDeps)
}

func resolveDefaultWorkspace(workspaces []config.Workspace, name string) (config.Workspace, error) {
	if name == "" {
		workspace, ok := config.FirstAvailableWorkspace(workspaces)
		if !ok {
			return config.Workspace{}, errors.New("no workspace has its key set")
		}
		return workspace, nil
	}
	for _, workspace := range workspaces {
		if !strings.EqualFold(workspace.Name, name) {
			continue
		}
		if workspace.APIKey() == "" {
			return config.Workspace{}, fmt.Errorf("%s is not set for %s", workspace.APIKeyEnv, workspace.Name)
		}
		return workspace, nil
	}
	return config.Workspace{}, fmt.Errorf("workspace %q is not configured", name)
}

func (row *startupDefaultsRow) depsFor(name string) (deps linearDeps, isLive bool, err error) {
	workspaces := row.app.config.Workspaces
	if len(workspaces) == 0 {
		return row.app.linearDeps, true, nil
	}
	if _, hasKey := config.FirstAvailableWorkspace(workspaces); name == "" && !hasKey {
		return row.app.linearDeps, true, nil
	}
	workspace, err := resolveDefaultWorkspace(workspaces, name)
	if err != nil {
		return linearDeps{}, false, err
	}
	if workspace.APIKey() == row.app.config.LinearAPIKey {
		return row.app.linearDeps, true, nil
	}
	if scoped, ok := row.scopedDeps[workspace.Name]; ok {
		return scoped, false, nil
	}
	deps = newLinearDeps(linearapi.ClientConfig{
		Token:    workspace.APIKey(),
		Endpoint: row.app.config.APIEndpoint,
		Timeout:  row.app.config.Timeout,
	}, row.app.config.CacheTTL)
	row.scopedDeps[workspace.Name] = deps
	return deps, false, nil
}

func (row *startupDefaultsRow) loadTeams() {
	row.teamsLoad++
	row.projectsLoad++
	load := row.teamsLoad
	row.teams, row.hasTeams = nil, false
	row.projects, row.hasProjects = nil, false
	row.renderTeams()
	row.renderProjects()

	deps, isLive, err := row.depsFor(row.chosen.workspace)
	if err != nil {
		row.fm.SetStatus(err.Error(), true)
		return
	}
	row.fm.SetStatus("", false)
	row.source = deps
	if isLive && len(row.app.navTeams) > 0 {
		row.showTeams(slices.Clone(row.app.navTeams))
		return
	}
	row.teamField.SetLoading("Loading teams…")
	fetch := deps.fetchTeamsFunc
	go func() {
		teams, err := fetch(context.Background())
		row.app.queueUpdateDraw(func() {
			if load != row.teamsLoad {
				return
			}
			if err != nil {
				logger.ErrorWithErr(err, "tui.settings: failed to load teams for default team workspace=%q", row.chosen.workspace)
				row.fm.SetStatus("Could not load teams for "+row.workspaceLabel(), true)
				row.renderTeams()
				return
			}
			row.showTeams(teams)
		})
	}()
}

func (row *startupDefaultsRow) showTeams(teams []linearapi.Team) {
	row.teams, row.hasTeams = teams, true
	row.renderTeams()
	row.loadProjects()
}

func (row *startupDefaultsRow) loadProjects() {
	row.projectsLoad++
	load := row.projectsLoad
	row.projects, row.hasProjects = nil, false
	row.renderProjects()

	team := findTeamByKeyOrName(row.teams, row.chosen.team)
	if team == nil {
		return
	}
	teamID, teamName := team.ID, team.Name
	row.projectField.SetLoading("Loading projects…")
	fetch := row.source.fetchProjectsFunc
	go func() {
		projects, err := fetch(context.Background(), teamID)
		row.app.queueUpdateDraw(func() {
			if load != row.projectsLoad {
				return
			}
			if err != nil {
				logger.ErrorWithErr(err, "tui.settings: failed to load projects for default project team_id=%s", teamID)
				row.fm.SetStatus("Could not load projects for "+teamName, true)
				row.renderProjects()
				return
			}
			row.fm.SetStatus("", false)
			row.projects, row.hasProjects = projects, true
			row.renderProjects()
		})
	}()
}

func (row *startupDefaultsRow) workspaceLabel() string {
	if len(row.app.config.Workspaces) == 0 {
		return "this session"
	}
	if row.chosen.workspace == "" {
		if workspace, ok := config.FirstAvailableWorkspace(row.app.config.Workspaces); ok {
			return workspace.Name
		}
	}
	return row.chosen.workspace
}

func (row *startupDefaultsRow) renderWorkspaces() {
	labels, values := []string{currentSessionLabel}, []string{row.chosen.workspace}
	if workspaces := row.app.config.Workspaces; len(workspaces) > 0 {
		labels, values = []string{firstWorkspaceLabel}, []string{""}
		found := row.chosen.workspace == ""
		for _, workspace := range workspaces {
			value := workspace.Name
			if strings.EqualFold(value, row.chosen.workspace) {
				value, found = row.chosen.workspace, true
			}
			labels = append(labels, workspace.Name)
			values = append(values, value)
		}
		if !found {
			labels = append(labels, row.chosen.workspace+notFoundSuffix)
			values = append(values, row.chosen.workspace)
		}
	}
	row.workspaceValues = values
	row.showChoice(row.workspaceField, labels, values, row.chosen.workspace, row.chooseWorkspace)
	row.fm.SetLocked(row.workspaceField.View(), len(row.app.config.Workspaces) == 0)
}

func (row *startupDefaultsRow) renderTeams() {
	labels, values := []string{noDefaultTeamLabel}, []string{""}
	chosen := row.chosen.team
	match := findTeamByKeyOrName(row.teams, chosen)
	for _, team := range row.teams {
		value := team.Key
		if match != nil && team.ID == match.ID {
			value = chosen
		}
		labels = append(labels, fmt.Sprintf("%s (%s)", team.Name, team.Key))
		values = append(values, value)
	}
	if chosen != "" && match == nil {
		labels = append(labels, unlistedLabel(chosen, row.hasTeams))
		values = append(values, chosen)
	}
	row.teamValues = values
	row.showChoice(row.teamField, labels, values, chosen, row.chooseTeam)
}

func (row *startupDefaultsRow) renderProjects() {
	labels, values := []string{noDefaultProject}, []string{""}
	chosen := row.chosen.project
	found := chosen == ""
	for _, project := range row.projects {
		value := project.Name
		if !found && strings.EqualFold(value, chosen) {
			value, found = chosen, true
		}
		labels = append(labels, project.Name)
		values = append(values, value)
	}
	if !found {
		labels = append(labels, unlistedLabel(chosen, row.hasProjects))
		values = append(values, chosen)
	}
	row.projectValues = values
	row.showChoice(row.projectField, labels, values, chosen, row.chooseProject)
	row.fm.SetLocked(row.projectField.View(), row.chosen.team == "")
}

func unlistedLabel(value string, hasList bool) string {
	if hasList {
		return value + notFoundSuffix
	}
	return value
}

func (row *startupDefaultsRow) showChoice(picker *FormPicker, labels, values []string, chosen string, onChange func(string, int)) {
	row.isSyncingField = true
	defer func() { row.isSyncingField = false }()
	row.fm.SetPickerOptions(picker, labels, onChange)
	for i, value := range values {
		if value == chosen {
			picker.SetCurrentOption(i)
			return
		}
	}
}

func (row *startupDefaultsRow) chooseWorkspace(_ string, index int) {
	if row.isSyncingField || index < 0 || index >= len(row.workspaceValues) {
		return
	}
	value := row.workspaceValues[index]
	if value == row.chosen.workspace {
		return
	}
	row.chosen = startupDefaults{workspace: value}
	row.loadTeams()
}

func (row *startupDefaultsRow) chooseTeam(_ string, index int) {
	if row.isSyncingField || index < 0 || index >= len(row.teamValues) {
		return
	}
	value := row.teamValues[index]
	if value == row.chosen.team {
		return
	}
	row.chosen.team, row.chosen.project = value, ""
	row.loadProjects()
}

func (row *startupDefaultsRow) chooseProject(_ string, index int) {
	if row.isSyncingField || index < 0 || index >= len(row.projectValues) {
		return
	}
	row.chosen.project = row.projectValues[index]
}
