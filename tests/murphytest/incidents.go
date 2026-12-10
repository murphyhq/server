package murphytest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server/client"
)

func (s *Service) Send(payload Payload) int {
	s.m.t.Helper()
	return s.m.SendWithKey(payload, s.key)
}

func (m *Murphy) SendWithKey(payload Payload, key string) int {
	m.t.Helper()
	authorization := ""
	if key != "" {
		authorization = "Bearer " + key
	}
	status, _ := m.SendWithAuthorization(payload, authorization)
	return status
}

func (m *Murphy) SendWithAuthorization(payload Payload, authorization string) (int, map[string]any) {
	m.t.Helper()
	request, err := http.NewRequestWithContext(m.t.Context(), http.MethodPost, m.ingest+payload.Path, bytes.NewReader(payload.Body))
	require.NoError(m.t, err)
	request.Header.Set("Content-Type", payload.ContentType)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	response, err := http.DefaultClient.Do(request)
	require.NoError(m.t, err)
	defer func() { _ = response.Body.Close() }()
	var body map[string]any
	_ = json.NewDecoder(response.Body).Decode(&body)
	return response.StatusCode, body
}

func (s *Service) Fire(dedupKey string) *Incident {
	s.m.t.Helper()
	require.Equal(s.m.t, http.StatusAccepted, s.Send(Generic(dedupKey, "firing")), "send a firing alert")
	return s.IncidentFor(dedupKey)
}

const clockSkew = 1100 * time.Millisecond

func (s *Service) Recover(dedupKey string) {
	s.m.t.Helper()
	s.SendRecovery(Generic(dedupKey, "resolved"))
}

func (s *Service) SendRecovery(payload Payload) {
	s.m.t.Helper()
	time.Sleep(clockSkew)
	require.Equal(s.m.t, http.StatusAccepted, s.Send(payload), "send a recovery")
}

func (s *Service) StaysWithoutIncidents() {
	s.m.t.Helper()
	services := []string{s.ID}
	require.Never(s.m.t, func() bool {
		list, err := s.m.API.ListIncidentsWithResponse(s.m.t.Context(), &client.ListIncidentsParams{ServiceId: &services})
		return err != nil || list.StatusCode() != http.StatusOK || len(list.JSON200.Items) > 0
	}, 2*time.Second, tick, "no incident opens")
}

type ServiceExpectation func(c *assert.CollectT, incidents []client.IncidentWithTimeline)

func (s *Service) WaitFor(expectations ...ServiceExpectation) {
	s.m.t.Helper()
	services := []string{s.ID}
	require.EventuallyWithT(s.m.t, func(c *assert.CollectT) {
		list, err := s.m.API.ListIncidentsWithResponse(s.m.t.Context(), &client.ListIncidentsParams{ServiceId: &services})
		if !assert.NoError(c, err) || !assert.Equal(c, http.StatusOK, list.StatusCode()) {
			return
		}
		incidents := make([]client.IncidentWithTimeline, 0, len(list.JSON200.Items))
		for _, incident := range list.JSON200.Items {
			got, err := s.m.API.GetIncidentWithResponse(s.m.t.Context(), incident.Id)
			if !assert.NoError(c, err) || !assert.Equal(c, http.StatusOK, got.StatusCode()) {
				return
			}
			incidents = append(incidents, *got.JSON200)
		}
		for _, expect := range expectations {
			expect(c, incidents)
		}
	}, s.m.patience, tick)
}

func AlertsAcrossIncidents(count int) ServiceExpectation {
	return func(c *assert.CollectT, incidents []client.IncidentWithTimeline) {
		got := 0
		for _, incident := range incidents {
			got += alerts(&incident)
		}
		assert.Equal(c, count, got, "alerts across the service's incidents")
	}
}

func OpenIncidents(count int) ServiceExpectation {
	return func(c *assert.CollectT, incidents []client.IncidentWithTimeline) {
		open := 0
		for _, incident := range incidents {
			if incident.Status != client.IncidentStatusResolved {
				open++
			}
		}
		assert.Equal(c, count, open, "open incidents")
	}
}

func (s *Service) Incidents() []client.Incident {
	s.m.t.Helper()
	services := []string{s.ID}
	list, err := s.m.API.ListIncidentsWithResponse(s.m.t.Context(), &client.ListIncidentsParams{ServiceId: &services})
	s.m.ok(list, err, "list the service's incidents")
	return list.JSON200.Items
}

func (s *Service) IncidentFor(dedupKey string) *Incident {
	s.m.t.Helper()
	services := []string{s.ID}
	var id string
	require.EventuallyWithT(s.m.t, func(c *assert.CollectT) {
		list, err := s.m.API.ListIncidentsWithResponse(s.m.t.Context(), &client.ListIncidentsParams{ServiceId: &services})
		if !assert.NoError(c, err) || !assert.Equal(c, http.StatusOK, list.StatusCode()) {
			return
		}
		for _, incident := range list.JSON200.Items {
			if incident.DedupKey == dedupKey {
				id = incident.Id
			}
		}
		assert.NotEmpty(c, id, "an incident for %s", dedupKey)
	}, s.m.patience, tick)
	return &Incident{ID: id, m: s.m}
}

func (s *Service) WaitForIncident() *Incident {
	s.m.t.Helper()
	var id string
	services := []string{s.ID}
	require.EventuallyWithT(s.m.t, func(c *assert.CollectT) {
		list, err := s.m.API.ListIncidentsWithResponse(s.m.t.Context(), &client.ListIncidentsParams{ServiceId: &services})
		if assert.NoError(c, err) && assert.Equal(c, http.StatusOK, list.StatusCode()) && assert.Len(c, list.JSON200.Items, 1, "the service has one incident") {
			id = list.JSON200.Items[0].Id
		}
	}, s.m.patience, tick)
	return &Incident{ID: id, m: s.m}
}

type Incident struct {
	ID string
	m  *Murphy
}

func (i *Incident) Get() *client.IncidentWithTimeline {
	i.m.t.Helper()
	got, err := i.m.API.GetIncidentWithResponse(i.m.t.Context(), i.ID)
	i.m.ok(got, err, "get the incident")
	return got.JSON200
}

type Expectation func(c *assert.CollectT, incident *client.IncidentWithTimeline)

func (i *Incident) WaitFor(expectations ...Expectation) *client.IncidentWithTimeline {
	i.m.t.Helper()
	var last *client.IncidentWithTimeline
	require.EventuallyWithT(i.m.t, func(c *assert.CollectT) {
		got, err := i.m.API.GetIncidentWithResponse(i.m.t.Context(), i.ID)
		if !assert.NoError(c, err) || !assert.Equal(c, http.StatusOK, got.StatusCode()) {
			return
		}
		last = got.JSON200
		for _, expect := range expectations {
			expect(c, last)
		}
	}, i.m.patience, tick)
	return last
}

func (i *Incident) Acknowledge() *client.Incident {
	i.m.t.Helper()
	got, err := i.m.API.AcknowledgeIncidentWithResponse(i.m.t.Context(), i.ID, nil)
	i.m.ok(got, err, "acknowledge the incident")
	return got.JSON200
}

func (i *Incident) Escalate() *client.Incident {
	i.m.t.Helper()
	got, err := i.m.API.EscalateIncidentWithResponse(i.m.t.Context(), i.ID, nil)
	i.m.ok(got, err, "escalate the incident")
	return got.JSON200
}

func (i *Incident) Resolve() *client.Incident {
	i.m.t.Helper()
	got, err := i.m.API.ResolveIncidentWithResponse(i.m.t.Context(), i.ID, nil)
	i.m.ok(got, err, "resolve the incident")
	return got.JSON200
}

func Status(status client.IncidentStatus) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		assert.Equal(c, status, incident.Status)
	}
}

func Entries(types ...client.TimelineEntryType) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var got []client.TimelineEntryType
		for _, entry := range incident.Timeline {
			if slices.Contains(types, entry.Type) {
				got = append(got, entry.Type)
			}
		}
		assert.Equal(c, types, got, "timeline entries of these types, in order")
	}
}

func Alerts(count int) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		assert.Equal(c, count, alerts(incident), "alerts on the timeline")
	}
}

func alerts(incident *client.IncidentWithTimeline) int {
	count := 0
	for _, entry := range incident.Timeline {
		if entry.Alert != nil {
			count++
		}
	}
	return count
}

func Paged(users ...*User) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		want := make([]string, len(users))
		for i, user := range users {
			want[i] = user.ID
		}
		assert.ElementsMatch(c, want, PagedUsers(incident))
	}
}

func PagedVia(user *User, via client.EscalationTarget) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		assert.Contains(c, pages(incident), client.Page{User: user.Reference(), Via: via})
	}
}

func pages(incident *client.IncidentWithTimeline) []client.Page {
	var all []client.Page
	for _, entry := range incident.Timeline {
		if entry.Type == client.TimelineEntryTypeEscalated {
			all = append(all, entry.Escalation.Paged...)
		}
	}
	return all
}

func PagedUsers(incident *client.IncidentWithTimeline) []string {
	var paged []string
	for _, entry := range incident.Timeline {
		if entry.Type == client.TimelineEntryTypeEscalated {
			for _, page := range entry.Escalation.Paged {
				paged = append(paged, page.User.Id)
			}
		}
	}
	return paged
}

func Notified(user *User, channel client.ContactMethodType) Expectation {
	return notification(client.TimelineEntryTypeNotified, user, channel)
}

func NotificationFailed(user *User, channel client.ContactMethodType) Expectation {
	return notification(client.TimelineEntryTypeNotificationFailed, user, channel)
}

func NotReachable(user *User) Expectation {
	return notification(client.TimelineEntryTypeNotificationFailed, user, "")
}

func NotificationFailedBecause(user *User, channel client.ContactMethodType, failure string) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var failures []string
		for _, entry := range incident.Timeline {
			if entry.Type == client.TimelineEntryTypeNotificationFailed && entry.Notification.User.Id == user.ID && entry.Notification.Channel != nil && *entry.Notification.Channel == channel {
				failures = append(failures, *entry.Notification.Failure)
			}
		}
		assert.Equal(c, []string{failure}, failures, "why the %s notification for %s failed", channel, user.Email)
	}
}

func Unreachable(user *User) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var failures []string
		for _, entry := range incident.Timeline {
			if entry.Type == client.TimelineEntryTypeNotificationFailed && entry.Notification.User.Id == user.ID && entry.Notification.Channel == nil {
				failures = append(failures, *entry.Notification.Failure)
			}
		}
		assert.Equal(c, []string{"the user has no working contact methods"}, failures, "%s couldn't be reached at all", user.Email)
	}
}

func notification(kind client.TimelineEntryType, user *User, channel client.ContactMethodType) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		for _, entry := range incident.Timeline {
			if entry.Type != kind || entry.Notification == nil || entry.Notification.User.Id != user.ID {
				continue
			}
			if channel == "" && entry.Notification.Channel == nil || entry.Notification.Channel != nil && *entry.Notification.Channel == channel {
				return
			}
		}
		assert.Fail(c, "no such notification on the timeline", "%s for %s by %q", kind, user.Email, channel)
	}
}

type Acting interface {
	Actor() client.Actor
}

func ActedBy(kind client.TimelineEntryType, who ...Acting) Expectation {
	want := make([]client.Actor, len(who))
	for i, actor := range who {
		want[i] = actor.Actor()
	}
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var actors []client.Actor
		for _, entry := range incident.Timeline {
			if entry.Type == kind && entry.Actor != nil {
				actors = append(actors, *entry.Actor)
			}
		}
		assert.Equal(c, want, actors, "who did it, in order")
	}
}

func (m *Murphy) IncidentsMatching(filter client.ListIncidentsParams) []string {
	m.t.Helper()
	list, err := m.API.ListIncidentsWithResponse(m.t.Context(), &filter)
	m.ok(list, err, "list incidents")
	ids := make([]string, len(list.JSON200.Items))
	for i, incident := range list.JSON200.Items {
		ids[i] = incident.Id
	}
	return ids
}

func (u *User) WaitForDisabledPhone() client.ContactMethod {
	u.m.t.Helper()
	var disabled client.ContactMethod
	require.EventuallyWithT(u.m.t, func(c *assert.CollectT) {
		methods, err := u.Own().ListContactMethodsWithResponse(u.m.t.Context())
		if !assert.NoError(c, err) || !assert.Equal(c, http.StatusOK, methods.StatusCode()) {
			return
		}
		for _, method := range methods.JSON200.Items {
			if method.Type == client.ContactMethodTypePush && method.DisabledAt != nil {
				disabled = method
			}
		}
		assert.NotNil(c, disabled.DisabledAt, "a disabled phone")
	}, u.m.patience, tick)
	return disabled
}

func Summaries(kind client.TimelineEntryType, want ...string) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var got []string
		for _, entry := range incident.Timeline {
			if entry.Type == kind {
				got = append(got, entry.Summary)
			}
		}
		assert.Equal(c, want, got, "what the timeline says")
	}
}

func (m *Member) Open(service *Service, title string) *Incident {
	m.m.t.Helper()
	got, err := m.API.OpenIncidentWithResponse(m.m.t.Context(), nil, client.IncidentInput{Service: client.Reference{Id: service.ID}, Title: title})
	m.m.created(got, err, "open an incident")
	return &Incident{ID: got.JSON201.Id, m: m.m}
}

func (m *Member) AddNote(incident *Incident, text string) client.TimelineEntry {
	m.m.t.Helper()
	got, err := m.API.AddIncidentNoteWithResponse(m.m.t.Context(), incident.ID, nil, client.NoteInput{Text: text})
	m.m.created(got, err, "add a note")
	return *got.JSON201
}

func Notes(want ...string) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		var got []string
		for _, entry := range incident.Timeline {
			if entry.Note != nil {
				got = append(got, *entry.Note)
			}
		}
		assert.Equal(c, want, got, "the notes, oldest first")
	}
}

func (m *Member) AddResponders(incident *Incident, message string, targets ...client.EscalationTarget) *client.ManualPage {
	m.m.t.Helper()
	got, err := m.API.AddIncidentRespondersWithResponse(m.m.t.Context(), incident.ID, nil, client.RespondersInput{Targets: targets, Message: &message})
	m.m.expect(got, err, http.StatusAccepted, "page people by hand")
	return got.JSON202
}

func (m *Member) SetRole(incident *Incident, role *IncidentRole, user *User) {
	m.m.t.Helper()
	got, err := m.API.SetIncidentRoleWithResponse(m.m.t.Context(), incident.ID, role.ID, client.IncidentRoleHolderInput{User: client.Reference{Id: user.ID}})
	m.m.expect(got, err, http.StatusNoContent, "give someone a role")
}

func (m *Member) ClearRole(incident *Incident, role *IncidentRole) {
	m.m.t.Helper()
	got, err := m.API.ClearIncidentRoleWithResponse(m.m.t.Context(), incident.ID, role.ID)
	m.m.expect(got, err, http.StatusNoContent, "take a role away")
}

func Holds(role *IncidentRole, user *User) Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		assert.Contains(c, incident.Roles, client.IncidentRoleHolder{
			Role: client.Reference{Id: role.ID, Name: &role.Name}, User: client.Reference{Id: user.ID, Name: &user.Name},
		}, "who holds which role")
	}
}

func HoldsNoRoles() Expectation {
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		assert.Empty(c, incident.Roles, "who holds which role")
	}
}

func Assigned(users ...*User) Expectation {
	want := make([]string, len(users))
	for i, user := range users {
		want[i] = user.ID
	}
	return func(c *assert.CollectT, incident *client.IncidentWithTimeline) {
		got := make([]string, len(incident.Assignees))
		for i, assignee := range incident.Assignees {
			got[i] = assignee.Id
		}
		assert.ElementsMatch(c, want, got, "who is assigned")
	}
}
