package db

import (
	"context"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/incidents"
)

type Tx interface {
	MarkHandled(ctx context.Context, messageID string, at time.Time) (first bool, err error)
	CreateIncident(ctx context.Context, incident *murphy.Incident) error
	UpdateIncident(ctx context.Context, incident *murphy.Incident) error
	CreateAlert(ctx context.Context, alert *murphy.Alert, incidentID string) error
	CreateTimelineEntries(ctx context.Context, entries []*murphy.TimelineEntry) error
	CreatePages(ctx context.Context, entries []*murphy.TimelineEntry, at time.Time) error
	DeleteAssignees(ctx context.Context, incidentID string) error
	DeleteAssigneesAmong(ctx context.Context, incidentID string, userIDs []string) error
	CreateAssignees(ctx context.Context, incidentID string, userIDs []string, at time.Time) error
	DeleteRoleHolder(ctx context.Context, incidentID, roleID string) error
	CreateRoleHolder(ctx context.Context, incidentID, roleID, userID string, at time.Time) error
	DeleteTimers(ctx context.Context, incidentID string) error
	CreateScheduledMessages(ctx context.Context, messages []*incidents.ScheduledMessage, at time.Time) error
	LockDueMessages(ctx context.Context, now time.Time, limit int) ([]*incidents.ScheduledMessage, error)
	ClaimMessages(ctx context.Context, ids []string, until time.Time) error
}

type Engine[T Tx] interface {
	FindOpenIncident(ctx context.Context, serviceID, dedupKey string) (*murphy.Incident, error)
	GetIncident(ctx context.Context, id string) (*murphy.Incident, error)
	ListIncidents(ctx context.Context, filter incidents.Filter, before string, limit int) ([]*murphy.Incident, error)
	CountOpenIncidents(ctx context.Context, filter incidents.Filter) ([]incidents.OpenCount, error)
	ListTimeline(ctx context.Context, incidentID string) ([]*murphy.TimelineEntry, error)
	AssigneesOf(ctx context.Context, incidentIDs []string) (map[string][]string, error)
	CreateRole(ctx context.Context, role *murphy.IncidentRole) error
	GetRole(ctx context.Context, id string) (*murphy.IncidentRole, error)
	ListRoles(ctx context.Context, before string, limit int) ([]*murphy.IncidentRole, error)
	UpdateRole(ctx context.Context, role *murphy.IncidentRole) error
	DeleteRole(ctx context.Context, id string) error
	RoleHoldersOf(ctx context.Context, incidentID string) ([]*murphy.IncidentRoleHolder, error)
	RoleOnIncident(ctx context.Context, incidentID, roleID, userID string) (role *murphy.IncidentRole, holder string, paged bool, err error)
	PolicyOfIncident(ctx context.Context, id, userID string) (policyID string, paged bool, err error)
	LatestFiringAt(ctx context.Context, incidentID string) (time.Time, error)
	OpenInstances(ctx context.Context, incidentID string) ([]string, error)
	PurgeHandledMessages(ctx context.Context, before time.Time) (int64, error)
	DeleteMessages(ctx context.Context, ids []string) error
	Transaction(ctx context.Context, work func(tx T) error) error
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Close()
}

type Repository[T Tx] struct {
	Engine[T]
}

var _ incidents.Repository = (*Repository[Tx])(nil)

func (r *Repository[T]) Record(ctx context.Context, change *incidents.Change) (recorded bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := time.Now().UTC()
	decision := change.Decision
	err = r.Transaction(ctx, func(tx T) error {
		if change.MessageID != "" {
			first, err := tx.MarkHandled(ctx, change.MessageID, now)
			if err != nil || !first {
				return err
			}
		}
		if decision.GetIncident() != nil && decision.Created {
			if err := tx.CreateIncident(ctx, decision.Incident); err != nil {
				return err
			}
		}
		if decision.GetIncident() != nil && !decision.Created {
			if err := tx.UpdateIncident(ctx, decision.Incident); err != nil {
				return err
			}
		}
		if change.Alert != nil {
			if err := tx.CreateAlert(ctx, change.Alert, change.IncidentID); err != nil {
				return err
			}
		}
		if decision.GetCancelTimers() {
			if err := tx.DeleteTimers(ctx, change.IncidentID); err != nil {
				return err
			}
		}
		if err := tx.CreateTimelineEntries(ctx, decision.GetTimeline()); err != nil {
			return err
		}
		if err := tx.CreatePages(ctx, decision.GetTimeline(), now); err != nil {
			return err
		}
		if assign := decision.GetAssign(); assign != nil {
			if err := assignIn(ctx, tx, change.IncidentID, assign, now); err != nil {
				return err
			}
		}
		if hold := decision.GetHold(); hold != nil {
			if err := holdIn(ctx, tx, change.IncidentID, hold, now); err != nil {
				return err
			}
		}
		messages, err := scheduledMessages(ctx, decision)
		if err != nil {
			return err
		}
		if err := tx.CreateScheduledMessages(ctx, messages, now); err != nil {
			return err
		}
		recorded = true
		return nil
	})
	return recorded, err
}

func assignIn[T Tx](ctx context.Context, tx T, incidentID string, assign *incidents.Assignment, at time.Time) error {
	users := slices.Compact(slices.Sorted(slices.Values(assign.UserIDs)))
	unassign := func() error { return tx.DeleteAssigneesAmong(ctx, incidentID, users) }
	if assign.Replace {
		unassign = func() error { return tx.DeleteAssignees(ctx, incidentID) }
	}
	if err := unassign(); err != nil {
		return err
	}
	return tx.CreateAssignees(ctx, incidentID, users, at)
}

func holdIn[T Tx](ctx context.Context, tx T, incidentID string, hold *incidents.Holding, at time.Time) error {
	if err := tx.DeleteRoleHolder(ctx, incidentID, hold.RoleID); err != nil {
		return err
	}
	if hold.UserID == "" {
		return nil
	}
	return tx.CreateRoleHolder(ctx, incidentID, hold.RoleID, hold.UserID, at)
}

func scheduledMessages(ctx context.Context, decision *incidents.Decision) ([]*incidents.ScheduledMessage, error) {
	var messages []*incidents.ScheduledMessage
	for _, announcement := range decision.GetAnnounce() {
		event, err := scheduled(ctx, decision.Incident.GetId(), incidents.MessageEvent, decision.Incident.GetUpdatedAt().AsTime(), &murphy.Envelope{
			Event: &murphy.Envelope_Incident{Incident: &murphy.IncidentEvent{Verb: announcement.Verb, Previous: announcement.Previous, Current: proto.CloneOf(decision.Incident)}},
		})
		if err != nil {
			return nil, err
		}
		messages = append(messages, event)
	}
	if timer := decision.GetNextTimer(); timer != nil {
		expired, err := scheduled(ctx, timer.GetIncidentId(), incidents.MessageTimer, timer.GetDueAt().AsTime(), &murphy.Envelope{
			Event: &murphy.Envelope_Timer{Timer: &murphy.TimerEvent{Verb: murphy.TimerVerb_TIMER_VERB_EXPIRED, Current: timer}},
		})
		if err != nil {
			return nil, err
		}
		messages = append(messages, expired)
	}
	return messages, nil
}

func scheduled(ctx context.Context, incidentID string, kind incidents.MessageKind, due time.Time, envelope *murphy.Envelope) (*incidents.ScheduledMessage, error) {
	envelope.Id, envelope.OccurredAt, envelope.TraceContext = murphy.NewID(), murphy.Now(), tracer.Inject(ctx)
	data, err := proto.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode message: %w", err)
	}
	return &incidents.ScheduledMessage{ID: envelope.GetId(), IncidentID: incidentID, Kind: kind, DueAt: due, Envelope: data}, nil
}

func (r *Repository[T]) ClaimDueMessages(ctx context.Context, now time.Time, limit int, lease time.Duration) (_ []*incidents.ScheduledMessage, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	var claimed []*incidents.ScheduledMessage
	err = r.Transaction(ctx, func(tx T) error {
		due, err := tx.LockDueMessages(ctx, now, limit)
		if err != nil || len(due) == 0 {
			return err
		}
		ids := make([]string, len(due))
		for i, message := range due {
			ids[i] = message.ID
		}
		if err := tx.ClaimMessages(ctx, ids, now.Add(lease)); err != nil {
			return err
		}
		claimed = due
		return nil
	})
	return claimed, err
}
