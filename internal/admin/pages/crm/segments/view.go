package segments

// Dữ liệu hiển thị trên trang.

import (
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
)

type segmentRow struct {
	Name, Words, By, EditURL, CopyURL string
	ID                                int64
	Broken                            bool
	Updated                           time.Time
}

type segmentForm struct {
	ID, Revision int64
	Name         string
	NameError    string
	Message      string // why a button did nothing, or why nothing was saved
	Root         *segNode
	CopyURL      string
}

type sampleRow struct {
	Name, Email, URL string
	Demo, Push       bool
}

type segmentCount struct {
	segment.Counts
	Words  string
	Sample []sampleRow
	Error  string
}

type segmentHistoryRow struct {
	At                time.Time
	Who, What         string
	Name, Old, New    string
	URL               string          // "" for a deleted segment
	Changes           []widget.Change // of the conditions, when a save changed them
	OldName, Renaming string
}

type segmentsData struct {
	CSRF, Notice string
	PushMeaning  string
	Rows         []segmentRow
	Form         *segmentForm
	Count        *segmentCount
	Confirm      *form.Confirm
	Back         []form.Field // the form to return to from a confirmation
	Unreadable   *segmentRow
	Revision, ID int64
	History      []segmentHistoryRow
	MaxEventDays int
}

var segmentNotices = map[string]string{
	"saved":     "Saved.",
	"deleted":   "Deleted.",
	"duplicate": "This form had already been sent, so nothing was done a second time.",
}

func segmentURL(path string, id int64, param string) string {
	return path + "?" + url.Values{param: {strconv.FormatInt(id, 10)}}.Encode()
}

func describeStored(data string) string {
	if data == "" {
		return ""
	}
	d, err := segment.Decode(data)
	if err != nil {
		return "(can not be read)"
	}
	return segment.Describe(d.Root)
}
