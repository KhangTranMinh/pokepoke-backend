package push

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"topics": {
			{Name: "Topic", Help: "Firebase Cloud Messaging topic the apps subscribe to (PUSH_TOPICS)."},
			{Name: "Interval", Help: "Time between two slots of this topic."},
			{Name: "Next slot", Help: "When the next message is due. Slots are counted from 00:00 UTC in steps of the interval."},
			{Name: "Newest slot", Help: "Time of the latest slot that has a record in the send history."},
			{Name: "Result", Help: "Outcome of that newest slot: sent, failed or pending."},
		},
		"sends": {
			{Name: "Topic", Help: "FCM topic the message went to."},
			{Name: "Slot", Help: "Scheduled send time. There is at most one send per topic and slot."},
			{Name: "Pokémon", Help: "Randomly picked Pokémon, avoiding the topic's last 50."},
			{Name: "Status", Help: "sent = FCM accepted it (not proof that devices showed it); failed = FCM rejected it or retries ran out, not resent; pending = recorded but no result yet, or the server stopped while sending (not resent)."},
			{Name: "Message id", Help: "Identifier FCM returned for an accepted message."},
			{Name: "Updated", Help: "When this record last changed."},
		},
	}
}
