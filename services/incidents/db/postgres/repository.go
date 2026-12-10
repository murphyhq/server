package postgres

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/database"
	murphypostgres "github.com/murphyhq/server/internal/postgres"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/incidents"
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
		Service:    "incidents",
		Migrations: migrations,
		Tx:         func(tx pgx.Tx) *Tx { return &Tx{queries: New(tx)} },
	})
	if err != nil {
		return nil, err
	}
	return &Repository{Database: db, queries: New(db.Pool())}, nil
}

func (r *Repository) FindOpenIncident(ctx context.Context, serviceID, dedupKey string) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.FindOpenIncident(ctx, FindOpenIncidentParams{ServiceID: serviceID, DedupKey: dedupKey})
	if err != nil {
		return nil, murphypostgres.Error("incident", err)
	}
	return toIncident(row), nil
}

func (r *Repository) GetIncident(ctx context.Context, id string) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetIncident(ctx, id)
	if err != nil {
		return nil, murphypostgres.Error("incident", err)
	}
	return toIncident(row), nil
}

func (r *Repository) ListIncidents(ctx context.Context, filter incidents.Filter, before string, limit int) (_ []*murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListIncidents(ctx, ListIncidentsParams{
		Before:              before,
		Statuses:            texts(filter.Statuses),
		ServiceIds:          filter.ServiceIDs,
		EscalationPolicyIds: filter.PolicyIDs,
		Urgencies:           texts(filter.Urgencies),
		PagedUserIds:        filter.PagedUserIDs,
		AssigneeIds:         filter.AssigneeIDs,
		CreatedAfter:        filter.CreatedAfter,
		CreatedBefore:       filter.CreatedBefore,
		MaxRows:             int32(limit),
	})
	if err != nil {
		return nil, murphypostgres.Error("incident", err)
	}
	items := make([]*murphy.Incident, len(rows))
	for i, row := range rows {
		items[i] = toIncident(row)
	}
	return items, nil
}

func (r *Repository) ListTimeline(ctx context.Context, incidentID string) (_ []*murphy.TimelineEntry, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListTimeline(ctx, incidentID)
	if err != nil {
		return nil, murphypostgres.Error("timeline entry", err)
	}
	entries := make([]*murphy.TimelineEntry, len(rows))
	for i, row := range rows {
		entry := &murphy.TimelineEntry{}
		if err := proto.Unmarshal(row.Details, entry); err != nil {
			return nil, fmt.Errorf("decode timeline entry %s: %w", row.ID, err)
		}
		entries[i] = entry
	}
	return entries, nil
}

func (r *Repository) LatestFiringAt(ctx context.Context, incidentID string) (_ time.Time, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	latest, err := r.queries.LatestFiringAt(ctx, &incidentID)
	if err != nil {
		return time.Time{}, murphypostgres.Error("alert", err)
	}
	return latest, nil
}

func (r *Repository) OpenInstances(ctx context.Context, incidentID string) (_ []string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	instances, err := r.queries.OpenInstances(ctx, &incidentID)
	if err != nil {
		return nil, murphypostgres.Error("alert", err)
	}
	return instances, nil
}

func (r *Repository) PurgeHandledMessages(ctx context.Context, before time.Time) (_ int64, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return r.queries.PurgeHandledMessages(ctx, before)
}

func toIncident(row Incident) *murphy.Incident {
	return &murphy.Incident{
		Id:         row.ID,
		Number:     row.Number,
		ServiceId:  row.ServiceID,
		DedupKey:   row.DedupKey,
		Title:      row.Title,
		Status:     murphy.IncidentStatusFromText(row.Status),
		Urgency:    murphy.UrgencyFromText(row.Urgency),
		Version:    row.Version,
		CreatedAt:  timestamppb.New(row.CreatedAt),
		UpdatedAt:  timestamppb.New(row.UpdatedAt),
		ResolvedAt: database.Timestamp(row.ResolvedAt),

		EscalationPolicyId:      row.EscalationPolicyID,
		EscalationPolicyVersion: row.EscalationPolicyVersion,
		EscalationLevel:         row.EscalationLevel,
		EscalationRound:         row.EscalationRound,
		EscalationExhausted:     row.EscalationExhausted,
		AcknowledgedAt:          database.Timestamp(row.AcknowledgedAt),
	}
}

func (r *Repository) DeleteMessages(ctx context.Context, ids []string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return nil
	}
	return murphypostgres.Error("scheduled message", r.queries.DeleteMessages(ctx, ids))
}

func texts[T interface{ Text() string }](values []T) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = value.Text()
	}
	return out
}

func (r *Repository) PolicyOfIncident(ctx context.Context, id, userID string) (_ string, paged bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.PolicyOfIncident(ctx, PolicyOfIncidentParams{ID: id, UserID: userID})
	if err != nil {
		return "", false, murphypostgres.Error("incident", err)
	}
	return row.EscalationPolicyID, row.Paged, nil
}

func (r *Repository) CountOpenIncidents(ctx context.Context, filter incidents.Filter) (_ []incidents.OpenCount, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.CountOpenIncidents(ctx, CountOpenIncidentsParams{
		ServiceIds:          filter.ServiceIDs,
		EscalationPolicyIds: filter.PolicyIDs,
		Urgencies:           texts(filter.Urgencies),
		PagedUserIds:        filter.PagedUserIDs,
		AssigneeIds:         filter.AssigneeIDs,
		CreatedAfter:        filter.CreatedAfter,
		CreatedBefore:       filter.CreatedBefore,
	})
	if err != nil {
		return nil, murphypostgres.Error("incident", err)
	}
	counts := make([]incidents.OpenCount, len(rows))
	for i, row := range rows {
		counts[i] = incidents.OpenCount{ServiceID: row.ServiceID, Status: murphy.IncidentStatusFromText(row.Status), Total: row.Total}
	}
	return counts, nil
}

func (r *Repository) AssigneesOf(ctx context.Context, incidentIDs []string) (_ map[string][]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.AssigneesOf(ctx, incidentIDs)
	if err != nil {
		return nil, murphypostgres.Error("assignee", err)
	}
	assignees := map[string][]string{}
	for _, row := range rows {
		assignees[row.IncidentID] = append(assignees[row.IncidentID], row.UserID)
	}
	return assignees, nil
}

func (r *Repository) CreateRole(ctx context.Context, role *murphy.IncidentRole) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("incident role", r.queries.CreateIncidentRole(ctx, CreateIncidentRoleParams{
		ID: role.GetId(), Name: role.GetName(), Description: role.GetDescription(), CreatedAt: role.GetCreatedAt().AsTime(), UpdatedAt: role.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetRole(ctx context.Context, id string) (_ *murphy.IncidentRole, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetIncidentRole(ctx, id)
	if err != nil {
		return nil, murphypostgres.Error("incident role", err)
	}
	return toRole(row), nil
}

func (r *Repository) ListRoles(ctx context.Context, before string, limit int) (_ []*murphy.IncidentRole, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListIncidentRoles(ctx, ListIncidentRolesParams{Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, murphypostgres.Error("incident role", err)
	}
	roles := make([]*murphy.IncidentRole, len(rows))
	for i, row := range rows {
		roles[i] = toRole(row)
	}
	return roles, nil
}

func (r *Repository) UpdateRole(ctx context.Context, role *murphy.IncidentRole) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UpdateIncidentRole(ctx, UpdateIncidentRoleParams{
		ID: role.GetId(), Name: role.GetName(), Description: role.GetDescription(), UpdatedAt: role.GetUpdatedAt().AsTime(),
	})
	return murphypostgres.Changed("incident role", rows, err)
}

func (r *Repository) DeleteRole(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteIncidentRole(ctx, id)
	return murphypostgres.Changed("incident role", rows, err)
}

func toRole(row IncidentRole) *murphy.IncidentRole {
	return &murphy.IncidentRole{
		Id: row.ID, Name: row.Name, Description: row.Description, CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func (r *Repository) RoleHoldersOf(ctx context.Context, incidentID string) (_ []*murphy.IncidentRoleHolder, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.RoleHoldersOf(ctx, incidentID)
	if err != nil {
		return nil, murphypostgres.Error("role holder", err)
	}
	holders := make([]*murphy.IncidentRoleHolder, len(rows))
	for i, row := range rows {
		holders[i] = &murphy.IncidentRoleHolder{RoleId: row.RoleID, RoleName: row.RoleName, UserId: row.UserID}
	}
	return holders, nil
}

func (r *Repository) RoleOnIncident(ctx context.Context, incidentID, roleID, userID string) (_ *murphy.IncidentRole, holder string, paged bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	var user *string
	if userID != "" {
		user = &userID
	}
	row, err := r.queries.RoleOnIncident(ctx, RoleOnIncidentParams{IncidentID: incidentID, RoleID: roleID, UserID: user})
	if err != nil {
		return nil, "", false, murphypostgres.Error("incident role", err)
	}
	role := toRole(IncidentRole{ID: row.ID, Name: row.Name, Description: row.Description, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt})
	return role, row.HolderID, row.Paged, nil
}
