package tui

import (
	"github.com/praxis-labs-io/zen-linear/internal/linearapi"
)

func (a *App) GetSelectedIssue() *linearapi.Issue {
	a.issuesMu.RLock()
	defer a.issuesMu.RUnlock()
	return a.selectedIssue
}

func (a *App) GetSelectedTeamID() string {
	if a.selectedNavigation != nil && a.selectedNavigation.TeamID != "" {
		return a.selectedNavigation.TeamID
	}
	a.issuesMu.RLock()
	selectedIssue := a.selectedIssue
	a.issuesMu.RUnlock()
	if selectedIssue != nil {
		return selectedIssue.TeamID
	}
	return ""
}

func (a *App) GetCurrentUser() *linearapi.User {
	return a.currentUser
}

func (a *App) GetTeamUsers() []linearapi.User {
	return a.teamUsers
}

func (a *App) GetTeamCycles() []linearapi.Cycle {
	return a.teamCycles
}

func (a *App) QueueUpdateDraw(f func()) {
	if a.queueUpdateDraw != nil {
		a.uiUpdateMu.Lock()
		defer a.uiUpdateMu.Unlock()
		a.queueUpdateDraw(f)
		return
	}
	a.app.QueueUpdateDraw(f)
}
