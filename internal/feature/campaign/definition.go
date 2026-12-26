package campaign

// Một chiến dịch gồm gì và luật kiểm khi lưu. Bước (step) dùng chung từ vựng với Journeys và Segments.

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
)

// Bounds of a definition.
const (
	MaxName        = 80
	MaxWait        = 30 * 24 * time.Hour
	MaxExpiry      = 30 * 24 * time.Hour
	DefaultExpiry  = 24 * time.Hour
	maxImageURL    = 500
	testWaitFactor = 60 // test accounts: 30 minutes become 30 seconds
)

// Fields of a ValidationError (also the names of the admin form).
const (
	FieldName     = "name"
	FieldKind     = "kind"
	FieldSegment  = "segment"
	FieldSendAt   = "send_at"
	FieldTrigger  = "trigger"
	FieldWait     = "wait"
	FieldGoal     = "goal"
	FieldCategory = "category"
	FieldTemplate = "template"
	FieldLink     = "link"
	FieldImage    = "image_url"
	FieldExpiry   = "expiry"
	FieldChannel  = "channel"
)

// Definition is what a person chooses for a campaign.
type Definition struct {
	Name      string
	Kind      string
	SegmentID int64     // 0 = everyone (behaviour only)
	SendAt    time.Time // once; zero = when started
	Trigger   string    // behaviour: journey step
	Wait      time.Duration
	Goal      string // journey step, "" = none
	Category  string
	Template  string
	Content   Content
	Link      string
	ImageURL  string
	Expiry    time.Duration
	InApp     bool // at least one of the two channels
	Push      bool
}

// ValidationError holds one message per rejected field.
type ValidationError map[string]string

func (e ValidationError) Error() string {
	parts := make([]string, 0, len(e))
	for f, m := range e {
		parts = append(parts, f+": "+m)
	}
	slices.Sort(parts)
	return "invalid campaign: " + strings.Join(parts, "; ")
}

// Steps are the journey steps a trigger or goal can be. A campaign's own
// messages can not trigger one.
func Steps() []string {
	return slices.DeleteFunc(journey.Steps(), func(s string) bool {
		return s == events.InAppShown || s == events.InAppClicked || s == events.InAppDismissed
	})
}

// links are the fixed deeplinks of api.md §22.
var links = []string{"home", "explore", "quiz", "chat", "rewards", "rewards/cart", "collection", "store", "store/subscription", "me", "me/credit", "favourite"}

// Links lists the fixed deeplinks; "pokemon/{id}" is allowed too.
func Links() []string { return slices.Clone(links) }

var pokemonLink = regexp.MustCompile(`^pokemon/[1-9][0-9]{0,5}$`)

func validLink(l string) bool {
	return l == "" || slices.Contains(links, l) || pokemonLink.MatchString(l)
}

func validImageURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= maxImageURL && !strings.ContainsAny(raw, " \t\r\n\"<>\\") &&
		u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

// normalize drops what the kind does not use, so it is neither checked nor stored.
func (d Definition) normalize() Definition {
	d.Name = strings.TrimSpace(d.Name)
	d.Link, d.ImageURL = strings.TrimSpace(d.Link), strings.TrimSpace(d.ImageURL)
	d.Content = d.Content.trimmed()
	switch d.Kind {
	case KindOnce:
		d.Trigger, d.Wait = "", 0
	case KindBehaviour:
		d.SendAt = time.Time{}
	}
	d.Wait = d.Wait.Truncate(time.Second)
	return d
}

// Validate checks a definition; nil or a ValidationError.
func (d Definition) Validate() error {
	e := ValidationError{}
	if n := utf8.RuneCountInString(d.Name); n < 1 || n > MaxName {
		e[FieldName] = "give a name of 1 to " + strconv.Itoa(MaxName) + " characters"
	}
	switch d.Kind {
	case KindOnce:
		if d.SegmentID <= 0 {
			e[FieldSegment] = "choose the segment to send to"
		}
	case KindBehaviour:
		if d.SegmentID < 0 {
			e[FieldSegment] = "unknown segment"
		}
		if !slices.Contains(Steps(), d.Trigger) {
			e[FieldTrigger] = "choose the event that starts the wait"
		}
		if d.Wait < 0 || d.Wait > MaxWait {
			e[FieldWait] = "from 0 minutes to 30 days"
		}
	default:
		e[FieldKind] = "choose one-off or behaviour"
	}
	if d.Goal != "" && !slices.Contains(Steps(), d.Goal) {
		e[FieldGoal] = "unknown event"
	} else if d.Goal != "" && d.Goal == d.Trigger {
		e[FieldGoal] = "can not be the same event as the trigger"
	}
	if d.Category != CategoryPromotion && d.Category != CategoryService {
		e[FieldCategory] = "choose promotion or service"
	}
	if d.Template != TemplatePopup && d.Template != TemplateBanner {
		e[FieldTemplate] = "choose popup or banner"
	}
	if !validLink(d.Link) {
		e[FieldLink] = "choose a deeplink of the list, or pokemon/{number}"
	}
	if !validImageURL(d.ImageURL) {
		e[FieldImage] = "must be an https:// address without spaces, up to " + strconv.Itoa(maxImageURL) + " characters"
	}
	if d.Expiry < time.Hour || d.Expiry > MaxExpiry {
		e[FieldExpiry] = "from 1 to 720 hours"
	}
	if !d.InApp && !d.Push {
		e[FieldChannel] = "choose in-app, push or both"
	}
	d.Content.validate(e, d.InApp)
	if len(e) > 0 {
		return e
	}
	return nil
}
