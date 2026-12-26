package menu

import "net/url"

// MoneyTab is the link to one Money page.
type MoneyTab struct {
	Label, URL string
	Active     bool
}

// MoneyTabs links one account across the pages that are about its money. The
// URL carries the user id, never an email.
func MoneyTabs(active, userID string) []MoneyTab {
	q := "?" + url.Values{"user": {userID}}.Encode()
	tab := func(key, path string) MoneyTab {
		return MoneyTab{Label: Title(key), URL: path + q, Active: key == active}
	}
	return []MoneyTab{tab("credit", PathCredit), tab("transactions", PathTransactions), tab("subscriptions", PathSubscriptions)}
}
