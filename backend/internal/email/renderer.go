// Package email renders and sends localized transactional email.
package email

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"io/fs"
	"strings"
	texttemplate "text/template"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
)

type Kind string

const (
	Signup                        Kind = "signup"
	SignupAlreadyRegistered       Kind = "signup-already-registered"
	PasswordReset                 Kind = "password-reset"
	ProfessionalEmailVerification Kind = "professional-email-verification"
	SubscriptionEnding            Kind = "subscription-ending"
	EmailChangeVerification       Kind = "email-change-verification"
	EmailChanged                  Kind = "email-changed"
	AgencyMessageReceived         Kind = "agency-message-received"
	// Chat request notices (MKT-REQ-010) name the agency and never the note.
	AgencyChatRequestReceived Kind = "agency-chat-request-received"
	AgencyChatRequestAccepted Kind = "agency-chat-request-accepted"

	// Application notices (HP-GEN-006) name the Org and Opening title and
	// link to the application; they carry no interview, offer, or result
	// content.
	ApplicationStatusChanged      Kind = "application-status-changed"
	ApplicationInterviewScheduled Kind = "application-interview-scheduled"
	ApplicationInterviewChanged   Kind = "application-interview-changed"
	ApplicationInterviewCancelled Kind = "application-interview-cancelled"
	ApplicationConsentRequested   Kind = "application-consent-requested"
	ApplicationOfferExtended      Kind = "application-offer-extended"
	ApplicationOfferWithdrawn     Kind = "application-offer-withdrawn"
	ApplicationOfferExpiring      Kind = "application-offer-expiring"
	ApplicationOfferExpired       Kind = "application-offer-expired"

	// A moderation decision names the kind of item, the action, the code, and
	// the text for the author, and never the item's words (MOD-NTC-002). The
	// outboxes of both portals call it moderation-decision.
	ModerationDecision    Kind = "moderation-decision"
	OrgModerationDecision Kind = "org-moderation-decision"

	OrgSignupDNSInstructions Kind = "org-signup-dns-instructions"
	OrgSignupLink            Kind = "org-signup-link"
	OrgPasswordReset         Kind = "org-password-reset"
	OrgDomainFailing         Kind = "org-domain-failing"
	OrgSuspended             Kind = "org-suspended"
	OrgInvitation            Kind = "org-invitation"
)

var hubKinds = []Kind{
	Signup, SignupAlreadyRegistered, PasswordReset,
	ProfessionalEmailVerification, SubscriptionEnding,
	EmailChangeVerification, EmailChanged,
	AgencyMessageReceived, AgencyChatRequestReceived, AgencyChatRequestAccepted,
	ApplicationStatusChanged, ApplicationInterviewScheduled,
	ApplicationInterviewChanged, ApplicationInterviewCancelled,
	ApplicationConsentRequested, ApplicationOfferExtended,
	ApplicationOfferWithdrawn, ApplicationOfferExpiring,
	ApplicationOfferExpired, ModerationDecision,
}

var orgKinds = []Kind{
	OrgSignupDNSInstructions, OrgSignupLink, OrgPasswordReset,
	OrgDomainFailing, OrgSuspended, OrgInvitation, OrgModerationDecision,
}

//go:embed templates/*/*
var templateFiles embed.FS

type TemplateData struct {
	DisplayName string
	ActionURL   string
	ExpiresAt   time.Time
	Code        string
	// LeadDays is the number of days a subscription-ending warning is ahead
	// of the period end: 7 or 1. Unused by every other kind.
	LeadDays int

	// Org domain verification: the domain and the TXT record that proves it,
	// and when a failing domain will be released.
	Domain       string
	RecordName   string
	RecordValue  string
	ReleaseAfter time.Time

	// OrgName and OpeningTitle name the application an application notice
	// is about. When Vetchium deleted the Opening, Render replaces the title
	// with a translated one (MOD-OPN-007). Unused by every other kind.
	OrgName        string
	OpeningTitle   string
	OpeningDeleted bool

	// DataCountry and Location name the account of a signup-already-registered
	// notice; Render gives the template their names. Unused by every other
	// kind.
	DataCountry  common.CountryCode
	Location     string
	CountryName  string
	LocationName string

	// AgencyName names the agency of an agency message or chat request
	// notice. Unused by every other kind.
	AgencyName string

	// A moderation decision. ModerationAction is the decision's action;
	// ReasonCode and AuthorText are empty for a restore or a reinstatement.
	// Render gives the template ItemName, ActionName, and ReasonName.
	ModerationItem   common.ModerationTargetType
	ModerationAction string
	ReasonCode       common.ModerationReasonCode
	AuthorText       string
	ItemName         string
	ActionName       string
	ReasonName       string
	// A moderation notice names its item by ActionURL, and by these where the
	// item has them: the number of an Opening, and the date of publication of
	// content that has no page any more.
	OpeningNumber int32
	PublishedAt   time.Time
}

type Message struct {
	To        string
	Subject   string
	TextBody  string
	HTMLBody  string
	MessageID string
}

type templateSet struct {
	subject *texttemplate.Template
	text    *texttemplate.Template
	html    *htmltemplate.Template
}

// Renderer renders one portal's kinds in that portal's locales. Each portal
// owns its locale set, so equal sets today are not shared policy.
type Renderer struct {
	templates map[string]map[Kind]templateSet
}

func NewRenderer() (*Renderer, error) {
	locales := []string{}
	for _, locale := range hub.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	return newRenderer(locales, hubKinds)
}

func NewOrgRenderer() (*Renderer, error) {
	locales := []string{}
	for _, locale := range orgs.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	return newRenderer(locales, orgKinds)
}

func newRenderer(locales []string, kinds []Kind) (*Renderer, error) {
	renderer := &Renderer{
		templates: make(map[string]map[Kind]templateSet),
	}
	for _, locale := range locales {
		renderer.templates[locale] = make(map[Kind]templateSet)
		for _, kind := range kinds {
			set, err := parseTemplateSet(templateFiles, locale, kind)
			if err != nil {
				return nil, err
			}
			renderer.templates[locale][kind] = set
		}
	}
	return renderer, nil
}

func (r *Renderer) Render(
	kind Kind, locale string, data TemplateData,
) (Message, error) {
	kinds, ok := r.templates[locale]
	if !ok {
		return Message{}, fmt.Errorf("unsupported email locale %q", locale)
	}
	set, ok := kinds[kind]
	if !ok {
		return Message{}, fmt.Errorf("unsupported email kind %q", kind)
	}
	if kind == SignupAlreadyRegistered {
		country, countryKnown := CountryName(locale, data.DataCountry)
		location, locationKnown := LocationName(locale, data.Location)
		if !countryKnown || !locationKnown {
			return Message{}, fmt.Errorf(
				"no %s name for %s at %q", locale, data.DataCountry, data.Location,
			)
		}
		data.CountryName, data.LocationName = country, location
	}
	if kind == ModerationDecision || kind == OrgModerationDecision {
		if err := nameModeration(locale, &data); err != nil {
			return Message{}, err
		}
	}
	if data.OpeningDeleted {
		title, ok := deletedOpeningTitles[locale]
		if !ok {
			return Message{}, fmt.Errorf(
				"no %s title for a deleted Opening", locale)
		}
		data.OpeningTitle = title
	}
	var subject bytes.Buffer
	if err := set.subject.Execute(&subject, data); err != nil {
		return Message{}, fmt.Errorf("render %s %s subject: %w", locale, kind, err)
	}
	var textBody bytes.Buffer
	if err := set.text.Execute(&textBody, data); err != nil {
		return Message{}, fmt.Errorf("render %s %s text: %w", locale, kind, err)
	}
	var htmlBody bytes.Buffer
	if err := set.html.Execute(&htmlBody, data); err != nil {
		return Message{}, fmt.Errorf("render %s %s HTML: %w", locale, kind, err)
	}
	return Message{
		Subject:  strings.TrimSpace(subject.String()),
		TextBody: strings.TrimSpace(textBody.String()) + "\n",
		HTMLBody: strings.TrimSpace(htmlBody.String()) + "\n",
	}, nil
}

func parseTemplateSet(
	files fs.FS, locale string, kind Kind,
) (templateSet, error) {
	directory := "templates/" + locale + "/" + string(kind)
	subjectSource, err := fs.ReadFile(files, directory+".subject.txt")
	if err != nil {
		return templateSet{}, fmt.Errorf("read %s subject: %w", directory, err)
	}
	subject, err := texttemplate.New("subject").Option("missingkey=error").
		Parse(string(subjectSource))
	if err != nil {
		return templateSet{}, fmt.Errorf("parse %s subject: %w", directory, err)
	}
	textSource, err := fs.ReadFile(files, directory+".body.txt")
	if err != nil {
		return templateSet{}, fmt.Errorf("read %s text: %w", directory, err)
	}
	textBody, err := texttemplate.New("text").Option("missingkey=error").
		Parse(string(textSource))
	if err != nil {
		return templateSet{}, fmt.Errorf("parse %s text: %w", directory, err)
	}
	htmlSource, err := fs.ReadFile(files, directory+".body.html")
	if err != nil {
		return templateSet{}, fmt.Errorf("read %s HTML: %w", directory, err)
	}
	htmlBody, err := htmltemplate.New("html").Option("missingkey=error").
		Parse(string(htmlSource))
	if err != nil {
		return templateSet{}, fmt.Errorf("parse %s HTML: %w", directory, err)
	}
	return templateSet{subject: subject, text: textBody, html: htmlBody}, nil
}

var deletedOpeningTitles = map[string]string{
	"en-US": "Removed Opening",
	"de-DE": "Entfernte Stellenanzeige",
	"ta":    "நீக்கப்பட்ட வேலை வாய்ப்பு",
}

// A location is the slug of a tenant in the country table.
var locationNames = map[string]map[string]string{
	"en-US": {
		"germany": "Germany", "india": "India",
		"singapore": "Singapore", "us-east": "US East",
	},
	"de-DE": {
		"germany": "Deutschland", "india": "Indien",
		"singapore": "Singapur", "us-east": "USA Ost",
	},
	"ta": {
		"germany": "ஜெர்மனி", "india": "இந்தியா",
		"singapore": "சிங்கப்பூர்", "us-east": "அமெரிக்கா கிழக்கு",
	},
}

// LocationName returns the display name of a location in an email's locale.
func LocationName(locale, location string) (string, bool) {
	name, ok := locationNames[locale][location]
	return name, ok
}

// CountryName returns the display name of a country in an email's locale.
func CountryName(locale string, country common.CountryCode) (string, bool) {
	tag, err := language.Parse(locale)
	if err != nil {
		return "", false
	}
	region, err := language.ParseRegion(string(country))
	if err != nil {
		return "", false
	}
	names := display.Regions(tag)
	if names == nil {
		return "", false
	}
	name := names.Name(region)
	return name, name != ""
}
