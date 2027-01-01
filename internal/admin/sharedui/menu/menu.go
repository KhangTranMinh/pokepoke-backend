// Package menu is the sidebar of /admin, the paths of its pages and the tabs
// between the Money pages. A new page is one line here.
package menu

// Item is a line of the menu; Dir is its folder under pages/<group>.
type Item struct{ Key, Label, Path, Dir string }

// Group is a titled part of the menu.
type Group struct {
	Title string
	Items []Item
}

// Navigation is the sidebar; Key is the Data.Active of the page.
func Navigation() []Group {
	return []Group{
		// Monitor is about the backend only.
		{"Monitor", []Item{
			{"overview", "Overview", PathOverview, "overview"},
			{"traffic", "Traffic", PathTraffic, "traffic"},
			{"logs", "Log", PathLogs, "logs"},
			{"push", "Push", PathPush, "push"},
		}},
		// Operations is the daily work on the app.
		{"Operations", []Item{
			{"users", "Users", PathUsers, "accounts"},
			{"devices", "Devices", PathDevices, "devices"},
			{"quizzes", "Quizzes", PathQuizzes, "quizzes"},
			{"chatbot", "Chatbot", PathChatbot, "chatbot"},
			{"rewards", "Rewards", PathRewards, "rewards"},
		}},
		{"CRM", []Item{
			{"events", "Events", PathEvents, "events"},
			{"journeys", "Journeys", PathJourneys, "journeys"},
			{"segments", "Segments", PathSegments, "segments"},
			{"campaigns", "Campaigns", PathCampaigns, "campaigns"},
		}},
		// Release decides who sees which feature and which app versions still work.
		{"Release", []Item{
			{"features", "Feature flags", PathFeatures, "flags"},
			{"app", "App versions", PathApp, "appversions"},
		}},
		{"Money", []Item{
			{"credit", "Credit", PathCredit, "credit"},
			{"transactions", "Transactions", PathTransactions, "transactions"},
			{"subscriptions", "Subscriptions", PathSubscriptions, "subscriptions"},
			{"cards", "Test cards", PathCards, "cards"},
		}},
	}
}

// Title is the menu label of a page, "" for a page without one (login).
func Title(key string) string {
	for _, g := range Navigation() {
		for _, i := range g.Items {
			if i.Key == key {
				return i.Label
			}
		}
	}
	return ""
}
