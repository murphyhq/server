package router

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
	"github.com/murphyhq/server/services/incidents"
)

func (s *Server) ListIncidents(ctx context.Context, request ListIncidentsRequestObject) (_ ListIncidentsResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	n := newNames()
	filter := incidents.Filter{
		ServiceIDs:    all(request.Params.ServiceId),
		PagedUserIDs:  all(request.Params.PagedUserId),
		AssigneeIDs:   all(request.Params.AssigneeId),
		CreatedAfter:  request.Params.CreatedAfter,
		CreatedBefore: request.Params.CreatedBefore,
	}
	for _, status := range all(request.Params.Status) {
		filter.Statuses = append(filter.Statuses, murphy.IncidentStatusFromText(string(status)))
	}
	for _, urgency := range all(request.Params.Urgency) {
		filter.Urgencies = append(filter.Urgencies, murphy.UrgencyFromText(string(urgency)))
	}
	counting := request.Params.Include != nil && *request.Params.Include == Counts
	if teams := all(request.Params.TeamId); len(teams) > 0 {
		policies, err := s.escalation.PoliciesOfTeams(ctx, teams)
		if err != nil {
			return nil, err
		}
		if len(policies) == 0 {
			return ListIncidents200JSONResponse{Items: []Incident{}, Counts: countsIf(counting, incidents.Counts{}, n)}, nil
		}
		for id, name := range policies {
			filter.PolicyIDs = append(filter.PolicyIDs, id)
			n.knowPolicy(id, name)
		}
	}
	found, next, err := s.incidents.ListIncidents(ctx, filter, page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(found))
	for i, incident := range found {
		ids[i] = incident.GetId()
	}
	assignees, err := s.incidents.AssigneesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]Incident, len(found))
	for i, incident := range found {
		items[i] = toIncident(incident, assignees[incident.GetId()], n)
	}
	var counts *IncidentCounts
	if counting {
		tallied, err := s.incidents.CountOpenIncidents(ctx, filter)
		if err != nil {
			return nil, err
		}
		counts = countsIf(counting, tallied, n)
	}
	return ListIncidents200JSONResponse{Items: items, NextCursor: next, Counts: counts}, s.name(ctx, n)
}

func countsIf(counting bool, tallied incidents.Counts, n *names) *IncidentCounts {
	if !counting {
		return nil
	}
	out := &IncidentCounts{
		ByStatus: OpenIncidentsByStatus{
			Triggered:    int(tallied.ByStatus[murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED]),
			Acknowledged: int(tallied.ByStatus[murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED]),
		},
		ByService: []ServiceOpenIncidents{},
	}
	for _, id := range slices.Sorted(maps.Keys(tallied.ByService)) {
		out.ByService = append(out.ByService, ServiceOpenIncidents{Service: n.service(id), Open: int(tallied.ByService[id])})
	}
	return out
}

func (s *Server) GetIncident(ctx context.Context, request GetIncidentRequestObject) (_ GetIncidentResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	n := newNames()
	incident, timeline, err := s.incidents.GetIncident(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	viewer, err := s.viewerOf(ctx, incident, timeline, n)
	if err != nil {
		return nil, err
	}
	assignees, err := s.incidents.AssigneesOf(ctx, []string{incident.GetId()})
	if err != nil {
		return nil, err
	}
	out := toIncident(incident, assignees[incident.GetId()], n)
	holders, err := s.incidents.RolesOf(ctx, incident.GetId())
	if err != nil {
		return nil, err
	}
	roles := make([]IncidentRoleHolder, len(holders))
	for i, holder := range holders {
		roles[i] = IncidentRoleHolder{Role: Reference{Id: holder.GetRoleId(), Name: new(holder.GetRoleName())}, User: n.user(holder.GetUserId())}
	}
	entries := make([]TimelineEntry, len(timeline))
	for i, entry := range timeline {
		entries[i] = toTimelineEntry(entry, n)
	}
	if err := s.name(ctx, n); err != nil {
		return nil, err
	}
	nameOf := func(actor *murphy.Actor) string { return *n.actor(actor).Name }
	for i, entry := range timeline {
		entries[i].Summary = incidents.Summary(entry, nameOf)
	}
	return GetIncident200JSONResponse{
		Id:         out.Id,
		Number:     out.Number,
		Service:    out.Service,
		DedupKey:   out.DedupKey,
		Title:      out.Title,
		Status:     out.Status,
		Urgency:    out.Urgency,
		Assignees:  out.Assignees,
		CreatedAt:  out.CreatedAt,
		UpdatedAt:  out.UpdatedAt,
		ResolvedAt: out.ResolvedAt,
		Roles:      roles,
		Timeline:   entries,
		Viewer:     viewer,

		AcknowledgedAt: out.AcknowledgedAt,
		Escalation:     out.Escalation,
	}, nil
}

func (s *Server) viewerOf(ctx context.Context, incident *murphy.Incident, timeline []*murphy.TimelineEntry, n *names) (IncidentViewer, error) {
	mayRespond, err := s.mayRespond(ctx, incident, timeline, n)
	if err != nil {
		return IncidentViewer{}, err
	}
	actions := incidents.ActionsFor(incident, mayRespond)
	return IncidentViewer{
		CanAcknowledge:   actions.Acknowledge,
		CanResolve:       actions.Resolve,
		CanEscalate:      actions.Escalate,
		CanAddResponders: actions.AddResponders,
		CanAddNote:       actions.AddNote,
		CanSetRoles:      actions.SetRoles,
	}, nil
}

func (s *Server) mayRespond(ctx context.Context, incident *murphy.Incident, timeline []*murphy.TimelineEntry, n *names) (bool, error) {
	current := sessionFrom(ctx)
	if current.caller.Role == murphy.UserRole_USER_ROLE_ADMIN || pagedIn(timeline, current.userID()) {
		return true, nil
	}
	if incident.GetEscalationPolicyId() == "" {
		return false, nil
	}
	policy, err := s.escalation.GetPolicyRecord(ctx, incident.GetEscalationPolicyId())
	if errors.Is(err, murphy.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	n.knowPolicy(policy.GetId(), policy.GetName())
	c := caller{id: current.userID(), roles: func() (map[string]murphy.TeamRole, error) {
		return s.people.TeamRolesOf(ctx, current.userID())
	}}
	refused := mayRespond(c, []string{policy.GetTeamId()})
	var forbidden *murphy.ForbiddenError
	if refused != nil && !errors.As(refused, &forbidden) {
		return false, refused
	}
	return refused == nil, nil
}

func toTimelineEntry(entry *murphy.TimelineEntry, n *names) TimelineEntry {
	out := TimelineEntry{
		Id:      entry.GetId(),
		Type:    TimelineEntryType(entry.GetType().Text()),
		Summary: entry.GetSummary(),
		At:      entry.GetAt().AsTime(),
	}
	if actor := entry.GetActor(); actor != nil {
		out.Actor = new(n.actor(actor))
	}
	if id := entry.GetAlertId(); id != "" {
		alert := ref(id)
		out.Alert = &alert
	}
	if text := entry.GetNote(); text != "" {
		out.Note = &text
	}
	if escalation := entry.GetEscalation(); escalation != nil {
		paged := &TimelineEscalation{Level: escalation.GetLevel(), Round: escalation.GetRound(), Paged: []Page{}, ReachedNobody: []EscalationTarget{}}
		for _, page := range escalation.GetPaged() {
			paged.Paged = append(paged.Paged, Page{User: n.user(page.GetUserId()), Via: n.target(page.GetVia())})
		}
		for _, target := range escalation.GetReachedNobody() {
			paged.ReachedNobody = append(paged.ReachedNobody, n.target(target))
		}
		out.Escalation = paged
	}
	if notification := entry.GetNotification(); notification != nil {
		sent := &TimelineNotification{Reason: TimelineNotificationReason(notification.GetReason().Text()), User: n.user(notification.GetUserId())}
		if id := notification.GetContactMethodId(); id != "" {
			method := ref(id)
			sent.ContactMethod = &method
			channel := ContactMethodType(notification.GetChannel().Text())
			sent.Channel = &channel
		}
		if failure := notification.GetFailure(); failure != "" {
			sent.Failure = &failure
		}
		out.Notification = sent
	}
	if role := entry.GetRole(); role != nil {
		held := &TimelineRole{Role: Reference{Id: role.GetRoleId(), Name: new(role.GetRoleName())}}
		if id := role.GetUserId(); id != "" {
			held.User = new(n.user(id))
		}
		if id := role.GetPreviousUserId(); id != "" {
			held.PreviousUser = new(n.user(id))
		}
		out.Role = held
	}
	return out
}

func pagedIn(timeline []*murphy.TimelineEntry, userID string) bool {
	return slices.ContainsFunc(timeline, func(entry *murphy.TimelineEntry) bool {
		return slices.ContainsFunc(entry.GetEscalation().GetPaged(), func(page *murphy.TimelinePage) bool { return page.GetUserId() == userID })
	})
}

func (s *Server) assigned(ctx context.Context, incident *murphy.Incident) (Incident, error) {
	assignees, err := s.incidents.AssigneesOf(ctx, []string{incident.GetId()})
	if err != nil {
		return Incident{}, err
	}
	return toIncident(incident, assignees[incident.GetId()], nil), nil
}

func toIncident(incident *murphy.Incident, assignees []string, n *names) Incident {
	out := Incident{
		Id:        incident.GetId(),
		Number:    incident.GetNumber(),
		Service:   n.service(incident.GetServiceId()),
		DedupKey:  incident.GetDedupKey(),
		Title:     incident.GetTitle(),
		Status:    IncidentStatus(incident.GetStatus().Text()),
		Urgency:   Urgency(incident.GetUrgency().Text()),
		Assignees: each(assignees, n.user),
		CreatedAt: incident.GetCreatedAt().AsTime(),
		UpdatedAt: incident.GetUpdatedAt().AsTime(),
	}
	if at := incident.GetResolvedAt(); at != nil {
		t := at.AsTime()
		out.ResolvedAt = &t
	}
	if at := incident.GetAcknowledgedAt(); at != nil {
		t := at.AsTime()
		out.AcknowledgedAt = &t
	}
	if incident.GetEscalationPolicyId() != "" {
		out.Escalation = &IncidentEscalation{
			Policy:    PolicyVersionReference{Id: incident.GetEscalationPolicyId(), Name: n.policy(incident.GetEscalationPolicyId()).Name, Version: incident.GetEscalationPolicyVersion()},
			Level:     incident.GetEscalationLevel(),
			Round:     incident.GetEscalationRound(),
			Exhausted: incident.GetEscalationExhausted(),
		}
	}
	return out
}

func (s *Server) OpenIncident(ctx context.Context, request OpenIncidentRequestObject) (_ OpenIncidentResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	in := &murphy.Incident{ServiceId: request.Body.Service.Id, Title: request.Body.Title}
	if urgency := request.Body.Urgency; urgency != nil {
		in.Urgency = murphy.UrgencyFromText(string(*urgency))
	}
	incident, err := s.incidents.Open(ctx, in, sessionFrom(ctx).caller.Actor)
	if err != nil {
		return nil, err
	}
	telemetry.Collect(ctx, telemetry.WithField("incident.id", incident.GetId()))
	return OpenIncident201JSONResponse(toIncident(incident, nil, nil)), nil
}

func (s *Server) AddIncidentNote(ctx context.Context, request AddIncidentNoteRequestObject) (_ AddIncidentNoteResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	entry, err := s.incidents.AddNote(ctx, request.Id, request.Body.Text, sessionFrom(ctx).caller.Actor)
	if err != nil {
		return nil, err
	}
	n := newNames()
	out := toTimelineEntry(entry, n)
	if err := s.name(ctx, n); err != nil {
		return nil, err
	}
	out.Summary = incidents.Summary(entry, func(actor *murphy.Actor) string { return *n.actor(actor).Name })
	return AddIncidentNote201JSONResponse(out), nil
}

func (s *Server) AcknowledgeIncident(ctx context.Context, request AcknowledgeIncidentRequestObject) (_ AcknowledgeIncidentResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	incident, err := s.incidents.Acknowledge(ctx, request.Id, sessionFrom(ctx).caller.Actor)
	if err != nil {
		return nil, err
	}
	out, err := s.assigned(ctx, incident)
	return AcknowledgeIncident200JSONResponse(out), err
}

func (s *Server) EscalateIncident(ctx context.Context, request EscalateIncidentRequestObject) (_ EscalateIncidentResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	incident, err := s.incidents.Escalate(ctx, request.Id, sessionFrom(ctx).caller.Actor)
	if err != nil {
		return nil, err
	}
	out, err := s.assigned(ctx, incident)
	return EscalateIncident200JSONResponse(out), err
}

func (s *Server) AddIncidentResponders(ctx context.Context, request AddIncidentRespondersRequestObject) (_ AddIncidentRespondersResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	incident, err := s.incidents.GetIncidentRecord(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	actor := sessionFrom(ctx).caller.Actor
	n := newNames()
	asker := n.actor(actor)
	if err := s.name(ctx, n); err != nil {
		return nil, err
	}
	manual := &murphy.ManualPage{Actor: actor, ActorName: *asker.Name, Message: text(request.Body.Message)}
	for _, target := range request.Body.Targets {
		manual.Targets = append(manual.Targets, &murphy.EscalationTarget{Type: murphy.EscalationTargetTypeFromText(string(target.Type)), Id: target.Id})
	}
	page, err := s.notifications.PageByHand(ctx, incident, manual)
	if err != nil {
		return nil, err
	}
	var unnamed *names
	out := AddIncidentResponders202JSONResponse{Paged: []Page{}, ReachedNobody: []EscalationTarget{}}
	for _, recipient := range page.GetReached() {
		out.Paged = append(out.Paged, Page{User: unnamed.user(recipient.GetUserId()), Via: unnamed.target(recipient.GetVia())})
	}
	for _, target := range page.GetUnreached() {
		out.ReachedNobody = append(out.ReachedNobody, unnamed.target(target))
	}
	return out, nil
}

func (s *Server) SetIncidentRole(ctx context.Context, request SetIncidentRoleRequestObject) (_ SetIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	actor := sessionFrom(ctx).caller.Actor
	incident, manual, err := s.incidents.HoldRole(ctx, request.Id, request.RoleId, request.Body.User.Id, actor)
	if err != nil {
		return nil, err
	}
	if manual == nil {
		return SetIncidentRole204Response{}, nil
	}
	n := newNames()
	asker := n.actor(actor)
	if err := s.name(ctx, n); err != nil {
		return nil, err
	}
	manual.ActorName = *asker.Name
	if _, err := s.notifications.PageByHand(ctx, incident, manual); err != nil {
		return nil, err
	}
	return SetIncidentRole204Response{}, nil
}

func (s *Server) ClearIncidentRole(ctx context.Context, request ClearIncidentRoleRequestObject) (_ ClearIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	if err := s.incidents.ClearRole(ctx, request.Id, request.RoleId, sessionFrom(ctx).caller.Actor); err != nil {
		return nil, err
	}
	return ClearIncidentRole204Response{}, nil
}

func (s *Server) ResolveIncident(ctx context.Context, request ResolveIncidentRequestObject) (_ ResolveIncidentResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	telemetry.Collect(ctx, telemetry.WithField("incident.id", request.Id))
	incident, err := s.incidents.Resolve(ctx, request.Id, sessionFrom(ctx).caller.Actor)
	if err != nil {
		return nil, err
	}
	out, err := s.assigned(ctx, incident)
	return ResolveIncident200JSONResponse(out), err
}

func all[T any](values *[]T) []T {
	if values == nil {
		return nil
	}
	return *values
}

func (s *Server) ListIncidentRoles(ctx context.Context, request ListIncidentRolesRequestObject) (_ ListIncidentRolesResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	roles, next, err := s.incidents.ListRoles(ctx, page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	items := make([]IncidentRole, len(roles))
	for i, role := range roles {
		items[i] = toIncidentRole(role)
	}
	return ListIncidentRoles200JSONResponse{Items: items, NextCursor: next}, nil
}

func (s *Server) CreateIncidentRole(ctx context.Context, request CreateIncidentRoleRequestObject) (_ CreateIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	role, err := s.incidents.CreateRole(ctx, &murphy.IncidentRole{Name: request.Body.Name, Description: text(request.Body.Description)})
	if err != nil {
		return nil, err
	}
	return CreateIncidentRole201JSONResponse(toIncidentRole(role)), nil
}

func (s *Server) GetIncidentRole(ctx context.Context, request GetIncidentRoleRequestObject) (_ GetIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	role, err := s.incidents.GetRole(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	return GetIncidentRole200JSONResponse(toIncidentRole(role)), nil
}

func (s *Server) UpdateIncidentRole(ctx context.Context, request UpdateIncidentRoleRequestObject) (_ UpdateIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	role, err := s.incidents.UpdateRole(ctx, &murphy.IncidentRole{Id: request.Id, Name: request.Body.Name, Description: text(request.Body.Description)})
	if err != nil {
		return nil, err
	}
	return UpdateIncidentRole200JSONResponse(toIncidentRole(role)), nil
}

func (s *Server) DeleteIncidentRole(ctx context.Context, request DeleteIncidentRoleRequestObject) (_ DeleteIncidentRoleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.incidents.DeleteRole(ctx, request.Id); err != nil {
		return nil, err
	}
	return DeleteIncidentRole204Response{}, nil
}

func toIncidentRole(role *murphy.IncidentRole) IncidentRole {
	return IncidentRole{
		Id: role.GetId(), Name: role.GetName(), Description: role.GetDescription(),
		CreatedAt: role.GetCreatedAt().AsTime(), UpdatedAt: role.GetUpdatedAt().AsTime(),
	}
}
