// Package menu is the areas of /admin with their pages, the paths of the pages
// and the tabs between the Money pages. A new page is one line here.
package menu

import "strings"

// Item is a line of the menu; Dir is its folder under pages/<area>.
type Item struct{ Key, Label, Path, Dir string }

// Area is the pages of one kind of user, with its own sidebar.
type Area struct {
	Title string
	About string // one line on the page that lists the areas
	Items []Item
}

// Dir is the folder of the area under pages/, and its part of the URL.
func (a Area) Dir() string { return strings.ToLower(a.Title) }

// Path opens the area: it leads to its first page.
func (a Area) Path() string { return PathHome + "/" + a.Dir() }

// Areas are all the pages; the Key of an item is the Data.Active of its page.
func Areas() []Area {
	return []Area{
		{"Monitor", "Is the server healthy? For developers.", []Item{
			{"overview", "Overview", PathOverview, "overview"},
			{"traffic", "Traffic", PathTraffic, "traffic"},
			{"logs", "Log", PathLogs, "logs"},
			{"push", "Push", PathPush, "push"},
		}},
		{"Operations", "The daily work on the app: accounts, quizzes, rewards.", []Item{
			{"users", "Users", PathUsers, "accounts"},
			{"devices", "Devices", PathDevices, "devices"},
			{"quizzes", "Quizzes", PathQuizzes, "quizzes"},
			{"chatbot", "Chatbot", PathChatbot, "chatbot"},
			{"rewards", "Rewards", PathRewards, "rewards"},
		}},
		{"CRM", "What users do in the app, and the messages sent to them.", []Item{
			{"events", "Events", PathEvents, "events"},
			{"journeys", "Journeys", PathJourneys, "journeys"},
			{"segments", "Segments", PathSegments, "segments"},
			{"campaigns", "Campaigns", PathCampaigns, "campaigns"},
		}},
		{"Release", "Who sees which feature, and which app versions still work.", []Item{
			{"features", "Feature flags", PathFeatures, "flags"},
			{"app", "App versions", PathApp, "appversions"},
		}},
		{"Money", "Credit, payments, refunds and plans.", []Item{
			{"credit", "Credit", PathCredit, "credit"},
			{"transactions", "Transactions", PathTransactions, "transactions"},
			{"subscriptions", "Subscriptions", PathSubscriptions, "subscriptions"},
			{"cards", "Test cards", PathCards, "cards"},
		}},
	}
}

// Title is the menu label of a page, "" for a page without one (login).
func Title(key string) string {
	_, item := find(key)
	return item.Label
}

// AreaOf is the area of a page, the zero Area for a page outside them.
func AreaOf(key string) Area {
	area, _ := find(key)
	return area
}

func find(key string) (Area, Item) {
	for _, a := range Areas() {
		for _, i := range a.Items {
			if i.Key == key {
				return a, i
			}
		}
	}
	return Area{}, Item{}
}
