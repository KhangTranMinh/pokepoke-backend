package admin

// Chỉ là chữ chú thích cho các cột và job trên dashboard.

import "strings"

// column is a table column: its header and a plain-English explanation, shown
// as the header's tooltip and in the legend under the table.
type column struct{ Name, Help string }

// tableColumns explains every column of every table, by table id.
var tableColumns = map[string][]column{
	"campaigns": {
		{"Campaign", "Its name and category."},
		{"When", "What sends it, and to which segment."},
		{"Status", "draft, running, paused or ended."},
		{"Waiting", "Eligible, not decided yet (the wait is not over)."},
		{"Sent", "People a message was made for."},
		{"Control", "Held back to compare with (10% of a promotion)."},
		{"Blocked", "Not eligible when due: goal reached, preference off, expired, trigger repeated, left the segment, or push only and no device."},
		{"In-app", "Messages the app showed · whose button was pressed. Test messages are in no number."},
		{"Push", "Pushes FCM accepted · opened (needs usage tracking on) · never sent (no device, limit, quiet hours, goal reached, seen in the app...)."},
		{"Actions", "Report counts eligible, delivered and converted people; Preview fills the text; Test sends it to a test account; Start, Pause and End ask first."},
	},
	"segments": {
		{"Name", "Opens the editor: conditions, count and history."},
		{"Conditions", "In words. AND = all of them, OR = any of them; brackets are groups."},
		{"Changed", "When and by whom it was last saved."},
		{"Actions", "Edit opens the editor; Members shows who matches now; Duplicate starts a new segment with the same conditions; Delete asks before it removes."},
	},
	"segmentSample": {
		{"Account", "The first matching accounts, in a fixed order, not a random pick. Opens their journey."},
		{"Email", "Masked."},
		{"Push", "Whether this account can receive a push today."},
	},
	"segmentHistory": {
		{"Time", "UTC."},
		{"By", "Admin account."},
		{"What", "Created, changed or deleted."},
		{"Before", "Conditions before the change."},
		{"After", "Conditions after the change."},
	},
	"journeyLinks": {
		{"Step", "Which move of the diagram: how far after (or before) the chosen step the later (or earlier) box is."},
		{"From", "What happened first. “Visit started” = nothing before it."},
		{"To", "What happened next. “Left the app” = the visit has nothing further."},
		{"Visits", "Visits that did this move."},
		{"Share", "Of all visits that contain the chosen step."},
	},
	"journeyFunnel": {
		{"Step", "Steps in the order they have to happen."},
		{"People", "Accounts that got this far; a signed-out installation counts as one person."},
		{"Of step 1", "Share of those who did step 1."},
		{"Of previous", "Share of those who did the step before."},
		{"Left", "Did the step before but not this one within the time limit. “make segment” starts a segment of accounts like them."},
		{"Median time", "Half of those who got here took less than this from the step before."},
	},
	"journeyDevices": {
		{"Platform", "android or ios."},
		{"Device", "Device model reported by the app."},
		{"OS", "Operating system version."},
		{"App", "App version name."},
		{"Locale", "Language the app is showing."},
		{"Push", "Whether notifications are on. iOS has no push: “Not available”."},
		{"Last seen", "Latest heartbeat signed in as this account."},
		{"Installation", "First characters of the installation id."},
	},
	"journeyTimeline": {
		{"Time", "When it happened, Vietnam time."},
		{"What", "Screen or event; ×n = the same screen n times in a row."},
		{"On screen", "Until the next screen of the visit."},
		{"Source", "client = sent by the app, server = recorded by the server."},
		{"Properties", "What the event carries."},
	},
	"jobs": {
		{"Job", "Name of a background task inside this server process, with what it does."},
		{"State", "running = in progress now; idle = the last finished run succeeded; error = the last finished run failed; not run yet = no run has finished since the server started."},
		{"Last started", "When the latest run began."},
		{"Duration", "How long the latest finished run took."},
		{"Runs", "Runs finished since the server started (resets on restart)."},
		{"Next run", "When the next run is expected; “due now” means it is about to start or has just been rescheduled."},
		{"Last error", "Message of the last finished run if it failed, and when. Cleared by the next successful run."},
	},
	"breakdown": {
		{"Platform", "android or ios, as reported by the app."},
		{"Flavor", "App build variant: dev, qa, stg or prod."},
		{"Version", "App version name."},
		{"24 hours", "Installations of this group that sent a heartbeat in the last 24 hours."},
		{"7 days", "Same, over the last 7 days (includes the 24-hour ones)."},
		{"30 days", "Same, over the last 30 days (includes the 7-day ones)."},
	},
	"installations": {
		{"Platform", "android or ios."},
		{"Flavor", "App build variant: dev, qa, stg or prod."},
		{"Device", "Device model reported by the app. “smoke” is the fake device sent by the deploy smoke test."},
		{"OS", "Operating system version."},
		{"App", "App version name, with the build number in brackets. “below min” = older than the minimum version of its platform, so the app is told to update."},
		{"Locale", "Language the app is showing."},
		{"Push on", "Whether the device allows the app to show notifications."},
		{"Signed in", "Whether the latest heartbeat carried a valid sign-in. An expired access token shows as no until the app refreshes it. Names and emails are never shown."},
		{"First seen", "First heartbeat received from this installation."},
		{"Last seen", "Latest heartbeat. Rows silent for 90 days are deleted."},
	},
	"topics": {
		{"Topic", "Firebase Cloud Messaging topic the apps subscribe to (PUSH_TOPICS)."},
		{"Interval", "Time between two slots of this topic."},
		{"Next slot", "When the next message is due. Slots are counted from 00:00 UTC in steps of the interval."},
		{"Newest slot", "Time of the latest slot that has a record in the send history."},
		{"Result", "Outcome of that newest slot: sent, failed or pending."},
	},
	"sends": {
		{"Topic", "FCM topic the message went to."},
		{"Slot", "Scheduled send time. There is at most one send per topic and slot."},
		{"Pokémon", "Randomly picked Pokémon, avoiding the topic's last 50."},
		{"Status", "sent = FCM accepted it (not proof that devices showed it); failed = FCM rejected it or retries ran out, not resent; pending = recorded but no result yet, or the server stopped while sending (not resent)."},
		{"Message id", "Identifier FCM returned for an accepted message."},
		{"Updated", "When this record last changed."},
	},
	"routes": {
		{"Route", "Method and path pattern of the router; {…} stands for any value. “(unmatched)” = unknown paths and requests refused before routing (rate limit, app version too old)."},
		{"Requests", "Requests finished in the last 24 hours."},
		{"4xx", "Answers 400–499: the client sent something wrong or was refused. Some are normal (an expired token, for example)."},
		{"5xx", "Answers 500 and above: the server failed."},
		{"Error %", "5xx as a share of the requests; 4xx are not counted. Flagged above 1%."},
		{"p50", "Half of the requests were at least this fast. Estimated from fixed buckets, so it reads as “at most”."},
		{"p95", "95 of 100 requests were at least this fast; the slow tail. Same bucket estimate."},
		{"Last 60 min", "Requests in the last 60 minutes."},
	},
	"favourites": {
		{"Id", "Pokémon number in PokeAPI."},
		{"Pokémon", "Name of the Pokémon."},
		{"Users", "How many users have it as a favourite (the top 10, most first)."},
		{"Share", "Bar relative to the most favourited Pokémon."},
	},
	"appHistory": {
		{"Time", "When the change was applied (UTC)."},
		{"Platform", "android or ios."},
		{"Who", "Admin account that applied it."},
		{"Minimum version", "Old → new. Builds below it get 426 update_required."},
		{"Latest version", "Old → new. Announced for the optional “update available” banner."},
		{"Update URL", "Old → new. Store page the app sends users to."},
	},
	"features": {
		{"Feature", "Key the apps receive from /v1/features, and what switching it off does. Click it to change it."},
		{"Switched", "Master switch. off = nobody gets the feature."},
		{"Android", "Minimum Android app version that gets it (0.0.0 = any); “no” = not on Android."},
		{"iOS", "Minimum iOS app version that gets it (0.0.0 = any); “no” = not on iOS."},
		{"Rollout", "Share of users (installations when signed out) who get it, besides the listed users."},
		{"Listed users", "Accounts switched on individually."},
		{"Actions", "Edit the settings and the listed users."},
	},
	"featureUsers": {
		{"Name", "Display name of the account."},
		{"Email", "Email of the account, masked."},
		{"Added", "When the user was listed (UTC)."},
		{"Who", "Admin account that added them."},
		{"Remove", "Takes the user off the list, after a confirmation."},
	},
	"featureHistory": {
		{"Time", "When the change was applied (UTC)."},
		{"Feature", "Flag key."},
		{"Who", "Admin account that applied it."},
		{"Change", "Old → new settings, or the user added to / removed from the list (email masked)."},
	},
	"cards": {
		{"Number", "Card number. Only numbers starting with 9999 are accepted anywhere. Click it for the history."},
		{"Holder", "Name to type on the payment page."},
		{"Expiry", "Month and year to type, MM/YY."},
		{"CVV", "Three digits to type. Made-up test data."},
		{"Code", "One-time code the page asks for; empty = this card never asks."},
		{"Balance", "Money on the card in this environment."},
		{"Result", "What paying with this card does."},
		{"Actions", "Open the card: history, top up and reset."},
	},
	"cardEntries": {
		{"Time", "When the line was written (UTC)."},
		{"What", "Initial balance, payment, renewal, refund, or a change made on this page, with the product paid for."},
		{"User", "Account that paid, email masked. Empty for the operator's lines and deleted accounts."},
		{"State", "succeeded, or why the payment was declined."},
		{"Amount", "Money into (+) or out of (-) the card. A declined payment takes 0đ."},
		{"Balance", "Balance right after this line."},
	},
	"transactions": {
		{"Time", "When the line was written (UTC). Click it for the detail and the refund."},
		{"Kind", "topup = credit bought; subscription_purchase / subscription_renewal = a period of a plan; refund = money given back."},
		{"Product", "What was paid for."},
		{"Account", "Email masked; deleted account = the lines outlive the account."},
		{"State", "succeeded; refunded = given back later (see its refund line); refund; or why the payment failed."},
		{"Amount", "VND charged; negative for a refund. A failed payment took nothing."},
		{"Credit", "Credit added (+) or taken back (-) by this line."},
		{"Card", "Last 4 digits of the virtual card."},
		{"Actions", "Open the line: detail and refund."},
	},
	"subscriptions": {
		{"Account", "Email masked. Click it for the plan, its periods and the test switch."},
		{"Plan", "Plan of the running period; an arrow = what it changes to at the next renewal."},
		{"State", "active renews itself; canceled runs until its end; past_due = a renewal was declined; expired = no benefits."},
		{"Ends", "End of the running period; for past_due, when the card is asked once more (UTC)."},
		{"Card", "Last 4 digits of the virtual card the renewals are taken from."},
		{"Periods", "test = the running period is a short one; test account = marked now."},
		{"Started", "When this run of the plan began (UTC)."},
		{"Actions", "Open the account: plan, periods and the test switch."},
	},
	"testAccounts": {
		{"Account", "Email masked."},
		{"Marked", "When it was marked (UTC)."},
		{"By", "Admin account that marked it."},
	},
	"subscriptionPeriods": {
		{"Plan", "Plan paid for."},
		{"Start", "Start of the period (UTC)."},
		{"End", "End of the period (UTC)."},
		{"Kind", "test = a short period of a test account."},
		{"Order", "Order of the gateway; the same one is on the transaction and the card history."},
	},
	"creditEntries": {
		{"Time", "When the entry was written (UTC)."},
		{"Amount", "Credit added (+) or spent (-)."},
		{"Balance", "Balance right after this entry."},
		{"Reason", "welcome = the gift of a new account; admin_adjust = changed on this page; quiz_correct / quiz_retry_correct = a quiz answered right at the first / a later try; chat_question = a question the chatbot answered; reward_redeem = rewards redeemed; topup = credit bought; refund = bought credit taken back, its money returned (see Transactions)."},
		{"Who", "Admin account that made the change; empty for changes made by the app."},
		{"Note", "Why an admin changed the balance. Never sent to the app."},
	},
	"eventCounts": {
		{"Name", "Event name (docs/api.md §15). Click it to see its newest events."},
		{"Source", "client = sent by an app; server = recorded by the server together with the action."},
		{"24 hours", "Events that happened in the last 24 hours."},
		{"7 days", "Same, over the last 7 days (includes the 24-hour ones)."},
	},
	"events": {
		{"Happened", "When it happened (UTC): the app's clock for client events."},
		{"Received", "When the server stored it (UTC). Much later than Happened = the app was offline."},
		{"Name", "Event name."},
		{"Source", "client = sent by an app; server = recorded by the server."},
		{"Properties", "Details of the event. Never emails, tokens or anything a user typed."},
		{"User", "Masked email of the account; empty = not signed in (yet)."},
		{"Installation", "Start of the random id of one app install."},
		{"Session", "Start of the id of one use of the app (not a sign-in session); empty = unknown or tracking turned off."},
		{"Seq", "Order of a client event within its session."},
	},
	"quizzes": {
		{"Quiz", "Number of the quiz; click it for the larger preview. Tick the box to switch several at once."},
		{"Silhouette", "The image the player sees."},
		{"Answer", "The Pokémon of the silhouette, with its artwork."},
		{"Options", "The four names offered, in the order the app shows them; the right one is marked."},
		{"State", "on = players get it; waiting for review = never switched on or off; off = switched off."},
		{"Correct", "Share of the players who answered and got it right, retries included; “-” = nobody answered yet."},
		{"Created", "When it was made (UTC)."},
		{"Actions", "Open the quiz: larger preview and switch."},
	},
	"rewards": {
		{"Reward", "Number of the reward; click it to edit it, change its stock or switch it."},
		{"Card", "The image the apps show, with the name, the set and the TCGdex card id."},
		{"Rarity", "common, rare or ultra_rare; the app frames the card by it."},
		{"Price", "Credit, before any plan discount."},
		{"Stock", "Cards left. A checkout takes one away."},
		{"Redeemed", "Users who redeemed this card."},
		{"State", "on = in the shop, sold out included; off = not in the shop, still in collections."},
		{"Actions", "Edit name, rarity, price, stock and switch it."},
	},
	"rewardOrders": {
		{"Order", "Number of the checkout."},
		{"User", "Email of the account, masked."},
		{"Cards", "What was redeemed, with the price paid for each."},
		{"Total", "Credit paid."},
		{"When", "Time of the checkout (UTC)."},
	},
	"chatIntents": {
		{"Intent", "Which kind of answer the app got: a rule below, askPokemon, notUnderstood, outOfScope or insufficient_credit."},
		{"24 hours", "Messages answered with it in the last 24 hours. A message sent again is not counted twice, unless it could not be paid for."},
		{"7 days", "Same, over the last 7 days (includes the 24-hour ones)."},
	},
	"chatRules": {
		{"Intent", "Name of the rule. Rules are tried from top to bottom; the first that fits wins."},
		{"Price", "free = never charged. Charged rules are still free when there is no data to answer with."},
		{"Patterns", "Words looked for in the question (without diacritics). none = the Pokémon or type found is enough."},
		{"Examples", "Questions the rule file says must be understood as this rule."},
		{"Answer", "Kinds of bubbles of the answer."},
	},
	"logs": {
		{"Time", "When the line was written."},
		{"Level", "INFO = normal activity; WARN = something unusual that was handled; ERROR = something failed and may need attention."},
		{"Message", "Short event name. Open the JSON to see all its fields."},
		{"Request id", "Id of the HTTP request that wrote the line (also sent in the X-Request-Id header); empty for background jobs. Click it to see that request only."},
		{"JSON", "Opens the complete structured line above the table."},
	},
}

func columns(table string) []column { return tableColumns[table] }

// jobHelp describes a background job by the name it registers in jobstatus.
func jobHelp(name string) string {
	switch name {
	case "catalog sync":
		return "Refreshes the Pokémon list from PokeAPI: at startup when due, then every 24 h; retries 5 min after a failure."
	case "detail warmup":
		return "Fetches Pokémon details that are still missing, after each sync or at startup. Single failures only appear in the log."
	case "image cache":
		return "Downloads pending artwork and makes thumbnails; checks again every minute, or 5 min after failures."
	case "reward images":
		return "Downloads card images of rewards that are missing on disk (after a restore), at startup and every 10 min."
	case "quiz silhouettes":
		return "Draws quiz silhouettes whose file is missing (e.g. after a restore): at startup, then every 10 minutes. An error usually means the artwork is not downloaded again yet."
	case "daily cleanup":
		return "Deletes expired sign-in sessions, installations silent for 90 days, events older than 90 days and chat answers older than 24 h: at startup, then every 24 h."
	}
	if topic, ok := strings.CutPrefix(name, "push "); ok {
		return "Sends a random Pokémon to the topic " + topic + " at every slot. An error means the latest handled slot failed."
	}
	return "Background task."
}
