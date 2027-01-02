package menu

// Paths of the pages, for the menu and for links between pages.
const (
	PathHome          = "/admin"       // the list of the areas
	PathLogin         = "/admin/login" // open to everybody, like the next one
	PathLogout        = "/admin/logout"
	PathStaff         = "/admin/staff" // the accounts, in no area: for the admin account only
	PathOverview      = "/admin/monitor/overview"
	PathTraffic       = "/admin/monitor/traffic"
	PathLogs          = "/admin/monitor/logs"
	PathPush          = "/admin/monitor/push"
	PathUsers         = "/admin/operations/users"
	PathDevices       = "/admin/operations/devices"
	PathQuizzes       = "/admin/operations/quizzes"
	PathChatbot       = "/admin/operations/chatbot"
	PathRewards       = "/admin/operations/rewards"
	PathEvents        = "/admin/crm/events"
	PathJourneys      = "/admin/crm/journeys"
	PathSegments      = "/admin/crm/segments"
	PathCampaigns     = "/admin/crm/campaigns"
	PathFeatures      = "/admin/release/flags"
	PathApp           = "/admin/release/app-versions"
	PathCredit        = "/admin/money/credit" //nolint:gosec // G101 reads "cred" as a credential; this is a URL path
	PathTransactions  = "/admin/money/transactions"
	PathSubscriptions = "/admin/money/subscriptions"
	PathCards         = "/admin/money/cards"
)
