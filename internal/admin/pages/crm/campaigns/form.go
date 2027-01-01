package campaigns

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

const (
	sendAtLayout = "2006-01-02T15:04"
	// The two channel checkboxes; their problem is campaign.FieldChannel.
	fieldInApp = "channel_inapp"
	fieldPush  = "channel_push"
)

type campaignOption struct {
	Value, Label string
	Selected     bool
}

// campaignLang is the fields of one language.
type campaignLang struct {
	Lang, Title string
	Optional    bool
	Open        bool
}

type campaignForm struct {
	ID, Revision int64
	Started      bool              // paused: audience and timing are fixed
	V            map[string]string // the posted values, by field name
	E            map[string]string // problems, by field name
	Message      string

	Kinds, Segments, Triggers, Goals, Categories, Templates []campaignOption
	Links, Variables                                        []string
	Languages                                               []campaignLang
}

// formFields are the fields the form posts, besides csrf, id and revision.
var formFields = func() []string {
	out := []string{campaign.FieldName, campaign.FieldKind, campaign.FieldSegment, campaign.FieldSendAt, campaign.FieldTrigger,
		campaign.FieldWait, campaign.FieldGoal, campaign.FieldCategory, campaign.FieldTemplate, campaign.FieldLink,
		campaign.FieldImage, campaign.FieldExpiry, fieldInApp, fieldPush}
	for _, l := range []string{campaign.LangVI, campaign.LangEN} {
		out = append(out, l+"_title", l+"_body", l+"_button")
		for _, v := range campaign.Variables() {
			out = append(out, l+"_fallback_"+v)
		}
	}
	return out
}()

func textValues(v map[string]string, lang string, t campaign.Text) {
	v[lang+"_title"], v[lang+"_body"], v[lang+"_button"] = t.Title, t.Body, t.Button
	for _, name := range campaign.Variables() {
		v[lang+"_fallback_"+name] = t.Fallbacks[name]
	}
}

func textOf(v map[string]string, lang string) campaign.Text {
	t := campaign.Text{Title: v[lang+"_title"], Body: strings.ReplaceAll(v[lang+"_body"], "\r\n", "\n"), Button: v[lang+"_button"], Fallbacks: map[string]string{}}
	for _, name := range campaign.Variables() {
		if f := strings.TrimSpace(v[lang+"_fallback_"+name]); f != "" {
			t.Fallbacks[name] = f
		}
	}
	return t
}

// valuesOf is a stored definition as form values.
func valuesOf(d campaign.Definition) map[string]string {
	v := map[string]string{
		campaign.FieldName: d.Name, campaign.FieldKind: d.Kind, campaign.FieldSegment: strconv.FormatInt(d.SegmentID, 10),
		campaign.FieldTrigger: d.Trigger, campaign.FieldWait: strconv.FormatInt(int64(d.Wait/time.Minute), 10), campaign.FieldGoal: d.Goal,
		campaign.FieldCategory: d.Category, campaign.FieldTemplate: d.Template, campaign.FieldLink: d.Link,
		campaign.FieldImage: d.ImageURL, campaign.FieldExpiry: strconv.FormatInt(int64(d.Expiry/time.Hour), 10),
	}
	if d.InApp {
		v[fieldInApp] = "on"
	}
	if d.Push {
		v[fieldPush] = "on"
	}
	if !d.SendAt.IsZero() {
		v[campaign.FieldSendAt] = d.SendAt.In(journey.Zone).Format(sendAtLayout)
	}
	textValues(v, campaign.LangVI, d.Content.VI)
	textValues(v, campaign.LangEN, d.Content.EN)
	return v
}

// definition reads the form values; problems that only the form can have are
// returned by field.
func definition(v map[string]string) (campaign.Definition, campaign.ValidationError) {
	problems := campaign.ValidationError{}
	number := func(field string, unit time.Duration) time.Duration {
		s := strings.TrimSpace(v[field])
		if s == "" {
			return 0
		}
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil || n < 0 {
			problems[field] = "must be a whole number"
			return 0
		}
		return time.Duration(min(n, 1_000_000)) * unit
	}
	d := campaign.Definition{
		Name: v[campaign.FieldName], Kind: v[campaign.FieldKind], Trigger: v[campaign.FieldTrigger], Goal: v[campaign.FieldGoal],
		Category: v[campaign.FieldCategory], Template: v[campaign.FieldTemplate], Link: strings.TrimSpace(v[campaign.FieldLink]),
		ImageURL: v[campaign.FieldImage], InApp: v[fieldInApp] != "", Push: v[fieldPush] != "",
		Wait: number(campaign.FieldWait, time.Minute), Expiry: number(campaign.FieldExpiry, time.Hour),
		Content: campaign.Content{VI: textOf(v, campaign.LangVI), EN: textOf(v, campaign.LangEN)},
	}
	if d.Expiry == 0 && strings.TrimSpace(v[campaign.FieldExpiry]) == "" {
		d.Expiry = campaign.DefaultExpiry
	}
	id, err := strconv.ParseInt(v[campaign.FieldSegment], 10, 64)
	if err != nil {
		problems[campaign.FieldSegment] = "unknown segment"
	}
	d.SegmentID = id
	if s := v[campaign.FieldSendAt]; s != "" && d.Kind == campaign.KindOnce {
		if d.SendAt, err = time.ParseInLocation(sendAtLayout, s, journey.Zone); err != nil {
			problems[campaign.FieldSendAt] = "must be a date and time"
		}
	}
	if d.Kind == campaign.KindBehaviour {
		d.SendAt = time.Time{}
	}
	return d, problems
}

// check is every problem of the form values.
func check(v map[string]string) (campaign.Definition, map[string]string) {
	d, problems := definition(v)
	var invalid campaign.ValidationError
	if errors.As(d.Validate(), &invalid) {
		for field, m := range invalid {
			if _, ok := problems[field]; !ok {
				problems[field] = m
			}
		}
	}
	return d, problems
}
