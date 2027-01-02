package email

import (
	"fmt"

	"github.com/vetchium/src/typespec/common"
)

// moderationNames are the words of a moderation notice in one locale.
type moderationNames struct {
	items   map[common.ModerationTargetType]string
	actions map[string]string
	reasons map[common.ModerationReasonCode]string
}

// Every locale of either portal has its names here and nowhere else.
var moderationWords = map[string]moderationNames{
	"en-US": {
		items: map[common.ModerationTargetType]string{
			common.ModerationTargetPost:    "Your post",
			common.ModerationTargetReply:   "Your reply",
			common.ModerationTargetArticle: "Your Article",
			common.ModerationTargetOpening: "Your Opening",
			common.ModerationTargetHubUser: "Your account",
			common.ModerationTargetOrg:     "Your Org",
		},
		actions: map[string]string{
			"hide":      "Hidden",
			"restore":   "Restored",
			"delete":    "Deleted",
			"suspend":   "Suspended",
			"reinstate": "Reinstated",
		},
		reasons: map[common.ModerationReasonCode]string{
			common.ReasonSpam:                 "Spam",
			common.ReasonScamOrFraud:          "Scam or fraud",
			common.ReasonFalseInformation:     "False information",
			common.ReasonImpersonation:        "Impersonation",
			common.ReasonHarassmentOrHate:     "Harassment or hate",
			common.ReasonViolenceOrThreats:    "Violence or threats",
			common.ReasonSexualContent:        "Sexual content",
			common.ReasonDiscrimination:       "Discrimination",
			common.ReasonPrivateData:          "Private data of another person",
			common.ReasonPoliticalContent:     "Political content",
			common.ReasonOffTopic:             "Off-topic for a professional network",
			common.ReasonRepeatedViolations:   "Repeated violations",
			common.ReasonIllegalContent:       "Illegal content",
			common.ReasonAuthorityOrder:       "Order of a court or an authority",
			common.ReasonCopyrightOrTrademark: "Copyright or trademark",
			common.ReasonOther:                "Other",
		},
	},
	"de-DE": {
		items: map[common.ModerationTargetType]string{
			common.ModerationTargetPost:    "Ihr Beitrag",
			common.ModerationTargetReply:   "Ihre Antwort",
			common.ModerationTargetArticle: "Ihr Artikel",
			common.ModerationTargetOpening: "Ihre Stellenanzeige",
			common.ModerationTargetHubUser: "Ihr Konto",
			common.ModerationTargetOrg:     "Ihre Organisation",
		},
		actions: map[string]string{
			"hide":      "Ausgeblendet",
			"restore":   "Wiederhergestellt",
			"delete":    "Gelöscht",
			"suspend":   "Gesperrt",
			"reinstate": "Entsperrt",
		},
		reasons: map[common.ModerationReasonCode]string{
			common.ReasonSpam:                 "Spam",
			common.ReasonScamOrFraud:          "Betrug oder Täuschung",
			common.ReasonFalseInformation:     "Falsche Informationen",
			common.ReasonImpersonation:        "Identitätsmissbrauch",
			common.ReasonHarassmentOrHate:     "Belästigung oder Hass",
			common.ReasonViolenceOrThreats:    "Gewalt oder Drohungen",
			common.ReasonSexualContent:        "Sexuelle Inhalte",
			common.ReasonDiscrimination:       "Diskriminierung",
			common.ReasonPrivateData:          "Private Daten einer anderen Person",
			common.ReasonPoliticalContent:     "Politische Inhalte",
			common.ReasonOffTopic:             "Passt nicht in ein berufliches Netzwerk",
			common.ReasonRepeatedViolations:   "Wiederholte Verstöße",
			common.ReasonIllegalContent:       "Rechtswidrige Inhalte",
			common.ReasonAuthorityOrder:       "Anordnung eines Gerichts oder einer Behörde",
			common.ReasonCopyrightOrTrademark: "Urheber- oder Markenrecht",
			common.ReasonOther:                "Sonstiges",
		},
	},
	"ta": {
		items: map[common.ModerationTargetType]string{
			common.ModerationTargetPost:    "உங்கள் பதிவு",
			common.ModerationTargetReply:   "உங்கள் பதில்",
			common.ModerationTargetArticle: "உங்கள் கட்டுரை",
			common.ModerationTargetOpening: "உங்கள் வேலை வாய்ப்பு",
			common.ModerationTargetHubUser: "உங்கள் கணக்கு",
			common.ModerationTargetOrg:     "உங்கள் நிறுவனம்",
		},
		actions: map[string]string{
			"hide":      "மறைக்கப்பட்டது",
			"restore":   "மீட்டமைக்கப்பட்டது",
			"delete":    "நீக்கப்பட்டது",
			"suspend":   "இடைநிறுத்தப்பட்டது",
			"reinstate": "மீண்டும் செயல்படுத்தப்பட்டது",
		},
		reasons: map[common.ModerationReasonCode]string{
			common.ReasonSpam:                 "தேவையற்ற செய்திகள்",
			common.ReasonScamOrFraud:          "மோசடி அல்லது ஏமாற்று",
			common.ReasonFalseInformation:     "தவறான தகவல்",
			common.ReasonImpersonation:        "ஆள்மாறாட்டம்",
			common.ReasonHarassmentOrHate:     "துன்புறுத்தல் அல்லது வெறுப்பு",
			common.ReasonViolenceOrThreats:    "வன்முறை அல்லது மிரட்டல்",
			common.ReasonSexualContent:        "பாலியல் உள்ளடக்கம்",
			common.ReasonDiscrimination:       "பாகுபாடு",
			common.ReasonPrivateData:          "மற்றொருவரின் தனிப்பட்ட தரவு",
			common.ReasonPoliticalContent:     "அரசியல் உள்ளடக்கம்",
			common.ReasonOffTopic:             "தொழில்முறை வலையமைப்புக்குப் பொருந்தாதது",
			common.ReasonRepeatedViolations:   "தொடர் மீறல்கள்",
			common.ReasonIllegalContent:       "சட்டவிரோத உள்ளடக்கம்",
			common.ReasonAuthorityOrder:       "நீதிமன்றம் அல்லது அதிகார அமைப்பின் உத்தரவு",
			common.ReasonCopyrightOrTrademark: "பதிப்புரிமை அல்லது வர்த்தகக் குறி",
			common.ReasonOther:                "மற்றவை",
		},
	},
}

// nameModeration gives a moderation notice its words in locale. A code this
// version has no name for shows alone (MOD-RSN-004).
func nameModeration(locale string, data *TemplateData) error {
	words, ok := moderationWords[locale]
	if !ok {
		return fmt.Errorf("no %s words for a moderation notice", locale)
	}
	item, ok := words.items[data.ModerationItem]
	if !ok {
		return fmt.Errorf("no %s name for a %q", locale, data.ModerationItem)
	}
	action, ok := words.actions[data.ModerationAction]
	if !ok {
		return fmt.Errorf(
			"no %s name for the action %q", locale, data.ModerationAction)
	}
	data.ItemName, data.ActionName = item, action
	data.ReasonName = words.reasons[data.ReasonCode]
	return nil
}
