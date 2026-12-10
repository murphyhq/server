package incidents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	murphy "github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/messaging"
	"github.com/murphyhq/server/internal/pagination"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Repository interface {
	FindOpenIncident(ctx context.Context, serviceID, dedupKey string) (*murphy.Incident, error)
	Record(ctx context.Context, change *Change) (recorded bool, err error)
	GetIncident(ctx context.Context, id string) (*murphy.Incident, error)
	PolicyOfIncident(ctx context.Context, id, userID string) (policyID string, paged bool, err error)
	ListIncidents(ctx context.Context, filter Filter, before string, limit int) ([]*murphy.Incident, error)
	CountOpenIncidents(ctx context.Context, filter Filter) ([]OpenCount, error)
	ListTimeline(ctx context.Context, incidentID string) ([]*murphy.TimelineEntry, error)
	AssigneesOf(ctx context.Context, incidentIDs []string) (map[string][]string, error)
	CreateRole(ctx context.Context, role *murphy.IncidentRole) error
	GetRole(ctx context.Context, id string) (*murphy.IncidentRole, error)
	ListRoles(ctx context.Context, before string, limit int) ([]*murphy.IncidentRole, error)
	UpdateRole(ctx context.Context, role *murphy.IncidentRole) error
	DeleteRole(ctx context.Context, id string) error
	RoleHoldersOf(ctx context.Context, incidentID string) ([]*murphy.IncidentRoleHolder, error)
	RoleOnIncident(ctx context.Context, incidentID, roleID, userID string) (role *murphy.IncidentRole, holder string, paged bool, err error)
	LatestFiringAt(ctx context.Context, incidentID string) (time.Time, error)
	OpenInstances(ctx context.Context, incidentID string) ([]string, error)
	PurgeHandledMessages(ctx context.Context, before time.Time) (int64, error)
	ClaimDueMessages(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]*ScheduledMessage, error)
	DeleteMessages(ctx context.Context, ids []string) error
}

type Catalog interface {
	GetService(ctx context.Context, id string) (*murphy.Service, error)
	GetIntegrationAndService(ctx context.Context, integrationID string) (*murphy.Integration, *murphy.Service, error)
}

type Policies interface {
	CurrentVersion(ctx context.Context, id string) (int32, error)
	GetPolicyVersion(ctx context.Context, id string, version int32) (*murphy.EscalationPolicy, error)
}

type People interface {
	ActiveUsers(ctx context.Context, ids []string) (map[string]bool, error)
}

type Change struct {
	MessageID  string
	IncidentID string
	Alert      *murphy.Alert
	Decision   *Decision
}

type MessageKind string

const (
	MessageEvent MessageKind = "event"
	MessageTimer MessageKind = "timer"
)

type ScheduledMessage struct {
	ID         string
	IncidentID string
	Kind       MessageKind
	DueAt      time.Time
	Envelope   []byte
}

const (
	HandledRetention = 7 * 24 * time.Hour
	clockSkew        = time.Second
	resolveWait      = time.Hour
	changeAttempts   = 3
)

var errNothingToResolve = errors.New("no open incident to resolve yet; retrying until its firing alert is handled")

type Service struct {
	repo     Repository
	catalog  Catalog
	policies Policies
	people   People
	versions sync.Map
}

func New(repo Repository, catalog Catalog, policies Policies, people People) *Service {
	return &Service{repo: repo, catalog: catalog, policies: policies, people: people}
}

func (s *Service) AlertReceived(ctx context.Context, messageID string, alert *murphy.Alert) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx,
		telemetry.WithField("alert.id", alert.GetId()),
		telemetry.WithField("integration.id", alert.GetIntegrationId()),
		telemetry.WithField("service.id", alert.GetServiceId()),
	)
	defer span.End(&err)

	if err := alert.Validate(); err != nil {
		return err
	}
	service, err := s.accept(ctx, alert)
	if err != nil {
		return err
	}
	open, err := s.repo.FindOpenIncident(ctx, alert.GetServiceId(), alert.GetDedupKey())
	if err != nil && !errors.Is(err, murphy.ErrNotFound) {
		return fmt.Errorf("find open incident: %w", err)
	}

	firing := alert.GetStatus() == murphy.AlertStatus_ALERT_STATUS_FIRING
	var decision *Decision
	switch {
	case open == nil && firing:
		policy, err := s.currentPolicy(ctx, service.GetEscalationPolicyId())
		if err != nil {
			return err
		}
		decision = OpenIncident(alert, service, policy, murphy.Now())
	case open == nil && time.Since(alert.GetReceivedAt().AsTime()) < resolveWait:
		return errNothingToResolve
	case open != nil:
		stillFiring, err := s.stillFiring(ctx, open, alert)
		if err != nil {
			return err
		}
		decision = ReceiveAlert(open, alert, stillFiring, murphy.Now())
	}

	incidentID := decision.GetIncident().GetId()
	ctx = span.Set(ctx, telemetry.WithField("incident.id", incidentID))
	return s.record(ctx, &Change{MessageID: messageID, IncidentID: incidentID, Alert: alert, Decision: decision})
}

func (s *Service) TimerExpired(ctx context.Context, messageID string, timer *murphy.Timer) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx,
		telemetry.WithField("incident.id", timer.GetIncidentId()),
		telemetry.WithField("escalation.level", timer.GetEscalationLevel()),
		telemetry.WithField("escalation.round", timer.GetEscalationRound()),
	)
	defer span.End(&err)

	incident, policy, err := s.escalatingIncident(ctx, timer.GetIncidentId())
	if errors.Is(err, murphy.ErrNotFound) {
		return s.record(ctx, &Change{MessageID: messageID})
	}
	if err != nil {
		return err
	}
	return s.record(ctx, &Change{MessageID: messageID, IncidentID: incident.GetId(), Decision: ExpireTimer(incident, timer, policy, murphy.Now())})
}

func (s *Service) PageCreated(ctx context.Context, messageID string, page *murphy.Page) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx,
		telemetry.WithField("incident.id", page.GetIncident().GetId()),
		telemetry.WithField("escalation.level", page.GetEscalationLevel()),
		telemetry.WithField("escalation.round", page.GetEscalationRound()),
	)
	defer span.End(&err)

	incident, policy, err := s.escalatingIncident(ctx, page.GetIncident().GetId())
	if err != nil {
		return err
	}
	return s.record(ctx, &Change{MessageID: messageID, IncidentID: incident.GetId(), Decision: RecordPage(incident, page, policy, murphy.Now())})
}

func (s *Service) NotificationSent(ctx context.Context, messageID string, notification *murphy.Notification) error {
	return s.notificationOutcome(ctx, messageID, notification, false)
}

func (s *Service) NotificationFailed(ctx context.Context, messageID string, notification *murphy.Notification) error {
	return s.notificationOutcome(ctx, messageID, notification, true)
}

func (s *Service) notificationOutcome(ctx context.Context, messageID string, notification *murphy.Notification, failed bool) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx,
		telemetry.WithField("incident.id", notification.GetIncident().GetId()),
		telemetry.WithField("notification.id", notification.GetId()),
	)
	defer span.End(&err)

	decision := NotificationOutcome(notification, failed)
	if decision == nil {
		return nil
	}
	return s.record(ctx, &Change{MessageID: messageID, IncidentID: notification.GetIncident().GetId(), Decision: decision})
}

func (s *Service) Open(ctx context.Context, in *murphy.Incident, actor *murphy.Actor) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service.id", in.GetServiceId()))
	defer span.End(&err)

	service, err := s.catalog.GetService(ctx, in.GetServiceId())
	if err != nil {
		return nil, err
	}
	if service.GetStatus() != murphy.ServiceStatus_SERVICE_STATUS_ACTIVE {
		return nil, &murphy.FieldError{Field: "service", Reason: "the service is disabled"}
	}
	policy, err := s.currentPolicy(ctx, service.GetEscalationPolicyId())
	if err != nil {
		return nil, err
	}
	decision := OpenIncidentByHand(in, service, policy, actor, murphy.Now())
	if err := decision.Incident.Validate(); err != nil {
		return nil, err
	}
	ctx = span.Set(ctx, telemetry.WithField("incident.id", decision.Incident.GetId()))
	if err := s.record(ctx, &Change{IncidentID: decision.Incident.GetId(), Decision: decision}); err != nil {
		return nil, err
	}
	return decision.Incident, nil
}

func (s *Service) AddNote(ctx context.Context, id, text string, actor *murphy.Actor) (_ *murphy.TimelineEntry, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident", id); err != nil {
		return nil, err
	}
	if err := murphy.ValidateNote(text); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetIncident(ctx, id); err != nil {
		return nil, fmt.Errorf("get incident: %w", err)
	}
	decision := AddNote(id, text, actor, murphy.Now())
	if err := s.record(ctx, &Change{IncidentID: id, Decision: decision}); err != nil {
		return nil, err
	}
	return decision.Timeline[0], nil
}

func (s *Service) HoldRole(ctx context.Context, id, roleID, userID string, actor *murphy.Actor) (_ *murphy.Incident, _ *murphy.ManualPage, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id), telemetry.WithField("incident_role.id", roleID))
	defer span.End(&err)

	if err := murphy.LookupID("user", userID); err != nil {
		return nil, nil, err
	}
	incident, role, holder, paged, err := s.roleOf(ctx, id, roleID, userID)
	if err != nil {
		return nil, nil, err
	}
	active, err := s.people.ActiveUsers(ctx, []string{userID})
	if err != nil {
		return nil, nil, fmt.Errorf("find active users: %w", err)
	}
	if !active[userID] {
		return nil, nil, &murphy.FieldError{Field: "user", Reason: "must be an active person"}
	}
	if err := s.hold(ctx, id, HoldRole(incident, role, userID, holder, actor, murphy.Now())); err != nil {
		return nil, nil, err
	}
	return incident, RolePage(role, userID, paged, actor), nil
}

func (s *Service) ClearRole(ctx context.Context, id, roleID string, actor *murphy.Actor) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id), telemetry.WithField("incident_role.id", roleID))
	defer span.End(&err)

	incident, role, holder, _, err := s.roleOf(ctx, id, roleID, "")
	if err != nil {
		return err
	}
	return s.hold(ctx, id, HoldRole(incident, role, "", holder, actor, murphy.Now()))
}

func (s *Service) hold(ctx context.Context, id string, decision *Decision) error {
	if decision == nil {
		return nil
	}
	return s.record(ctx, &Change{IncidentID: id, Decision: decision})
}

func (s *Service) roleOf(ctx context.Context, id, roleID, userID string) (*murphy.Incident, *murphy.IncidentRole, string, bool, error) {
	if err := murphy.LookupID("incident", id); err != nil {
		return nil, nil, "", false, err
	}
	if err := murphy.LookupID("incident role", roleID); err != nil {
		return nil, nil, "", false, err
	}
	incident, err := s.repo.GetIncident(ctx, id)
	if err != nil {
		return nil, nil, "", false, fmt.Errorf("get incident: %w", err)
	}
	if !incident.Open() {
		return nil, nil, "", false, &murphy.FieldError{Field: "status", Reason: "a resolved incident's roles can't change"}
	}
	role, holder, paged, err := s.repo.RoleOnIncident(ctx, id, roleID, userID)
	if err != nil {
		return nil, nil, "", false, fmt.Errorf("get incident role: %w", err)
	}
	return incident, role, holder, paged, nil
}

func (s *Service) RolesOf(ctx context.Context, id string) (_ []*murphy.IncidentRoleHolder, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	holders, err := s.repo.RoleHoldersOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("find who holds the incident's roles: %w", err)
	}
	return holders, nil
}

func (s *Service) Acknowledge(ctx context.Context, id string, actor *murphy.Actor) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	return s.change(ctx, id, func(incident *murphy.Incident, now *timestamppb.Timestamp) (*Decision, error) {
		return AcknowledgeIncident(incident, actor, now), nil
	})
}

func (s *Service) Resolve(ctx context.Context, id string, actor *murphy.Actor) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	return s.change(ctx, id, func(incident *murphy.Incident, now *timestamppb.Timestamp) (*Decision, error) {
		return ResolveIncident(incident, actor, now), nil
	})
}

func (s *Service) Escalate(ctx context.Context, id string, actor *murphy.Actor) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	return s.change(ctx, id, func(incident *murphy.Incident, now *timestamppb.Timestamp) (*Decision, error) {
		if err := Escalatable(incident); err != nil {
			return nil, err
		}
		policy, err := s.policyVersion(ctx, incident.GetEscalationPolicyId(), incident.GetEscalationPolicyVersion())
		if errors.Is(err, murphy.ErrNotFound) {
			return nil, &murphy.FieldError{Field: "escalation", Reason: "the incident's escalation policy no longer exists"}
		}
		if err != nil {
			return nil, fmt.Errorf("get the incident's escalation policy version: %w", err)
		}
		decision := EscalateIncident(incident, policy, actor, now)
		if decision == nil {
			return nil, errExhausted
		}
		return decision, nil
	})
}

func (s *Service) change(ctx context.Context, id string, decide func(*murphy.Incident, *timestamppb.Timestamp) (*Decision, error)) (*murphy.Incident, error) {
	if err := murphy.LookupID("incident", id); err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		incident, err := s.repo.GetIncident(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("get incident: %w", err)
		}
		decision, err := decide(incident, murphy.Now())
		if err != nil {
			return nil, err
		}
		if decision == nil {
			return incident, nil
		}
		err = s.record(ctx, &Change{IncidentID: id, Decision: decision})
		if errors.Is(err, murphy.ErrConflict) && attempt < changeAttempts {
			continue
		}
		return incident, err
	}
}

func (s *Service) record(ctx context.Context, change *Change) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	recorded, err := s.repo.Record(ctx, change)
	if errors.Is(err, murphy.ErrConflict) {
		return fmt.Errorf("the incident changed meanwhile; retrying: %w", err)
	}
	if err != nil {
		return fmt.Errorf("record the change: %w", err)
	}
	span.Set(ctx, telemetry.WithField("message.duplicate", !recorded))
	return nil
}

func (s *Service) escalatingIncident(ctx context.Context, id string) (*murphy.Incident, *murphy.EscalationPolicy, error) {
	incident, err := s.repo.GetIncident(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("get incident: %w", err)
	}
	if !Escalating(incident) {
		return incident, nil, nil
	}
	policy, err := s.policyVersion(ctx, incident.GetEscalationPolicyId(), incident.GetEscalationPolicyVersion())
	if errors.Is(err, murphy.ErrNotFound) {
		return incident, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("get the incident's escalation policy version: %w", err)
	}
	return incident, policy, nil
}

func (s *Service) currentPolicy(ctx context.Context, id string) (*murphy.EscalationPolicy, error) {
	version, err := s.policies.CurrentVersion(ctx, id)
	if errors.Is(err, murphy.ErrNotFound) || errors.Is(err, murphy.ErrInvalid) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get the service's escalation policy version: %w", err)
	}
	return s.policyVersion(ctx, id, version)
}

func (s *Service) stillFiring(ctx context.Context, incident *murphy.Incident, resolve *murphy.Alert) (bool, error) {
	if resolve.GetStatus() == murphy.AlertStatus_ALERT_STATUS_FIRING {
		return true, nil
	}
	if resolve.GetInstance() != "" {
		instances, err := s.repo.OpenInstances(ctx, incident.GetId())
		if err != nil {
			return false, fmt.Errorf("find open instances: %w", err)
		}
		for _, instance := range instances {
			if instance != resolve.GetInstance() {
				return true, nil
			}
		}
		return false, nil
	}
	latest, err := s.repo.LatestFiringAt(ctx, incident.GetId())
	if err != nil {
		return false, fmt.Errorf("find latest firing alert: %w", err)
	}
	return resolve.GetReceivedAt().AsTime().Sub(latest) <= clockSkew, nil
}

func (s *Service) accept(ctx context.Context, alert *murphy.Alert) (*murphy.Service, error) {
	integration, service, err := s.catalog.GetIntegrationAndService(ctx, alert.GetIntegrationId())
	if errors.Is(err, murphy.ErrNotFound) {
		return nil, invalidKey("its integration no longer exists")
	}
	if err != nil {
		return nil, err
	}
	if integration.GetServiceId() != alert.GetServiceId() {
		return nil, invalidKey("it belongs to another service")
	}
	if source := murphy.Or(alert.GetSource(), murphy.IntegrationType_INTEGRATION_TYPE_GENERIC); source != integration.GetType() {
		return nil, invalidKey("it was sent in the " + source.Text() + " format, and the integration expects " + integration.GetType().Text())
	}
	if !integration.Accepts(alert.GetKeyVersion(), alert.GetReceivedAt().AsTime()) {
		return nil, invalidKey("the integration is disabled, or the key was rotated")
	}
	if service.GetStatus() != murphy.ServiceStatus_SERVICE_STATUS_ACTIVE {
		return nil, &murphy.FieldError{Field: "service_id", Reason: "the service is disabled"}
	}
	return service, nil
}

func invalidKey(reason string) error {
	return &murphy.FieldError{Field: "key", Reason: "refused because " + reason}
}

func (s *Service) AssigneesOf(ctx context.Context, incidentIDs []string) (_ map[string][]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(incidentIDs) == 0 {
		return map[string][]string{}, nil
	}
	assignees, err := s.repo.AssigneesOf(ctx, incidentIDs)
	if err != nil {
		return nil, fmt.Errorf("find who is assigned: %w", err)
	}
	return assignees, nil
}

func (s *Service) CreateRole(ctx context.Context, in *murphy.IncidentRole) (_ *murphy.IncidentRole, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := murphy.Now()
	role := &murphy.IncidentRole{Id: murphy.NewID(), Name: in.GetName(), Description: in.GetDescription(), CreatedAt: now, UpdatedAt: now}
	ctx = span.Set(ctx, telemetry.WithField("incident_role.id", role.GetId()))
	if err := role.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.CreateRole(ctx, role); err != nil {
		return nil, fmt.Errorf("create incident role: %w", err)
	}
	return role, nil
}

func (s *Service) GetRole(ctx context.Context, id string) (_ *murphy.IncidentRole, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident_role.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident role", id); err != nil {
		return nil, err
	}
	role, err := s.repo.GetRole(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get incident role: %w", err)
	}
	return role, nil
}

func (s *Service) ListRoles(ctx context.Context, page pagination.Page) (_ []*murphy.IncidentRole, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	roles, err := s.repo.ListRoles(ctx, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list incident roles: %w", err)
	}
	items, next := pagination.Trim(roles, window)
	return items, next, nil
}

func (s *Service) UpdateRole(ctx context.Context, in *murphy.IncidentRole) (_ *murphy.IncidentRole, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident_role.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetRole(ctx, in.GetId())
	if err != nil {
		return nil, err
	}
	role := &murphy.IncidentRole{Id: current.GetId(), Name: in.GetName(), Description: in.GetDescription(), CreatedAt: current.GetCreatedAt(), UpdatedAt: murphy.Now()}
	if err := role.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateRole(ctx, role); err != nil {
		return nil, fmt.Errorf("update incident role: %w", err)
	}
	return role, nil
}

func (s *Service) DeleteRole(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident_role.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident role", id); err != nil {
		return err
	}
	if err := s.repo.DeleteRole(ctx, id); err != nil {
		return fmt.Errorf("delete incident role: %w", err)
	}
	return nil
}

func (s *Service) GetIncidentRecord(ctx context.Context, id string) (_ *murphy.Incident, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident", id); err != nil {
		return nil, err
	}
	incident, err := s.repo.GetIncident(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get incident: %w", err)
	}
	return incident, nil
}

func (s *Service) GetIncident(ctx context.Context, id string) (_ *murphy.Incident, _ []*murphy.TimelineEntry, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident", id); err != nil {
		return nil, nil, err
	}
	incident, err := s.repo.GetIncident(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("get incident: %w", err)
	}
	timeline, err := s.repo.ListTimeline(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("list timeline: %w", err)
	}
	return incident, timeline, nil
}

type Filter struct {
	Statuses      []murphy.IncidentStatus
	ServiceIDs    []string
	PolicyIDs     []string
	Urgencies     []murphy.Urgency
	PagedUserIDs  []string
	AssigneeIDs   []string
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
}

func validateFilter(filter Filter) error {
	for _, status := range filter.Statuses {
		if status == murphy.IncidentStatus_INCIDENT_STATUS_UNSPECIFIED || murphy.IncidentStatus_name[int32(status)] == "" {
			return &murphy.FieldError{Field: "status", Reason: "must be triggered, acknowledged or resolved"}
		}
	}
	for _, id := range filter.ServiceIDs {
		if err := murphy.LookupID("service", id); err != nil {
			return err
		}
	}
	for _, id := range slices.Concat(filter.PagedUserIDs, filter.AssigneeIDs) {
		if err := murphy.LookupID("user", id); err != nil {
			return err
		}
	}
	for _, urgency := range filter.Urgencies {
		if urgency == murphy.Urgency_URGENCY_UNSPECIFIED || murphy.Urgency_name[int32(urgency)] == "" {
			return &murphy.FieldError{Field: "urgency", Reason: "must be high or low"}
		}
	}
	return nil
}

type OpenCount struct {
	ServiceID string
	Status    murphy.IncidentStatus
	Total     int64
}

type Counts struct {
	ByStatus  map[murphy.IncidentStatus]int64
	ByService map[string]int64
}

func (s *Service) ListIncidents(ctx context.Context, filter Filter, page pagination.Page) (_ []*murphy.Incident, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := validateFilter(filter); err != nil {
		return nil, "", err
	}
	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	incidents, err := s.repo.ListIncidents(ctx, filter, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list incidents: %w", err)
	}
	items, next := pagination.Trim(incidents, window)
	return items, next, nil
}

func (s *Service) CountOpenIncidents(ctx context.Context, filter Filter) (_ Counts, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := validateFilter(filter); err != nil {
		return Counts{}, err
	}
	rows, err := s.repo.CountOpenIncidents(ctx, filter)
	if err != nil {
		return Counts{}, fmt.Errorf("count open incidents: %w", err)
	}
	counts := Counts{ByStatus: map[murphy.IncidentStatus]int64{}, ByService: map[string]int64{}}
	for _, row := range rows {
		counts.ByStatus[row.Status] += row.Total
		counts.ByService[row.ServiceID] += row.Total
	}
	return counts, nil
}

func (s *Service) PurgeHandledMessages(ctx context.Context) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	purged, err := s.repo.PurgeHandledMessages(ctx, time.Now().Add(-HandledRetention))
	if err != nil {
		return fmt.Errorf("purge handled messages: %w", err)
	}
	span.Set(ctx, telemetry.WithField("messages.purged", purged))
	return nil
}

func (s *Service) policyVersion(ctx context.Context, id string, version int32) (*murphy.EscalationPolicy, error) {
	key := fmt.Sprintf("%s/%d", id, version)
	if cached, ok := s.versions.Load(key); ok {
		return cached.(*murphy.EscalationPolicy), nil
	}
	policy, err := s.policies.GetPolicyVersion(ctx, id, version)
	if err != nil {
		return nil, err
	}
	s.versions.Store(key, policy)
	return policy, nil
}

func (s *Service) ClaimDueMessages(ctx context.Context, limit int, lease time.Duration) (_ []messaging.ScheduledMessage, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	claimed, err := s.repo.ClaimDueMessages(ctx, time.Now().UTC(), limit, lease)
	if err != nil {
		return nil, fmt.Errorf("claim due messages: %w", err)
	}
	due := make([]messaging.ScheduledMessage, len(claimed))
	for i, message := range claimed {
		due[i] = messaging.ScheduledMessage{ID: message.ID, Kind: string(message.Kind), DueAt: message.DueAt, Envelope: message.Envelope}
	}
	return due, nil
}

func (s *Service) MessagesSent(ctx context.Context, ids []string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.repo.DeleteMessages(ctx, ids); err != nil {
		return fmt.Errorf("delete sent messages: %w", err)
	}
	return nil
}

func (s *Service) PolicyOfIncident(ctx context.Context, id, userID string) (policyID string, paged bool, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("incident", id); err != nil {
		return "", false, err
	}
	return s.repo.PolicyOfIncident(ctx, id, userID)
}
