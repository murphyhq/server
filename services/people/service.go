package people

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/pagination"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
)

type Repository interface {
	Store
	ReplaceNotificationRule(ctx context.Context, rule *murphy.NotificationRule, at time.Time) error
}

type Store interface {
	CreateUser(ctx context.Context, user *murphy.User) error
	GetUser(ctx context.Context, id string) (*murphy.User, error)
	ListUsers(ctx context.Context, before string, limit int) ([]*murphy.User, error)
	UpdateUser(ctx context.Context, user *murphy.User) error
	DeleteUser(ctx context.Context, id string) error
	CreateContactMethod(ctx context.Context, method *murphy.ContactMethod) error
	GetContactMethod(ctx context.Context, userID, id string) (*murphy.ContactMethod, error)
	ListContactMethods(ctx context.Context, userID string) ([]*murphy.ContactMethod, error)
	ListContactMethodsOfUsers(ctx context.Context, userIDs []string) ([]*murphy.ContactMethod, error)
	UpdateContactMethod(ctx context.Context, method *murphy.ContactMethod) error
	DeleteContactMethod(ctx context.Context, userID, id string) error
	DisableContactMethod(ctx context.Context, method *murphy.ContactMethod) error
	CreateTeam(ctx context.Context, team *murphy.Team) error
	GetTeam(ctx context.Context, id string) (*murphy.Team, error)
	ListTeams(ctx context.Context, before string, limit int) ([]*murphy.Team, error)
	UpdateTeam(ctx context.Context, team *murphy.Team) error
	DeleteTeam(ctx context.Context, id string) error
	SetMembership(ctx context.Context, membership *murphy.TeamMembership) error
	GetMembership(ctx context.Context, teamID, userID string) (*murphy.TeamMembership, error)
	ListMemberships(ctx context.Context, teamID string) ([]*murphy.TeamMembership, error)
	DeleteMembership(ctx context.Context, teamID, userID string) error
	UserNames(ctx context.Context, ids []string) (map[string]string, error)
	TeamNames(ctx context.Context, ids []string) (map[string]string, error)
	ActiveUsers(ctx context.Context, ids []string) ([]string, error)
	ActiveUserTimeZones(ctx context.Context, ids []string) (map[string]string, error)
	ListMembershipsOfUser(ctx context.Context, userID string) ([]*murphy.TeamMembership, error)
	ListNotificationRules(ctx context.Context, userID string) ([]*murphy.NotificationRule, error)
	ListNotificationRulesOfUsers(ctx context.Context, userIDs []string, urgency murphy.Urgency) ([]*murphy.NotificationRule, error)
	DeleteNotificationRule(ctx context.Context, userID string, urgency murphy.Urgency) error
	ListNotificationPreferences(ctx context.Context, userID string) ([]*murphy.NotificationPreference, error)
	ListNotificationPreferencesOfUsers(ctx context.Context, userIDs []string, kind murphy.NotificationKind) ([]*murphy.NotificationPreference, error)
	SetNotificationPreference(ctx context.Context, preference *murphy.NotificationPreference, at time.Time) error
	DeleteNotificationPreference(ctx context.Context, userID string, kind murphy.NotificationKind) error
	CreateServiceAccount(ctx context.Context, account *murphy.ServiceAccount) error
	GetServiceAccount(ctx context.Context, id string) (*murphy.ServiceAccount, error)
	ListServiceAccounts(ctx context.Context, before string, limit int) ([]*murphy.ServiceAccount, error)
	UpdateServiceAccount(ctx context.Context, account *murphy.ServiceAccount) error
	DeleteServiceAccount(ctx context.Context, id string) error
	ServiceAccountNames(ctx context.Context, ids []string) (map[string]string, error)
	CreateApiToken(ctx context.Context, token *murphy.ApiToken) error
	ListApiTokens(ctx context.Context, serviceAccountID, before string, limit int) ([]*murphy.ApiToken, error)
	DeleteApiToken(ctx context.Context, serviceAccountID, id string) error
}

type Service struct {
	repo Repository
}

func New(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) CreateUser(ctx context.Context, in *murphy.User) (_ *murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := murphy.Now()
	user := &murphy.User{
		Id:        murphy.NewID(),
		Name:      in.GetName(),
		Email:     in.GetEmail(),
		TimeZone:  murphy.Or(in.GetTimeZone(), "UTC"),
		Status:    murphy.Or(in.GetStatus(), murphy.UserStatus_USER_STATUS_ACTIVE),
		Role:      murphy.Or(in.GetRole(), murphy.UserRole_USER_ROLE_MEMBER),
		CreatedAt: now,
		UpdatedAt: now,
	}
	ctx = span.Set(ctx, telemetry.WithField("user.id", user.GetId()))
	if err := user.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.CreateUser(ctx, user); err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *Service) GetUser(ctx context.Context, id string) (_ *murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("user", id); err != nil {
		return nil, err
	}
	user, err := s.repo.GetUser(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

func (s *Service) ListUsers(ctx context.Context, page pagination.Page) (_ []*murphy.User, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	users, err := s.repo.ListUsers(ctx, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list users: %w", err)
	}
	items, next := pagination.Trim(users, window)
	return items, next, nil
}

func (s *Service) UpdateUser(ctx context.Context, in *murphy.User) (_ *murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetUser(ctx, in.GetId())
	if err != nil {
		return nil, err
	}
	user := &murphy.User{
		Id:        current.GetId(),
		Name:      in.GetName(),
		Email:     in.GetEmail(),
		TimeZone:  murphy.Or(in.GetTimeZone(), current.GetTimeZone()),
		Status:    murphy.Or(in.GetStatus(), current.GetStatus()),
		Role:      current.GetRole(),
		CreatedAt: current.GetCreatedAt(),
		UpdatedAt: murphy.Now(),
	}
	if err := user.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateUser(ctx, user); err != nil {
		return nil, fmt.Errorf("update user: %w", err)
	}
	return user, nil
}

func (s *Service) DeleteUser(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("user", id); err != nil {
		return err
	}
	if err := s.repo.DeleteUser(ctx, id); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

func (s *Service) CreateContactMethod(ctx context.Context, in *murphy.ContactMethod) (_ *murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", in.GetUserId()))
	defer span.End(&err)

	now := murphy.Now()
	method := &murphy.ContactMethod{
		Id:           murphy.NewID(),
		UserId:       in.GetUserId(),
		Type:         in.GetType(),
		Address:      in.GetAddress(),
		PushPlatform: in.GetPushPlatform(),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := method.Validate(); err != nil {
		return nil, err
	}
	if err := sendable(method.GetType()); err != nil {
		return nil, err
	}
	if _, err := s.GetUser(ctx, method.GetUserId()); err != nil {
		return nil, err
	}
	if err := s.repo.CreateContactMethod(ctx, method); err != nil {
		return nil, fmt.Errorf("create contact method: %w", err)
	}
	return method, nil
}

func (s *Service) GetContactMethod(ctx context.Context, userID, id string) (_ *murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("contact_method.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("contact method", id); err != nil {
		return nil, err
	}
	method, err := s.repo.GetContactMethod(ctx, userID, id)
	if err != nil {
		return nil, fmt.Errorf("get contact method: %w", err)
	}
	return method, nil
}

func (s *Service) ListContactMethods(ctx context.Context, userID string) (_ *murphy.User, _ []*murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	methods, err := s.repo.ListContactMethods(ctx, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("list contact methods: %w", err)
	}
	return user, methods, nil
}

func (s *Service) UpdateContactMethod(ctx context.Context, in *murphy.ContactMethod) (_ *murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("contact_method.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetContactMethod(ctx, in.GetUserId(), in.GetId())
	if err != nil {
		return nil, err
	}
	method := &murphy.ContactMethod{
		Id:           current.GetId(),
		UserId:       current.GetUserId(),
		Type:         murphy.Or(in.GetType(), current.GetType()),
		Address:      in.GetAddress(),
		PushPlatform: murphy.Or(in.GetPushPlatform(), current.GetPushPlatform()),
		CreatedAt:    current.GetCreatedAt(),
		UpdatedAt:    murphy.Now(),
	}
	if method.GetAddress() == current.GetAddress() {
		method.DisabledAt, method.DisabledReason = current.GetDisabledAt(), current.GetDisabledReason()
	}
	if err := method.Validate(); err != nil {
		return nil, err
	}
	if err := sendable(method.GetType()); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateContactMethod(ctx, method); err != nil {
		return nil, fmt.Errorf("update contact method: %w", err)
	}
	return method, nil
}

func (s *Service) DisableContactMethod(ctx context.Context, method *murphy.ContactMethod, reason string, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("contact_method.id", method.GetId()))
	defer span.End(&err)

	disabled := &murphy.ContactMethod{Id: method.GetId(), Address: method.GetAddress(), DisabledAt: timestamppb.New(at), DisabledReason: reason}
	if err := s.repo.DisableContactMethod(ctx, disabled); err != nil {
		return fmt.Errorf("disable contact method: %w", err)
	}
	return nil
}

func (s *Service) DeleteContactMethod(ctx context.Context, userID, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("contact_method.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("contact method", id); err != nil {
		return err
	}
	if err := s.repo.DeleteContactMethod(ctx, userID, id); err != nil {
		return fmt.Errorf("delete contact method: %w", err)
	}
	return nil
}

func (s *Service) CreateTeam(ctx context.Context, in *murphy.Team) (_ *murphy.Team, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := murphy.Now()
	team := &murphy.Team{Id: murphy.NewID(), Name: in.GetName(), CreatedAt: now, UpdatedAt: now}
	ctx = span.Set(ctx, telemetry.WithField("team.id", team.GetId()))
	if err := team.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.CreateTeam(ctx, team); err != nil {
		return nil, fmt.Errorf("create team: %w", err)
	}
	return team, nil
}

func (s *Service) GetTeam(ctx context.Context, id string) (_ *murphy.Team, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("team", id); err != nil {
		return nil, err
	}
	team, err := s.repo.GetTeam(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get team: %w", err)
	}
	return team, nil
}

func (s *Service) ListTeams(ctx context.Context, page pagination.Page) (_ []*murphy.Team, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	teams, err := s.repo.ListTeams(ctx, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list teams: %w", err)
	}
	items, next := pagination.Trim(teams, window)
	return items, next, nil
}

func (s *Service) UpdateTeam(ctx context.Context, in *murphy.Team) (_ *murphy.Team, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetTeam(ctx, in.GetId())
	if err != nil {
		return nil, err
	}
	team := &murphy.Team{Id: current.GetId(), Name: in.GetName(), CreatedAt: current.GetCreatedAt(), UpdatedAt: murphy.Now()}
	if err := team.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateTeam(ctx, team); err != nil {
		return nil, fmt.Errorf("update team: %w", err)
	}
	return team, nil
}

func (s *Service) DeleteTeam(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("team", id); err != nil {
		return err
	}
	if err := s.repo.DeleteTeam(ctx, id); err != nil {
		return fmt.Errorf("delete team: %w", err)
	}
	return nil
}

func (s *Service) SetMembership(ctx context.Context, in *murphy.TeamMembership) (_ *murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", in.GetTeamId()), telemetry.WithField("user.id", in.GetUserId()))
	defer span.End(&err)

	now := murphy.Now()
	membership := &murphy.TeamMembership{
		Id: murphy.NewID(), TeamId: in.GetTeamId(), UserId: in.GetUserId(), Role: in.GetRole(), CreatedAt: now, UpdatedAt: now,
	}
	if err := membership.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.GetTeam(ctx, membership.GetTeamId()); err != nil {
		return nil, err
	}
	if _, err := s.GetUser(ctx, membership.GetUserId()); err != nil {
		return nil, err
	}
	if err := s.repo.SetMembership(ctx, membership); err != nil {
		return nil, fmt.Errorf("set team membership: %w", err)
	}
	stored, err := s.repo.GetMembership(ctx, membership.GetTeamId(), membership.GetUserId())
	if err != nil {
		return nil, fmt.Errorf("read team membership: %w", err)
	}
	return stored, nil
}

func (s *Service) ListMemberships(ctx context.Context, teamID string) (_ *murphy.Team, _ []*murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", teamID))
	defer span.End(&err)

	team, err := s.GetTeam(ctx, teamID)
	if err != nil {
		return nil, nil, err
	}
	memberships, err := s.repo.ListMemberships(ctx, teamID)
	if err != nil {
		return nil, nil, fmt.Errorf("list team memberships: %w", err)
	}
	return team, memberships, nil
}

func (s *Service) RemoveMembership(ctx context.Context, teamID, userID string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("team.id", teamID), telemetry.WithField("user.id", userID))
	defer span.End(&err)

	if err := murphy.LookupID("team", teamID); err != nil {
		return err
	}
	if err := murphy.LookupID("user", userID); err != nil {
		return err
	}
	if err := s.repo.DeleteMembership(ctx, teamID, userID); err != nil {
		return fmt.Errorf("remove team membership: %w", err)
	}
	return nil
}

func (s *Service) UserNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	return s.repo.UserNames(ctx, ids)
}

func (s *Service) TeamNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	return s.repo.TeamNames(ctx, ids)
}

func (s *Service) ActiveUserTimeZones(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	return s.repo.ActiveUserTimeZones(ctx, ids)
}

func (s *Service) ActiveUsers(ctx context.Context, ids []string) (_ map[string]bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	found := map[string]bool{}
	if len(ids) == 0 {
		return found, nil
	}
	active, err := s.repo.ActiveUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range active {
		found[id] = true
	}
	return found, nil
}

func (s *Service) ContactMethodsOfUsers(ctx context.Context, userIDs []string) (_ map[string][]*murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	byUser := map[string][]*murphy.ContactMethod{}
	if len(userIDs) == 0 {
		return byUser, nil
	}
	methods, err := s.repo.ListContactMethodsOfUsers(ctx, userIDs)
	if err != nil {
		return nil, fmt.Errorf("list contact methods: %w", err)
	}
	for _, method := range methods {
		byUser[method.GetUserId()] = append(byUser[method.GetUserId()], method)
	}
	return byUser, nil
}

func (s *Service) ListMembershipsOfUser(ctx context.Context, userID string) (_ *murphy.User, _ []*murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	memberships, err := s.repo.ListMembershipsOfUser(ctx, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("list the user's memberships: %w", err)
	}
	return user, memberships, nil
}

func (s *Service) TeamRolesOf(ctx context.Context, userID string) (_ map[string]murphy.TeamRole, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	memberships, err := s.repo.ListMembershipsOfUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list the user's team roles: %w", err)
	}
	roles := make(map[string]murphy.TeamRole, len(memberships))
	for _, membership := range memberships {
		roles[membership.GetTeamId()] = membership.GetRole()
	}
	return roles, nil
}

const (
	maxNotificationSteps = 10
	maxNotificationDelay = time.Hour
	defaultFollowUpDelay = 2 * time.Minute
)

var urgencies = []murphy.Urgency{murphy.Urgency_URGENCY_HIGH, murphy.Urgency_URGENCY_LOW}

func (s *Service) NotificationRules(ctx context.Context, userID string) (_ []*murphy.NotificationRule, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	_, methods, err := s.ListContactMethods(ctx, userID)
	if err != nil {
		return nil, err
	}
	custom, err := s.repo.ListNotificationRules(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list notification rules: %w", err)
	}
	rules := make([]*murphy.NotificationRule, len(urgencies))
	for i, urgency := range urgencies {
		rules[i] = DefaultNotificationRule(userID, urgency, methods)
		for _, rule := range custom {
			if rule.GetUrgency() == urgency {
				rules[i] = rule
			}
		}
	}
	return rules, nil
}

func (s *Service) SetNotificationRule(ctx context.Context, in *murphy.NotificationRule) (_ *murphy.NotificationRule, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", in.GetUserId()))
	defer span.End(&err)

	_, methods, err := s.ListContactMethods(ctx, in.GetUserId())
	if err != nil {
		return nil, err
	}
	rule := &murphy.NotificationRule{UserId: in.GetUserId(), Urgency: in.GetUrgency(), Steps: in.GetSteps(), Custom: true}
	slices.SortStableFunc(rule.Steps, func(a, b *murphy.NotificationStep) int {
		return cmp.Compare(a.GetDelay().AsDuration(), b.GetDelay().AsDuration())
	})
	if err := validRule(rule, methods); err != nil {
		return nil, err
	}
	if err := s.repo.ReplaceNotificationRule(ctx, rule, time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("replace notification rule: %w", err)
	}
	return rule, nil
}

func (s *Service) ResetNotificationRule(ctx context.Context, userID string, urgency murphy.Urgency) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	if _, err := s.GetUser(ctx, userID); err != nil {
		return err
	}
	if err := s.repo.DeleteNotificationRule(ctx, userID, urgency); err != nil {
		return fmt.Errorf("reset notification rule: %w", err)
	}
	return nil
}

func (s *Service) NotificationRulesOfUsers(ctx context.Context, userIDs []string, urgency murphy.Urgency) (_ map[string]*murphy.NotificationRule, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	methods, err := s.ContactMethodsOfUsers(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	rules := make(map[string]*murphy.NotificationRule, len(userIDs))
	for _, user := range userIDs {
		rules[user] = DefaultNotificationRule(user, urgency, methods[user])
	}
	if len(userIDs) > 0 {
		custom, err := s.repo.ListNotificationRulesOfUsers(ctx, userIDs, urgency)
		if err != nil {
			return nil, fmt.Errorf("list notification rules: %w", err)
		}
		for _, rule := range custom {
			rules[rule.GetUserId()] = rule
		}
	}
	for user, rule := range rules {
		working := map[string]*murphy.ContactMethod{}
		for _, method := range methods[user] {
			working[method.GetId()] = method
		}
		rule.Steps = slices.DeleteFunc(rule.Steps, func(step *murphy.NotificationStep) bool { return working[step.GetContactMethodId()] == nil })
		for _, step := range rule.Steps {
			step.ContactMethod = working[step.GetContactMethodId()]
		}
	}
	return rules, nil
}

func DefaultNotificationRule(userID string, urgency murphy.Urgency, methods []*murphy.ContactMethod) *murphy.NotificationRule {
	working := slices.DeleteFunc(slices.Clone(methods), func(method *murphy.ContactMethod) bool { return method.GetDisabledAt() != nil })
	hasPush := slices.ContainsFunc(working, func(method *murphy.ContactMethod) bool {
		return method.GetType() == murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH
	})
	rule := &murphy.NotificationRule{UserId: userID, Urgency: urgency}
	for _, method := range working {
		delay := time.Duration(0)
		if hasPush && method.GetType() != murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH {
			delay = defaultFollowUpDelay
		}
		rule.Steps = append(rule.Steps, &murphy.NotificationStep{ContactMethodId: method.GetId(), Delay: durationpb.New(delay)})
	}
	slices.SortStableFunc(rule.Steps, func(a, b *murphy.NotificationStep) int {
		return cmp.Compare(a.GetDelay().AsDuration(), b.GetDelay().AsDuration())
	})
	return rule
}

func validRule(rule *murphy.NotificationRule, methods []*murphy.ContactMethod) error {
	var errs []error
	if !slices.Contains(urgencies, rule.GetUrgency()) {
		errs = append(errs, &murphy.FieldError{Field: "urgency", Reason: "must be high or low"})
	}
	steps := rule.GetSteps()
	if len(steps) == 0 || len(steps) > maxNotificationSteps {
		errs = append(errs, &murphy.FieldError{Field: "steps", Reason: fmt.Sprintf("must have between 1 and %d steps", maxNotificationSteps)})
	}
	if len(steps) > 0 && steps[0].GetDelay().AsDuration() != 0 {
		errs = append(errs, &murphy.FieldError{Field: "steps", Reason: "must reach you at once: one step needs a delay of 0, so a page is never only on its way"})
	}
	owned := map[string]*murphy.ContactMethod{}
	for _, method := range methods {
		owned[method.GetId()] = method
	}
	seen := map[string]bool{}
	for i, step := range steps {
		field := fmt.Sprintf("steps[%d]", i)
		delay := step.GetDelay().AsDuration()
		method, ok := owned[step.GetContactMethodId()]
		switch {
		case !ok:
			errs = append(errs, &murphy.FieldError{Field: field + ".contact_method", Reason: "must be one of your contact methods"})
		case method.GetDisabledAt() != nil:
			errs = append(errs, &murphy.FieldError{Field: field + ".contact_method", Reason: "is disabled: " + method.GetDisabledReason()})
		}
		if delay < 0 || delay > maxNotificationDelay || delay%time.Second != 0 {
			errs = append(errs, &murphy.FieldError{Field: field + ".delay_seconds", Reason: "must be whole seconds, from 0 to 3600"})
		}
		key := fmt.Sprintf("%s@%s", step.GetContactMethodId(), delay)
		if seen[key] {
			errs = append(errs, &murphy.FieldError{Field: field, Reason: "repeats an earlier step"})
		}
		seen[key] = true
	}
	return errors.Join(errs...)
}

var (
	notificationKinds = []murphy.NotificationKind{
		murphy.NotificationKind_NOTIFICATION_KIND_INCIDENT_UPDATES,
		murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS,
		murphy.NotificationKind_NOTIFICATION_KIND_COVERS,
	}
	defaultChannels = map[murphy.NotificationKind][]murphy.ContactMethodType{
		murphy.NotificationKind_NOTIFICATION_KIND_INCIDENT_UPDATES: {murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH},
		murphy.NotificationKind_NOTIFICATION_KIND_SHIFT_REMINDERS:  {murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL, murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH},
		murphy.NotificationKind_NOTIFICATION_KIND_COVERS:           {murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL},
	}
	preferenceChannels = []murphy.ContactMethodType{
		murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH,
		murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL,
		murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK,
	}
)

func (s *Service) NotificationPreferences(ctx context.Context, userID string) (_ []*murphy.NotificationPreference, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	custom, err := s.repo.ListNotificationPreferences(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list notification preferences: %w", err)
	}
	chosen := map[murphy.NotificationKind]*murphy.NotificationPreference{}
	for _, preference := range custom {
		chosen[preference.GetKind()] = preference
	}
	preferences := make([]*murphy.NotificationPreference, len(notificationKinds))
	for i, kind := range notificationKinds {
		preferences[i] = cmp.Or(chosen[kind], DefaultNotificationPreference(userID, kind))
	}
	return preferences, nil
}

func (s *Service) SetNotificationPreference(ctx context.Context, in *murphy.NotificationPreference) (_ *murphy.NotificationPreference, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", in.GetUserId()))
	defer span.End(&err)

	if err := validPreference(in); err != nil {
		return nil, err
	}
	preference := &murphy.NotificationPreference{UserId: in.GetUserId(), Kind: in.GetKind(), Channels: in.GetChannels(), Custom: true}
	if err := s.repo.SetNotificationPreference(ctx, preference, time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("set notification preference: %w", err)
	}
	return preference, nil
}

func (s *Service) ResetNotificationPreference(ctx context.Context, userID string, kind murphy.NotificationKind) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("user.id", userID))
	defer span.End(&err)

	if _, known := defaultChannels[kind]; !known {
		return errUnknownKind
	}
	if err := s.repo.DeleteNotificationPreference(ctx, userID, kind); err != nil {
		return fmt.Errorf("reset notification preference: %w", err)
	}
	return nil
}

func (s *Service) NotificationPreferencesOfUsers(ctx context.Context, userIDs []string, kind murphy.NotificationKind) (_ map[string]*murphy.NotificationPreference, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	preferences := make(map[string]*murphy.NotificationPreference, len(userIDs))
	for _, user := range userIDs {
		preferences[user] = DefaultNotificationPreference(user, kind)
	}
	if len(userIDs) == 0 {
		return preferences, nil
	}
	custom, err := s.repo.ListNotificationPreferencesOfUsers(ctx, userIDs, kind)
	if err != nil {
		return nil, fmt.Errorf("list notification preferences: %w", err)
	}
	for _, preference := range custom {
		preferences[preference.GetUserId()] = preference
	}
	return preferences, nil
}

func (s *Service) ContactMethodsFor(ctx context.Context, userIDs []string, kind murphy.NotificationKind) (_ map[string][]*murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	methods, err := s.ContactMethodsOfUsers(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	preferences, err := s.NotificationPreferencesOfUsers(ctx, userIDs, kind)
	if err != nil {
		return nil, err
	}
	for user, list := range methods {
		methods[user] = slices.DeleteFunc(list, func(method *murphy.ContactMethod) bool { return !preferences[user].Wants(method.GetType()) })
	}
	return methods, nil
}

func DefaultNotificationPreference(userID string, kind murphy.NotificationKind) *murphy.NotificationPreference {
	return &murphy.NotificationPreference{UserId: userID, Kind: kind, Channels: slices.Clone(defaultChannels[kind])}
}

var errUnknownKind = &murphy.FieldError{Field: "kind", Reason: "must be incident_updates, shift_reminders or covers"}

func validPreference(preference *murphy.NotificationPreference) error {
	var errs []error
	if _, known := defaultChannels[preference.GetKind()]; !known {
		errs = append(errs, errUnknownKind)
	}
	for i, channel := range preference.GetChannels() {
		field := fmt.Sprintf("channels[%d]", i)
		switch {
		case !slices.Contains(preferenceChannels, channel):
			errs = append(errs, &murphy.FieldError{Field: field, Reason: "must be push, email or webhook"})
		case slices.Contains(preference.GetChannels()[:i], channel):
			errs = append(errs, &murphy.FieldError{Field: field, Reason: "repeats an earlier channel"})
		}
	}
	return errors.Join(errs...)
}

func sendable(kind murphy.ContactMethodType) error {
	switch kind {
	case murphy.ContactMethodType_CONTACT_METHOD_TYPE_SMS, murphy.ContactMethodType_CONTACT_METHOD_TYPE_VOICE:
		return &murphy.FieldError{Field: "type", Reason: "can't be " + kind.Text() + " yet: Murphy can only send by webhook, push and email for now"}
	}
	return nil
}

func (s *Service) CreateServiceAccount(ctx context.Context, in *murphy.ServiceAccount) (_ *murphy.ServiceAccount, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := murphy.Now()
	account := &murphy.ServiceAccount{Id: murphy.NewID(), Name: in.GetName(), CreatedAt: now, UpdatedAt: now}
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", account.GetId()))
	if err := account.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.CreateServiceAccount(ctx, account); err != nil {
		return nil, fmt.Errorf("create service account: %w", err)
	}
	return account, nil
}

func (s *Service) GetServiceAccount(ctx context.Context, id string) (_ *murphy.ServiceAccount, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("service account", id); err != nil {
		return nil, err
	}
	account, err := s.repo.GetServiceAccount(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get service account: %w", err)
	}
	return account, nil
}

func (s *Service) ListServiceAccounts(ctx context.Context, page pagination.Page) (_ []*murphy.ServiceAccount, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	accounts, err := s.repo.ListServiceAccounts(ctx, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list service accounts: %w", err)
	}
	items, next := pagination.Trim(accounts, window)
	return items, next, nil
}

func (s *Service) UpdateServiceAccount(ctx context.Context, in *murphy.ServiceAccount) (_ *murphy.ServiceAccount, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetServiceAccount(ctx, in.GetId())
	if err != nil {
		return nil, err
	}
	account := &murphy.ServiceAccount{Id: current.GetId(), Name: in.GetName(), CreatedAt: current.GetCreatedAt(), UpdatedAt: murphy.Now()}
	if err := account.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateServiceAccount(ctx, account); err != nil {
		return nil, fmt.Errorf("update service account: %w", err)
	}
	return account, nil
}

func (s *Service) DeleteServiceAccount(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", id))
	defer span.End(&err)

	if err := murphy.LookupID("service account", id); err != nil {
		return err
	}
	if err := s.repo.DeleteServiceAccount(ctx, id); err != nil {
		return fmt.Errorf("delete service account: %w", err)
	}
	return nil
}

func (s *Service) ServiceAccountNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	return s.repo.ServiceAccountNames(ctx, ids)
}

func (s *Service) CreateApiToken(ctx context.Context, in *murphy.ApiToken) (_ *murphy.ApiToken, plain string, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", in.GetServiceAccountId()))
	defer span.End(&err)

	now := murphy.Now()
	plain = apiTokenPrefix + secret()
	token := &murphy.ApiToken{
		Id: murphy.NewID(), ServiceAccountId: in.GetServiceAccountId(), Name: in.GetName(), TokenHash: hash(plain),
		ExpiresAt: in.GetExpiresAt(), CreatedAt: now, UpdatedAt: now,
	}
	if err := token.Validate(now.AsTime()); err != nil {
		return nil, "", err
	}
	if _, err := s.GetServiceAccount(ctx, token.GetServiceAccountId()); err != nil {
		return nil, "", err
	}
	if err := s.repo.CreateApiToken(ctx, token); err != nil {
		return nil, "", fmt.Errorf("create API token: %w", err)
	}
	return token, plain, nil
}

func (s *Service) ListApiTokens(ctx context.Context, serviceAccountID string, page pagination.Page) (_ []*murphy.ApiToken, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", serviceAccountID))
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	if _, err := s.GetServiceAccount(ctx, serviceAccountID); err != nil {
		return nil, "", err
	}
	tokens, err := s.repo.ListApiTokens(ctx, serviceAccountID, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list API tokens: %w", err)
	}
	items, next := pagination.Trim(tokens, window)
	return items, next, nil
}

func (s *Service) DeleteApiToken(ctx context.Context, serviceAccountID, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("service_account.id", serviceAccountID))
	defer span.End(&err)

	if err := murphy.LookupID("service account", serviceAccountID); err != nil {
		return err
	}
	if err := murphy.LookupID("API token", id); err != nil {
		return err
	}
	if err := s.repo.DeleteApiToken(ctx, serviceAccountID, id); err != nil {
		return fmt.Errorf("delete API token: %w", err)
	}
	return nil
}
