package incidents_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/incidents"
)

const (
	primary = "0195f3a0-0000-7000-8000-00000000000a"
	ana     = "0195f3a0-0000-7000-8000-0000000000a1"
)

func twoLevels() *murphy.EscalationPolicy {
	return &murphy.EscalationPolicy{
		Id: murphy.NewID(), Version: 3, RepeatCount: 1,
		Levels: []*murphy.EscalationLevel{
			{Delay: durationpb.New(5 * time.Minute), Targets: []*murphy.EscalationTarget{{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, Id: primary}}},
			{Delay: durationpb.New(10 * time.Minute), Targets: []*murphy.EscalationTarget{{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: bo}}},
		},
	}
}

func incidentAt(level, round int32) *murphy.Incident {
	return &murphy.Incident{
		Id: murphy.NewID(), Status: murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, Version: 2,
		EscalationPolicyVersion: 3, EscalationLevel: level, EscalationRound: round,
	}
}

func firing() *murphy.Alert {
	return &murphy.Alert{Id: murphy.NewID(), ServiceId: murphy.NewID(), DedupKey: "disk-full", Status: murphy.AlertStatus_ALERT_STATUS_FIRING, Summary: "Disk almost full"}
}

func verbs(decision *incidents.Decision) []murphy.IncidentVerb {
	out := make([]murphy.IncidentVerb, len(decision.Announce))
	for i, announcement := range decision.Announce {
		out[i] = announcement.Verb
	}
	return out
}

func entries(decision *incidents.Decision) []murphy.TimelineEntryType {
	out := make([]murphy.TimelineEntryType, len(decision.Timeline))
	for i, entry := range decision.Timeline {
		out[i] = entry.GetType()
	}
	return out
}

func TestAnIncidentOpensOnItsFirstLevel(t *testing.T) {
	policy := twoLevels()
	service := &murphy.Service{Urgency: murphy.Urgency_URGENCY_LOW, EscalationPolicyId: policy.GetId()}

	decision := incidents.OpenIncident(firing(), service, policy, murphy.Now())

	opened := decision.Incident
	assert.True(t, decision.Created)
	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, opened.GetStatus())
	assert.Equal(t, murphy.Urgency_URGENCY_LOW, opened.GetUrgency())
	assert.Equal(t, "Disk almost full", opened.GetTitle())
	assert.Equal(t, int32(3), opened.GetEscalationPolicyVersion())
	assert.Equal(t, []int32{1, 1}, []int32{opened.GetEscalationLevel(), opened.GetEscalationRound()})
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_CREATED, murphy.IncidentVerb_INCIDENT_VERB_ESCALATED}, verbs(decision))
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED}, entries(decision))
	assert.Equal(t, []int32{2, 1}, []int32{decision.NextTimer.GetEscalationLevel(), decision.NextTimer.GetEscalationRound()}, "the next level")
	assert.WithinDuration(t, time.Now().Add(5*time.Minute), decision.NextTimer.GetDueAt().AsTime(), time.Second, "after the first level's delay")
}

func TestAnIncidentWhosePolicyIsGoneOpensWithoutPaging(t *testing.T) {
	decision := incidents.OpenIncident(firing(), &murphy.Service{}, nil, murphy.Now())

	assert.True(t, decision.Incident.GetEscalationExhausted())
	assert.Nil(t, decision.NextTimer)
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_CREATED}, verbs(decision))
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATION_EXHAUSTED}, entries(decision))
}

func TestAnIncidentOpenedByHandPagesLikeOneOpenedByAnAlert(t *testing.T) {
	policy := twoLevels()
	service := &murphy.Service{Id: murphy.NewID(), Urgency: murphy.Urgency_URGENCY_LOW, EscalationPolicyId: policy.GetId()}

	decision := incidents.OpenIncidentByHand(&murphy.Incident{Title: "Checkout is slow"}, service, policy, murphy.UserActor(ana), murphy.Now())

	opened := decision.Incident
	assert.True(t, decision.Created)
	assert.Equal(t, service.GetId(), opened.GetServiceId())
	assert.Equal(t, "Checkout is slow", opened.GetTitle())
	assert.Equal(t, murphy.Urgency_URGENCY_LOW, opened.GetUrgency(), "the service's urgency")
	assert.Equal(t, opened.GetId(), opened.GetDedupKey(), "no alert can join it")
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_CREATED, murphy.IncidentVerb_INCIDENT_VERB_ESCALATED}, verbs(decision))
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED}, entries(decision))
	assert.Equal(t, murphy.UserActor(ana), decision.Timeline[0].GetActor())
	assert.Equal(t, []int32{2, 1}, []int32{decision.NextTimer.GetEscalationLevel(), decision.NextTimer.GetEscalationRound()})
}

func TestAnIncidentOpenedByHandCanBeMoreUrgentThanItsService(t *testing.T) {
	service := &murphy.Service{Id: murphy.NewID(), Urgency: murphy.Urgency_URGENCY_LOW}

	decision := incidents.OpenIncidentByHand(&murphy.Incident{Title: "Checkout is down", Urgency: murphy.Urgency_URGENCY_HIGH}, service, twoLevels(), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, murphy.Urgency_URGENCY_HIGH, decision.Incident.GetUrgency())
}

func TestANoteOnlyAddsToTheTimeline(t *testing.T) {
	incident := murphy.NewID()

	decision := incidents.AddNote(incident, "Rolled back the deploy", murphy.UserActor(ana), murphy.Now())

	assert.Nil(t, decision.Incident, "the incident doesn't change")
	assert.Empty(t, decision.Announce, "nobody is told")
	require.Len(t, decision.Timeline, 1)
	assert.Equal(t, incident, decision.Timeline[0].GetIncidentId())
	assert.Equal(t, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTE, decision.Timeline[0].GetType())
	assert.Equal(t, "Rolled back the deploy", decision.Timeline[0].GetNote())
	assert.Equal(t, murphy.UserActor(ana), decision.Timeline[0].GetActor())
}

func TestAnAlertJoinsAnIncidentWhileAnythingStillFires(t *testing.T) {
	incident := incidentAt(1, 1)

	decision := incidents.ReceiveAlert(incident, firing(), true, murphy.Now())

	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, decision.Incident.GetStatus())
	assert.Equal(t, int32(3), decision.Incident.GetVersion())
	assert.False(t, decision.CancelTimers)
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_UPDATED}, verbs(decision))
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ALERTED}, entries(decision))
}

func TestTheLastResolveResolvesTheIncident(t *testing.T) {
	incident := incidentAt(1, 1)

	decision := incidents.ReceiveAlert(incident, firing(), false, murphy.Now())

	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED, decision.Incident.GetStatus())
	assert.NotNil(t, decision.Incident.GetResolvedAt())
	assert.True(t, decision.CancelTimers)
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_RESOLVED}, verbs(decision))
	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, decision.Announce[0].Previous.GetStatus())
}

func TestATimerMovesTheIncidentToTheNextLevel(t *testing.T) {
	incident := incidentAt(1, 1)

	decision := incidents.ExpireTimer(incident, &murphy.Timer{EscalationLevel: 2, EscalationRound: 1}, twoLevels(), murphy.Now())

	assert.Equal(t, []int32{2, 1}, []int32{decision.Incident.GetEscalationLevel(), decision.Incident.GetEscalationRound()})
	assert.Empty(t, decision.Timeline, "whom the level reached is recorded when its page comes back")
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_ESCALATED}, verbs(decision))
	assert.Equal(t, []int32{1, 2}, []int32{decision.NextTimer.GetEscalationLevel(), decision.NextTimer.GetEscalationRound()}, "after the last level, back to the first")
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), decision.NextTimer.GetDueAt().AsTime(), time.Second)
}

func TestEscalationIsExhaustedAfterItsRepeats(t *testing.T) {
	incident := incidentAt(2, 2)

	decision := incidents.ExpireTimer(incident, &murphy.Timer{}, twoLevels(), murphy.Now())

	assert.True(t, decision.Incident.GetEscalationExhausted())
	assert.True(t, decision.CancelTimers)
	assert.Nil(t, decision.NextTimer)
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATION_EXHAUSTED}, entries(decision))
}

func TestEscalatingNowPagesTheNextLevelAndRestartsItsDelay(t *testing.T) {
	decision := incidents.EscalateIncident(incidentAt(1, 1), twoLevels(), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, []int32{2, 1}, []int32{decision.Incident.GetEscalationLevel(), decision.Incident.GetEscalationRound()})
	assert.True(t, decision.CancelTimers, "the current level's timer no longer applies")
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_ESCALATED}, verbs(decision))
	assert.Equal(t, []int32{1, 2}, []int32{decision.NextTimer.GetEscalationLevel(), decision.NextTimer.GetEscalationRound()}, "the repeat after the last level")
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), decision.NextTimer.GetDueAt().AsTime(), time.Second, "after the second level's delay")
	require.Len(t, decision.Timeline, 1)
	assert.Equal(t, murphy.UserActor(ana), decision.Timeline[0].GetActor())
	assert.Equal(t, int32(2), decision.Timeline[0].GetEscalation().GetLevel())
}

func TestEscalatingAnAcknowledgedIncidentTriggersItAgain(t *testing.T) {
	acknowledged := incidentAt(1, 1)
	acknowledged.Status, acknowledged.AcknowledgedAt = murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, murphy.Now()

	decision := incidents.EscalateIncident(acknowledged, twoLevels(), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, decision.Incident.GetStatus())
	assert.Nil(t, decision.Incident.GetAcknowledgedAt())
	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, decision.Announce[0].Previous.GetStatus())
}

func TestEscalatingFromTheLastLevelStartsTheRepeat(t *testing.T) {
	decision := incidents.EscalateIncident(incidentAt(2, 1), twoLevels(), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, []int32{1, 2}, []int32{decision.Incident.GetEscalationLevel(), decision.Incident.GetEscalationRound()})
}

func TestThereIsNothingToEscalateToOnceTheRepeatsAreUsedOrTheIncidentIsResolved(t *testing.T) {
	resolved := incidentAt(1, 1)
	resolved.Status = murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED

	assert.Nil(t, incidents.EscalateIncident(incidentAt(2, 2), twoLevels(), murphy.UserActor(ana), murphy.Now()))
	assert.Nil(t, incidents.EscalateIncident(resolved, twoLevels(), murphy.UserActor(ana), murphy.Now()))
	assert.Nil(t, incidents.EscalateIncident(incidentAt(1, 1), nil, murphy.UserActor(ana), murphy.Now()), "the policy is gone")
}

func TestATimerThatIsNoLongerNeededDecidesNothing(t *testing.T) {
	acknowledged := incidentAt(1, 1)
	acknowledged.Status = murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED
	for name, test := range map[string]struct {
		incident *murphy.Incident
		timer    *murphy.Timer
	}{
		"incident acknowledged": {acknowledged, &murphy.Timer{EscalationLevel: 2, EscalationRound: 1}},
		"step already taken":    {incidentAt(2, 1), &murphy.Timer{EscalationLevel: 2, EscalationRound: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Nil(t, incidents.ExpireTimer(test.incident, test.timer, twoLevels(), murphy.Now()))
		})
	}
}

func page(level, round int32, reached ...*murphy.PageRecipient) *murphy.Page {
	return &murphy.Page{EscalationLevel: level, EscalationRound: round, Reached: reached}
}

func TestAPageRecordsWhomItReached(t *testing.T) {
	incident := incidentAt(1, 1)
	via := &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, Id: primary}

	decision := incidents.RecordPage(incident, page(1, 1, &murphy.PageRecipient{UserId: ana, Via: via, ContactMethods: 2}), twoLevels(), murphy.Now())

	assert.Nil(t, decision.Incident, "the incident stays on its level")
	require.Len(t, decision.Timeline, 1)
	assert.Equal(t, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED, decision.Timeline[0].GetType())
	assert.Equal(t, ana, decision.Timeline[0].GetEscalation().GetPaged()[0].GetUserId())
	assert.Equal(t, primary, decision.Timeline[0].GetEscalation().GetPaged()[0].GetVia().GetId())
}

func TestAPageIsOnTheTimelineWhenItWasCreated(t *testing.T) {
	created := page(1, 1, &murphy.PageRecipient{UserId: ana})
	created.CreatedAt = murphy.Now()

	decision := incidents.RecordPage(incidentAt(1, 1), created, twoLevels(), timestamppb.New(created.GetCreatedAt().AsTime().Add(time.Second)))

	assert.Equal(t, created.GetCreatedAt().AsTime(), decision.Timeline[0].GetAt().AsTime(), "the level comes before what its notifications did")
	assert.Equal(t, created.GetCreatedAt().AsTime(), decision.Timeline[1].GetAt().AsTime())
}

func TestSomeoneReachedWithoutContactMethodsIsOnTheTimeline(t *testing.T) {
	decision := incidents.RecordPage(incidentAt(1, 1), page(1, 1, &murphy.PageRecipient{UserId: ana}), twoLevels(), murphy.Now())

	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED}, entries(decision))
	assert.Equal(t, ana, decision.Timeline[1].GetNotification().GetUserId())
}

func TestAPageThatReachedNobodyMovesOnAtOnce(t *testing.T) {
	empty := page(1, 1)
	empty.Unreached = []*murphy.EscalationTarget{{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, Id: primary}}

	decision := incidents.RecordPage(incidentAt(1, 1), empty, twoLevels(), murphy.Now())

	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATION_SKIPPED}, entries(decision))
	assert.Equal(t, primary, decision.Timeline[0].GetEscalation().GetReachedNobody()[0].GetId())
	assert.Equal(t, int32(2), decision.Incident.GetEscalationLevel())
	assert.True(t, decision.CancelTimers, "the timer for the level it moved to is no longer needed")
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_ESCALATED}, verbs(decision))
	assert.Equal(t, int32(1), decision.NextTimer.GetEscalationLevel())
}

func TestAPageByHandGoesOnTheTimelineWithWhoAskedAndWhy(t *testing.T) {
	asked := &murphy.Page{
		Manual:  &murphy.ManualPage{Actor: murphy.UserActor(ana), Message: "Can you look at the database?"},
		Reached: []*murphy.PageRecipient{{UserId: bo, Via: &murphy.EscalationTarget{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: bo}}},
	}

	decision := incidents.RecordPage(incidentAt(1, 1), asked, twoLevels(), murphy.Now())

	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_PAGED, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED}, entries(decision), "bo has no contact methods")
	assert.Equal(t, murphy.UserActor(ana), decision.Timeline[0].GetActor())
	assert.Equal(t, "Can you look at the database?", decision.Timeline[0].GetNote())
	assert.Equal(t, bo, decision.Timeline[0].GetEscalation().GetPaged()[0].GetUserId(), "so bo can respond")
}

func TestAPageByHandThatReachedNobodyLeavesTheEscalationAlone(t *testing.T) {
	asked := &murphy.Page{
		Manual:    &murphy.ManualPage{Actor: murphy.UserActor(ana)},
		Unreached: []*murphy.EscalationTarget{{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE, Id: primary}},
	}

	decision := incidents.RecordPage(incidentAt(1, 1), asked, twoLevels(), murphy.Now())

	assert.Nil(t, decision.Incident)
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_PAGED}, entries(decision))
}

func TestAnEmptyPageForALevelAlreadyLeftOnlyRecordsIt(t *testing.T) {
	decision := incidents.RecordPage(incidentAt(2, 1), page(1, 1), twoLevels(), murphy.Now())

	assert.Nil(t, decision.Incident)
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATION_SKIPPED}, entries(decision))
}

func TestAcknowledgingCancelsTimersAndAnnouncesIt(t *testing.T) {
	decision := incidents.AcknowledgeIncident(incidentAt(1, 1), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, decision.Incident.GetStatus())
	assert.NotNil(t, decision.Incident.GetAcknowledgedAt())
	assert.True(t, decision.CancelTimers)
	assert.Equal(t, []murphy.IncidentVerb{murphy.IncidentVerb_INCIDENT_VERB_ACKNOWLEDGED}, verbs(decision))
	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_TRIGGERED, decision.Announce[0].Previous.GetStatus())
}

func TestAResolvedIncidentCantBeAcknowledgedOrResolvedAgain(t *testing.T) {
	resolved := incidentAt(1, 1)
	resolved.Status = murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED

	assert.Nil(t, incidents.AcknowledgeIncident(resolved, murphy.UserActor(ana), murphy.Now()))
	assert.Nil(t, incidents.ResolveIncident(resolved, murphy.UserActor(ana), murphy.Now()))
}

func TestAcknowledgingAnAcknowledgedIncidentOnlyAddsToTheTimeline(t *testing.T) {
	acknowledged := incidentAt(1, 1)
	acknowledged.Status, acknowledged.AcknowledgedAt = murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, murphy.Now()
	first := acknowledged.GetAcknowledgedAt()

	decision := incidents.AcknowledgeIncident(acknowledged, murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ACKNOWLEDGED}, entries(decision))
	assert.Equal(t, murphy.UserActor(ana), decision.Timeline[0].GetActor())
	assert.Empty(t, decision.Announce, "nobody is told again")
	assert.False(t, decision.CancelTimers)
	assert.Equal(t, murphy.IncidentStatus_INCIDENT_STATUS_ACKNOWLEDGED, decision.Incident.GetStatus())
	assert.Equal(t, first, decision.Incident.GetAcknowledgedAt(), "the incident keeps its first acknowledgement")
}

func TestWhoAcknowledgesOrResolvesGoesOnTheTimeline(t *testing.T) {
	acknowledged := incidents.AcknowledgeIncident(incidentAt(1, 1), murphy.UserActor(ana), murphy.Now())
	resolved := incidents.ResolveIncident(incidentAt(1, 1), murphy.UserActor(ana), murphy.Now())

	assert.Equal(t, murphy.UserActor(ana), acknowledged.Timeline[0].GetActor())
	assert.Equal(t, murphy.UserActor(ana), resolved.Timeline[0].GetActor())
}

func TestANotificationOutcomeGoesOnTheTimeline(t *testing.T) {
	notification := &murphy.Notification{
		Id: murphy.NewID(), Reason: murphy.NotificationReason_NOTIFICATION_REASON_PAGED, Incident: &murphy.Incident{Id: murphy.NewID()}, UserId: ana,
		ContactMethod: &murphy.ContactMethod{Id: murphy.NewID(), Type: murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK}, Failure: "the receiver answered 410",
	}

	decision := incidents.NotificationOutcome(notification, true)

	assert.Nil(t, decision.Incident, "an outcome changes only the timeline")
	require.Len(t, decision.Timeline, 1)
	entry := decision.Timeline[0]
	assert.Equal(t, murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED, entry.GetType())
	assert.Equal(t, "Page by webhook failed: the receiver answered 410", entry.GetSummary())
	assert.Equal(t, notification.GetContactMethod().GetId(), entry.GetNotification().GetContactMethodId())
}

func TestTellingSomeoneItWasAcknowledgedOrResolvedStaysOffTheTimelineUnlessItFails(t *testing.T) {
	notification := func(reason murphy.NotificationReason) *murphy.Notification {
		return &murphy.Notification{
			Id: murphy.NewID(), Reason: reason, Incident: &murphy.Incident{Id: murphy.NewID()}, UserId: ana,
			ContactMethod: &murphy.ContactMethod{Id: murphy.NewID(), Type: murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK}, Failure: "the receiver answered 503",
		}
	}

	acknowledged := incidents.NotificationOutcome(notification(murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED), false)
	resolved := incidents.NotificationOutcome(notification(murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED), false)
	failed := incidents.NotificationOutcome(notification(murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED), true)
	paged := incidents.NotificationOutcome(notification(murphy.NotificationReason_NOTIFICATION_REASON_PAGED), false)

	assert.Nil(t, acknowledged)
	assert.Nil(t, resolved)
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED}, entries(failed), "a follow-up that couldn't be delivered is worth knowing")
	assert.Equal(t, []murphy.TimelineEntryType{murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFIED}, entries(paged), "who a page reached always stays")
}

func named(actor *murphy.Actor) string {
	return map[string]string{"user/ana": "Ana", "user/bo": "Bo", "user/cy": "Cy", "service_account/deploys": "deploys"}[actor.GetType().Text()+"/"+actor.GetId()]
}

func notifiedEntry(kind murphy.TimelineEntryType, reason murphy.NotificationReason, channel murphy.ContactMethodType, failure string) *murphy.TimelineEntry {
	return &murphy.TimelineEntry{Type: kind, Summary: "stored", Notification: &murphy.TimelineNotification{Reason: reason, UserId: "ana", Channel: channel, Failure: failure}}
}

func TestANotificationSaysWhoWasReachedAndHow(t *testing.T) {
	paged := notifiedEntry(murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFIED, murphy.NotificationReason_NOTIFICATION_REASON_PAGED, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK, "")
	told := notifiedEntry(murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFIED, murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED, murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH, "")
	failed := notifiedEntry(murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED, murphy.NotificationReason_NOTIFICATION_REASON_PAGED, murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH, "the phone is no longer registered for pushes")
	unreachable := notifiedEntry(murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTIFICATION_FAILED, murphy.NotificationReason_NOTIFICATION_REASON_PAGED, murphy.ContactMethodType_CONTACT_METHOD_TYPE_UNSPECIFIED, "the user has no working contact methods")

	assert.Equal(t, "Paged Ana by webhook", incidents.Summary(paged, named))
	assert.Equal(t, "Told Ana by push that it was acknowledged", incidents.Summary(told, named))
	assert.Equal(t, "Couldn't page Ana by push: the phone is no longer registered for pushes", incidents.Summary(failed, named))
	assert.Equal(t, "Couldn't page Ana: the user has no working contact methods", incidents.Summary(unreachable, named))
}

func TestALevelNamesEveryoneItPagedOnce(t *testing.T) {
	escalated := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED, Escalation: &murphy.TimelineEscalation{
		Level: 2, Round: 2, Paged: []*murphy.TimelinePage{{UserId: "ana"}, {UserId: "bo"}, {UserId: "ana"}, {UserId: "cy"}},
	}}

	assert.Equal(t, "Level 2 paged Ana, Bo and Cy, round 2", incidents.Summary(escalated, named))
}

func TestWhoActedAndSomeoneDeletedAreNamed(t *testing.T) {
	acknowledged := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ACKNOWLEDGED, Actor: murphy.UserActor("bo")}
	resolved := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_RESOLVED, Actor: murphy.UserActor("someone-deleted")}
	byScript := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ACKNOWLEDGED, Actor: murphy.ServiceAccountActor("deploys")}

	assert.Equal(t, "Acknowledged by Bo", incidents.Summary(acknowledged, named))
	assert.Equal(t, "Resolved by someone since deleted", incidents.Summary(resolved, named))
	assert.Equal(t, "Acknowledged by deploys", incidents.Summary(byScript, named), "a service account is named like a person")
}

func TestWhoOpenedEscalatedPagedOrAddedANoteIsNamed(t *testing.T) {
	opened := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED, Actor: murphy.UserActor("bo")}
	noted := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_NOTE, Actor: murphy.UserActor("ana"), Note: "Rolled back"}
	byAlert := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_TRIGGERED, Summary: "Disk almost full"}

	assert.Equal(t, "Opened by Bo", incidents.Summary(opened, named))
	assert.Equal(t, "Ana paged Bo and Cy", incidents.Summary(&murphy.TimelineEntry{
		Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_PAGED, Actor: murphy.UserActor("ana"), Escalation: &murphy.TimelineEscalation{Paged: []*murphy.TimelinePage{{UserId: "bo"}, {UserId: "cy"}}},
	}, named))
	assert.Equal(t, "Ana paged, but it reached nobody", incidents.Summary(&murphy.TimelineEntry{
		Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_PAGED, Actor: murphy.UserActor("ana"), Escalation: &murphy.TimelineEscalation{},
	}, named))
	assert.Equal(t, "Escalated to level 2 by Ana", incidents.Summary(&murphy.TimelineEntry{
		Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATED, Actor: murphy.UserActor("ana"), Escalation: &murphy.TimelineEscalation{Level: 2, Round: 1},
	}, named))
	assert.Equal(t, "Ana added a note", incidents.Summary(noted, named))
	assert.Equal(t, "Disk almost full", incidents.Summary(byAlert, named), "an alert's incident keeps the alert's summary")
}

func TestEntriesWithoutPeopleKeepTheirStoredSummary(t *testing.T) {
	exhausted := &murphy.TimelineEntry{Type: murphy.TimelineEntryType_TIMELINE_ENTRY_TYPE_ESCALATION_EXHAUSTED, Summary: "Escalation is exhausted: every level and repeat was paged"}

	assert.Equal(t, "Escalation is exhausted: every level and repeat was paged", incidents.Summary(exhausted, named))
}

func TestATestPageNeverReachesAnIncident(t *testing.T) {
	test := &murphy.Notification{Id: murphy.NewID(), Reason: murphy.NotificationReason_NOTIFICATION_REASON_TEST, TestId: murphy.NewID(), Failure: "the receiver answered 503"}

	assert.Nil(t, incidents.NotificationOutcome(test, false))
	assert.Nil(t, incidents.NotificationOutcome(test, true))
}

func TestSomeoneWhoMayRespondCanDoWhatTheIncidentsStateAllows(t *testing.T) {
	resolved, exhausted := incidentAt(1, 1), incidentAt(2, 2)
	resolved.Status = murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED
	exhausted.EscalationExhausted = true

	assert.Equal(t, incidents.Actions{Acknowledge: true, Resolve: true, Escalate: true, AddResponders: true, AddNote: true, SetRoles: true}, incidents.ActionsFor(incidentAt(1, 1), true))
	assert.Equal(t, incidents.Actions{Acknowledge: true, Resolve: true, AddResponders: true, AddNote: true, SetRoles: true}, incidents.ActionsFor(exhausted, true), "nothing left to escalate to")
	assert.Equal(t, incidents.Actions{AddNote: true}, incidents.ActionsFor(resolved, true), "a resolved incident takes only notes")
	assert.Equal(t, incidents.Actions{}, incidents.ActionsFor(incidentAt(1, 1), false))
}

func TestTheCurrentLevelsPageAssignsWhoeverItReached(t *testing.T) {
	decision := incidents.RecordPage(incidentAt(2, 1), page(2, 1, &murphy.PageRecipient{UserId: bo}, &murphy.PageRecipient{UserId: ana}), twoLevels(), murphy.Now())

	assert.Equal(t, &incidents.Assignment{UserIDs: []string{bo, ana}, Replace: true}, decision.Assign, "escalating moves the assignment")
}

func TestALevelThatReachedNobodyLeavesNobodyAssigned(t *testing.T) {
	decision := incidents.RecordPage(incidentAt(1, 1), page(1, 1), twoLevels(), murphy.Now())

	assert.Equal(t, &incidents.Assignment{UserIDs: []string{}, Replace: true}, decision.Assign)
}

func TestAPageForALevelAlreadyLeftAssignsNobody(t *testing.T) {
	decision := incidents.RecordPage(incidentAt(2, 1), page(1, 1, &murphy.PageRecipient{UserId: ana}), twoLevels(), murphy.Now())

	assert.Nil(t, decision.Assign)
}

func TestAPageByHandAddsWhoeverItReachedToTheAssignees(t *testing.T) {
	asked := &murphy.Page{Manual: &murphy.ManualPage{Actor: murphy.UserActor(ana)}, Reached: []*murphy.PageRecipient{{UserId: bo}}}

	decision := incidents.RecordPage(incidentAt(1, 1), asked, twoLevels(), murphy.Now())

	assert.Equal(t, &incidents.Assignment{UserIDs: []string{bo}}, decision.Assign)
}

func commander() *murphy.IncidentRole {
	return &murphy.IncidentRole{Id: murphy.NewID(), Name: "Incident commander"}
}

func TestGivingARoleRecordsWhoHeldItBefore(t *testing.T) {
	role := commander()

	decision := incidents.HoldRole(incidentAt(1, 1), role, "cy", "bo", murphy.UserActor("ana"), murphy.Now())

	assert.Equal(t, &incidents.Holding{RoleID: role.GetId(), UserID: "cy"}, decision.Hold)
	require.Len(t, decision.Timeline, 1)
	assert.Equal(t, &murphy.TimelineRole{RoleId: role.GetId(), RoleName: "Incident commander", UserId: "cy", PreviousUserId: "bo"}, decision.Timeline[0].GetRole())
	assert.Equal(t, "Ana made Cy Incident commander", incidents.Summary(decision.Timeline[0], named))
}

func TestGivingARoleToWhoeverHoldsItChangesNothing(t *testing.T) {
	assert.Nil(t, incidents.HoldRole(incidentAt(1, 1), commander(), "bo", "bo", murphy.UserActor("ana"), murphy.Now()))
	assert.Nil(t, incidents.HoldRole(incidentAt(1, 1), commander(), "", "", murphy.UserActor("ana"), murphy.Now()), "clearing a role nobody holds")
}

func TestClearingARoleSaysWhoLostIt(t *testing.T) {
	role := commander()

	decision := incidents.HoldRole(incidentAt(1, 1), role, "", "bo", murphy.UserActor("ana"), murphy.Now())

	assert.Equal(t, &incidents.Holding{RoleID: role.GetId()}, decision.Hold)
	assert.Equal(t, "Ana removed Bo as Incident commander", incidents.Summary(decision.Timeline[0], named))
}

func TestARoleForSomeoneNotYetPagedPagesThem(t *testing.T) {
	notPaged := incidents.RolePage(commander(), "bo", false, murphy.UserActor("ana"))

	assert.Equal(t, []*murphy.EscalationTarget{{Type: murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_USER, Id: "bo"}}, notPaged.GetTargets())
	assert.Equal(t, "You're the Incident commander on this incident.", notPaged.GetMessage())
	assert.Nil(t, incidents.RolePage(commander(), "bo", true, murphy.UserActor("ana")), "someone already paged is not paged again")
}

func TestALinkActsOnlyForAnActivePersonOnAnOpenIncident(t *testing.T) {
	resolved := incidentAt(1, 1)
	resolved.Number, resolved.Status = 14, murphy.IncidentStatus_INCIDENT_STATUS_RESOLVED

	assert.NoError(t, incidents.LinkRefusal(incidentAt(1, 1), true))
	assert.ErrorContains(t, incidents.LinkRefusal(incidentAt(1, 1), false), "no longer active")
	assert.ErrorContains(t, incidents.LinkRefusal(resolved, true), "#14 is already resolved")
}
