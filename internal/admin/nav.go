package admin

import "net/url"

// The menu and the tabs between the Money pages. A new page is one line here.

type navItem struct{ Key, Label, Path string }

type navGroup struct {
	Title string
	Items []navItem
}

// navigation is the sidebar; Key is the page.Active of the page.
var navigation = []navGroup{
	// Monitor is about the backend only.
	{"Monitor", []navItem{
		{"overview", "Overview", "/admin"},
		{"traffic", "Traffic", "/admin/traffic"},
		{"logs", "Log", "/admin/logs"},
		{"push", "Push", "/admin/push"},
	}},
	{"Users", []navItem{
		{"users", "Users", "/admin/users"},
		{"devices", "Devices", "/admin/devices"},
	}},
	{"CRM", []navItem{
		{"events", "Events", eventsPath},
		{"journeys", "Journeys", journeysPath},
		{"segments", "Segments", segmentsPath},
		{"campaigns", "Campaigns", campaignsPath},
	}},
	{"Features", []navItem{
		{"features", "Feature flags", featuresPath},
		{"app", "App versions", appPath},
		{"quizzes", "Quizzes", quizzesPath},
		{"chat", "Chat", chatPath},
		{"rewards", "Rewards", rewardsPath},
	}},
	{"Money", []navItem{
		{"credit", "Credit", creditPath},
		{"transactions", "Transactions", transactionsPath},
		{"subscriptions", "Subscriptions", subscriptionsPath},
		{"cards", "Test cards", cardsPath},
	}},
}

// pageTitle is the menu label of a page, "" for a page without one (login).
func pageTitle(key string) string {
	for _, g := range navigation {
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
	return []moneyTab{tab("credit", creditPath), tab("transactions", transactionsPath), tab("subscriptions", subscriptionsPath)}
}
