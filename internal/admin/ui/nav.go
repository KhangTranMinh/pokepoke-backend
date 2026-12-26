package ui

import "net/url"

// Paths of the pages, for the menu and for links between pages.
const (
	PathOverview      = "/admin"
	PathTraffic       = "/admin/traffic"
	PathLogs          = "/admin/logs"
	PathPush          = "/admin/push"
	PathUsers         = "/admin/users"
	PathDevices       = "/admin/devices"
	PathEvents        = "/admin/events"
	PathJourneys      = "/admin/journeys"
	PathSegments      = "/admin/segments"
	PathCampaigns     = "/admin/campaigns"
	PathFeatures      = "/admin/features"
	PathApp           = "/admin/app"
	PathQuizzes       = "/admin/quizzes"
	PathChat          = "/admin/chat"
	PathRewards       = "/admin/rewards"
	PathCredit        = "/admin/credit"
	PathTransactions  = "/admin/transactions"
	PathSubscriptions = "/admin/subscriptions"
	PathCards         = "/admin/cards"
)

// The menu and the tabs between the Money pages. A new page is one line here.

// NavItem is a line of the menu; Dir is its folder under pages/<group>.
type NavItem struct{ Key, Label, Path, Dir string }

// NavGroup is a titled part of the menu.
type NavGroup struct {
	Title string
	Items []NavItem
}

// Navigation is the sidebar; Key is the Data.Active of the page.
func Navigation() []NavGroup {
	return []NavGroup{
		// Monitor is about the backend only.
		{"Monitor", []NavItem{
			{"overview", "Overview", PathOverview, "overview"},
			{"traffic", "Traffic", PathTraffic, "traffic"},
			{"logs", "Log", PathLogs, "logs"},
			{"push", "Push", PathPush, "push"},
		}},
		{"Users", []NavItem{
			{"users", "Users", PathUsers, "accounts"},
			{"devices", "Devices", PathDevices, "devices"},
		}},
		{"CRM", []NavItem{
			{"events", "Events", PathEvents, "events"},
			{"journeys", "Journeys", PathJourneys, "journeys"},
			{"segments", "Segments", PathSegments, "segments"},
			{"campaigns", "Campaigns", PathCampaigns, "campaigns"},
		}},
		{"Features", []NavItem{
			{"features", "Feature flags", PathFeatures, "flags"},
			{"app", "App versions", PathApp, "appversions"},
			{"quizzes", "Quizzes", PathQuizzes, "quizzes"},
			{"chat", "Chat", PathChat, "chat"},
			{"rewards", "Rewards", PathRewards, "rewards"},
		}},
		{"Money", []NavItem{
			{"credit", "Credit", PathCredit, "credit"},
			{"transactions", "Transactions", PathTransactions, "transactions"},
			{"subscriptions", "Subscriptions", PathSubscriptions, "subscriptions"},
			{"cards", "Test cards", PathCards, "cards"},
		}},
	}
}

// pageTitle is the menu label of a page, "" for a page without one (login).
func pageTitle(key string) string {
	for _, g := range Navigation() {
		for _, i := range g.Items {
			if i.Key == key {
				return i.Label
			}
		}
	}
	return ""
}

type moneyTab struct {
	Label, URL string
	Active     bool
}

// moneyTabs links one account across the pages that are about its money. The
// URL carries the user id, never an email.
func moneyTabs(active, userID string) []moneyTab {
	q := "?" + url.Values{"user": {userID}}.Encode()
	tab := func(key, path string) moneyTab {
		return moneyTab{Label: pageTitle(key), URL: path + q, Active: key == active}
	}
	return []moneyTab{tab("credit", PathCredit), tab("transactions", PathTransactions), tab("subscriptions", PathSubscriptions)}
}
