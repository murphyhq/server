package postgres

import (
	"context"
	"embed"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/murphyhq/server"
	murphypostgres "github.com/murphyhq/server/internal/postgres"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/notifications"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Repository struct {
	*murphypostgres.Database[*Tx]
	queries *Queries
}

func Open(ctx context.Context, url string) (*Repository, error) {
	db, err := murphypostgres.OpenDatabase(ctx, murphypostgres.DatabaseConfig[*Tx]{
		URL:        url,
		Service:    "notifications",
		Migrations: migrations,
		Tx:         func(tx pgx.Tx) *Tx { return &Tx{queries: New(tx)} },
	})
	if err != nil {
		return nil, err
	}
	return &Repository{Database: db, queries: New(db.Pool())}, nil
}

func (r *Repository) RecipientsOf(ctx context.Context, incidentID string) (_ []string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	users, err := r.queries.RecipientsOf(ctx, incidentID)
	if err != nil {
		return nil, murphypostgres.Error("page recipient", err)
	}
	return users, nil
}

func (r *Repository) DeleteMessages(ctx context.Context, ids []string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("scheduled message", r.queries.DeleteMessages(ctx, ids))
}

func (r *Repository) PurgeHandledMessages(ctx context.Context, before time.Time) (_ int64, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	purged, err := r.queries.PurgeHandledMessages(ctx, before.UTC())
	if err != nil {
		return 0, murphypostgres.Error("message", err)
	}
	return purged, nil
}

func (r *Repository) RecordOutcome(ctx context.Context, messageID string, notification *murphy.Notification, at time.Time) (_ bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	params := RecordOutcomeParams{MessageID: messageID, At: at, ID: notification.GetId(), Status: "failed"}
	if failure := notification.GetFailure(); failure != "" {
		params.Failure = &failure
	}
	if sent := notification.GetSentAt(); sent != nil {
		sentAt := sent.AsTime()
		params.Status, params.SentAt = "sent", &sentAt
	}
	handled, err := r.queries.RecordOutcome(ctx, params)
	if err != nil {
		return false, murphypostgres.Error("notification", err)
	}
	return handled == 1, nil
}

func (r *Repository) RecordPage(ctx context.Context, change *notifications.Change, at time.Time) (_ bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	page := change.Page
	params := RecordPageParams{
		MessageID: change.MessageID, At: at, PageID: page.GetId(), IncidentID: page.GetIncident().GetId(),
		EscalationLevel: page.GetEscalationLevel(), EscalationRound: page.GetEscalationRound(), CreatedAt: page.GetCreatedAt().AsTime(),
	}
	for _, recipient := range page.GetReached() {
		params.RecipientIds = append(params.RecipientIds, murphy.NewID())
		params.RecipientUserIds = append(params.RecipientUserIds, recipient.GetUserId())
		params.RecipientViaTypes = append(params.RecipientViaTypes, recipient.GetVia().GetType().Text())
		params.RecipientViaIds = append(params.RecipientViaIds, recipient.GetVia().GetId())
	}
	for _, notification := range change.Notifications {
		params.NotificationIds = append(params.NotificationIds, notification.GetId())
		params.NotificationUserIds = append(params.NotificationUserIds, notification.GetUserId())
		params.ContactMethodIds = append(params.ContactMethodIds, notification.GetContactMethod().GetId())
		params.Channels = append(params.Channels, notification.GetContactMethod().GetType().Text())
	}
	for _, message := range change.Messages {
		params.MessageIds = append(params.MessageIds, message.ID)
		params.DueAts = append(params.DueAts, message.DueAt.UTC())
		params.Envelopes = append(params.Envelopes, message.Envelope)
		params.WaitingIncidentIds = append(params.WaitingIncidentIds, message.Waiting.GetIncident().GetId())
		params.WaitingNotificationIds = append(params.WaitingNotificationIds, message.Waiting.GetId())
	}
	handled, err := r.queries.RecordPage(ctx, params)
	if err != nil {
		return false, murphypostgres.Error("page", err)
	}
	return handled == 1, nil
}

func (r *Repository) GetTestPage(ctx context.Context, id, userID string) (_ *notifications.TestPage, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListTestNotifications(ctx, ListTestNotificationsParams{TestID: id, UserID: userID})
	if err != nil {
		return nil, murphypostgres.Error("test page", err)
	}
	if len(rows) == 0 {
		return nil, &murphy.NotFoundError{Entity: "test page"}
	}
	page := &notifications.TestPage{ID: id, UserID: userID, CreatedAt: rows[0].CreatedAt}
	for _, row := range rows {
		status := notifications.DeliveryPending
		if row.Status == "sent" || row.Status == "failed" {
			status = notifications.DeliveryStatus(row.Status)
		}
		failure := ""
		if row.Failure != nil {
			failure = *row.Failure
		}
		page.Deliveries = append(page.Deliveries, &notifications.TestDelivery{
			ContactMethodID: row.ContactMethodID, Channel: murphy.ContactMethodTypeFromText(row.Channel), Status: status, Failure: failure,
		})
	}
	return page, nil
}

func (r *Repository) ShiftCheckedUntil(ctx context.Context, now time.Time) (_ time.Time, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := r.queries.StartShiftCheck(ctx, now); err != nil {
		return time.Time{}, murphypostgres.Error("shift check", err)
	}
	checked, err := r.queries.GetShiftCheck(ctx)
	if err != nil {
		return time.Time{}, murphypostgres.Error("shift check", err)
	}
	return checked.UTC(), nil
}
