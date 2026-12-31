package traffic

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"routes": {
			{Name: "Route", Help: "Method and path pattern of the router; {…} stands for any value. “(unmatched)” = unknown paths and requests refused before routing (rate limit, app version too old)."},
			{Name: "Requests", Help: "Requests finished in the last 24 hours."},
			{Name: "4xx", Help: "Answers 400–499: the client sent something wrong or was refused. Some are normal (an expired token, for example)."},
			{Name: "5xx", Help: "Answers 500 and above: the server failed."},
			{Name: "Error %", Help: "5xx as a share of the requests; 4xx are not counted. Flagged above 1%."},
			{Name: "p50", Help: "Half of the requests were at least this fast. Estimated from fixed buckets, so it reads as “at most”."},
			{Name: "p95", Help: "95 of 100 requests were at least this fast; the slow tail. Same bucket estimate."},
			{Name: "Last 60 min", Help: "Requests in the last 60 minutes."},
		},
	}
}
