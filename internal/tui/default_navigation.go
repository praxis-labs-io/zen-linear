package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/praxis-labs-io/zen-linear/internal/linearapi"
	"github.com/praxis-labs-io/zen-linear/internal/logger"
	"github.com/rivo/tview"
)

type defaultPlace struct {
	team               string
	project            string
	isDefaultWorkspace bool
	workspaceErr       error
}

func (a *App) defaultPlace() defaultPlace {
	isActive, err := a.isDefaultWorkspaceActive()
	return defaultPlace{
		team:               a.config.DefaultTeam,
		project:            a.config.DefaultProject,
		isDefaultWorkspace: isActive,
		workspaceErr:       err,
	}
}

func (a *App) applyDefaultNavigation(ctx context.Context, teams []linearapi.Team, place defaultPlace, fetchers teamChildFetchers) bool {
	teamQuery := strings.TrimSpace(place.team)
	if teamQuery == "" {
		return false
	}
	if err := place.workspaceErr; err != nil {
		logger.Warning("tui.app: default team skipped, default workspace unresolved team=%q err=%v", teamQuery, err)
		a.queueUpdateDraw(func() {
			a.flashError(fmt.Sprintf("Default team %q skipped: %v", teamQuery, err))
		})
		return false
	}
	if !place.isDefaultWorkspace {
		logger.Info("tui.app: default team skipped outside the default workspace team=%q", teamQuery)
		return false
	}

	team := findTeamByKeyOrName(teams, teamQuery)
	if team == nil {
		logger.Warning("tui.app: default team not found team=%q", teamQuery)
		a.queueUpdateDraw(func() {
			a.flashError(fmt.Sprintf("Default team %q not found", teamQuery))
		})
		return false
	}

	projects, projectsErr := fetchers.projects(ctx, team.ID)
	states, statesErr := fetchers.states(ctx, team.ID)
	cycles, cyclesErr := fetchers.cycles(ctx, team.ID)
	childrenLoaded := projectsErr == nil && statesErr == nil && cyclesErr == nil
	if !childrenLoaded {
		logger.Warning("tui.app: failed to load default team children team_id=%s projects_err=%v states_err=%v cycles_err=%v", team.ID, projectsErr, statesErr, cyclesErr)
	}

	var project *linearapi.Project
	projectQuery := strings.TrimSpace(place.project)
	if projectQuery != "" {
		if projectsErr != nil {
			logger.Warning("tui.app: failed to load default project team_id=%s project=%q error=%v", team.ID, projectQuery, projectsErr)
			a.queueUpdateDraw(func() {
				a.flashError(fmt.Sprintf("Could not load default project %q", projectQuery))
			})
		} else {
			project = findProjectByName(projects, projectQuery)
			switch {
			case project == nil:
				logger.Warning("tui.app: default project not found team_id=%s project=%q", team.ID, projectQuery)
				a.queueUpdateDraw(func() {
					a.flashError(fmt.Sprintf("Default project %q not found", projectQuery))
				})
			case !childrenLoaded:
				logger.Warning("tui.app: could not apply default project after partial child load failure team_id=%s project=%q", team.ID, projectQuery)
				a.queueUpdateDraw(func() {
					a.flashError(fmt.Sprintf("Could not load default project %q", projectQuery))
				})
			}
		}
	}

	a.queueUpdateDraw(func() {
		teamNode := a.findTeamTreeNode(team.ID)
		if teamNode == nil {
			a.refreshIssues()
			return
		}
		if childrenLoaded && !teamChildrenLoaded(teamNode) {
			a.populateTeamNodeChildren(teamNode, team.ID, projects, states, cycles)
		}
		if teamChildrenLoaded(teamNode) {
			setNavFold(teamNode, true)
		}

		target := teamNode
		if project != nil {
			if projectNode := findProjectTreeNode(teamNode, project.ID); projectNode != nil {
				target = projectNode
				revealNavNode(teamNode, projectNode)
			}
		}
		a.navigationTree.SetCurrentNode(target)
		nav, ok := target.GetReference().(*NavigationNode)
		if !ok {
			a.refreshIssues()
			return
		}
		a.onNavigationSelected(nav)
	})
	return true
}

// The default team and project belong to the default workspace; a session no entry names cannot be told apart from it, so it keeps them.
func (a *App) isDefaultWorkspaceActive() (bool, error) {
	if len(a.config.Workspaces) == 0 || a.activeWorkspaceName == "" {
		return true, nil
	}
	workspace, err := resolveDefaultWorkspace(a.config.Workspaces, a.config.DefaultWorkspace)
	if err != nil {
		return false, err
	}
	return workspace.APIKey() == a.config.LinearAPIKey, nil
}

func (a *App) findTeamTreeNode(teamID string) *tview.TreeNode {
	if a.teamsGroup == nil {
		return nil
	}
	for _, child := range a.teamsGroup.GetChildren() {
		if nav, ok := child.GetReference().(*NavigationNode); ok && nav.IsTeam && nav.TeamID == teamID {
			return child
		}
	}
	return nil
}

func findProjectTreeNode(teamNode *tview.TreeNode, projectID string) *tview.TreeNode {
	return findTeamDescendant(teamNode, func(nav *NavigationNode) bool {
		return nav.IsProject && nav.ID == projectID
	})
}

func findTeamByKeyOrName(teams []linearapi.Team, query string) *linearapi.Team {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	for i := range teams {
		if strings.EqualFold(teams[i].Key, query) || strings.EqualFold(teams[i].Name, query) {
			return &teams[i]
		}
	}
	return nil
}

func findProjectByName(projects []linearapi.Project, query string) *linearapi.Project {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	for i := range projects {
		if strings.EqualFold(projects[i].Name, query) {
			return &projects[i]
		}
	}
	return nil
}
