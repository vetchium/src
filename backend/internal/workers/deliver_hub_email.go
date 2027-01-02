package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/countryshards"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/shardkeys"
)

const maxHubEmailBatchSize = 100

type hubEmailQueries interface {
	ListDueHubEmailShards(context.Context) ([]int32, error)
	ClaimHubEmail(context.Context, sqlc.ClaimHubEmailParams) (
		sqlc.ClaimHubEmailRow, error,
	)
	MarkHubEmailFailed(context.Context, sqlc.MarkHubEmailFailedParams) (
		bool, error,
	)
	MarkHubEmailSent(context.Context, sqlc.MarkHubEmailSentParams) (
		bool, error,
	)
	ScheduleHubEmailRetry(
		context.Context, sqlc.ScheduleHubEmailRetryParams,
	) (bool, error)
}

type HubEmailDelivery struct {
	TenantID    string
	Renderer    *email.Renderer
	Sender      email.Sender
	Keys        shardkeys.Source
	LeaseTTL    time.Duration
	MaxAttempts int
	Now         func() time.Time
	// PublicBaseURL is the Hub portal's origin, which application notices
	// link to.
	PublicBaseURL string
	// Location is this tenant's name in links, and Shards gives the data
	// country of a number.
	Location string
	Shards   CountryShards
}

// CountryShards is the stored country_shards table.
type CountryShards interface {
	Info(countryshards.ID) (directoryspec.CountryShard, bool)
}

func (d *HubEmailDelivery) dataCountry(number int32) (common.CountryCode, error) {
	return dataCountry(d.Shards, number)
}

func dataCountry(
	shards CountryShards, number int32,
) (common.CountryCode, error) {
	shard, known := shards.Info(countryshards.ID(number))
	if !known {
		return "", fmt.Errorf("unknown country_shard %d", number)
	}
	return shard.DataCountry, nil
}

type hubEmailPayload struct {
	DisplayName     string    `json:"display_name"`
	VerificationURL string    `json:"verification_url"`
	ResetURL        string    `json:"reset_url"`
	ExpiresAt       time.Time `json:"expires_at"`
	Code            string    `json:"code"`
	// LeadDays carries the subscription-ending warning's lead time (7 or 1).
	// Unused by every other kind.
	LeadDays int `json:"lead_days"`
	// DataCountry, Location, and SignInURL carry the account that a
	// signup-already-registered notice is about; unused by every other kind.
	DataCountry common.CountryCode `json:"data_country"`
	Location    string             `json:"location"`
	SignInURL   string             `json:"sign_in_url"`
	// OrgName, OpeningTitle, OpeningDeleted, and ApplicationURL carry an
	// application notice's subject and link; unused by every other kind.
	OrgName        string `json:"org_name"`
	OpeningTitle   string `json:"opening_title"`
	OpeningDeleted bool   `json:"opening_deleted,omitempty"`
	ApplicationURL string `json:"application_url"`
	// AgencyName and MessagesURL carry an agency message or chat request
	// notice's agency and link; unused by every other kind.
	AgencyName  string `json:"agency_name,omitempty"`
	MessagesURL string `json:"messages_url,omitempty"`
	// A moderation decision's notice: the kind of item, the action, the code,
	// and the text for the author. ModerationURL links to stored content, and
	// PublishedAt names content that has no page any more.
	ModerationItem   string    `json:"moderation_item,omitempty"`
	ModerationAction string    `json:"moderation_action,omitempty"`
	ReasonCode       string    `json:"reason_code,omitempty"`
	AuthorText       string    `json:"author_text,omitempty"`
	ModerationURL    string    `json:"moderation_url,omitempty"`
	PublishedAt      time.Time `json:"published_at,omitzero"`
}

func (w *Worker) deliverHubEmail(ctx context.Context) error {
	numbers, err := w.hubEmailQueries.ListDueHubEmailShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with due Hub email: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxHubEmailBatchSize,
		func(number int32) (bool, error) {
			return w.deliverNextHubEmail(ctx, number)
		})
}

func (w *Worker) deliverNextHubEmail(
	ctx context.Context, number int32,
) (bool, error) {
	delivery := w.hubEmailDelivery
	leaseToken, err := dbvalue.NewUUID()
	if err != nil {
		return false, err
	}
	now := delivery.currentTime()
	var row sqlc.ClaimHubEmailRow
	err = w.hubEmailWrite(ctx, number, func(q hubEmailQueries) (err error) {
		row, err = q.ClaimHubEmail(ctx, sqlc.ClaimHubEmailParams{
			CountryShardID: number,
			LeaseToken:     leaseToken,
			LeasedUntil:    dbvalue.Timestamp(now.Add(delivery.LeaseTTL)),
			TenantID:       delivery.TenantID,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim Hub email: %w", err)
	}

	if err := w.sendClaimedHubEmail(ctx, row); err != nil {
		w.log.Warn(
			"Hub email delivery attempt failed",
			"event", "hub_email_delivery_failed",
			"outboxID", dbvalue.FormatUUID(row.HubEmailOutboxID),
			"attempt", row.AttemptCount,
			"error", err,
		)
		if markErr := w.recordHubEmailFailure(
			ctx, number, row, leaseToken, now,
		); markErr != nil {
			return true, errors.Join(err, markErr)
		}
		return true, nil
	}
	var marked bool
	err = w.hubEmailWrite(ctx, number, func(q hubEmailQueries) (err error) {
		marked, err = q.MarkHubEmailSent(ctx, sqlc.MarkHubEmailSentParams{
			HubEmailOutboxID: row.HubEmailOutboxID,
			LeaseToken:       leaseToken,
			TenantID:         delivery.TenantID,
		})
		return err
	})
	if err != nil {
		return true, fmt.Errorf("mark Hub email sent: %w", err)
	}
	if !marked {
		return true, fmt.Errorf("hub email lease was lost after delivery")
	}
	return true, nil
}

func (w *Worker) sendClaimedHubEmail(
	ctx context.Context, row sqlc.ClaimHubEmailRow,
) error {
	delivery := w.hubEmailDelivery
	key, err := delivery.Keys.StoredSubkey(ctx, row.CountryShardID, "outbox")
	if err != nil {
		return err
	}
	plaintext, err := credentials.Decrypt(key, row.PayloadCiphertext)
	if err != nil {
		return fmt.Errorf("decrypt email payload: %w", err)
	}
	var payload hubEmailPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return fmt.Errorf("decode email payload: %w", err)
	}
	kind, actionURL, err := hubEmailKind(row.Kind, payload)
	if err != nil {
		return err
	}
	message, err := delivery.Renderer.Render(
		kind,
		row.PreferredLanguage,
		email.TemplateData{
			DisplayName:    payload.DisplayName,
			ActionURL:      actionURL,
			ExpiresAt:      payload.ExpiresAt,
			Code:           payload.Code,
			LeadDays:       payload.LeadDays,
			DataCountry:    payload.DataCountry,
			Location:       payload.Location,
			OrgName:        payload.OrgName,
			OpeningTitle:   payload.OpeningTitle,
			OpeningDeleted: payload.OpeningDeleted,
			AgencyName:     payload.AgencyName,
			ModerationItem: common.ModerationTargetType(
				payload.ModerationItem),
			ModerationAction: payload.ModerationAction,
			ReasonCode: common.ModerationReasonCode(
				payload.ReasonCode),
			AuthorText:  payload.AuthorText,
			PublishedAt: payload.PublishedAt,
		},
	)
	if err != nil {
		return err
	}
	message.To = row.RecipientEmailAddress
	message.MessageID = "hub-" + dbvalue.FormatUUID(row.HubEmailOutboxID) +
		"@" + delivery.TenantID + ".vetchium"
	return delivery.Sender.Send(ctx, message)
}

func (w *Worker) recordHubEmailFailure(
	ctx context.Context,
	number int32,
	row sqlc.ClaimHubEmailRow,
	leaseToken pgtype.UUID,
	now time.Time,
) error {
	delivery := w.hubEmailDelivery
	if int(row.AttemptCount) >= delivery.MaxAttempts {
		var marked bool
		err := w.hubEmailWrite(ctx, number, func(q hubEmailQueries) (err error) {
			marked, err = q.MarkHubEmailFailed(ctx,
				sqlc.MarkHubEmailFailedParams{
					HubEmailOutboxID: row.HubEmailOutboxID,
					LeaseToken:       leaseToken,
					TenantID:         delivery.TenantID,
				})
			return err
		})
		if err != nil {
			return fmt.Errorf("mark Hub email failed: %w", err)
		}
		if !marked {
			return fmt.Errorf("hub email lease was lost after failure")
		}
		return nil
	}
	retryDelay := time.Minute << min(row.AttemptCount-1, 10)
	var marked bool
	err := w.hubEmailWrite(ctx, number, func(q hubEmailQueries) (err error) {
		marked, err = q.ScheduleHubEmailRetry(ctx,
			sqlc.ScheduleHubEmailRetryParams{
				NextAttemptAt:    dbvalue.Timestamp(now.Add(retryDelay)),
				HubEmailOutboxID: row.HubEmailOutboxID,
				LeaseToken:       leaseToken,
				TenantID:         delivery.TenantID,
			})
		return err
	})
	if err != nil {
		return fmt.Errorf("schedule Hub email retry: %w", err)
	}
	if !marked {
		return fmt.Errorf("hub email lease was lost while scheduling retry")
	}
	return nil
}

func hubEmailKind(
	kind string, payload hubEmailPayload,
) (email.Kind, string, error) {
	switch email.Kind(kind) {
	case email.Signup:
		if payload.VerificationURL == "" {
			return "", "", fmt.Errorf("signup email has no verification URL")
		}
		return email.Signup, payload.VerificationURL, nil
	case email.SignupAlreadyRegistered:
		if payload.SignInURL == "" || payload.DataCountry == "" ||
			payload.Location == "" {
			return "", "", fmt.Errorf(
				"signup-already-registered email is missing its account",
			)
		}
		return email.SignupAlreadyRegistered, payload.SignInURL, nil
	case email.PasswordReset:
		if payload.ResetURL == "" {
			return "", "", fmt.Errorf("password reset email has no reset URL")
		}
		return email.PasswordReset, payload.ResetURL, nil
	case email.ProfessionalEmailVerification:
		if !verificationCodePattern.MatchString(payload.Code) {
			return "", "", fmt.Errorf("professional email code is malformed")
		}
		return email.ProfessionalEmailVerification, "", nil
	case email.EmailChangeVerification:
		if !verificationCodePattern.MatchString(payload.Code) {
			return "", "", fmt.Errorf("email change code is malformed")
		}
		return email.EmailChangeVerification, "", nil
	case email.EmailChanged:
		return email.EmailChanged, "", nil
	case email.SubscriptionEnding:
		if payload.LeadDays != 7 && payload.LeadDays != 1 {
			return "", "", fmt.Errorf("subscription ending lead is invalid")
		}
		return email.SubscriptionEnding, "", nil
	case email.AgencyMessageReceived, email.AgencyChatRequestReceived,
		email.AgencyChatRequestAccepted:
		if payload.MessagesURL == "" || payload.AgencyName == "" {
			return "", "", fmt.Errorf("%s email is missing its agency or link", kind)
		}
		return email.Kind(kind), payload.MessagesURL, nil
	case email.ApplicationStatusChanged, email.ApplicationInterviewScheduled,
		email.ApplicationInterviewChanged, email.ApplicationInterviewCancelled,
		email.ApplicationConsentRequested, email.ApplicationOfferExtended,
		email.ApplicationOfferWithdrawn, email.ApplicationOfferExpiring,
		email.ApplicationOfferExpired:
		if payload.ApplicationURL == "" || payload.OrgName == "" ||
			payload.OpeningTitle == "" {
			return "", "", fmt.Errorf("%s email is missing its application", kind)
		}
		return email.Kind(kind), payload.ApplicationURL, nil
	case email.ModerationDecision:
		if payload.ModerationItem == "" || payload.ModerationAction == "" {
			return "", "", fmt.Errorf("%s email is missing its decision", kind)
		}
		return email.ModerationDecision, payload.ModerationURL, nil
	default:
		return "", "", fmt.Errorf("unsupported email kind %q", kind)
	}
}

var verificationCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

func (d *HubEmailDelivery) currentTime() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}
