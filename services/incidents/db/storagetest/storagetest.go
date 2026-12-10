package storagetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/incidents"
)

func Run(t *testing.T, open func(t *testing.T) incidents.Repository) {
	t.Run("stores an opened incident with a number", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")

		recorded, err := repo.Record(t.Context(), outcome)

		require.NoError(t, err)
		assert.True(t, recorded)
		assert.Positive(t, outcome.Decision.Incident.GetNumber())
		got, err := repo.GetIncident(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Equal(t, outcome.Decision.Incident.GetNumber(), got.GetNumber())
		assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, got.GetStatus())
		assert.Equal(t, int32(1), got.GetVersion())
		timeline, err := repo.ListTimeline(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		require.Len(t, timeline, 1)
		assert.Equal(t, outcome.Alert.GetId(), timeline[0].GetAlertId())
	})

	t.Run("numbers incidents in the order they were opened", func(t *testing.T) {
		repo := open(t)
		first, second := opened(murphy.NewID(), "a"), opened(murphy.NewID(), "b")
		_, err := repo.Record(t.Context(), first)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), second)
		require.NoError(t, err)

		assert.Greater(t, second.Decision.Incident.GetNumber(), first.Decision.Incident.GetNumber())
	})

	t.Run("remembers which policy version an incident follows", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		got, err := repo.GetIncident(t.Context(), outcome.IncidentID)

		require.NoError(t, err)
		assert.Equal(t, outcome.Decision.Incident.GetEscalationPolicyId(), got.GetEscalationPolicyId())
		assert.Equal(t, int32(3), got.GetEscalationPolicyVersion())
	})

	t.Run("records escalation progress and the people paged", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		ana, bo := murphy.NewID(), murphy.NewID()
		escalated := joined(outcome.Decision.Incident, murphy.NewID())
		escalated.Alert = nil
		escalated.Decision.Incident.EscalationLevel, escalated.Decision.Incident.EscalationRound = 2, 1
		escalated.Decision.Timeline = []*murphy.TimelineEntry{{
			Id: murphy.NewID(), IncidentId: outcome.IncidentID, Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED,
			Summary: "level 2", Escalation: &murphy.TimelineEscalation{Level: 2, Round: 1, Paged: []*murphy.TimelinePage{
				{UserId: bo, Via: &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: bo}},
				{UserId: ana, Via: &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, Id: murphy.NewID()}},
			}}, At: murphy.Now(),
		}}
		_, err = repo.Record(t.Context(), escalated)
		require.NoError(t, err)

		got, err := repo.GetIncident(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Equal(t, int32(2), got.GetEscalationLevel())
		assert.Equal(t, int32(1), got.GetEscalationRound())
		timeline, err := repo.ListTimeline(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		require.Len(t, timeline, 2)
		assert.Equal(t, int32(2), timeline[1].GetEscalation().GetLevel())
		paged := timeline[1].GetEscalation().GetPaged()
		require.Len(t, paged, 2)
		assert.Equal(t, bo, paged[0].GetUserId())
		assert.Equal(t, ana, paged[1].GetUserId())
		assert.Equal(t, murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, paged[1].GetVia().GetType())
		assert.Equal(t, outcome.Alert.GetId(), timeline[0].GetAlertId())
	})

	t.Run("records a change without a message, every time", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		acknowledged := joined(outcome.Decision.Incident, "")
		acknowledged.Alert = nil
		acknowledged.Decision.Incident.Status = murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED
		acknowledged.Decision.Incident.AcknowledgedAt = murphy.Now()
		recorded, err := repo.Record(t.Context(), acknowledged)

		require.NoError(t, err)
		assert.True(t, recorded)
		got, err := repo.GetIncident(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, got.GetStatus())
		assert.NotNil(t, got.GetAcknowledgedAt())
	})

	t.Run("hands out due messages once, until their claim expires", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		now := time.Now().UTC()
		outcome.Decision.NextTimer = timer(outcome.IncidentID, now.Add(time.Hour))
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		claimed, err := repo.ClaimDueMessages(t.Context(), now.Add(time.Second), 10, time.Minute)
		require.NoError(t, err)
		require.Len(t, claimed, 1, "the announcement is due now, the timer later")
		assert.Equal(t, incidents.MessageEvent, claimed[0].Kind)
		announced := &murphy.Envelope{}
		require.NoError(t, proto.Unmarshal(claimed[0].Envelope, announced))
		assert.Equal(t, murphy.IncidentVerb_INCIDENT_VERB_CREATED, announced.GetIncident().GetVerb())
		assert.Positive(t, announced.GetIncident().GetCurrent().GetNumber(), "the announcement carries the number the insert gave")

		again, err := repo.ClaimDueMessages(t.Context(), now.Add(2*time.Second), 10, time.Minute)
		require.NoError(t, err)
		assert.Empty(t, again)

		expired, err := repo.ClaimDueMessages(t.Context(), now.Add(2*time.Minute), 10, time.Minute)
		require.NoError(t, err)
		require.Len(t, expired, 1)
		assert.Equal(t, claimed[0].ID, expired[0].ID)

		require.NoError(t, repo.DeleteMessages(t.Context(), []string{claimed[0].ID}))
		later, err := repo.ClaimDueMessages(t.Context(), now.Add(2*time.Hour), 10, time.Minute)
		require.NoError(t, err)
		require.Len(t, later, 1)
		assert.Equal(t, incidents.MessageTimer, later[0].Kind)
	})

	t.Run("cancelling timers keeps the incident's events", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		now := time.Now().UTC()
		outcome.Decision.NextTimer = timer(outcome.IncidentID, now)
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		acknowledged := joined(outcome.Decision.Incident, "")
		acknowledged.Alert = nil
		acknowledged.Decision.Incident.Status = murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED
		acknowledged.Decision.CancelTimers = true
		acknowledged.Decision.Announce = []incidents.Announcement{{Verb: murphy.IncidentVerb_INCIDENT_VERB_ACKNOWLEDGED}}
		_, err = repo.Record(t.Context(), acknowledged)
		require.NoError(t, err)

		claimed, err := repo.ClaimDueMessages(t.Context(), now.Add(time.Second), 10, time.Minute)
		require.NoError(t, err)
		kinds := make([]incidents.MessageKind, len(claimed))
		for i, message := range claimed {
			kinds[i] = message.Kind
		}
		assert.Equal(t, []incidents.MessageKind{incidents.MessageEvent, incidents.MessageEvent}, kinds)
	})

	t.Run("keeps a note with who wrote it", func(t *testing.T) {
		repo := open(t)
		outcome, ana := opened(murphy.NewID(), "disk-full"), murphy.NewID()
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		_, err = repo.Record(t.Context(), &incidents.Change{IncidentID: outcome.IncidentID, Decision: incidents.AddNote(outcome.IncidentID, "Rolled back the deploy", murphy.UserActor(ana), murphy.Now())})

		require.NoError(t, err)
		timeline, err := repo.ListTimeline(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		require.Len(t, timeline, 2)
		assert.Equal(t, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTE, timeline[1].GetType())
		assert.Equal(t, "Rolled back the deploy", timeline[1].GetNote())
		assert.Equal(t, murphy.UserActor(ana), timeline[1].GetActor())
	})

	t.Run("records a message only once", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		again := joined(outcome.Decision.Incident, outcome.MessageID)
		recorded, err := repo.Record(t.Context(), again)

		require.NoError(t, err)
		assert.False(t, recorded)
		timeline, err := repo.ListTimeline(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Len(t, timeline, 1)
	})

	t.Run("refuses a second open incident for the same key", func(t *testing.T) {
		repo := open(t)
		first := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), first)
		require.NoError(t, err)

		second := opened(first.Decision.Incident.GetServiceId(), "disk-full")
		_, err = repo.Record(t.Context(), second)

		assert.ErrorIs(t, err, murphy.ErrConflict)
	})

	t.Run("allows a new incident once the open one is resolved", func(t *testing.T) {
		repo := open(t)
		first := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), first)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), resolved(first.Decision.Incident))
		require.NoError(t, err)

		_, err = repo.Record(t.Context(), opened(first.Decision.Incident.GetServiceId(), "disk-full"))

		assert.NoError(t, err)
	})

	t.Run("refuses an update from a stale version and keeps nothing of it", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), joined(outcome.Decision.Incident, murphy.NewID()))
		require.NoError(t, err)

		stale := resolved(outcome.Decision.Incident)
		stale.Decision.Incident.Version = 1
		_, err = repo.Record(t.Context(), stale)

		assert.ErrorIs(t, err, murphy.ErrConflict)
		got, err := repo.GetIncident(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, got.GetStatus())
		assert.Equal(t, int32(2), got.GetVersion())
		timeline, err := repo.ListTimeline(t.Context(), outcome.IncidentID)
		require.NoError(t, err)
		assert.Len(t, timeline, 2)
		retried, err := repo.Record(t.Context(), joined(got, stale.MessageID))
		require.NoError(t, err)
		assert.True(t, retried, "a refused message must not count as handled")
	})

	t.Run("finds only the open incident for a key", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		serviceID := outcome.Decision.Incident.GetServiceId()
		_, err := repo.FindOpenIncident(t.Context(), serviceID, "disk-full")
		assert.ErrorIs(t, err, murphy.ErrNotFound)

		_, err = repo.Record(t.Context(), outcome)
		require.NoError(t, err)
		found, err := repo.FindOpenIncident(t.Context(), serviceID, "disk-full")
		require.NoError(t, err)
		assert.Equal(t, outcome.IncidentID, found.GetId())

		_, err = repo.Record(t.Context(), resolved(found))
		require.NoError(t, err)
		_, err = repo.FindOpenIncident(t.Context(), serviceID, "disk-full")
		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("lists incidents newest first, filtered by status and service", func(t *testing.T) {
		repo := open(t)
		first, second := opened(murphy.NewID(), "a"), opened(murphy.NewID(), "b")
		_, err := repo.Record(t.Context(), first)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), second)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), resolved(first.Decision.Incident))
		require.NoError(t, err)

		all, err := repo.ListIncidents(t.Context(), incidents.Filter{}, maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{second.IncidentID, first.IncidentID}, ids(all))

		open, err := repo.ListIncidents(t.Context(), incidents.Filter{Statuses: []murphy.IncidentStatus{murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED}}, maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{second.IncidentID}, ids(open))

		ofService, err := repo.ListIncidents(t.Context(), incidents.Filter{ServiceIDs: []string{first.Decision.Incident.GetServiceId()}}, maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{first.IncidentID}, ids(ofService))

		page, err := repo.ListIncidents(t.Context(), incidents.Filter{}, second.IncidentID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{first.IncidentID}, ids(page))
	})

	t.Run("lists incidents by policy, urgency, person paged and when they opened", func(t *testing.T) {
		repo := open(t)
		quiet, paging := opened(murphy.NewID(), "a"), opened(murphy.NewID(), "b")
		quiet.Decision.Incident.Urgency = murphy.Urgency_URGENCY_LOW
		ana := murphy.NewID()
		page := &murphy.TimelinePage{UserId: ana, Via: &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: ana}}
		paging.Decision.Timeline = append(paging.Decision.Timeline, &murphy.TimelineEntry{
			Id: murphy.NewID(), IncidentId: paging.IncidentID, Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED,
			Summary: "level 1", Escalation: &murphy.TimelineEscalation{Level: 1, Round: 1, Paged: []*murphy.TimelinePage{page, page}}, At: murphy.Now(),
		})
		_, err := repo.Record(t.Context(), quiet)
		require.NoError(t, err)
		_, err = repo.Record(t.Context(), paging)
		require.NoError(t, err)
		opening := quiet.Decision.Incident.GetCreatedAt().AsTime()
		before, after := opening.Add(-time.Minute), opening.Add(time.Minute)

		ofPolicy, err := repo.ListIncidents(t.Context(), incidents.Filter{PolicyIDs: []string{quiet.Decision.Incident.GetEscalationPolicyId()}}, maxID, 10)
		require.NoError(t, err)
		low, err := repo.ListIncidents(t.Context(), incidents.Filter{Urgencies: []murphy.Urgency{murphy.Urgency_URGENCY_LOW}}, maxID, 10)
		require.NoError(t, err)
		pagedAna, err := repo.ListIncidents(t.Context(), incidents.Filter{PagedUserIDs: []string{ana}}, maxID, 10)
		require.NoError(t, err)
		openedAfter, err := repo.ListIncidents(t.Context(), incidents.Filter{CreatedAfter: &before}, maxID, 10)
		require.NoError(t, err)
		openedBefore, err := repo.ListIncidents(t.Context(), incidents.Filter{CreatedBefore: &before}, maxID, 10)
		require.NoError(t, err)
		openedLater, err := repo.ListIncidents(t.Context(), incidents.Filter{CreatedAfter: &after}, maxID, 10)
		require.NoError(t, err)

		assert.Equal(t, []string{quiet.IncidentID}, ids(ofPolicy))
		assert.Equal(t, []string{quiet.IncidentID}, ids(low))
		assert.Equal(t, []string{paging.IncidentID}, ids(pagedAna), "once, though paged twice")
		assert.Equal(t, []string{paging.IncidentID, quiet.IncidentID}, ids(openedAfter))
		assert.Empty(t, openedBefore)
		assert.Empty(t, openedLater)
	})

	t.Run("counts open incidents per status and service, leaving out resolved ones", func(t *testing.T) {
		repo := open(t)
		first, second := murphy.NewID(), murphy.NewID()
		openOnFirst, otherOpenOnFirst := opened(first, "a"), opened(first, "b")
		openOnSecond, resolvedOnSecond := opened(second, "c"), opened(second, "d")
		for _, outcome := range []*incidents.Change{openOnFirst, otherOpenOnFirst, openOnSecond, resolvedOnSecond} {
			_, err := repo.Record(t.Context(), outcome)
			require.NoError(t, err)
		}
		_, err := repo.Record(t.Context(), resolved(resolvedOnSecond.Decision.Incident))
		require.NoError(t, err)

		all, err := repo.CountOpenIncidents(t.Context(), incidents.Filter{})
		require.NoError(t, err)
		assert.ElementsMatch(t, []incidents.OpenCount{
			{ServiceID: first, Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Total: 2},
			{ServiceID: second, Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Total: 1},
		}, all)

		ofSecond, err := repo.CountOpenIncidents(t.Context(), incidents.Filter{ServiceIDs: []string{second}})
		require.NoError(t, err)
		assert.ElementsMatch(t, []incidents.OpenCount{
			{ServiceID: second, Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Total: 1},
		}, ofSecond)
	})

	t.Run("tells an incident's policy and whether someone was paged for it", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		ana := murphy.NewID()
		outcome.Decision.Timeline = append(outcome.Decision.Timeline, &murphy.TimelineEntry{
			Id: murphy.NewID(), IncidentId: outcome.IncidentID, Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED, Summary: "level 1", At: murphy.Now(),
			Escalation: &murphy.TimelineEscalation{Level: 1, Round: 1, Paged: []*murphy.TimelinePage{{UserId: ana, Via: &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: ana}}}},
		})
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		policy, anaPaged, err := repo.PolicyOfIncident(t.Context(), outcome.IncidentID, ana)
		require.NoError(t, err)
		_, boPaged, err := repo.PolicyOfIncident(t.Context(), outcome.IncidentID, murphy.NewID())
		require.NoError(t, err)
		_, _, missing := repo.PolicyOfIncident(t.Context(), murphy.NewID(), ana)

		assert.Equal(t, outcome.Decision.Incident.GetEscalationPolicyId(), policy)
		assert.True(t, anaPaged)
		assert.False(t, boPaged)
		assert.ErrorIs(t, missing, murphy.ErrNotFound)
	})

	t.Run("a level's page replaces the assignees, and a page by hand adds to them", func(t *testing.T) {
		repo := open(t)
		outcome, other := opened(murphy.NewID(), "disk-full"), opened(murphy.NewID(), "cpu-high")
		ana, bo, cy := murphy.NewID(), murphy.NewID(), murphy.NewID()
		for _, change := range []*incidents.Change{outcome, other} {
			_, err := repo.Record(t.Context(), change)
			require.NoError(t, err)
		}
		id := outcome.IncidentID
		assign(t, repo, id, &incidents.Assignment{UserIDs: []string{ana, bo}, Replace: true})
		assign(t, repo, id, &incidents.Assignment{UserIDs: []string{bo, cy}})
		assign(t, repo, other.IncidentID, &incidents.Assignment{UserIDs: []string{ana}, Replace: true})

		added, err := repo.AssigneesOf(t.Context(), []string{id, other.IncidentID})
		require.NoError(t, err)
		assign(t, repo, id, &incidents.Assignment{UserIDs: []string{cy}, Replace: true})
		replaced, err := repo.AssigneesOf(t.Context(), []string{id})
		require.NoError(t, err)
		mine, err := repo.ListIncidents(t.Context(), incidents.Filter{AssigneeIDs: []string{cy}}, maxID, 10)
		require.NoError(t, err)
		counted, err := repo.CountOpenIncidents(t.Context(), incidents.Filter{AssigneeIDs: []string{ana}})
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{ana, bo, cy}, added[id], "bo was already assigned and stays once")
		assert.Equal(t, []string{ana}, added[other.IncidentID])
		assert.Equal(t, map[string][]string{id: {cy}}, replaced)
		assert.Equal(t, []string{id}, ids(mine))
		require.Len(t, counted, 1)
		assert.Equal(t, other.Decision.Incident.GetServiceId(), counted[0].ServiceID, "ana is assigned only to the other incident now")
	})

	t.Run("each role has one holder on an incident, and its holders go with the role", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)
		commander, scribe := role("Incident commander"), role("Scribe")
		require.NoError(t, repo.CreateRole(t.Context(), commander))
		require.NoError(t, repo.CreateRole(t.Context(), scribe))
		incident, bo, cy := outcome.Decision.Incident, murphy.NewID(), murphy.NewID()
		hold(t, repo, incident, scribe, bo, "")
		hold(t, repo, incident, commander, bo, "")
		hold(t, repo, incident, commander, cy, bo)

		held, err := repo.RoleHoldersOf(t.Context(), incident.GetId())
		require.NoError(t, err)
		found, holder, paged, err := repo.RoleOnIncident(t.Context(), incident.GetId(), commander.GetId(), bo)
		require.NoError(t, err)
		_, _, _, unknown := repo.RoleOnIncident(t.Context(), incident.GetId(), murphy.NewID(), bo)
		hold(t, repo, incident, scribe, "", bo)
		require.NoError(t, repo.DeleteRole(t.Context(), commander.GetId()))
		left, err := repo.RoleHoldersOf(t.Context(), incident.GetId())
		require.NoError(t, err)
		timeline, err := repo.ListTimeline(t.Context(), incident.GetId())
		require.NoError(t, err)

		assert.Equal(t, []*murphy.IncidentRoleHolder{
			{RoleId: commander.GetId(), RoleName: "Incident commander", UserId: cy},
			{RoleId: scribe.GetId(), RoleName: "Scribe", UserId: bo},
		}, held, "cy replaced bo as commander, in the order the roles were created")
		assert.True(t, proto.Equal(commander, found), "got %v", found)
		assert.Equal(t, cy, holder)
		assert.False(t, paged, "bo holds a role but was never paged")
		assert.ErrorIs(t, unknown, murphy.ErrNotFound)
		assert.Empty(t, left, "the scribe was cleared, and the commander went with its role")
		require.Len(t, timeline, 5)
		assert.Equal(t, "Incident commander", timeline[2].GetRole().GetRoleName(), "the timeline names the role as it was")
	})

	t.Run("an instance is open until its episode resolves, and a new episode is a new instance", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)
		firing, resolved := murphy.AlertStatus_ALERT_STATUS_FIRING, murphy.AlertStatus_ALERT_STATUS_RESOLVED
		incident := alerted(t, repo, outcome.Decision.Incident, "db-1@t1", firing)
		incident = alerted(t, repo, incident, "db-2@t1", firing)
		incident = alerted(t, repo, incident, "db-1@t1", resolved)
		incident = alerted(t, repo, incident, "db-1@t2", firing)
		incident = alerted(t, repo, incident, "db-2@t1", resolved)
		alerted(t, repo, incident, "db-1@t1", firing)

		firingNow, err := repo.OpenInstances(t.Context(), outcome.IncidentID)

		require.NoError(t, err)
		assert.Equal(t, []string{"db-1@t2"}, firingNow, "db-1 fired again as a new episode; its first episode's late firing changes nothing")
	})

	t.Run("tells when the latest firing alert arrived", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)
		later := joined(outcome.Decision.Incident, murphy.NewID())
		later.Alert.ReceivedAt = timestamppb.New(outcome.Alert.GetReceivedAt().AsTime().Add(time.Minute))
		_, err = repo.Record(t.Context(), later)
		require.NoError(t, err)

		latest, err := repo.LatestFiringAt(t.Context(), outcome.IncidentID)

		require.NoError(t, err)
		assert.WithinDuration(t, later.Alert.GetReceivedAt().AsTime(), latest, time.Millisecond)
	})

	t.Run("keeps incident roles with unique names, newest first, until deleted", func(t *testing.T) {
		repo := open(t)
		commander, scribe := role("Incident commander"), role("Scribe")
		require.NoError(t, repo.CreateRole(t.Context(), commander))
		require.NoError(t, repo.CreateRole(t.Context(), scribe))

		duplicate := repo.CreateRole(t.Context(), role("Incident commander"))
		scribe.Name, scribe.Description, scribe.UpdatedAt = "Communications lead", "Updates the status page", murphy.Now()
		require.NoError(t, repo.UpdateRole(t.Context(), scribe))
		scribe.Name = "Incident commander"
		renamedOnto := repo.UpdateRole(t.Context(), scribe)
		scribe.Name = "Communications lead"
		listed, err := repo.ListRoles(t.Context(), maxID, 10)
		require.NoError(t, err)
		require.NoError(t, repo.DeleteRole(t.Context(), commander.GetId()))
		_, deleted := repo.GetRole(t.Context(), commander.GetId())

		assert.ErrorIs(t, duplicate, murphy.ErrConflict)
		assert.ErrorIs(t, renamedOnto, murphy.ErrConflict)
		require.Len(t, listed, 2)
		assert.True(t, proto.Equal(scribe, listed[0]), "got %v", listed[0])
		assert.True(t, proto.Equal(commander, listed[1]), "got %v", listed[1])
		assert.ErrorIs(t, deleted, murphy.ErrNotFound)
		assert.ErrorIs(t, repo.DeleteRole(t.Context(), commander.GetId()), murphy.ErrNotFound)
	})

	t.Run("forgets handled messages older than the purge", func(t *testing.T) {
		repo := open(t)
		outcome := opened(murphy.NewID(), "disk-full")
		_, err := repo.Record(t.Context(), outcome)
		require.NoError(t, err)

		purged, err := repo.PurgeHandledMessages(t.Context(), time.Now().Add(-time.Hour))
		require.NoError(t, err)
		assert.Zero(t, purged)
		purged, err = repo.PurgeHandledMessages(t.Context(), time.Now().Add(time.Hour))
		require.NoError(t, err)
		assert.Equal(t, int64(1), purged)
	})
}

const maxID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

func role(name string) *murphy.IncidentRole {
	now := murphy.Now()
	return &murphy.IncidentRole{Id: murphy.NewID(), Name: name, CreatedAt: now, UpdatedAt: now}
}

func alert(serviceID, dedupKey string, status murphy.AlertStatus) *murphy.Alert {
	return &murphy.Alert{
		Id:            murphy.NewID(),
		IntegrationId: murphy.NewID(),
		ServiceId:     serviceID,
		DedupKey:      dedupKey,
		Status:        status,
		Summary:       dedupKey,
		Labels:        map[string]string{"host": "db-1"},
		ReceivedAt:    murphy.Now(),
	}
}

func entry(incidentID string, kind murphy.TimelineEntryType, a *murphy.Alert) *murphy.TimelineEntry {
	return &murphy.TimelineEntry{Id: murphy.NewID(), IncidentId: incidentID, Type: kind, AlertId: a.GetId(), Summary: a.GetSummary(), At: murphy.Now()}
}

func opened(serviceID, dedupKey string) *incidents.Change {
	now := murphy.Now()
	a := alert(serviceID, dedupKey, murphy.AlertStatus_ALERT_STATUS_FIRING)
	incident := &murphy.Incident{
		Id: murphy.NewID(), ServiceId: serviceID, DedupKey: dedupKey, Title: dedupKey,
		Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Urgency: murphy.Urgency_URGENCY_HIGH,
		Version: 1, CreatedAt: now, UpdatedAt: now,
		EscalationPolicyId: murphy.NewID(), EscalationPolicyVersion: 3,
	}
	return &incidents.Change{
		MessageID: murphy.NewID(), Alert: a, IncidentID: incident.GetId(),
		Decision: &incidents.Decision{
			Incident: incident, Created: true,
			Announce: []incidents.Announcement{{Verb: murphy.IncidentVerb_INCIDENT_VERB_CREATED}},
			Timeline: []*murphy.TimelineEntry{entry(incident.GetId(), murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED, a)},
		},
	}
}

func joined(incident *murphy.Incident, messageID string) *incidents.Change {
	a := alert(incident.GetServiceId(), incident.GetDedupKey(), murphy.AlertStatus_ALERT_STATUS_FIRING)
	updated := &murphy.Incident{
		Id: incident.GetId(), ServiceId: incident.GetServiceId(), DedupKey: incident.GetDedupKey(), Title: incident.GetTitle(),
		Status: incident.GetStatus(), Urgency: incident.GetUrgency(), Version: incident.GetVersion() + 1,
		CreatedAt: incident.GetCreatedAt(), UpdatedAt: murphy.Now(),
		EscalationPolicyId: incident.GetEscalationPolicyId(), EscalationPolicyVersion: incident.GetEscalationPolicyVersion(),
		EscalationLevel: incident.GetEscalationLevel(), EscalationRound: incident.GetEscalationRound(),
	}
	return &incidents.Change{
		MessageID: messageID, Alert: a, IncidentID: incident.GetId(),
		Decision: &incidents.Decision{
			Incident: updated,
			Timeline: []*murphy.TimelineEntry{entry(incident.GetId(), murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ALERTED, a)},
		},
	}
}

func assign(t *testing.T, repo incidents.Repository, incidentID string, assignment *incidents.Assignment) {
	t.Helper()
	_, err := repo.Record(t.Context(), &incidents.Change{IncidentID: incidentID, Decision: &incidents.Decision{Assign: assignment}})
	require.NoError(t, err)
}

func hold(t *testing.T, repo incidents.Repository, incident *murphy.Incident, role *murphy.IncidentRole, userID, holder string) {
	t.Helper()
	decision := incidents.HoldRole(incident, role, userID, holder, murphy.UserActor(murphy.NewID()), murphy.Now())
	_, err := repo.Record(t.Context(), &incidents.Change{IncidentID: incident.GetId(), Decision: decision})
	require.NoError(t, err)
}

func alerted(t *testing.T, repo incidents.Repository, incident *murphy.Incident, instance string, status murphy.AlertStatus) *murphy.Incident {
	t.Helper()
	change := joined(incident, murphy.NewID())
	change.Alert.Instance, change.Alert.Status = instance, status
	_, err := repo.Record(t.Context(), change)
	require.NoError(t, err)
	return change.Decision.Incident
}

func resolved(incident *murphy.Incident) *incidents.Change {
	outcome := joined(incident, murphy.NewID())
	outcome.Alert.Status = murphy.AlertStatus_ALERT_STATUS_RESOLVED
	outcome.Decision.Incident.Status, outcome.Decision.Incident.ResolvedAt = murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED, murphy.Now()
	outcome.Decision.Timeline[0].Type = murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_RESOLVED
	return outcome
}

func ids(list []*murphy.Incident) []string {
	out := make([]string, len(list))
	for i, incident := range list {
		out[i] = incident.GetId()
	}
	return out
}

func timer(incidentID string, due time.Time) *murphy.Timer {
	return &murphy.Timer{Id: murphy.NewID(), IncidentId: incidentID, EscalationLevel: 2, EscalationRound: 1, DueAt: timestamppb.New(due)}
}
