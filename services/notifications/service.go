package notifications

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/messaging"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
)

type Repository interface {
	Record(ctx context.Context, change *Change) (recorded bool, err error)
	RecipientsOf(ctx context.Context, incidentID string) ([]string, error)
	ClaimDueMessages(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]*ScheduledMessage, error)
	DeleteMessages(ctx context.Context, ids []string) error
	PurgeHandledMessages(ctx context.Context, before time.Time) (int64, error)
	GetEmailProvider(ctx context.Context) (*murphy.EmailProvider, error)
	SetEmailProvider(ctx context.Context, provider *murphy.EmailProvider) error
	DeleteEmailProvider(ctx context.Context) error
	RecordEmailProviderCheck(ctx context.Context, provider *murphy.EmailProvider) error
	GetTestPage(ctx context.Context, id, userID string) (*TestPage, error)
	ShiftCheckedUntil(ctx context.Context, now time.Time) (time.Time, error)
}

type Policies interface {
	GetPolicyVersion(ctx context.Context, id string, version int32) (*murphy.EscalationPolicy, error)
}

type OnCall interface {
	WhoIsOnCall(ctx context.Context, scheduleIDs []string, at time.Time) (map[string]string, error)
	AllShifts(ctx context.Context, from, to time.Time) ([]*murphy.Shift, error)
	ShiftsWithout(ctx context.Context, override *murphy.Override) (scheduleName string, _ []*murphy.Shift, err error)
}

type People interface {
	ActiveUsers(ctx context.Context, ids []string) (map[string]bool, error)
	ActiveUserTimeZones(ctx context.Context, ids []string) (map[string]string, error)
	UserNames(ctx context.Context, ids []string) (map[string]string, error)
	ContactMethodsOfUsers(ctx context.Context, userIDs []string) (map[string][]*murphy.ContactMethod, error)
	NotificationRulesOfUsers(ctx context.Context, userIDs []string, urgency murphy.Urgency) (map[string]*murphy.NotificationRule, error)
	ContactMethodsFor(ctx context.Context, userIDs []string, kind murphy.NotificationKind) (map[string][]*murphy.ContactMethod, error)
	DisableContactMethod(ctx context.Context, method *murphy.ContactMethod, reason string, at time.Time) error
}

type Limiter interface {
	Hit(ctx context.Context, key string, window time.Duration) (int64, error)
}

type Change struct {
	MessageID     string
	Page          *murphy.Page
	Notifications []*murphy.Notification
	Outcome       *murphy.Notification
	Messages      []*ScheduledMessage
	StopWaiting   string
	ShiftCheck    *ShiftCheck
}

type ShiftCheck struct {
	Previously time.Time
	Until      time.Time
}

type ScheduledMessage struct {
	ID       string
	DueAt    time.Time
	Envelope []byte
	Waiting  *murphy.Notification
}

const (
	HandledRetention  = 7 * 24 * time.Hour
	FollowUpDeadline  = 5 * time.Minute
	TestPageInterval  = time.Minute
	ShiftReminderLead = time.Hour
	ShiftCatchUp      = 10 * time.Minute
	shiftLookAround   = 7 * 24 * time.Hour
)

type Service struct {
	repo     Repository
	policies Policies
	oncall   OnCall
	people   People
	limiter  Limiter
	versions sync.Map
}

func New(repo Repository, policies Policies, oncall OnCall, people People, limiter Limiter) *Service {
	return &Service{repo: repo, policies: policies, oncall: oncall, people: people, limiter: limiter}
}

func (s *Service) IncidentEscalated(ctx context.Context, messageID string, incident *murphy.Incident) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx,
		telemetry.WithField("incident.id", incident.GetId()),
		telemetry.WithField("escalation.level", incident.GetEscalationLevel()),
		telemetry.WithField("escalation.round", incident.GetEscalationRound()),
	)
	defer span.End(&err)

	policy, err := s.policyVersion(ctx, incident.GetEscalationPolicyId(), incident.GetEscalationPolicyVersion())
	if err != nil {
		return fmt.Errorf("get the incident's escalation policy version: %w", err)
	}
	level := incident.GetEscalationLevel()
	if level < 1 || int(level) > len(policy.GetLevels()) {
		return messaging.Reject(fmt.Errorf("escalation level %d is not in policy version %d", level, policy.GetVersion()))
	}
	now := murphy.Now()
	page := &murphy.Page{
		Id: murphy.NewID(), Incident: incident, EscalationLevel: level, EscalationRound: incident.GetEscalationRound(), CreatedAt: now,
	}
	nextLevelDue := now.AsTime().Add(policy.GetLevels()[level-1].GetDelay().AsDuration())
	if err := s.reach(ctx, page, policy.GetLevels()[level-1].GetTargets(), now.AsTime()); err != nil {
		return err
	}
	change, err := s.paged(ctx, page, func(due time.Time) *timestamppb.Timestamp {
		if due.Before(nextLevelDue) {
			return timestamppb.New(nextLevelDue)
		}
		return timestamppb.New(due.Add(FollowUpDeadline))
	})
	if err != nil {
		return err
	}
	change.MessageID = messageID
	return s.record(ctx, change)
}

func (s *Service) PageByHand(ctx context.Context, incident *murphy.Incident, manual *murphy.ManualPage) (_ *murphy.Page, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", incident.GetId()))
	defer span.End(&err)

	if err := manual.Validate(); err != nil {
		return nil, err
	}
	if !incident.Open() {
		return nil, &murphy.FieldError{Field: "incident", Reason: "a resolved incident can't page anyone"}
	}
	now := murphy.Now()
	page := &murphy.Page{Id: murphy.NewID(), Incident: incident, CreatedAt: now, Manual: manual}
	if err := s.reach(ctx, page, manual.GetTargets(), now.AsTime()); err != nil {
		return nil, err
	}
	change, err := s.paged(ctx, page, func(due time.Time) *timestamppb.Timestamp {
		return timestamppb.New(due.Add(FollowUpDeadline))
	})
	if err != nil {
		return nil, err
	}
	return page, s.record(ctx, change)
}

func (s *Service) paged(ctx context.Context, page *murphy.Page, deadline func(due time.Time) *timestamppb.Timestamp) (*Change, error) {
	incident, now := page.GetIncident(), page.GetCreatedAt()
	users := make([]string, len(page.GetReached()))
	for i, recipient := range page.GetReached() {
		users[i] = recipient.GetUserId()
	}
	rules, err := s.people.NotificationRulesOfUsers(ctx, users, incident.GetUrgency())
	if err != nil {
		return nil, fmt.Errorf("find how to reach who was paged: %w", err)
	}
	var created []*murphy.Notification
	for _, recipient := range page.GetReached() {
		steps := rules[recipient.GetUserId()].GetSteps()
		recipient.ContactMethods = int32(len(steps))
		for _, step := range steps {
			due := now.AsTime().Add(step.GetDelay().AsDuration())
			notification := newNotification(incident, murphy.NotificationReason_NOTIFICATION_REASON_PAGED, step.GetContactMethod(), now, deadline(due))
			notification.PageId, notification.Via, notification.DueAt, notification.Manual = page.GetId(), recipient.GetVia(), timestamppb.New(due), page.GetManual()
			notification.EscalationLevel, notification.EscalationRound = page.GetEscalationLevel(), page.GetEscalationRound()
			created = append(created, notification)
		}
	}
	pageCreated, err := message(ctx, now.AsTime(), &murphy.Envelope{
		Event: &murphy.Envelope_Page{Page: &murphy.PageEvent{Verb: murphy.PageVerb_PAGE_VERB_CREATED, Current: page}},
	})
	if err != nil {
		return nil, err
	}
	messages, err := notificationsCreated(ctx, created)
	if err != nil {
		return nil, err
	}
	return &Change{Page: page, Notifications: created, Messages: append([]*ScheduledMessage{pageCreated}, messages...)}, nil
}

func (s *Service) reach(ctx context.Context, page *murphy.Page, targets []*murphy.EscalationTarget, at time.Time) error {
	var schedules []string
	for _, target := range targets {
		if target.GetType() == murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE {
			schedules = append(schedules, target.GetId())
		}
	}
	onCall, err := s.oncall.WhoIsOnCall(ctx, schedules, at)
	if err != nil {
		return fmt.Errorf("find who is on call: %w", err)
	}
	candidates := make([]string, len(targets))
	for i, target := range targets {
		candidates[i] = target.GetId()
		if target.GetType() == murphy.EscalationTargetType_ESCALATION_TARGET_TYPE_SCHEDULE {
			candidates[i] = onCall[target.GetId()]
		}
	}
	active, err := s.people.ActiveUsers(ctx, slices.DeleteFunc(slices.Clone(candidates), func(user string) bool { return user == "" }))
	if err != nil {
		return fmt.Errorf("find active users: %w", err)
	}
	seen := map[string]bool{}
	for i, target := range targets {
		user := candidates[i]
		switch {
		case user == "" || !active[user]:
			page.Unreached = append(page.Unreached, target)
		case !seen[user]:
			seen[user] = true
			page.Reached = append(page.Reached, &murphy.PageRecipient{UserId: user, Via: target})
		}
	}
	return nil
}

func (s *Service) IncidentAcknowledged(ctx context.Context, messageID string, incident *murphy.Incident) error {
	return s.followUp(ctx, messageID, incident, murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED)
}

func (s *Service) IncidentResolved(ctx context.Context, messageID string, incident *murphy.Incident) error {
	return s.followUp(ctx, messageID, incident, murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED)
}

func (s *Service) followUp(ctx context.Context, messageID string, incident *murphy.Incident, reason murphy.NotificationReason) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("incident.id", incident.GetId()))
	defer span.End(&err)

	users, err := s.repo.RecipientsOf(ctx, incident.GetId())
	if err != nil {
		return fmt.Errorf("find who was paged: %w", err)
	}
	methods, err := s.people.ContactMethodsFor(ctx, users, murphy.NotificationKind_NOTIFICATION_KIND_INCIDENT_UPDATES)
	if err != nil {
		return fmt.Errorf("find how people want incident updates: %w", err)
	}
	now := murphy.Now()
	deadline := timestamppb.New(now.AsTime().Add(FollowUpDeadline))
	var created []*murphy.Notification
	for _, user := range users {
		for _, method := range methods[user] {
			created = append(created, newNotification(incident, reason, method, now, deadline))
		}
	}
	messages, err := notificationsCreated(ctx, created)
	if err != nil {
		return err
	}
	return s.record(ctx, &Change{MessageID: messageID, Notifications: created, Messages: messages, StopWaiting: incident.GetId()})
}

func (s *Service) NotificationSent(ctx context.Context, messageID string, notification *murphy.Notification) error {
	return s.outcome(ctx, messageID, notification)
}

func (s *Service) NotificationFailed(ctx context.Context, messageID string, notification *murphy.Notification) error {
	return s.outcome(ctx, messageID, notification)
}

func (s *Service) outcome(ctx context.Context, messageID string, notification *murphy.Notification) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("notification.id", notification.GetId()))
	defer span.End(&err)

	if notification.GetContactMethodGone() {
		if err := s.people.DisableContactMethod(ctx, notification.GetContactMethod(), notification.GetFailure(), time.Now()); err != nil {
			return fmt.Errorf("disable the contact method that is gone: %w", err)
		}
	}
	return s.record(ctx, &Change{MessageID: messageID, Outcome: notification})
}

func (s *Service) SendTestPage(ctx context.Context, userID, contactMethodID string) (_ *TestPage, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	methods, err := s.testedMethods(ctx, userID, contactMethodID)
	if err != nil {
		return nil, err
	}
	sent, err := s.limiter.Hit(ctx, "test-page:"+userID, TestPageInterval)
	if err != nil {
		return nil, fmt.Errorf("count recent test pages: %w", err)
	}
	if sent > 1 {
		return nil, fmt.Errorf("%w: a test page was sent less than a minute ago", murphy.ErrTooManyAttempts)
	}
	now := murphy.Now()
	page := &TestPage{ID: murphy.NewID(), UserID: userID, CreatedAt: now.AsTime()}
	deadline := timestamppb.New(now.AsTime().Add(FollowUpDeadline))
	created := make([]*murphy.Notification, len(methods))
	for i, method := range methods {
		created[i] = newNotification(nil, murphy.NotificationReason_NOTIFICATION_REASON_TEST, method, now, deadline)
		created[i].TestId = page.ID
		page.Deliveries = append(page.Deliveries, &TestDelivery{ContactMethodID: method.GetId(), Channel: method.GetType(), Status: DeliveryPending})
	}
	messages, err := notificationsCreated(ctx, created)
	if err != nil {
		return nil, err
	}
	if err := s.record(ctx, &Change{Notifications: created, Messages: messages}); err != nil {
		return nil, err
	}
	return page, nil
}

func (s *Service) testedMethods(ctx context.Context, userID, contactMethodID string) ([]*murphy.ContactMethod, error) {
	rules, err := s.people.NotificationRulesOfUsers(ctx, []string{userID}, murphy.Urgency_URGENCY_HIGH)
	if err != nil {
		return nil, fmt.Errorf("find how to reach you: %w", err)
	}
	var methods []*murphy.ContactMethod
	seen := map[string]bool{}
	for _, step := range rules[userID].GetSteps() {
		method := step.GetContactMethod()
		if seen[method.GetId()] || (contactMethodID != "" && method.GetId() != contactMethodID) {
			continue
		}
		seen[method.GetId()] = true
		methods = append(methods, method)
	}
	if len(methods) == 0 && contactMethodID != "" {
		return nil, &murphy.FieldError{Field: "contact_method", Reason: "must be one of your working contact methods, in your steps for high urgency"}
	}
	if len(methods) == 0 {
		return nil, &murphy.FieldError{Field: "steps", Reason: "reach you nowhere: add a contact method first"}
	}
	return methods, nil
}

func (s *Service) TestPage(ctx context.Context, userID, id string) (_ *TestPage, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	if err := murphy.LookupID("test page", id); err != nil {
		return nil, err
	}
	page, err := s.repo.GetTestPage(ctx, id, userID)
	if err != nil {
		return nil, fmt.Errorf("get test page: %w", err)
	}
	return page, nil
}

func (s *Service) record(ctx context.Context, change *Change) error {
	if _, err := s.repo.Record(ctx, change); err != nil {
		return fmt.Errorf("record notifications: %w", err)
	}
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

func (s *Service) RemindShifts(ctx context.Context) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := time.Now().UTC().Truncate(time.Second)
	checked, err := s.repo.ShiftCheckedUntil(ctx, now)
	if err != nil || !now.After(checked) {
		return err
	}
	since := checked
	if oldest := now.Add(-ShiftCatchUp); since.Before(oldest) {
		since = oldest
	}
	shifts, err := s.oncall.AllShifts(ctx, since.Add(-shiftLookAround), now.Add(ShiftReminderLead+shiftLookAround))
	if err != nil {
		return fmt.Errorf("find shifts: %w", err)
	}
	var due []*murphy.Notification
	for _, shift := range shifts {
		if within(shift.GetStartsAt(), since.Add(ShiftReminderLead), now.Add(ShiftReminderLead)) {
			due = append(due, &murphy.Notification{Reason: murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_STARTING, UserId: shift.GetUserId(), ShiftReminder: &murphy.ShiftReminder{Shift: shift}})
		}
		if within(shift.GetEndsAt(), since, now) {
			due = append(due, &murphy.Notification{Reason: murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_ENDED, UserId: shift.GetUserId(), ShiftReminder: &murphy.ShiftReminder{Shift: shift}})
		}
	}
	created, err := s.inform(ctx, due, murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS)
	if err != nil {
		return err
	}
	messages, err := notificationsCreated(ctx, created)
	if err != nil {
		return err
	}
	_, err = s.repo.Record(ctx, &Change{Notifications: created, Messages: messages, ShiftCheck: &ShiftCheck{Previously: checked, Until: now}})
	return err
}

func (s *Service) OverrideCreated(ctx context.Context, messageID string, override *murphy.Override) error {
	return s.cover(ctx, messageID, override, murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_CREATED)
}

func (s *Service) OverrideDeleted(ctx context.Context, messageID string, override *murphy.Override) error {
	return s.cover(ctx, messageID, override, murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_DELETED)
}

func (s *Service) cover(ctx context.Context, messageID string, override *murphy.Override, reason murphy.NotificationReason) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("override.id", override.GetId()))
	defer span.End(&err)

	if !override.GetEndsAt().AsTime().After(time.Now()) {
		return s.record(ctx, &Change{MessageID: messageID})
	}
	schedule, covered, err := s.oncall.ShiftsWithout(ctx, override)
	if err != nil {
		return fmt.Errorf("find whose shifts the override covers: %w", err)
	}
	names, err := s.people.UserNames(ctx, []string{override.GetUserId()})
	if err != nil {
		return fmt.Errorf("name who covers: %w", err)
	}
	notice := func(shift *murphy.Shift) *murphy.Notification {
		return &murphy.Notification{Reason: reason, UserId: shift.GetUserId(), Cover: &murphy.CoverNotice{
			Override: override, ScheduleName: schedule, CoveringName: names[override.GetUserId()], Shift: shift,
		}}
	}
	due := []*murphy.Notification{notice(&murphy.Shift{
		ScheduleId: override.GetScheduleId(), ScheduleName: schedule, UserId: override.GetUserId(), StartsAt: override.GetStartsAt(), EndsAt: override.GetEndsAt(),
	})}
	for _, shift := range covered {
		if shift.GetUserId() != override.GetUserId() {
			due = append(due, notice(shift))
		}
	}
	created, err := s.inform(ctx, due, murphy.NotificationKind_NOTIFICATION_KIND_COVERS)
	if err != nil {
		return err
	}
	messages, err := notificationsCreated(ctx, created)
	if err != nil {
		return err
	}
	return s.record(ctx, &Change{MessageID: messageID, Notifications: created, Messages: messages})
}

func within(at *timestamppb.Timestamp, after, until time.Time) bool {
	return at.AsTime().After(after) && !at.AsTime().After(until)
}

func (s *Service) inform(ctx context.Context, due []*murphy.Notification, kind murphy.NotificationKind) ([]*murphy.Notification, error) {
	if len(due) == 0 {
		return nil, nil
	}
	users := make([]string, len(due))
	for i, notification := range due {
		users[i] = notification.GetUserId()
	}
	zones, err := s.people.ActiveUserTimeZones(ctx, users)
	if err != nil {
		return nil, fmt.Errorf("find who is still here, and their time zones: %w", err)
	}
	methods, err := s.people.ContactMethodsFor(ctx, users, kind)
	if err != nil {
		return nil, fmt.Errorf("find how people want %s: %w", kind.Text(), err)
	}
	now := murphy.Now()
	deadline := timestamppb.New(now.AsTime().Add(FollowUpDeadline))
	var created []*murphy.Notification
	for _, notification := range due {
		zone, active := zones[notification.GetUserId()]
		if !active {
			continue
		}
		for _, method := range methods[notification.GetUserId()] {
			one := proto.CloneOf(notification)
			one.Id, one.ContactMethod, one.CreatedAt, one.Deadline, one.TimeZone = murphy.NewID(), method, now, deadline, zone
			created = append(created, one)
		}
	}
	return created, nil
}

func newNotification(incident *murphy.Incident, reason murphy.NotificationReason, method *murphy.ContactMethod, now, deadline *timestamppb.Timestamp) *murphy.Notification {
	return &murphy.Notification{
		Id:              murphy.NewID(),
		Reason:          reason,
		Incident:        incident,
		UserId:          method.GetUserId(),
		ContactMethod:   method,
		EscalationLevel: incident.GetEscalationLevel(),
		EscalationRound: incident.GetEscalationRound(),
		CreatedAt:       now,
		Deadline:        deadline,
	}
}

func notificationsCreated(ctx context.Context, notifications []*murphy.Notification) ([]*ScheduledMessage, error) {
	messages := make([]*ScheduledMessage, len(notifications))
	for i, notification := range notifications {
		due := notification.GetCreatedAt().AsTime()
		if notification.GetDueAt() != nil {
			due = notification.GetDueAt().AsTime()
		}
		created, err := message(ctx, due, &murphy.Envelope{
			Event: &murphy.Envelope_Notification{Notification: &murphy.NotificationEvent{Verb: murphy.NotificationVerb_NOTIFICATION_VERB_CREATED, Current: notification}},
		})
		if err != nil {
			return nil, err
		}
		if due.After(notification.GetCreatedAt().AsTime()) {
			created.Waiting = notification
		}
		messages[i] = created
	}
	return messages, nil
}

func message(ctx context.Context, due time.Time, envelope *murphy.Envelope) (*ScheduledMessage, error) {
	envelope.Id, envelope.OccurredAt, envelope.TraceContext = murphy.NewID(), murphy.Now(), tracer.Inject(ctx)
	data, err := proto.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode message: %w", err)
	}
	return &ScheduledMessage{ID: envelope.GetId(), DueAt: due, Envelope: data}, nil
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
		due[i] = messaging.ScheduledMessage{ID: message.ID, Kind: "event", DueAt: message.DueAt, Envelope: message.Envelope}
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

func (s *Service) EmailProvider(ctx context.Context) (_ *murphy.EmailProvider, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	provider, err := s.repo.GetEmailProvider(ctx)
	if err != nil {
		return nil, fmt.Errorf("get email provider: %w", err)
	}
	return provider, nil
}

func (s *Service) SetEmailProvider(ctx context.Context, in *murphy.EmailProvider) (_ *murphy.EmailProvider, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	provider := &murphy.EmailProvider{
		Type: in.GetType(), From: in.GetFrom(), Host: in.GetHost(), Port: in.GetPort(),
		Username: in.GetUsername(), Secret: in.GetSecret(), UpdatedAt: murphy.Now(),
		Status: murphy.EmailProviderStatus_EMAIL_PROVIDER_STATUS_PENDING,
	}
	if err := provider.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.SetEmailProvider(ctx, provider); err != nil {
		return nil, fmt.Errorf("set email provider: %w", err)
	}
	return provider, nil
}

func (s *Service) RemoveEmailProvider(ctx context.Context) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.repo.DeleteEmailProvider(ctx); err != nil {
		return fmt.Errorf("remove email provider: %w", err)
	}
	return nil
}
