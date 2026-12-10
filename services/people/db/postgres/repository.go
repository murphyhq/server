package postgres

import (
	"context"
	"embed"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/database"
	murphypostgres "github.com/murphyhq/server/internal/postgres"
	"github.com/murphyhq/server/internal/tracer"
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
		Service:    "people",
		Migrations: migrations,
		Tx:         func(tx pgx.Tx) *Tx { return &Tx{queries: New(tx)} },
	})
	if err != nil {
		return nil, err
	}
	return &Repository{Database: db, queries: New(db.Pool())}, nil
}

func (r *Repository) CreateUser(ctx context.Context, user *murphy.User) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("user", r.queries.CreateUser(ctx, CreateUserParams{
		ID: user.GetId(), Name: user.GetName(), Email: user.GetEmail(), TimeZone: user.GetTimeZone(),
		Status: user.GetStatus().Text(), Role: user.GetRole().Text(), CreatedAt: user.GetCreatedAt().AsTime(), UpdatedAt: user.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetUser(ctx context.Context, id string) (_ *murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetUser(ctx, id)
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	return toUser(row), nil
}

func (r *Repository) ListUsers(ctx context.Context, query, before string, limit int) (_ []*murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	var rows []User
	if query == "" {
		rows, err = r.queries.ListUsers(ctx, ListUsersParams{Before: before, MaxRows: int32(limit)})
	} else {
		rows, err = r.queries.SearchUsers(ctx, SearchUsersParams{Before: before, Pattern: database.LikePattern(query), MaxRows: int32(limit)})
	}
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	users := make([]*murphy.User, len(rows))
	for i, row := range rows {
		users[i] = toUser(row)
	}
	return users, nil
}

func (r *Repository) GetUserByEmail(ctx context.Context, email string) (_ *murphy.User, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	return toUser(row), nil
}

func (r *Repository) AdminExists(ctx context.Context) (_ bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return r.queries.AdminExists(ctx)
}

func (r *Repository) UpdateUser(ctx context.Context, user *murphy.User) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UpdateUser(ctx, UpdateUserParams{
		ID: user.GetId(), Name: user.GetName(), Email: user.GetEmail(), TimeZone: user.GetTimeZone(),
		Status: user.GetStatus().Text(), UpdatedAt: user.GetUpdatedAt().AsTime(),
	})
	return murphypostgres.Changed("user", rows, err)
}

func (r *Repository) DeleteUser(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteUser(ctx, id)
	return murphypostgres.Changed("user", rows, err)
}

func (r *Repository) CreateContactMethod(ctx context.Context, method *murphy.ContactMethod) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return insertContactMethod(ctx, r.queries, method)
}

func insertContactMethod(ctx context.Context, queries *Queries, method *murphy.ContactMethod) error {
	return murphypostgres.Error("contact method", queries.CreateContactMethod(ctx, CreateContactMethodParams{
		ID: method.GetId(), UserID: method.GetUserId(), Type: method.GetType().Text(), Address: method.GetAddress(),
		PushPlatform: pushPlatform(method), CreatedAt: method.GetCreatedAt().AsTime(), UpdatedAt: method.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetContactMethod(ctx context.Context, userID, id string) (_ *murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetContactMethod(ctx, GetContactMethodParams{ID: id, UserID: userID})
	if err != nil {
		return nil, murphypostgres.Error("contact method", err)
	}
	return toContactMethod(row), nil
}

func (r *Repository) ListContactMethods(ctx context.Context, userID string) (_ []*murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListContactMethods(ctx, userID)
	if err != nil {
		return nil, murphypostgres.Error("contact method", err)
	}
	methods := make([]*murphy.ContactMethod, len(rows))
	for i, row := range rows {
		methods[i] = toContactMethod(row)
	}
	return methods, nil
}

func (r *Repository) ListContactMethodsOfUsers(ctx context.Context, userIDs []string) (_ []*murphy.ContactMethod, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListContactMethodsOfUsers(ctx, userIDs)
	if err != nil {
		return nil, murphypostgres.Error("contact method", err)
	}
	methods := make([]*murphy.ContactMethod, len(rows))
	for i, row := range rows {
		methods[i] = toContactMethod(row)
	}
	return methods, nil
}

func (r *Repository) UpdateContactMethod(ctx context.Context, method *murphy.ContactMethod) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UpdateContactMethod(ctx, UpdateContactMethodParams{
		ID: method.GetId(), UserID: method.GetUserId(), Type: method.GetType().Text(), Address: method.GetAddress(), UpdatedAt: method.GetUpdatedAt().AsTime(),
		DisabledAt: database.Time(method.GetDisabledAt()), DisabledReason: database.Text(method.GetDisabledReason()),
	})
	return murphypostgres.Changed("contact method", rows, err)
}

func (r *Repository) DisableContactMethod(ctx context.Context, method *murphy.ContactMethod) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("contact method", r.queries.DisableContactMethod(ctx, DisableContactMethodParams{
		ID: method.GetId(), Address: method.GetAddress(), UpdatedAt: method.GetDisabledAt().AsTime(),
		DisabledAt: database.Time(method.GetDisabledAt()), DisabledReason: database.Text(method.GetDisabledReason()),
	}))
}

func (r *Repository) DeleteContactMethod(ctx context.Context, userID, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteContactMethod(ctx, DeleteContactMethodParams{ID: id, UserID: userID})
	return murphypostgres.Changed("contact method", rows, err)
}

func toUser(row User) *murphy.User {
	return &murphy.User{
		Id: row.ID, Name: row.Name, Email: row.Email, TimeZone: row.TimeZone, Status: murphy.UserStatusFromText(row.Status),
		Role: murphy.UserRoleFromText(row.Role), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func toContactMethod(row ContactMethod) *murphy.ContactMethod {
	return &murphy.ContactMethod{
		Id: row.ID, UserId: row.UserID, Type: murphy.ContactMethodTypeFromText(row.Type), Address: row.Address,
		PushPlatform: murphy.PushPlatformFromText(database.TextValue(row.PushPlatform)),
		CreatedAt:    timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
		DisabledAt: database.Timestamp(row.DisabledAt), DisabledReason: database.TextValue(row.DisabledReason),
	}
}

func pushPlatform(method *murphy.ContactMethod) *string {
	if method.GetPushPlatform() == murphy.PushPlatform_PUSH_PLATFORM_UNSPECIFIED {
		return nil
	}
	return database.Text(method.GetPushPlatform().Text())
}

func (r *Repository) CreateTeam(ctx context.Context, team *murphy.Team) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("team", r.queries.CreateTeam(ctx, CreateTeamParams{
		ID: team.GetId(), Name: team.GetName(), CreatedAt: team.GetCreatedAt().AsTime(), UpdatedAt: team.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetTeam(ctx context.Context, id string) (_ *murphy.Team, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetTeam(ctx, id)
	if err != nil {
		return nil, murphypostgres.Error("team", err)
	}
	return toTeam(row), nil
}

func (r *Repository) ListTeams(ctx context.Context, before string, limit int) (_ []*murphy.Team, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListTeams(ctx, ListTeamsParams{Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, murphypostgres.Error("team", err)
	}
	teams := make([]*murphy.Team, len(rows))
	for i, row := range rows {
		teams[i] = toTeam(row)
	}
	return teams, nil
}

func (r *Repository) UpdateTeam(ctx context.Context, team *murphy.Team) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UpdateTeam(ctx, UpdateTeamParams{ID: team.GetId(), Name: team.GetName(), UpdatedAt: team.GetUpdatedAt().AsTime()})
	return murphypostgres.Changed("team", rows, err)
}

func (r *Repository) DeleteTeam(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteTeam(ctx, id)
	return murphypostgres.Changed("team", rows, err)
}

func (r *Repository) SetMembership(ctx context.Context, membership *murphy.TeamMembership) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("team membership", r.queries.SetMembership(ctx, SetMembershipParams{
		ID: membership.GetId(), TeamID: membership.GetTeamId(), UserID: membership.GetUserId(), Role: membership.GetRole().Text(),
		CreatedAt: membership.GetCreatedAt().AsTime(), UpdatedAt: membership.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetMembership(ctx context.Context, teamID, userID string) (_ *murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetMembership(ctx, GetMembershipParams{TeamID: teamID, UserID: userID})
	if err != nil {
		return nil, murphypostgres.Error("team membership", err)
	}
	return toMembership(row), nil
}

func (r *Repository) ListMemberships(ctx context.Context, teamID string) (_ []*murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListMemberships(ctx, teamID)
	if err != nil {
		return nil, murphypostgres.Error("team membership", err)
	}
	memberships := make([]*murphy.TeamMembership, len(rows))
	for i, row := range rows {
		memberships[i] = toMembership(row)
	}
	return memberships, nil
}

func (r *Repository) DeleteMembership(ctx context.Context, teamID, userID string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteMembership(ctx, DeleteMembershipParams{TeamID: teamID, UserID: userID})
	return murphypostgres.Changed("team membership", rows, err)
}

func toTeam(row Team) *murphy.Team {
	return &murphy.Team{Id: row.ID, Name: row.Name, CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt)}
}

func toMembership(row TeamMembership) *murphy.TeamMembership {
	return &murphy.TeamMembership{
		Id: row.ID, TeamId: row.TeamID, UserId: row.UserID, Role: murphy.TeamRoleFromText(row.Role),
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func (r *Repository) UserNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UserNames(ctx, ids)
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

func (r *Repository) TeamNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.TeamNames(ctx, ids)
	if err != nil {
		return nil, murphypostgres.Error("team", err)
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

func (r *Repository) ActiveUsers(ctx context.Context, ids []string) (_ []string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	active, err := r.queries.ActiveUsers(ctx, ids)
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	return active, nil
}

func (r *Repository) GetIdentity(ctx context.Context, issuer, subject string) (_ *murphy.Identity, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetIdentity(ctx, GetIdentityParams{Issuer: issuer, Subject: subject})
	if err != nil {
		return nil, murphypostgres.Error("identity", err)
	}
	return &murphy.Identity{
		Id: row.ID, UserId: row.UserID, Issuer: row.Issuer, Subject: row.Subject,
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}, nil
}

func (r *Repository) CreateIdentity(ctx context.Context, identity *murphy.Identity) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return insertIdentity(ctx, r.queries, identity)
}

func (r *Repository) CreateSession(ctx context.Context, session *murphy.Session) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("session", r.queries.CreateSession(ctx, CreateSessionParams{
		ID: session.GetId(), UserID: session.GetUserId(), TokenHash: session.GetTokenHash(), Client: session.GetClient().Text(), ExpiresAt: session.GetExpiresAt().AsTime(),
		RenewableUntil: session.GetRenewableUntil().AsTime(), CreatedAt: session.GetCreatedAt().AsTime(), UpdatedAt: session.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetActiveSession(ctx context.Context, tokenHash []byte, now time.Time) (_ *murphy.Session, _ murphy.UserRole, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetActiveSession(ctx, GetActiveSessionParams{TokenHash: tokenHash, Now: now})
	if err != nil {
		return nil, 0, murphypostgres.Error("session", err)
	}
	session := toSession(Session{
		ID: row.ID, UserID: row.UserID, TokenHash: row.TokenHash, Client: row.Client, ExpiresAt: row.ExpiresAt, RenewableUntil: row.RenewableUntil,
		RevokedAt: row.RevokedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	})
	return session, murphy.UserRoleFromText(row.Role), nil
}

func (r *Repository) ListMembershipsOfUser(ctx context.Context, userID string) (_ []*murphy.TeamMembership, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListMembershipsOfUser(ctx, userID)
	if err != nil {
		return nil, murphypostgres.Error("team membership", err)
	}
	memberships := make([]*murphy.TeamMembership, len(rows))
	for i, row := range rows {
		memberships[i] = toMembership(row)
	}
	return memberships, nil
}

func (r *Repository) RenewSession(ctx context.Context, id string, expiresAt, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("session", r.queries.RenewSession(ctx, RenewSessionParams{ExpiresAt: expiresAt, UpdatedAt: at, ID: id}))
}

func (r *Repository) RevokeSession(ctx context.Context, tokenHash []byte, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.RevokeSession(ctx, RevokeSessionParams{RevokedAt: &at, UpdatedAt: at, TokenHash: tokenHash})
	return murphypostgres.Changed("session", rows, err)
}

func (r *Repository) CreateSignIn(ctx context.Context, signIn *murphy.SignIn) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("sign-in", r.queries.CreateSignIn(ctx, CreateSignInParams{
		ID: signIn.GetId(), StateHash: signIn.GetStateHash(), Nonce: signIn.GetNonce(), Verifier: signIn.GetVerifier(),
		ReturnTo: database.Text(signIn.GetReturnTo()), CodeChallenge: database.Text(signIn.GetCodeChallenge()),
		ExpiresAt: signIn.GetExpiresAt().AsTime(),
		CreatedAt: signIn.GetCreatedAt().AsTime(), UpdatedAt: signIn.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) UseSignIn(ctx context.Context, stateHash []byte, now time.Time) (_ bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UseSignIn(ctx, UseSignInParams{UsedAt: &now, UpdatedAt: now, StateHash: stateHash, Now: now})
	if err != nil {
		return false, murphypostgres.Error("sign-in", err)
	}
	return rows == 1, nil
}

func (r *Repository) GetSignIn(ctx context.Context, stateHash []byte) (_ *murphy.SignIn, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetSignIn(ctx, stateHash)
	if err != nil {
		return nil, murphypostgres.Error("sign-in", err)
	}
	return &murphy.SignIn{
		Id: row.ID, StateHash: row.StateHash, Nonce: row.Nonce, Verifier: row.Verifier, ReturnTo: database.TextValue(row.ReturnTo), CodeChallenge: database.TextValue(row.CodeChallenge),
		ExpiresAt: timestamppb.New(row.ExpiresAt), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}, nil
}

func (r *Repository) DeleteExpiredSignIns(ctx context.Context, before time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	_, err = r.queries.DeleteExpiredSignIns(ctx, before)
	return err
}

func insertIdentity(ctx context.Context, queries *Queries, identity *murphy.Identity) error {
	return murphypostgres.Error("identity", queries.CreateIdentity(ctx, CreateIdentityParams{
		ID: identity.GetId(), UserID: identity.GetUserId(), Issuer: identity.GetIssuer(), Subject: identity.GetSubject(),
		CreatedAt: identity.GetCreatedAt().AsTime(), UpdatedAt: identity.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) CreateOneTimeCode(ctx context.Context, code *murphy.OneTimeCode) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("one-time code", r.queries.CreateOneTimeCode(ctx, CreateOneTimeCodeParams{
		ID: code.GetId(), CodeHash: code.GetCodeHash(), UserID: code.GetUserId(), Purpose: code.GetPurpose().Text(),
		CodeChallenge: database.Text(code.GetCodeChallenge()), ExpiresAt: code.GetExpiresAt().AsTime(),
		CreatedAt: code.GetCreatedAt().AsTime(), UpdatedAt: code.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) UseOneTimeCode(ctx context.Context, codeHash []byte, now time.Time) (_ bool, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UseOneTimeCode(ctx, UseOneTimeCodeParams{UsedAt: &now, UpdatedAt: now, CodeHash: codeHash, Now: now})
	if err != nil {
		return false, murphypostgres.Error("one-time code", err)
	}
	return rows == 1, nil
}

func (r *Repository) GetOneTimeCode(ctx context.Context, codeHash []byte) (_ *murphy.OneTimeCode, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetOneTimeCode(ctx, codeHash)
	if err != nil {
		return nil, murphypostgres.Error("one-time code", err)
	}
	return &murphy.OneTimeCode{
		Id: row.ID, CodeHash: row.CodeHash, UserId: row.UserID, Purpose: murphy.OneTimeCodePurposeFromText(row.Purpose),
		CodeChallenge: database.TextValue(row.CodeChallenge), ExpiresAt: timestamppb.New(row.ExpiresAt),
		UsedAt: database.Timestamp(row.UsedAt), CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}, nil
}

func (r *Repository) ListActiveSessions(ctx context.Context, userID, before string, limit int, now time.Time) (_ []*murphy.Session, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListActiveSessions(ctx, ListActiveSessionsParams{UserID: userID, Now: now, Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, murphypostgres.Error("session", err)
	}
	sessions := make([]*murphy.Session, len(rows))
	for i, row := range rows {
		sessions[i] = toSession(row)
	}
	return sessions, nil
}

func (r *Repository) RevokeSessionOfUser(ctx context.Context, userID, id string, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.RevokeSessionOfUser(ctx, RevokeSessionOfUserParams{RevokedAt: &at, UpdatedAt: at, ID: id, UserID: userID})
	return murphypostgres.Changed("session", rows, err)
}

func toSession(row Session) *murphy.Session {
	return &murphy.Session{
		Id: row.ID, UserId: row.UserID, TokenHash: row.TokenHash, Client: murphy.SessionClientFromText(row.Client),
		ExpiresAt: timestamppb.New(row.ExpiresAt), RenewableUntil: timestamppb.New(row.RenewableUntil), RevokedAt: database.Timestamp(row.RevokedAt),
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func (r *Repository) SetPassword(ctx context.Context, userID, hash string, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("password", r.queries.SetPassword(ctx, SetPasswordParams{ID: murphy.NewID(), UserID: userID, Hash: hash, At: at}))
}

func (r *Repository) GetPasswordHash(ctx context.Context, userID string) (_ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	hash, err := r.queries.GetPasswordHash(ctx, userID)
	if err != nil {
		return "", murphypostgres.Error("password", err)
	}
	return hash, nil
}

func (r *Repository) ListNotificationRules(ctx context.Context, userID string) (_ []*murphy.NotificationRule, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListNotificationRules(ctx, userID)
	if err != nil {
		return nil, murphypostgres.Error("notification rule", err)
	}
	return toNotificationRules(rows), nil
}

func (r *Repository) ListNotificationRulesOfUsers(ctx context.Context, userIDs []string, urgency murphy.Urgency) (_ []*murphy.NotificationRule, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListNotificationRulesOfUsers(ctx, ListNotificationRulesOfUsersParams{UserIds: userIDs, Urgency: urgency.Text()})
	if err != nil {
		return nil, murphypostgres.Error("notification rule", err)
	}
	return toNotificationRules(rows), nil
}

func toNotificationRules(rows []NotificationRule) []*murphy.NotificationRule {
	var rules []*murphy.NotificationRule
	for _, row := range rows {
		urgency := murphy.UrgencyFromText(row.Urgency)
		last := len(rules) - 1
		if last < 0 || rules[last].GetUserId() != row.UserID || rules[last].GetUrgency() != urgency {
			rules = append(rules, &murphy.NotificationRule{UserId: row.UserID, Urgency: urgency, Custom: true})
		}
		rule := rules[len(rules)-1]
		rule.Steps = append(rule.Steps, &murphy.NotificationStep{ContactMethodId: row.ContactMethodID, Delay: durationpb.New(time.Duration(row.DelaySeconds) * time.Second)})
	}
	return rules
}

func (r *Repository) DeleteNotificationRule(ctx context.Context, userID string, urgency murphy.Urgency) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return deleteNotificationRule(ctx, r.queries, userID, urgency)
}

func deleteNotificationRule(ctx context.Context, queries *Queries, userID string, urgency murphy.Urgency) error {
	return murphypostgres.Error("notification rule", queries.DeleteNotificationRules(ctx, DeleteNotificationRulesParams{UserID: userID, Urgency: urgency.Text()}))
}

func (r *Repository) ListNotificationPreferences(ctx context.Context, userID string) (_ []*murphy.NotificationPreference, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListNotificationPreferences(ctx, userID)
	if err != nil {
		return nil, murphypostgres.Error("notification preference", err)
	}
	return toNotificationPreferences(rows), nil
}

func (r *Repository) ListNotificationPreferencesOfUsers(ctx context.Context, userIDs []string, kind murphy.NotificationKind) (_ []*murphy.NotificationPreference, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListNotificationPreferencesOfUsers(ctx, ListNotificationPreferencesOfUsersParams{UserIds: userIDs, Kind: kind.Text()})
	if err != nil {
		return nil, murphypostgres.Error("notification preference", err)
	}
	return toNotificationPreferences(rows), nil
}

func (r *Repository) SetNotificationPreference(ctx context.Context, preference *murphy.NotificationPreference, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("notification preference", r.queries.SetNotificationPreference(ctx, SetNotificationPreferenceParams{
		ID: murphy.NewID(), UserID: preference.GetUserId(), Kind: preference.GetKind().Text(), At: at,
		Push:    preference.Wants(murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH),
		Email:   preference.Wants(murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL),
		Webhook: preference.Wants(murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK),
	}))
}

func (r *Repository) DeleteNotificationPreference(ctx context.Context, userID string, kind murphy.NotificationKind) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("notification preference", r.queries.DeleteNotificationPreference(ctx, DeleteNotificationPreferenceParams{UserID: userID, Kind: kind.Text()}))
}

func toNotificationPreferences(rows []NotificationPreference) []*murphy.NotificationPreference {
	preferences := make([]*murphy.NotificationPreference, len(rows))
	for i, row := range rows {
		preference := &murphy.NotificationPreference{UserId: row.UserID, Kind: murphy.NotificationKindFromText(row.Kind), Custom: true}
		for channel, wanted := range map[murphy.ContactMethodType]bool{
			murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH:    row.Push,
			murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL:   row.Email,
			murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK: row.Webhook,
		} {
			if wanted {
				preference.Channels = append(preference.Channels, channel)
			}
		}
		slices.Sort(preference.Channels)
		preferences[i] = preference
	}
	return preferences
}

func (r *Repository) ActiveUserTimeZones(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ActiveUserTimeZones(ctx, ids)
	if err != nil {
		return nil, murphypostgres.Error("user", err)
	}
	zones := make(map[string]string, len(rows))
	for _, row := range rows {
		zones[row.ID] = row.TimeZone
	}
	return zones, nil
}

func (r *Repository) CreateServiceAccount(ctx context.Context, account *murphy.ServiceAccount) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("service account", r.queries.CreateServiceAccount(ctx, CreateServiceAccountParams{
		ID: account.GetId(), Name: account.GetName(), CreatedAt: account.GetCreatedAt().AsTime(), UpdatedAt: account.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetServiceAccount(ctx context.Context, id string) (_ *murphy.ServiceAccount, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetServiceAccount(ctx, id)
	if err != nil {
		return nil, murphypostgres.Error("service account", err)
	}
	return toServiceAccount(row), nil
}

func (r *Repository) ListServiceAccounts(ctx context.Context, before string, limit int) (_ []*murphy.ServiceAccount, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListServiceAccounts(ctx, ListServiceAccountsParams{Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, murphypostgres.Error("service account", err)
	}
	accounts := make([]*murphy.ServiceAccount, len(rows))
	for i, row := range rows {
		accounts[i] = toServiceAccount(row)
	}
	return accounts, nil
}

func (r *Repository) UpdateServiceAccount(ctx context.Context, account *murphy.ServiceAccount) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.UpdateServiceAccount(ctx, UpdateServiceAccountParams{ID: account.GetId(), Name: account.GetName(), UpdatedAt: account.GetUpdatedAt().AsTime()})
	return murphypostgres.Changed("service account", rows, err)
}

func (r *Repository) DeleteServiceAccount(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteServiceAccount(ctx, id)
	return murphypostgres.Changed("service account", rows, err)
}

func (r *Repository) ServiceAccountNames(ctx context.Context, ids []string) (_ map[string]string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ServiceAccountNames(ctx, ids)
	if err != nil {
		return nil, murphypostgres.Error("service account", err)
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

func (r *Repository) CreateApiToken(ctx context.Context, token *murphy.ApiToken) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("API token", r.queries.CreateApiToken(ctx, CreateApiTokenParams{
		ID: token.GetId(), ServiceAccountID: token.GetServiceAccountId(), Name: token.GetName(), TokenHash: token.GetTokenHash(),
		ExpiresAt: database.Time(token.GetExpiresAt()), CreatedAt: token.GetCreatedAt().AsTime(), UpdatedAt: token.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) ListApiTokens(ctx context.Context, serviceAccountID, before string, limit int) (_ []*murphy.ApiToken, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListApiTokens(ctx, ListApiTokensParams{ServiceAccountID: serviceAccountID, Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, murphypostgres.Error("API token", err)
	}
	tokens := make([]*murphy.ApiToken, len(rows))
	for i, row := range rows {
		tokens[i] = toApiToken(row)
	}
	return tokens, nil
}

func (r *Repository) DeleteApiToken(ctx context.Context, serviceAccountID, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteApiToken(ctx, DeleteApiTokenParams{ServiceAccountID: serviceAccountID, ID: id})
	return murphypostgres.Changed("API token", rows, err)
}

func (r *Repository) GetActiveApiToken(ctx context.Context, tokenHash []byte, now time.Time) (_ *murphy.ApiToken, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetActiveApiToken(ctx, GetActiveApiTokenParams{TokenHash: tokenHash, Now: &now})
	if err != nil {
		return nil, murphypostgres.Error("API token", err)
	}
	return toApiToken(row), nil
}

func (r *Repository) MarkApiTokenUsed(ctx context.Context, id string, at time.Time) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	return murphypostgres.Error("API token", r.queries.MarkApiTokenUsed(ctx, MarkApiTokenUsedParams{ID: id, LastUsedAt: &at}))
}

func toServiceAccount(row ServiceAccount) *murphy.ServiceAccount {
	return &murphy.ServiceAccount{Id: row.ID, Name: row.Name, CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt)}
}

func toApiToken(row ApiToken) *murphy.ApiToken {
	return &murphy.ApiToken{
		Id: row.ID, ServiceAccountId: row.ServiceAccountID, Name: row.Name, TokenHash: row.TokenHash,
		ExpiresAt: database.Timestamp(row.ExpiresAt), LastUsedAt: database.Timestamp(row.LastUsedAt),
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}
