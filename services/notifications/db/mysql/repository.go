package mysql

import (
	"context"
	"embed"
	"time"

	"github.com/murphyhq/server"
	murphymysql "github.com/murphyhq/server/internal/mysql"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/notifications"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Repository struct {
	*murphymysql.Database[*Tx]
	queries *Queries
}

func Open(ctx context.Context, url string) (*Repository, error) {
	db, err := murphymysql.OpenDatabase(ctx, murphymysql.DatabaseConfig[*Tx]{
		URL:        url,
		Service:    "notifications",
		Migrations: migrations,
		Tx:         func(tx murphymysql.DBTX) *Tx { return &Tx{tx: tx, queries: New(tx)} },
	})
	if err != nil {
		return nil, err
	}
	return &Repository{Database: db, queries: New(db.DB())}, nil
}

func (r *Repository) RecipientsOf(ctx context.Context, incidentID string) (_ []string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	users, err := r.queries.RecipientsOf(ctx, incidentID)
	if err != nil {
		return nil, murphymysql.Error("page recipient", err)
	}
	return users, nil
}

func (r *Repository) DeleteMessages(ctx context.Context, ids []string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return nil
	}
	return murphymysql.Error("scheduled message", r.queries.DeleteMessages(ctx, ids))
}

func (r *Repository) PurgeHandledMessages(ctx context.Context, before time.Time) (_ int64, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	purged, err := r.queries.PurgeHandledMessages(ctx, before.UTC())
	if err != nil {
		return 0, murphymysql.Error("message", err)
	}
	return purged, nil
}

func (r *Repository) GetTestPage(ctx context.Context, id, userID string) (_ *notifications.TestPage, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListTestNotifications(ctx, ListTestNotificationsParams{TestID: id, UserID: userID})
	if err != nil {
		return nil, murphymysql.Error("test page", err)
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

	if err := r.queries.StartShiftCheck(ctx, StartShiftCheckParams{At: now}); err != nil {
		return time.Time{}, murphymysql.Error("shift check", err)
	}
	checked, err := r.queries.GetShiftCheck(ctx)
	if err != nil {
		return time.Time{}, murphymysql.Error("shift check", err)
	}
	return checked.UTC(), nil
}
